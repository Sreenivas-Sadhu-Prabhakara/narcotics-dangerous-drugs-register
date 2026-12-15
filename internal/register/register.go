package register

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Register is the whole of the user's data: their own drug list, and the
// append-only chain of entries recorded against it.
//
// There is no balance field here, and there is no balance field on a drug or on
// an entry. Every balance this tool shows is worked out by replaying the chain
// from the beginning, every time it is asked for. That is the design: a stored
// total can be edited to agree with a shortfall, and a derived one cannot.
type Register struct {
	Facility Facility `json:"facility"`
	DrugList []Drug   `json:"drugs"`
	Entries  []Entry  `json:"entries"`
}

// Facility is who is keeping the register, printed on the export.
type Facility struct {
	Name           string `json:"name"`
	LicenceNo      string `json:"licenceNo"`
	Address        string `json:"address"`
	PersonInCharge string `json:"personInCharge"`
	// Market is "IN" or "PH" or empty, and changes nothing but the wording of
	// the reminders about which rules the user should be checking.
	Market string `json:"market"`
}

// New starts an empty register. The drug list starts empty on purpose: see Drug.
func New() *Register {
	return &Register{DrugList: []Drug{}, Entries: []Entry{}}
}

// Normalise tidies a register loaded from a file. It does not and must not
// repair the chain: a file whose hashes do not line up stays exactly as it was
// found, so that Verify reports the break instead of the tool quietly hiding it.
func (r *Register) Normalise() {
	if r.DrugList == nil {
		r.DrugList = []Drug{}
	}
	if r.Entries == nil {
		r.Entries = []Entry{}
	}
	for i, d := range r.DrugList {
		r.DrugList[i] = NormaliseDrug(d)
	}
	r.Facility.Name = strings.TrimSpace(r.Facility.Name)
	r.Facility.LicenceNo = strings.TrimSpace(r.Facility.LicenceNo)
	r.Facility.Address = strings.TrimSpace(r.Facility.Address)
	r.Facility.PersonInCharge = strings.TrimSpace(r.Facility.PersonInCharge)
	r.Facility.Market = strings.ToUpper(strings.TrimSpace(r.Facility.Market))
}

// InsufficientBalanceError is the refusal that matters most in this tool: an
// issue larger than the stock the register says is there.
//
// It is an error and not a warning. A register that lets you take out more than
// went in is a register that balances on paper while the stock does not, and
// that is the discrepancy the whole exercise exists to make impossible to
// create by accident.
type InsufficientBalanceError struct {
	DrugID    string
	DrugName  string
	Unit      string
	Requested Qty
	Available Qty
}

func (e *InsufficientBalanceError) Error() string {
	return fmt.Sprintf(
		"REFUSED: issuing %s %s of %s would take the balance below nought — the register holds %s %s. "+
			"Nothing has been recorded. Either the quantity is wrong, or a receipt has not been entered, or stock is missing: count the stock and find out which before you record anything",
		e.Requested, e.Unit, e.DrugName, e.Available, e.Unit)
}

// ErrClockWentBackwards is refused rather than recorded: an entry timestamped
// before the one above it is indistinguishable from a back-dated one, and
// Verify would — correctly — report it as a break in the chain.
var ErrClockWentBackwards = errors.New("this machine's clock reads earlier than the last entry recorded")

// Last is the entry at the end of the chain.
func (r *Register) Last() (Entry, bool) {
	if len(r.Entries) == 0 {
		return Entry{}, false
	}
	return r.Entries[len(r.Entries)-1], true
}

// HeadHash is the hash of the last entry, or the genesis hash for an empty
// register. This single value commits to the entire register: write it down or
// photograph it, and nobody can afterwards remove entries from the end of the
// file without you being able to show it.
func (r *Register) HeadHash() string {
	if last, ok := r.Last(); ok {
		return last.Hash
	}
	return GenesisHash
}

