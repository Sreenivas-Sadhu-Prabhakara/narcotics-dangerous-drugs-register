package register

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// chained builds a register of six entries across three drugs, serialises it,
// and hands back both the register and the JSON, so a test can tamper with the
// file the way somebody with a text editor would.
func chained(t *testing.T) (*Register, []byte) {
	t.Helper()
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "100", "Pharmacist"), at(10, 9))
	mustAppend(t, r, issue("tab-a", "5", "Pharmacist"), at(10, 10))
	mustAppend(t, r, receipt("inj-b", "20", "Pharmacist"), at(10, 11))
	mustAppend(t, r, issue("inj-b", "2", "Pharmacist"), at(11, 9))
	mustAppend(t, r, receipt("liq-c", "500", "Pharmacist"), at(11, 10))
	mustAppend(t, r, issue("liq-c", "12.5", "Pharmacist"), at(11, 11))

	if v := r.Verify(""); !v.OK {
		t.Fatalf("the fixture chain does not verify: %s", v.Reason)
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return r, raw
}

// reload parses a tampered file back into a register without repairing it.
func reload(t *testing.T, raw []byte) *Register {
	t.Helper()
	out := New()
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out.Normalise()
	return out
}

func TestChainLinksEveryEntryToTheOneBefore(t *testing.T) {
	r, _ := chained(t)
	prev := GenesisHash
	for i, e := range r.Entries {
		if e.PrevHash != prev {
			t.Errorf("entry %d does not link to the one before", e.Seq)
		}
		if len(e.Hash) != 64 {
			t.Errorf("entry %d hash is %d characters, want 64", e.Seq, len(e.Hash))
		}
		if e.Hash != e.ComputeHash() {
			t.Errorf("entry %d hash does not match its own content", e.Seq)
		}
		if e.Seq != i+1 {
			t.Errorf("entry at position %d is numbered %d", i, e.Seq)
		}
		prev = e.Hash
	}
	if r.HeadHash() != r.Entries[len(r.Entries)-1].Hash {
		t.Error("the head hash is not the last entry's hash")
	}
}

// Every field that the register shows, exports or relies on must be inside the
// hash. A field left out is a field somebody can change without breaking
// anything, which is the whole failure this chain exists to prevent.
func TestEveryFieldIsCoveredByTheHash(t *testing.T) {
	base := Entry{
		Seq: 3, RecordedAt: at(12, 9), Kind: Issue,
		DrugID: "tab-a", DrugName: "Tablet A", DrugStrength: "10 mg", DrugForm: "tablet", Unit: "tablet",
		Quantity: MustParseQty("5"), AssertedDate: "2026-03-11",
		Supplier: "Wholesaler", InvoiceRef: "INV-1",
		Prescriber: "Dr Example", PrescriberRegNo: "REG-1",
		Patient: "Patient One", PatientRef: "PT-1", PrescriptionRef: "RX-1",
		RecordedBy: "Pharmacist", Witness: "Technician",
		Note: "a note", Reason: "a reason", ReversesSeq: 2,
		PrevHash: strings.Repeat("a", 64),
	}
	original := base.ComputeHash()

	mutations := map[string]func(*Entry){
		"seq":             func(e *Entry) { e.Seq = 4 },
		"recordedAt":      func(e *Entry) { e.RecordedAt = at(12, 10) },
		"kind":            func(e *Entry) { e.Kind = Receipt },
		"drugId":          func(e *Entry) { e.DrugID = "inj-b" },
		"drugName":        func(e *Entry) { e.DrugName = "Tablet B" },
		"drugStrength":    func(e *Entry) { e.DrugStrength = "20 mg" },
		"drugForm":        func(e *Entry) { e.DrugForm = "capsule" },
		"unit":            func(e *Entry) { e.Unit = "capsule" },
		"quantity":        func(e *Entry) { e.Quantity = MustParseQty("5.001") },
		"assertedDate":    func(e *Entry) { e.AssertedDate = "2026-03-12" },
		"supplier":        func(e *Entry) { e.Supplier = "Another wholesaler" },
		"invoiceRef":      func(e *Entry) { e.InvoiceRef = "INV-2" },
		"prescriber":      func(e *Entry) { e.Prescriber = "Dr Other" },
		"prescriberRegNo": func(e *Entry) { e.PrescriberRegNo = "REG-2" },
		"patient":         func(e *Entry) { e.Patient = "Patient Two" },
		"patientRef":      func(e *Entry) { e.PatientRef = "PT-2" },
		"prescriptionRef": func(e *Entry) { e.PrescriptionRef = "RX-2" },
		"recordedBy":      func(e *Entry) { e.RecordedBy = "Someone else" },
		"witness":         func(e *Entry) { e.Witness = "Nobody" },
		"note":            func(e *Entry) { e.Note = "a different note" },
		"reason":          func(e *Entry) { e.Reason = "a different reason" },
		"reversesSeq":     func(e *Entry) { e.ReversesSeq = 1 },
		"prevHash":        func(e *Entry) { e.PrevHash = strings.Repeat("b", 64) },
	}
	for field, mutate := range mutations {
		t.Run(field, func(t *testing.T) {
			altered := base
			mutate(&altered)
			if altered.ComputeHash() == original {
				t.Errorf("changing %s left the hash unchanged, so that field is outside the chain", field)
			}
		})
	}

	// And a quantity that is the same quantity written differently must hash
	// the same, or a chain would break by itself on a reformat.
	same := base
	same.Quantity = MustParseQty("5.000")
	if same.ComputeHash() != original {
		t.Error("5 and 5.000 hash differently; they are the same quantity")
	}
}

