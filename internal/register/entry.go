package register

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Kind is what an entry records.
type Kind string

const (
	// Receipt is stock coming in: a delivery from a supplier, a transfer in, a
	// return to stock.
	Receipt Kind = "receipt"
	// Issue is stock going out: a dispensing against a prescription, an
	// administration, a destruction, a transfer out.
	Issue Kind = "issue"
	// Reversal cancels the effect of one earlier entry. It is the only way to
	// correct this register, because there is no edit and no delete.
	Reversal Kind = "reversal"
)

// ParseKind reads a kind from the interface or a file.
func ParseKind(raw string) (Kind, error) {
	switch Kind(strings.ToLower(strings.TrimSpace(raw))) {
	case Receipt:
		return Receipt, nil
	case Issue:
		return Issue, nil
	case Reversal:
		return Reversal, nil
	}
	return "", fmt.Errorf("%q is not a receipt, an issue or a reversal", raw)
}

// Label is the kind in the words the register uses on screen.
func (k Kind) Label() string {
	switch k {
	case Receipt:
		return "Received"
	case Issue:
		return "Issued"
	case Reversal:
		return "Correction"
	}
	return string(k)
}

// GenesisHash stands in for the previous hash of the first entry, so that every
// entry in the file carries a 64-character previous hash and a reader can tell
// "this is the first entry" from "the previous hash is missing".
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// Entry is one line of the register. Once it is appended it is never changed
// and never removed: a mistake is corrected by appending a Reversal that
// references it and says why.
//
// Two different times appear here and they are deliberately not the same field.
// RecordedAt is set by this tool from the machine clock at the moment the entry
// is appended, and cannot be supplied, chosen or back-dated. AssertedDate is
// the date the person recording the entry says the stock actually moved. They
// are usually the same day; when they are not, the register shows both and
// labels the second as the user's own assertion.
type Entry struct {
	Seq        int       `json:"seq"`
	RecordedAt time.Time `json:"recordedAt"`
	Kind       Kind      `json:"kind"`

	// The drug, snapshotted as it was named when the entry was recorded, so
	// that later editing of the drug list cannot silently restate history. The
	// snapshot is inside the hash; the drug list is not.
	DrugID       string `json:"drugId"`
	DrugName     string `json:"drugName"`
	DrugStrength string `json:"drugStrength"`
	DrugForm     string `json:"drugForm"`
	Unit         string `json:"unit"`

	// Quantity is always positive and always in Unit. Which way it moves the
	// balance is decided by Kind, never by a sign.
	Quantity Qty `json:"quantity"`

	// AssertedDate is the date the person says the movement happened, in
	// YYYY-MM-DD. It is their assertion, not this tool's observation, and the
	// register never uses it to order entries or to work out a balance.
	AssertedDate string `json:"assertedDate"`

	// Receipt side.
	Supplier   string `json:"supplier"`
	InvoiceRef string `json:"invoiceRef"`

	// Issue side. A controlled drug goes out against a named prescriber and an
	// identified patient; both are sensitive and both stay on this machine.
	Prescriber      string `json:"prescriber"`
	PrescriberRegNo string `json:"prescriberRegNo"`
	Patient         string `json:"patient"`
	PatientRef      string `json:"patientRef"`
	PrescriptionRef string `json:"prescriptionRef"`

	// Who at the pharmacy or clinic recorded this, and anyone who witnessed it.
	RecordedBy string `json:"recordedBy"`
	Witness    string `json:"witness"`

	// Note is free text. Reason is required on a Reversal and says why the
	// correction is being made.
	Note   string `json:"note"`
	Reason string `json:"reason"`

	// ReversesSeq is the entry a Reversal cancels; nought on anything else.
	ReversesSeq int `json:"reversesSeq"`

	// The chain. PrevHash is the hash of the entry before this one, or
	// GenesisHash for the first. Hash covers PrevHash and every field above.
	PrevHash string `json:"prevHash"`
	Hash     string `json:"hash"`
}

// canonical builds the exact bytes that are hashed.
//
// It is written by hand rather than taken from JSON because a hash is only
// evidence if the bytes behind it cannot move: a field reordered by a library,
// a time formatted with a different precision, or a quantity written as "2"
// in one version and "2.0" in the next would all change the hash of an entry
// nobody touched, and a chain that breaks by itself tells you nothing.
//
// Every value is written length-prefixed, so no value can be split or joined to
// forge the same bytes from different content — "ab" + "c" cannot be made to
// look like "a" + "bc".
func (e Entry) canonical() []byte {
	var b strings.Builder
	field := func(key, value string) {
		b.WriteString(key)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(len(value)))
		b.WriteByte(':')
		b.WriteString(value)
		b.WriteByte('\n')
	}
	b.WriteString("ndr-entry-v1\n")
	field("seq", strconv.Itoa(e.Seq))
	field("recordedAt", e.RecordedAt.UTC().Format(time.RFC3339))
	field("kind", string(e.Kind))
	field("drugId", e.DrugID)
	field("drugName", e.DrugName)
	field("drugStrength", e.DrugStrength)
	field("drugForm", e.DrugForm)
	field("unit", e.Unit)
	field("quantity", e.Quantity.Canonical())
	field("assertedDate", e.AssertedDate)
	field("supplier", e.Supplier)
	field("invoiceRef", e.InvoiceRef)
	field("prescriber", e.Prescriber)
	field("prescriberRegNo", e.PrescriberRegNo)
	field("patient", e.Patient)
	field("patientRef", e.PatientRef)
	field("prescriptionRef", e.PrescriptionRef)
	field("recordedBy", e.RecordedBy)
	field("witness", e.Witness)
	field("note", e.Note)
	field("reason", e.Reason)
	field("reversesSeq", strconv.Itoa(e.ReversesSeq))
	field("prevHash", e.PrevHash)
	return []byte(b.String())
}

// ComputeHash is the entry's own hash: SHA-256 over the previous hash and this
// entry's content. Changing any byte of any field, or re-pointing the entry at
// a different predecessor, changes it.
func (e Entry) ComputeHash() string {
	sum := sha256.Sum256(e.canonical())
	return hex.EncodeToString(sum[:])
}

// Effect is how much this entry moves the balance of its drug, given the entry
// it reverses when it is a Reversal. A receipt adds, an issue takes away, and a
// reversal does the opposite of whatever it cancels.
func (e Entry) Effect(reversed *Entry) Qty {
	switch e.Kind {
	case Receipt:
		return e.Quantity
	case Issue:
		return -e.Quantity
	case Reversal:
		if reversed == nil {
			return 0
		}
		switch reversed.Kind {
		case Receipt:
			return -e.Quantity
		case Issue:
			return e.Quantity
		}
	}
	return 0
}

// Short is the first eight characters of the hash, which is what a person can
// usefully compare by eye against a printed register.
func (e Entry) Short() string {
	if len(e.Hash) < 8 {
		return e.Hash
	}
	return e.Hash[:8]
}

// ParseAssertedDate checks a user-asserted movement date. An empty date is
// allowed and means "the person did not say"; the register never substitutes
// the recording date for it.
func ParseAssertedDate(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", nil
	}
	parsed, err := time.Parse("2006-01-02", text)
	if err != nil {
		return "", fmt.Errorf("%q is not a date in YYYY-MM-DD form", raw)
	}
	return parsed.Format("2006-01-02"), nil
}