// EntryBySeq finds an entry by its sequence number.
func (r *Register) EntryBySeq(seq int) (Entry, bool) {
	for _, e := range r.Entries {
		if e.Seq == seq {
			return e, true
		}
	}
	return Entry{}, false
}

// Append records a receipt or an issue. It is the only way an entry enters this
// register, and there is no counterpart that changes or removes one.
//
// The caller supplies the drug, the quantity and the paperwork. It does not
// supply the sequence number, the recording time, the hash or the drug
// snapshot: those are this function's to set, which is what stops a caller
// back-dating an entry or slipping one in between two others.
func (r *Register) Append(draft Entry, now time.Time) (Entry, error) {
	kind, err := ParseKind(string(draft.Kind))
	if err != nil {
		return Entry{}, err
	}
	if kind == Reversal {
		return Entry{}, errors.New("a correction is recorded with Reverse, which has to name the entry it corrects and why")
	}

	drug, ok := r.Drug(draft.DrugID)
	if !ok {
		return Entry{}, fmt.Errorf("no drug with the short code %q is on your drug list; add it there first", strings.TrimSpace(draft.DrugID))
	}
	if !draft.Quantity.Positive() {
		return Entry{}, fmt.Errorf("a %s needs a quantity greater than nought", kind)
	}
	asserted, err := ParseAssertedDate(draft.AssertedDate)
	if err != nil {
		return Entry{}, err
	}
	if strings.TrimSpace(draft.RecordedBy) == "" {
		return Entry{}, errors.New("every entry has to name the person recording it")
	}
	if kind == Issue {
		if strings.TrimSpace(draft.Prescriber) == "" {
			return Entry{}, errors.New("an issue of a controlled drug has to name the prescriber")
		}
		if strings.TrimSpace(draft.Patient) == "" && strings.TrimSpace(draft.PatientRef) == "" {
			return Entry{}, errors.New("an issue has to identify the patient, by name or by a reference that your own records can resolve")
		}
	}
	if kind == Receipt && strings.TrimSpace(draft.Supplier) == "" {
		return Entry{}, errors.New("a receipt has to name where the stock came from")
	}

	if kind == Issue {
		available := r.Balance(drug.ID)
		if draft.Quantity > available {
			return Entry{}, &InsufficientBalanceError{
				DrugID: drug.ID, DrugName: drug.Describe(), Unit: drug.Unit,
				Requested: draft.Quantity, Available: available,
			}
		}
	}

	entry := Entry{
		Kind:            kind,
		DrugID:          drug.ID,
		DrugName:        drug.Name,
		DrugStrength:    drug.Strength,
		DrugForm:        drug.Form,
		Unit:            drug.Unit,
		Quantity:        draft.Quantity,
		AssertedDate:    asserted,
		Supplier:        strings.TrimSpace(draft.Supplier),
		InvoiceRef:      strings.TrimSpace(draft.InvoiceRef),
		Prescriber:      strings.TrimSpace(draft.Prescriber),
		PrescriberRegNo: strings.TrimSpace(draft.PrescriberRegNo),
		Patient:         strings.TrimSpace(draft.Patient),
		PatientRef:      strings.TrimSpace(draft.PatientRef),
		PrescriptionRef: strings.TrimSpace(draft.PrescriptionRef),
		RecordedBy:      strings.TrimSpace(draft.RecordedBy),
		Witness:         strings.TrimSpace(draft.Witness),
		Note:            strings.TrimSpace(draft.Note),
	}
	if kind == Receipt {
		entry.Prescriber, entry.PrescriberRegNo = "", ""
		entry.Patient, entry.PatientRef, entry.PrescriptionRef = "", "", ""
	} else {
		entry.Supplier, entry.InvoiceRef = "", ""
	}
	return r.seal(entry, now)
}

