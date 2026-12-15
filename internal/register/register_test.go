package register

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// at is a fixed clock, so every test in this file produces the same hashes.
func at(day, hour int) time.Time {
	return time.Date(2026, time.March, day, hour, 0, 0, 0, time.UTC)
}

// fixture builds a register with two drugs on the user's own list and no
// entries. The schedules are the user's text; nothing here is this tool's.
func fixture(t *testing.T) *Register {
	t.Helper()
	r := New()
	for _, d := range []Drug{
		{ID: "tab-a", Name: "Tablet A", Strength: "10 mg", Form: "tablet", Unit: "tablet", Schedule: "as per our licence", ScheduleSource: "typed in by the pharmacist"},
		{ID: "inj-b", Name: "Injection B", Strength: "100 mg/2 mL", Form: "ampoule", Unit: "ampoule"},
		{ID: "liq-c", Name: "Oral solution C", Strength: "5 mg/5 mL", Form: "solution", Unit: "mL"},
	} {
		if _, err := r.PutDrug(d); err != nil {
			t.Fatalf("PutDrug(%s): %v", d.ID, err)
		}
	}
	return r
}

func receipt(drug, qty, who string) Entry {
	return Entry{Kind: Receipt, DrugID: drug, Quantity: MustParseQty(qty), Supplier: "Wholesaler", InvoiceRef: "INV-1", RecordedBy: who}
}

func issue(drug, qty, who string) Entry {
	return Entry{
		Kind: Issue, DrugID: drug, Quantity: MustParseQty(qty),
		Prescriber: "Dr Example", PrescriberRegNo: "REG-1", Patient: "Patient One", PatientRef: "PT-1",
		PrescriptionRef: "RX-1", RecordedBy: who,
	}
}

func mustAppend(t *testing.T, r *Register, draft Entry, when time.Time) Entry {
	t.Helper()
	e, err := r.Append(draft, when)
	if err != nil {
		t.Fatalf("Append(%s %s %s): %v", draft.Kind, draft.Quantity, draft.DrugID, err)
	}
	return e
}

// ---------- the balance is derived, not stored ----------

func TestBalanceIsDerivedByReplay(t *testing.T) {
	cases := []struct {
		name string
		// moves are kind/drug/quantity triples applied in order.
		moves   [][3]string
		drug    string
		want    string
		wantErr bool
	}{
		{
			name:  "a drug with no movement at all derives nought",
			drug:  "tab-a",
			want:  "0",
			moves: nil,
		},
		{
			name:  "one receipt",
			moves: [][3]string{{"receipt", "tab-a", "100"}},
			drug:  "tab-a", want: "100",
		},
		{
			name: "receipts and issues net off",
			moves: [][3]string{
				{"receipt", "tab-a", "100"},
				{"issue", "tab-a", "10"},
				{"issue", "tab-a", "15"},
				{"receipt", "tab-a", "50"},
			},
			drug: "tab-a", want: "125",
		},
		{
			name: "issuing the whole balance lands on exactly nought",
			moves: [][3]string{
				{"receipt", "inj-b", "10"},
				{"issue", "inj-b", "10"},
			},
			drug: "inj-b", want: "0",
		},
		{
			name: "fractional millilitres stay exact",
			moves: [][3]string{
				{"receipt", "liq-c", "100"},
				{"issue", "liq-c", "2.5"},
				{"issue", "liq-c", "2.5"},
				{"issue", "liq-c", "0.125"},
			},
			drug: "liq-c", want: "94.875",
		},
		{
			name: "another drug's movements do not touch this balance",
			moves: [][3]string{
				{"receipt", "tab-a", "100"},
				{"receipt", "inj-b", "40"},
				{"issue", "inj-b", "40"},
			},
			drug: "tab-a", want: "100",
		},
		{
			name: "an issue larger than the balance is refused and changes nothing",
			moves: [][3]string{
				{"receipt", "tab-a", "10"},
				{"issue", "tab-a", "11"},
			},
			drug: "tab-a", want: "10", wantErr: true,
		},
		{
			name: "an issue against a drug with no stock at all is refused",
			moves: [][3]string{
				{"issue", "tab-a", "1"},
			},
			drug: "tab-a", want: "0", wantErr: true,
		},
		{
			name: "issuing exactly the balance is allowed; one thousandth more is not",
			moves: [][3]string{
				{"receipt", "liq-c", "5"},
				{"issue", "liq-c", "5"},
				{"issue", "liq-c", "0.001"},
			},
			drug: "liq-c", want: "0", wantErr: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := fixture(t)
			var lastErr error
			for i, move := range c.moves {
				draft := receipt(move[1], move[2], "Pharmacist")
				if move[0] == "issue" {
					draft = issue(move[1], move[2], "Pharmacist")
				}
				_, err := r.Append(draft, at(1, i+1))
				if err != nil {
					lastErr = err
				}
			}
			if c.wantErr && lastErr == nil {
				t.Fatal("wanted the register to refuse a move; it accepted every one")
			}
			if !c.wantErr && lastErr != nil {
				t.Fatalf("unexpected refusal: %v", lastErr)
			}
			if got := r.Balance(c.drug); got.String() != c.want {
				t.Errorf("Balance(%s) = %s, want %s", c.drug, got, c.want)
			}
		})
	}
}