// Values are length-prefixed inside the hash, so text cannot be moved from one
// field to the next to forge the same bytes.
func TestAdjacentFieldsCannotBeForgedIntoEachOther(t *testing.T) {
	a := Entry{Kind: Issue, Patient: "ab", PatientRef: "c", PrevHash: GenesisHash}
	b := Entry{Kind: Issue, Patient: "a", PatientRef: "bc", PrevHash: GenesisHash}
	if a.ComputeHash() == b.ComputeHash() {
		t.Error("\"ab\"+\"c\" hashes the same as \"a\"+\"bc\"; the canonical form is ambiguous")
	}
}

func TestVerifyFindsTheAlteredEntry(t *testing.T) {
	// Mutate a serialised entry exactly as somebody with a text editor would:
	// change the quantity on entry 4 and leave everything else alone.
	_, raw := chained(t)

	var file map[string]any
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	entries := file["entries"].([]any)
	entries[3].(map[string]any)["quantity"] = "1"
	tampered, err := json.Marshal(file)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	r := reload(t, tampered)
	if got := r.Entries[3].Quantity; got != MustParseQty("1") {
		t.Fatalf("the tamper did not land: entry 4 holds %s", got)
	}

	v := r.Verify("")
	if v.OK {
		t.Fatal("verification passed on an altered register")
	}
	if v.BreakAtSeq != 4 {
		t.Errorf("break reported at entry %d, want entry 4", v.BreakAtSeq)
	}
	if v.BreakAtIndex != 3 {
		t.Errorf("break reported at file position %d, want 3", v.BreakAtIndex)
	}
	if !strings.Contains(v.Reason, "altered") {
		t.Errorf("reason does not say the entry was altered: %q", v.Reason)
	}
}

func TestVerifyFindsEveryKindOfBreak(t *testing.T) {
	cases := []struct {
		name       string
		tamper     func(t *testing.T, file map[string]any)
		wantSeq    int
		wantIndex  int
		wantReason string
	}{
		{
			name: "an entry deleted from the middle",
			tamper: func(t *testing.T, file map[string]any) {
				entries := file["entries"].([]any)
				file["entries"] = append(entries[:2:2], entries[3:]...)
			},
			// Entry 3 is gone, so what is now at position 2 is entry 4, whose
			// number no longer matches its place.
			wantSeq: 4, wantIndex: 2, wantReason: "numbered 4",
		},
		{
			name: "an entry deleted and the numbers tidied up afterwards",
			tamper: func(t *testing.T, file map[string]any) {
				entries := file["entries"].([]any)
				entries = append(entries[:2:2], entries[3:]...)
				for i, raw := range entries {
					raw.(map[string]any)["seq"] = float64(i + 1)
				}
				file["entries"] = entries
			},
			// The numbers run 1..5 again, but entry 4's previous hash still
			// points at the entry that was removed.
			wantSeq: 3, wantIndex: 2, wantReason: "does not follow",
		},
		{
			name: "the first entry removed",
			tamper: func(t *testing.T, file map[string]any) {
				entries := file["entries"].([]any)
				entries = entries[1:]
				for i, raw := range entries {
					raw.(map[string]any)["seq"] = float64(i + 1)
				}
				file["entries"] = entries
			},
			wantSeq: 1, wantIndex: 0, wantReason: "genesis",
		},
		{
			name: "two entries swapped",
			tamper: func(t *testing.T, file map[string]any) {
				entries := file["entries"].([]any)
				entries[2], entries[3] = entries[3], entries[2]
				entries[2].(map[string]any)["seq"] = float64(3)
				entries[3].(map[string]any)["seq"] = float64(4)
				file["entries"] = entries
			},
			wantSeq: 3, wantIndex: 2, wantReason: "the order has been changed",
		},
		{
			name: "a patient name rewritten",
			tamper: func(t *testing.T, file map[string]any) {
				file["entries"].([]any)[1].(map[string]any)["patient"] = "Somebody Else"
			},
			wantSeq: 2, wantIndex: 1, wantReason: "altered",
		},
		{
			name: "a recording time back-dated, and the hash recomputed to match",
			tamper: func(t *testing.T, file map[string]any) {
				entries := file["entries"].([]any)
				target := entries[4].(map[string]any)
				target["recordedAt"] = at(1, 1).Format(time.RFC3339)
				// Somebody who knows how the hash is built can recompute it.
				// The chain still catches them, because the recording order is
				// itself part of what verification checks.
				var e Entry
				blob, _ := json.Marshal(target)
				if err := json.Unmarshal(blob, &e); err != nil {
					t.Fatalf("re-encode: %v", err)
				}
				target["hash"] = e.ComputeHash()
				entries[5].(map[string]any)["prevHash"] = e.ComputeHash()
				var next Entry
				blob, _ = json.Marshal(entries[5])
				if err := json.Unmarshal(blob, &next); err != nil {
					t.Fatalf("re-encode: %v", err)
				}
				entries[5].(map[string]any)["hash"] = next.ComputeHash()
			},
			wantSeq: 5, wantIndex: 4, wantReason: "back-dated",
		},
		{
			name: "a hash replaced with something plausible",
			tamper: func(t *testing.T, file map[string]any) {
				file["entries"].([]any)[0].(map[string]any)["hash"] = strings.Repeat("f", 64)
			},
			wantSeq: 1, wantIndex: 0, wantReason: "altered",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, raw := chained(t)
			var file map[string]any
			if err := json.Unmarshal(raw, &file); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			c.tamper(t, file)
			tampered, err := json.Marshal(file)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}

			v := reload(t, tampered).Verify("")
			if v.OK {
				t.Fatal("verification passed on a tampered register")
			}
			if v.BreakAtSeq != c.wantSeq {
				t.Errorf("break at entry %d, want %d (reason given: %s)", v.BreakAtSeq, c.wantSeq, v.Reason)
			}
			if v.BreakAtIndex != c.wantIndex {
				t.Errorf("break at file position %d, want %d", v.BreakAtIndex, c.wantIndex)
			}
			if !strings.Contains(v.Reason, c.wantReason) {
				t.Errorf("reason %q does not mention %q", v.Reason, c.wantReason)
			}
		})
	}
}

