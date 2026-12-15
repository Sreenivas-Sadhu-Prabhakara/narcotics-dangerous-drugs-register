package register

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// LedgerRow is one entry with the balance as it stood after it, worked out by
// replaying everything up to and including it.
//
// Balance is not read from anywhere. It is the sum of the effects of every
// entry for this drug from the first to this one, recomputed on every call.
type LedgerRow struct {
	Entry Entry `json:"entry"`
	// Balance after this entry, in the drug's own unit.
	Balance Qty `json:"balance"`
	// ReversedBySeq is the correction that cancels this entry, if any.
	ReversedBySeq int `json:"reversedBySeq"`
	// ReversesKind is what the entry this correction cancels actually was, so
	// the row can say "cancels a receipt" rather than just "correction".
	ReversesKind Kind `json:"reversesKind"`
	// AssertedOutOfOrder is set when this entry's user-asserted movement date
	// is earlier than that of an entry recorded before it. It is not an error
	// and nothing is refused: a delivery entered on Monday for a movement that
	// happened on Saturday is ordinary. It is flagged because an inspector
	// reading the asserted dates down the page will see them run backwards and
	// will ask, and the answer should not be a surprise.
	AssertedOutOfOrder bool `json:"assertedOutOfOrder"`
}

// StockRow is a drug and what the register says is on the shelf.
type StockRow struct {
	Drug     Drug   `json:"drug"`
	Balance  Qty    `json:"balance"`
	Received Qty    `json:"received"`
	Issued   Qty    `json:"issued"`
	Entries  int    `json:"entries"`
	LastMove string `json:"lastMove"`
	// LastAsserted is the latest user-asserted movement date seen, which is
	// usually what a person means by "when did we last touch this".
	LastAsserted string `json:"lastAsserted"`
	Corrections  int    `json:"corrections"`
}

// reversedIndex maps a reversal's target sequence number to the reversal.
func (r *Register) reversedIndex() map[int]Entry {
	out := make(map[int]Entry, len(r.Entries))
	for _, e := range r.Entries {
		if e.Kind == Reversal {
			out[e.ReversesSeq] = e
		}
	}
	return out
}

// bySeq indexes entries by sequence number for the reversal lookup in Effect.
func (r *Register) bySeq() map[int]Entry {
	out := make(map[int]Entry, len(r.Entries))
	for _, e := range r.Entries {
		out[e.Seq] = e
	}
	return out
}

// Balance is the quantity of one drug the register says is in stock, derived by
// replaying every entry for it in the order they were recorded.
//
// This is deliberately recomputed rather than cached. Replaying a few thousand
// entries costs microseconds, and the alternative — a stored total kept in step
// by hand — is the single thing that makes a controlled-drugs register
// worthless when it is wrong.
func (r *Register) Balance(drugID string) Qty {
	drugID = strings.ToLower(strings.TrimSpace(drugID))
	index := r.bySeq()
	var balance Qty
	for _, e := range r.Entries {
		if e.DrugID != drugID {
			continue
		}
		var original *Entry
		if e.Kind == Reversal {
			if o, ok := index[e.ReversesSeq]; ok {
				original = &o
			}
		}
		balance += e.Effect(original)
	}
	return balance
}

// Ledger is every entry for one drug, oldest first, each with the balance as it
// stood after it.
func (r *Register) Ledger(drugID string) []LedgerRow {
	drugID = strings.ToLower(strings.TrimSpace(drugID))
	index := r.bySeq()
	reversals := r.reversedIndex()

	out := []LedgerRow{}
	var balance Qty
	highWaterAsserted := ""
	for _, e := range r.Entries {
		if e.DrugID != drugID {
			continue
		}
		var original *Entry
		var reversesKind Kind
		if e.Kind == Reversal {
			if o, ok := index[e.ReversesSeq]; ok {
				original = &o
				reversesKind = o.Kind
			}
		}
		balance += e.Effect(original)

		row := LedgerRow{Entry: e, Balance: balance, ReversesKind: reversesKind}
		if rev, ok := reversals[e.Seq]; ok {
			row.ReversedBySeq = rev.Seq
		}
		if e.AssertedDate != "" {
			if highWaterAsserted != "" && e.AssertedDate < highWaterAsserted {
				row.AssertedOutOfOrder = true
			}
			if e.AssertedDate > highWaterAsserted {
				highWaterAsserted = e.AssertedDate
			}
		}
		out = append(out, row)
	}
	return out
}