// Reverse appends a correcting entry that cancels an earlier one. This is the
// whole of the correction mechanism, and it adds a line rather than changing
// one: the original stays in the register, visibly reversed, with the reason
// beside it and the name of whoever decided.
func (r *Register) Reverse(seq int, reason, recordedBy string, now time.Time) (Entry, error) {
	original, ok := r.EntryBySeq(seq)
	if !ok {
		return Entry{}, fmt.Errorf("there is no entry %d in this register", seq)
	}
	if original.Kind == Reversal {
		return Entry{}, fmt.Errorf("entry %d is itself a correction. A correction is not undone by another correction — record the receipt or issue you actually meant, and say in its note what happened", seq)
	}
	if who, already := r.ReversedBy(seq); already {
		return Entry{}, fmt.Errorf("entry %d was already corrected by entry %d", seq, who)
	}
	if strings.TrimSpace(reason) == "" {
		return Entry{}, errors.New("a correction has to say why. A reversal with no reason is the thing an inspector asks about")
	}
	if strings.TrimSpace(recordedBy) == "" {
		return Entry{}, errors.New("every entry has to name the person recording it")
	}

	// Reversing a receipt takes that stock back out, and that can no more go
	// below nought than an ordinary issue can.
	if original.Kind == Receipt {
		if available := r.Balance(original.DrugID); original.Quantity > available {
			return Entry{}, &InsufficientBalanceError{
				DrugID: original.DrugID, DrugName: original.DrugName, Unit: original.Unit,
				Requested: original.Quantity, Available: available,
			}
		}
	}

	entry := Entry{
		Kind:         Reversal,
		DrugID:       original.DrugID,
		DrugName:     original.DrugName,
		DrugStrength: original.DrugStrength,
		DrugForm:     original.DrugForm,
		Unit:         original.Unit,
		Quantity:     original.Quantity,
		ReversesSeq:  original.Seq,
		Reason:       strings.TrimSpace(reason),
		RecordedBy:   strings.TrimSpace(recordedBy),
	}
	return r.seal(entry, now)
}

// seal stamps an entry with its place in the chain and links it to the one
// before. It is the only writer of Seq, RecordedAt, PrevHash and Hash.
func (r *Register) seal(entry Entry, now time.Time) (Entry, error) {
	now = now.UTC().Truncate(time.Second)
	entry.PrevHash = GenesisHash
	if last, ok := r.Last(); ok {
		if now.Before(last.RecordedAt) {
			return Entry{}, fmt.Errorf("%w (%s, against this entry's %s). Nothing has been recorded. Put the clock right and record the entry again: an entry timestamped before the one above it cannot be told apart from a back-dated one",
				ErrClockWentBackwards, now.Format(time.RFC3339), last.RecordedAt.UTC().Format(time.RFC3339))
		}
		entry.PrevHash = last.Hash
	}
	entry.Seq = len(r.Entries) + 1
	entry.RecordedAt = now
	entry.Hash = entry.ComputeHash()
	r.Entries = append(r.Entries, entry)
	return entry, nil
}

// ReversedBy returns the sequence number of the correction that cancels an
// entry, if there is one.
func (r *Register) ReversedBy(seq int) (int, bool) {
	for _, e := range r.Entries {
		if e.Kind == Reversal && e.ReversesSeq == seq {
			return e.Seq, true
		}
	}
	return 0, false
}

// --------- verification ---------

// Verification is what re-walking the chain found.
type Verification struct {
	OK      bool `json:"ok"`
	Entries int  `json:"entries"`
	// BreakAtSeq is the sequence number of the first entry that does not hold
	// up, or nought when the chain is intact.
	BreakAtSeq int `json:"breakAtSeq"`
	// BreakAtIndex is that entry's position in the file, counted from nought,
	// which is where to look when the sequence numbers themselves are wrong.
	BreakAtIndex int    `json:"breakAtIndex"`
	Reason       string `json:"reason"`
	HeadHash     string `json:"headHash"`
	// HeadMatches is set only when the caller supplied a head hash it had
	// recorded earlier. False means entries have been taken off the end.
	HeadChecked bool `json:"headChecked"`
	HeadMatches bool `json:"headMatches"`
}

