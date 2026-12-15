package register

import (
	"strings"
	"testing"
)

func TestStockShowsADrugWithZeroMovementApartFromOneAtZero(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "10", "Pharmacist"), at(13, 9))
	mustAppend(t, r, issue("tab-a", "10", "Pharmacist"), at(13, 10))
	// inj-b and liq-c have never moved.

	rows := r.Stock()
	if len(rows) != 3 {
		t.Fatalf("Stock() returned %d rows, want 3", len(rows))
	}
	byID := map[string]StockRow{}
	for _, row := range rows {
		byID[row.Drug.ID] = row
	}

	dispensedOut := byID["tab-a"]
	if dispensedOut.Balance != 0 || dispensedOut.Entries != 2 {
		t.Errorf("tab-a: balance %s over %d entries, want 0 over 2", dispensedOut.Balance, dispensedOut.Entries)
	}
	if dispensedOut.Received != MustParseQty("10") || dispensedOut.Issued != MustParseQty("10") {
		t.Errorf("tab-a: received %s, issued %s", dispensedOut.Received, dispensedOut.Issued)
	}
	if dispensedOut.LastMove == "" {
		t.Error("tab-a has entries but no last movement")
	}

	untouched := byID["inj-b"]
	if untouched.Balance != 0 || untouched.Entries != 0 {
		t.Errorf("inj-b: balance %s over %d entries, want 0 over 0", untouched.Balance, untouched.Entries)
	}
	if untouched.LastMove != "" {
		t.Errorf("inj-b has never moved but reports a last movement of %q", untouched.LastMove)
	}
	if len(r.Ledger("inj-b")) != 0 {
		t.Error("a drug with no movement has ledger rows")
	}

	totals := Summarise(rows)
	if totals.Drugs != 3 || totals.Entries != 2 || totals.Zero != 3 || totals.NoMovement != 2 {
		t.Errorf("Summarise = %+v", totals)
	}
}

func TestStockCountsCorrectionsSeparately(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "50", "Pharmacist"), at(14, 9))
	wrong := mustAppend(t, r, issue("tab-a", "7", "Pharmacist"), at(14, 10))
	if _, err := r.Reverse(wrong.Seq, "wrong strength dispensed", "Pharmacist", at(14, 11)); err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	var row StockRow
	for _, candidate := range r.Stock() {
		if candidate.Drug.ID == "tab-a" {
			row = candidate
		}
	}
	if row.Balance != MustParseQty("50") {
		t.Errorf("balance %s, want 50", row.Balance)
	}
	if row.Corrections != 1 {
		t.Errorf("%d corrections, want 1", row.Corrections)
	}
	// A reversal is not an ordinary movement: it must not inflate either total.
	if row.Received != MustParseQty("50") || row.Issued != MustParseQty("7") {
		t.Errorf("received %s, issued %s — a correction was counted as a movement", row.Received, row.Issued)
	}
	if row.Entries != 3 {
		t.Errorf("%d entries, want 3", row.Entries)
	}
}

func TestLedgerMarksTheReversedEntryAndTheCorrection(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("inj-b", "20", "Pharmacist"), at(15, 9))
	wrong := mustAppend(t, r, issue("inj-b", "5", "Pharmacist"), at(15, 10))
	correction, err := r.Reverse(wrong.Seq, "five entered, two issued", "Pharmacist", at(15, 11))
	if err != nil {
		t.Fatalf("Reverse: %v", err)
	}

	rows := r.Ledger("inj-b")
	if len(rows) != 3 {
		t.Fatalf("%d ledger rows, want 3", len(rows))
	}
	if rows[1].ReversedBySeq != correction.Seq {
		t.Errorf("the reversed entry does not point at its correction (%d)", rows[1].ReversedBySeq)
	}
	if rows[2].ReversesKind != Issue {
		t.Errorf("the correction says it cancels a %q, want an issue", rows[2].ReversesKind)
	}
	wantBalances := []string{"20", "15", "20"}
	for i, row := range rows {
		if row.Balance.String() != wantBalances[i] {
			t.Errorf("row %d balance %s, want %s", i, row.Balance, wantBalances[i])
		}
	}
}

func TestCheckAgainstAPhysicalCount(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "100", "Pharmacist"), at(16, 9))
	mustAppend(t, r, issue("tab-a", "12", "Pharmacist"), at(16, 10))

	cases := []struct {
		name       string
		counted    string
		wantDiff   string
		wantAgrees bool
		wantSays   string
	}{
		{name: "the count agrees", counted: "88", wantDiff: "0", wantAgrees: true, wantSays: "agrees"},
		{name: "stock is short", counted: "86", wantDiff: "-2", wantSays: "SHORT"},
		{name: "stock is over", counted: "90", wantDiff: "2", wantSays: "OVER"},
		{name: "a fractional difference is exact", counted: "87.5", wantDiff: "-0.5", wantSays: "0.5 tablet SHORT"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := r.Check("tab-a", MustParseQty(c.counted))
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if got.Difference.String() != c.wantDiff {
				t.Errorf("difference %s, want %s", got.Difference, c.wantDiff)
			}
			if got.Agrees != c.wantAgrees {
				t.Errorf("agrees = %v", got.Agrees)
			}
			if !strings.Contains(got.Verdict, c.wantSays) {
				t.Errorf("verdict %q does not say %q", got.Verdict, c.wantSays)
			}
			if got.Derived != MustParseQty("88") {
				t.Errorf("derived %s, want 88", got.Derived)
			}
		})
	}

	// A count never records anything: comparing the shelf with the register is
	// not a movement, and the register must not grow an entry from one.
	if len(r.Entries) != 2 {
		t.Errorf("checking the stock added %d entries", len(r.Entries)-2)
	}
	if _, err := r.Check("not-a-drug", 0); err == nil {
		t.Error("a count against a drug that is not on the list was accepted")
	}
}

func TestStockKeepsEntriesForADrugHandEditedOffTheList(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "10", "Pharmacist"), at(17, 9))
	// Simulate somebody editing the drug out of the data file by hand. The
	// register must still account for the stock, under the name the entry
	// itself recorded.
	r.DrugList = r.DrugList[1:]

	var found bool
	for _, row := range r.Stock() {
		if row.Drug.ID == "tab-a" {
			found = true
			if row.Balance != MustParseQty("10") {
				t.Errorf("balance %s, want 10", row.Balance)
			}
			if row.Drug.Name != "Tablet A" {
				t.Errorf("name %q, want the one the entry recorded", row.Drug.Name)
			}
			if !strings.Contains(row.Drug.Notes, "not on the drug list") {
				t.Errorf("notes %q do not say the drug has gone from the list", row.Drug.Notes)
			}
		}
	}
	if !found {
		t.Error("stock recorded against a drug that was hand-edited off the list has vanished")
	}
}