// Stock is every drug on the list with its derived balance. A drug nobody has
// ever recorded a movement against appears with a balance of nought and no last
// movement, which is a different thing from a drug that has gone to nought.
func (r *Register) Stock() []StockRow {
	index := r.bySeq()
	totals := map[string]*StockRow{}
	for _, d := range r.Drugs() {
		row := &StockRow{Drug: d}
		totals[d.ID] = row
	}

	for _, e := range r.Entries {
		row, ok := totals[e.DrugID]
		if !ok {
			// An entry for a drug that is no longer on the list. The drug list
			// cannot drop a drug with entries, so this only happens in a
			// hand-edited file; the stock is still shown, under the name the
			// entry itself recorded.
			row = &StockRow{Drug: Drug{ID: e.DrugID, Name: e.DrugName, Strength: e.DrugStrength, Form: e.DrugForm, Unit: e.Unit, Notes: "not on the drug list — this drug was removed from the list by hand"}}
			totals[e.DrugID] = row
		}
		var original *Entry
		if e.Kind == Reversal {
			if o, ok := index[e.ReversesSeq]; ok {
				original = &o
			}
		}
		effect := e.Effect(original)
		row.Balance += effect
		row.Entries++
		switch {
		case e.Kind == Reversal:
			row.Corrections++
		case effect > 0:
			row.Received += effect
		case effect < 0:
			row.Issued += -effect
		}
		row.LastMove = e.RecordedAt.UTC().Format(time.RFC3339)
		if e.AssertedDate > row.LastAsserted {
			row.LastAsserted = e.AssertedDate
		}
	}

	out := make([]StockRow, 0, len(totals))
	for _, row := range totals {
		out = append(out, *row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Drug.Retired != out[j].Drug.Retired {
			return !out[i].Drug.Retired
		}
		a, b := strings.ToLower(out[i].Drug.Name), strings.ToLower(out[j].Drug.Name)
		if a == b {
			return out[i].Drug.ID < out[j].Drug.ID
		}
		return a < b
	})
	return out
}

// Discrepancy is the difference between what the register derives and what
// somebody counted off the shelf. It records nothing: a physical count is not a
// movement, and making it one would be exactly the stored-balance edit this
// register refuses to have.
type Discrepancy struct {
	DrugID   string `json:"drugId"`
	DrugName string `json:"drugName"`
	Unit     string `json:"unit"`
	Derived  Qty    `json:"derived"`
	Counted  Qty    `json:"counted"`
	// Difference is counted minus derived: negative is stock missing.
	Difference Qty    `json:"difference"`
	Agrees     bool   `json:"agrees"`
	Verdict    string `json:"verdict"`
}

// Check compares a physical count against the derived balance and says what the
// difference is. It deliberately offers no way to "adjust" the register to the
// count: if the shelf and the register disagree, the answer is to find out why,
// and if a real movement was never entered, to enter it.
func (r *Register) Check(drugID string, counted Qty) (Discrepancy, error) {
	drug, ok := r.Drug(drugID)
	if !ok {
		return Discrepancy{}, fmt.Errorf("no drug with the short code %q is on your drug list", strings.TrimSpace(drugID))
	}
	derived := r.Balance(drug.ID)
	out := Discrepancy{
		DrugID: drug.ID, DrugName: drug.Describe(), Unit: drug.Unit,
		Derived: derived, Counted: counted, Difference: counted - derived,
		Agrees: counted == derived,
	}
	switch {
	case out.Agrees:
		out.Verdict = fmt.Sprintf("The count agrees with the register: %s %s.", derived, drug.Unit)
	case out.Difference < 0:
		out.Verdict = fmt.Sprintf("%s %s SHORT. The register says %s and the shelf holds %s. Stock is unaccounted for, or an issue was made and never entered. This register cannot be adjusted to agree with the count — find out which, and if a real movement was never recorded, record it now.",
			(-out.Difference).String(), drug.Unit, derived, counted)
	default:
		out.Verdict = fmt.Sprintf("%s %s OVER. The shelf holds %s and the register says %s. A receipt was probably never entered, or an issue was entered that did not happen. Record the receipt, or correct the issue with a reversal that says why.",
			out.Difference.String(), drug.Unit, counted, derived)
	}
	return out, nil
}

// Totals is the whole register in one line, for the top of the screen.
type Totals struct {
	Drugs       int `json:"drugs"`
	Entries     int `json:"entries"`
	Corrections int `json:"corrections"`
	// Zero is how many drugs on the list derive a balance of nought.
	Zero int `json:"zero"`
	// NoMovement is how many have never had an entry at all.
	NoMovement int `json:"noMovement"`
}

// Summarise counts the stock rows.
func Summarise(rows []StockRow) Totals {
	out := Totals{Drugs: len(rows)}
	for _, row := range rows {
		out.Entries += row.Entries
		out.Corrections += row.Corrections
		if row.Balance == 0 {
			out.Zero++
		}
		if row.Entries == 0 {
			out.NoMovement++
		}
	}
	return out
}