// Verify re-walks the chain from the beginning and reports the first entry that
// does not hold up, by sequence number and by position in the file.
//
// It catches three things. An altered entry: the hash recomputed from its own
// content no longer matches the hash stored with it. A deleted or reordered
// entry: the next entry's previous hash no longer matches its predecessor.
// A back-dated entry: a recording time earlier than the entry above it.
//
// It cannot, on its own, catch entries removed from the end of the file — there
// is nothing left to disagree with. That is what expectedHead is for: pass the
// head hash you wrote down last time and a truncated register is caught too.
// Pass an empty string if you have not got one.
func (r *Register) Verify(expectedHead string) Verification {
	out := Verification{OK: true, Entries: len(r.Entries), HeadHash: r.HeadHash()}

	prev := GenesisHash
	var prevTime time.Time
	for i, e := range r.Entries {
		fail := func(reason string) Verification {
			out.OK = false
			out.BreakAtSeq = e.Seq
			out.BreakAtIndex = i
			out.Reason = reason
			out.HeadChecked = strings.TrimSpace(expectedHead) != ""
			return out
		}
		if e.Seq != i+1 {
			return fail(fmt.Sprintf("the entry at position %d in the file is numbered %d. Entry numbers run 1, 2, 3 with nothing missing, so a gap or a repeat means an entry has been removed or inserted", i+1, e.Seq))
		}
		if e.PrevHash != prev {
			if i == 0 {
				return fail("the first entry does not start the chain: its previous hash is not the genesis hash, which means at least one entry has been removed from the front of the register")
			}
			return fail(fmt.Sprintf("entry %d does not follow entry %d: it carries previous hash %s, but entry %d hashes to %s. An entry between them has been removed, or the order has been changed", e.Seq, e.Seq-1, shorten(e.PrevHash), e.Seq-1, shorten(prev)))
		}
		if recomputed := e.ComputeHash(); recomputed != e.Hash {
			return fail(fmt.Sprintf("entry %d has been altered: its contents now hash to %s, but the hash stored with it is %s. Compare it against your printed or exported copy to see what was changed", e.Seq, shorten(recomputed), shorten(e.Hash)))
		}
		if i > 0 && e.RecordedAt.Before(prevTime) {
			return fail(fmt.Sprintf("entry %d was recorded at %s, before entry %d at %s. Entries are recorded in order, so this one has been back-dated", e.Seq, e.RecordedAt.UTC().Format(time.RFC3339), e.Seq-1, prevTime.UTC().Format(time.RFC3339)))
		}
		if e.Kind == Reversal {
			original, ok := r.EntryBySeq(e.ReversesSeq)
			if !ok || e.ReversesSeq >= e.Seq {
				return fail(fmt.Sprintf("entry %d says it corrects entry %d, which is not an earlier entry in this register", e.Seq, e.ReversesSeq))
			}
			if original.DrugID != e.DrugID || original.Quantity != e.Quantity {
				return fail(fmt.Sprintf("entry %d corrects entry %d but does not match it: a correction cancels the whole of one entry, for the same drug and the same quantity", e.Seq, e.ReversesSeq))
			}
		}
		prev = e.Hash
		prevTime = e.RecordedAt
	}

	if want := strings.TrimSpace(expectedHead); want != "" {
		out.HeadChecked = true
		out.HeadMatches = strings.EqualFold(want, out.HeadHash)
		if !out.HeadMatches && out.OK {
			out.OK = false
			out.Reason = fmt.Sprintf("the chain holds together, but it does not end where you recorded it ending. You expected the register to head at %s; it heads at %s after %d entries. Entries have been removed from the end of the file, or this is a different copy of the register",
				shorten(want), shorten(out.HeadHash), out.Entries)
		}
	}
	return out
}

func shorten(hash string) string {
	if len(hash) <= 12 {
		return hash
	}
	return hash[:12] + "…"
}