func TestIssueOverBalanceIsRefusedLoudly(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "10", "Pharmacist"), at(1, 9))

	before := len(r.Entries)
	_, err := r.Append(issue("tab-a", "10.001", "Pharmacist"), at(1, 10))
	if err == nil {
		t.Fatal("the register accepted an issue larger than the balance")
	}

	var insufficient *InsufficientBalanceError
	if !errors.As(err, &insufficient) {
		t.Fatalf("error was %T, want *InsufficientBalanceError", err)
	}
	if insufficient.Available != MustParseQty("10") || insufficient.Requested != MustParseQty("10.001") {
		t.Errorf("error reports %s requested against %s available", insufficient.Requested, insufficient.Available)
	}
	if !strings.Contains(err.Error(), "REFUSED") {
		t.Errorf("the refusal is not loud enough: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "Nothing has been recorded") {
		t.Errorf("the refusal does not say that nothing was recorded: %q", err.Error())
	}
	if len(r.Entries) != before {
		t.Errorf("a refused issue left %d entries behind", len(r.Entries)-before)
	}
	if got := r.Balance("tab-a"); got != MustParseQty("10") {
		t.Errorf("balance after a refused issue is %s, want 10", got)
	}
}

func TestReplayTwiceGivesTheSameBalance(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "100", "Pharmacist"), at(1, 1))
	mustAppend(t, r, issue("tab-a", "12.5", "Pharmacist"), at(1, 2))
	mustAppend(t, r, receipt("liq-c", "60", "Pharmacist"), at(1, 3))
	mustAppend(t, r, issue("liq-c", "2.125", "Pharmacist"), at(1, 4))
	if _, err := r.Reverse(2, "quantity misread from the prescription", "Pharmacist", at(1, 5)); err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	first := r.Balance("tab-a")
	second := r.Balance("tab-a")
	if first != second {
		t.Fatalf("two replays of the same chain gave %s then %s", first, second)
	}
	if first != MustParseQty("100") {
		t.Errorf("balance after the correction is %s, want 100", first)
	}

	// And a replay after a round trip through the data file agrees too: the
	// balance comes from the entries, so saving and loading cannot move it.
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	reloaded := New()
	if err := json.Unmarshal(raw, reloaded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	reloaded.Normalise()
	if got := reloaded.Balance("tab-a"); got != first {
		t.Errorf("after save and load the balance is %s, want %s", got, first)
	}
	if got := reloaded.Balance("liq-c"); got != MustParseQty("57.875") {
		t.Errorf("after save and load liq-c is %s, want 57.875", got)
	}
}