// A chain cannot, by itself, notice entries removed from its own end — there is
// nothing left to disagree with. The head hash the user wrote down is what
// catches that, and the tool must be honest about needing it.
func TestTruncationIsOnlyCaughtByTheRecordedHeadHash(t *testing.T) {
	r, raw := chained(t)
	head := r.HeadHash()

	var file map[string]any
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	file["entries"] = file["entries"].([]any)[:4]
	truncated, err := json.Marshal(file)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	short := reload(t, truncated)

	if v := short.Verify(""); !v.OK {
		t.Errorf("a truncated chain reported a break with nothing to compare against: %s", v.Reason)
	}

	v := short.Verify(head)
	if v.OK {
		t.Fatal("the recorded head hash did not catch the truncation")
	}
	if !v.HeadChecked || v.HeadMatches {
		t.Errorf("head check reported checked=%v matches=%v", v.HeadChecked, v.HeadMatches)
	}
	if !strings.Contains(v.Reason, "removed from the end") {
		t.Errorf("reason %q does not explain the truncation", v.Reason)
	}

	// The same head hash against the untouched register passes.
	if v := r.Verify(head); !v.OK || !v.HeadMatches {
		t.Errorf("the real register failed its own head hash: %+v", v)
	}
	// Case is not significant in a hex digest.
	if v := r.Verify(strings.ToUpper(head)); !v.OK {
		t.Error("an upper-case head hash was rejected")
	}
}

func TestVerifyEmptyRegister(t *testing.T) {
	r := New()
	v := r.Verify("")
	if !v.OK || v.Entries != 0 {
		t.Errorf("an empty register does not verify: %+v", v)
	}
	if v.HeadHash != GenesisHash {
		t.Errorf("an empty register heads at %q, want the genesis hash", v.HeadHash)
	}
	if v := r.Verify(GenesisHash); !v.OK || !v.HeadMatches {
		t.Errorf("an empty register against the genesis hash: %+v", v)
	}
}

func TestVerifyCatchesADetachedCorrection(t *testing.T) {
	_, raw := chained(t)
	r := reload(t, raw)
	if _, err := r.Reverse(2, "entered against the wrong patient", "Pharmacist", at(12, 9)); err != nil {
		t.Fatalf("Reverse: %v", err)
	}
	if v := r.Verify(""); !v.OK {
		t.Fatalf("a correction broke the chain: %s", v.Reason)
	}

	// Re-point the correction at an entry it does not match, and re-hash it so
	// the content check passes. Verification still refuses it, because a
	// correction has to cancel the whole of one earlier, matching entry.
	last := len(r.Entries) - 1
	r.Entries[last].ReversesSeq = 3
	r.Entries[last].Hash = r.Entries[last].ComputeHash()

	v := r.Verify("")
	if v.OK {
		t.Fatal("a correction pointing at a different drug was accepted")
	}
	if v.BreakAtSeq != 7 || !strings.Contains(v.Reason, "does not match it") {
		t.Errorf("break at %d: %s", v.BreakAtSeq, v.Reason)
	}
}