// There is no stored balance to mutate. This test states that as a fact about
// the serialised data, so that adding one would break the build.
func TestNoStoredBalanceFieldAnywhere(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "5", "Pharmacist"), at(1, 1))
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, drug := range generic["drugs"].([]any) {
		for key := range drug.(map[string]any) {
			if strings.Contains(strings.ToLower(key), "balance") || strings.Contains(strings.ToLower(key), "stock") {
				t.Errorf("a drug carries field %q; the balance must be derived, never stored", key)
			}
		}
	}
	for _, entry := range generic["entries"].([]any) {
		for key := range entry.(map[string]any) {
			if strings.Contains(strings.ToLower(key), "balance") {
				t.Errorf("an entry carries field %q; the balance must be derived, never stored", key)
			}
		}
	}
	for key := range generic {
		if strings.Contains(strings.ToLower(key), "balance") {
			t.Errorf("the register carries field %q; the balance must be derived, never stored", key)
		}
	}
}

// ---------- corrections ----------

func TestReverseIsTheOnlyCorrection(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("inj-b", "20", "Pharmacist"), at(2, 9))
	wrong := mustAppend(t, r, issue("inj-b", "5", "Pharmacist"), at(2, 10))
	if got := r.Balance("inj-b"); got != MustParseQty("15") {
		t.Fatalf("balance before the correction is %s, want 15", got)
	}

	correction, err := r.Reverse(wrong.Seq, "two ampoules issued, five entered; witness countersigned", "Pharmacist", at(2, 11))
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}
	if correction.Kind != Reversal || correction.ReversesSeq != wrong.Seq {
		t.Errorf("correction is %s referencing %d", correction.Kind, correction.ReversesSeq)
	}
	if correction.Quantity != wrong.Quantity {
		t.Errorf("correction quantity is %s, want the whole of %s", correction.Quantity, wrong.Quantity)
	}
	if got := r.Balance("inj-b"); got != MustParseQty("20") {
		t.Errorf("balance after reversing the issue is %s, want 20", got)
	}

	// The original is still there, untouched, with the correction beside it.
	original, ok := r.EntryBySeq(wrong.Seq)
	if !ok {
		t.Fatal("the reversed entry has gone from the register")
	}
	if original.Quantity != MustParseQty("5") || original.Kind != Issue {
		t.Error("the reversed entry was altered rather than cancelled")
	}
	if by, reversed := r.ReversedBy(wrong.Seq); !reversed || by != correction.Seq {
		t.Errorf("ReversedBy(%d) = %d, %v", wrong.Seq, by, reversed)
	}

	// And then the entry that was actually meant.
	if _, err := r.Append(issue("inj-b", "2", "Pharmacist"), at(2, 12)); err != nil {
		t.Fatalf("recording the correct issue: %v", err)
	}
	if got := r.Balance("inj-b"); got != MustParseQty("18") {
		t.Errorf("final balance is %s, want 18", got)
	}
	if v := r.Verify(""); !v.OK {
		t.Errorf("the chain broke across a correction: %s", v.Reason)
	}
}

func TestReverseRefusals(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "10", "Pharmacist"), at(3, 9))
	mustAppend(t, r, issue("tab-a", "10", "Pharmacist"), at(3, 10))
	correction, err := r.Reverse(2, "wrong patient", "Pharmacist", at(3, 11))
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	cases := []struct {
		name   string
		seq    int
		reason string
		who    string
		want   string
	}{
		{name: "no such entry", seq: 99, reason: "a reason", who: "Pharmacist", want: "no entry 99"},
		{name: "a reason is required", seq: 1, reason: "   ", who: "Pharmacist", want: "has to say why"},
		{name: "the recorder is required", seq: 1, reason: "a reason", who: " ", want: "name the person"},
		{name: "a correction cannot be corrected", seq: correction.Seq, reason: "a reason", who: "Pharmacist", want: "itself a correction"},
		{name: "an entry cannot be corrected twice", seq: 2, reason: "a reason", who: "Pharmacist", want: "already corrected"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := len(r.Entries)
			_, err := r.Reverse(c.seq, c.reason, c.who, at(3, 12))
			if err == nil {
				t.Fatal("wanted a refusal")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err.Error(), c.want)
			}
			if len(r.Entries) != before {
				t.Error("a refused correction was recorded anyway")
			}
		})
	}
}

func TestReversingAReceiptCannotDriveTheBalanceNegative(t *testing.T) {
	r := fixture(t)
	delivery := mustAppend(t, r, receipt("tab-a", "10", "Pharmacist"), at(4, 9))
	mustAppend(t, r, issue("tab-a", "8", "Pharmacist"), at(4, 10))

	// Eight of the ten are already dispensed, so the delivery cannot simply be
	// taken back out: that would say the register holds minus two tablets.
	_, err := r.Reverse(delivery.Seq, "the delivery was never received", "Pharmacist", at(4, 11))
	var insufficient *InsufficientBalanceError
	if !errors.As(err, &insufficient) {
		t.Fatalf("error was %v (%T), want *InsufficientBalanceError", err, err)
	}
	if got := r.Balance("tab-a"); got != MustParseQty("2") {
		t.Errorf("balance is %s after the refused correction, want 2", got)
	}
}

// ---------- recording time against asserted date ----------

func TestAssertedDateIsNeverTheRecordingTime(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "100", "Pharmacist"), at(5, 8))

	saturday := issue("tab-a", "3", "Pharmacist")
	saturday.AssertedDate = "2026-03-07"
	recorded := mustAppend(t, r, saturday, at(9, 10)) // entered on the Monday

	if recorded.AssertedDate != "2026-03-07" {
		t.Errorf("asserted date is %q, want the date the person gave", recorded.AssertedDate)
	}
	if got := recorded.RecordedAt.Format("2006-01-02"); got != "2026-03-09" {
		t.Errorf("recorded at %s, want the day it was actually entered", got)
	}
	if recorded.RecordedAt.Format("2006-01-02") == recorded.AssertedDate {
		t.Error("the two dates have been conflated")
	}

	// A caller cannot set the recording time, whatever it puts in the draft.
	forged := issue("tab-a", "1", "Pharmacist")
	forged.RecordedAt = at(1, 1)
	forged.Seq = 999
	forged.Hash = "deadbeef"
	saved := mustAppend(t, r, forged, at(9, 11))
	if !saved.RecordedAt.Equal(at(9, 11)) {
		t.Errorf("a caller set the recording time to %s", saved.RecordedAt)
	}
	if saved.Seq != 3 {
		t.Errorf("a caller set the sequence number to %d", saved.Seq)
	}
	if saved.Hash == "deadbeef" {
		t.Error("a caller set the hash")
	}
}

func TestOutOfOrderAssertedDatesAreFlaggedNotRefused(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "100", "Pharmacist"), at(5, 8))

	later := issue("tab-a", "1", "Pharmacist")
	later.AssertedDate = "2026-03-06"
	mustAppend(t, r, later, at(9, 10))

	earlier := issue("tab-a", "2", "Pharmacist")
	earlier.AssertedDate = "2026-03-04" // happened first, entered second
	mustAppend(t, r, earlier, at(9, 11))

	rows := r.Ledger("tab-a")
	if len(rows) != 3 {
		t.Fatalf("ledger has %d rows, want 3", len(rows))
	}
	if rows[1].AssertedOutOfOrder {
		t.Error("the first asserted date was flagged as out of order")
	}
	if !rows[2].AssertedOutOfOrder {
		t.Error("an asserted date earlier than the one recorded before it was not flagged")
	}

	// The balance and the ledger order follow the recording order, not the
	// asserted dates: those are the user's own claim about the world.
	wantBalances := []string{"100", "99", "97"}
	for i, row := range rows {
		if row.Balance.String() != wantBalances[i] {
			t.Errorf("row %d balance = %s, want %s", i, row.Balance, wantBalances[i])
		}
		if row.Entry.Seq != i+1 {
			t.Errorf("row %d is entry %d; the ledger must stay in recording order", i, row.Entry.Seq)
		}
	}
	if v := r.Verify(""); !v.OK {
		t.Errorf("out-of-order asserted dates broke the chain: %s", v.Reason)
	}
}

func TestClockGoingBackwardsIsRefused(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "10", "Pharmacist"), at(6, 10))
	_, err := r.Append(receipt("tab-a", "10", "Pharmacist"), at(6, 9))
	if !errors.Is(err, ErrClockWentBackwards) {
		t.Fatalf("error was %v, want ErrClockWentBackwards", err)
	}
	if len(r.Entries) != 1 {
		t.Error("an entry stamped before the one above it was recorded anyway")
	}
}

// ---------- the refusals that keep the entries honest ----------

func TestAppendRefusals(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "50", "Pharmacist"), at(7, 8))

	cases := []struct {
		name  string
		draft Entry
		want  string
	}{
		{
			name:  "a drug that is not on the user's own list",
			draft: receipt("not-on-the-list", "1", "Pharmacist"),
			want:  "drug list",
		},
		{
			name:  "a quantity of nought",
			draft: receipt("tab-a", "0", "Pharmacist"),
			want:  "greater than nought",
		},
		{
			name:  "a negative quantity",
			draft: receipt("tab-a", "-5", "Pharmacist"),
			want:  "greater than nought",
		},
		{
			name:  "nobody named as recording it",
			draft: receipt("tab-a", "1", "  "),
			want:  "person recording it",
		},
		{
			name: "an issue with no prescriber",
			draft: func() Entry {
				e := issue("tab-a", "1", "Pharmacist")
				e.Prescriber = ""
				return e
			}(),
			want: "prescriber",
		},
		{
			name: "an issue with no patient at all",
			draft: func() Entry {
				e := issue("tab-a", "1", "Pharmacist")
				e.Patient, e.PatientRef = "", ""
				return e
			}(),
			want: "identify the patient",
		},
		{
			name: "a receipt with no source",
			draft: func() Entry {
				e := receipt("tab-a", "1", "Pharmacist")
				e.Supplier = ""
				return e
			}(),
			want: "where the stock came from",
		},
		{
			name: "a movement date that is not a date",
			draft: func() Entry {
				e := receipt("tab-a", "1", "Pharmacist")
				e.AssertedDate = "last Tuesday"
				return e
			}(),
			want: "YYYY-MM-DD",
		},
		{
			name:  "a correction cannot be appended as an ordinary entry",
			draft: Entry{Kind: Reversal, DrugID: "tab-a", Quantity: MustParseQty("1"), RecordedBy: "Pharmacist"},
			want:  "Reverse",
		},
		{
			name:  "something that is not a kind at all",
			draft: Entry{Kind: "adjustment", DrugID: "tab-a", Quantity: MustParseQty("1"), RecordedBy: "Pharmacist"},
			want:  "not a receipt, an issue or a reversal",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := len(r.Entries)
			_, err := r.Append(c.draft, at(7, 9))
			if err == nil {
				t.Fatal("wanted a refusal")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err.Error(), c.want)
			}
			if len(r.Entries) != before {
				t.Error("a refused entry was recorded anyway")
			}
		})
	}
}

// An issue must not carry supplier fields and a receipt must not carry patient
// details: a controlled drug's paperwork is only evidence if each line says one
// thing.
func TestTheWrongSideOfTheFormIsDropped(t *testing.T) {
	r := fixture(t)
	in := receipt("tab-a", "10", "Pharmacist")
	in.Patient, in.Prescriber = "Someone", "Dr Someone"
	saved := mustAppend(t, r, in, at(8, 9))
	if saved.Patient != "" || saved.Prescriber != "" {
		t.Error("a receipt kept patient details")
	}

	out := issue("tab-a", "1", "Pharmacist")
	out.Supplier, out.InvoiceRef = "Wholesaler", "INV-9"
	saved = mustAppend(t, r, out, at(8, 10))
	if saved.Supplier != "" || saved.InvoiceRef != "" {
		t.Error("an issue kept supplier details")
	}
}
