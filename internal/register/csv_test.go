package register

import (
	"encoding/csv"
	"strings"
	"testing"
)

func TestDrugValidation(t *testing.T) {
	cases := []struct {
		name string
		in   Drug
		want string
	}{
		{name: "a short code is required", in: Drug{Name: "Something", Unit: "tablet"}, want: "short code"},
		{name: "a name is required", in: Drug{ID: "x", Unit: "tablet"}, want: "needs a name"},
		{name: "a unit is required", in: Drug{ID: "x", Name: "Something"}, want: "needs a unit"},
		{name: "spaces in the short code", in: Drug{ID: "a b", Name: "S", Unit: "tablet"}, want: "letters, digits"},
		{name: "punctuation in the short code", in: Drug{ID: "a/b", Name: "S", Unit: "tablet"}, want: "letters, digits"},
		{name: "a very long short code", in: Drug{ID: strings.Repeat("a", 49), Name: "S", Unit: "tablet"}, want: "too long"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := NormaliseDrug(c.in).Validate()
			if err == nil {
				t.Fatal("wanted a refusal")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q does not mention %q", err.Error(), c.want)
			}
		})
	}

	good := NormaliseDrug(Drug{ID: "  TAB-A  ", Name: " Tablet A ", Unit: " tablet "})
	if err := good.Validate(); err != nil {
		t.Fatalf("a good drug was refused: %v", err)
	}
	if good.ID != "tab-a" || good.Name != "Tablet A" || good.Unit != "tablet" {
		t.Errorf("NormaliseDrug gave %+v", good)
	}
}

// This tool asserts no schedule. It does ask the user to say where theirs came
// from, because a classification nobody can trace is a classification nobody
// can check — but that is a warning, never a refusal.
func TestAScheduleWithNoSourceWarnsAndIsStillAccepted(t *testing.T) {
	d := NormaliseDrug(Drug{ID: "x", Name: "Something", Unit: "tablet", Schedule: "Schedule as per our own licence"})
	if err := d.Validate(); err != nil {
		t.Fatalf("a drug with an unsourced schedule was refused: %v", err)
	}
	warnings := d.DrugWarnings()
	if len(warnings) != 1 || !strings.Contains(warnings[0], "no source recorded") {
		t.Errorf("warnings = %v", warnings)
	}

	d.ScheduleSource = "notification dated 2026-01-02, as supplied to us"
	if len(d.DrugWarnings()) != 0 {
		t.Error("a sourced classification still warns")
	}
}

func TestDrugListProtectsWhatTheLedgerDependsOn(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "10", "Pharmacist"), at(18, 9))

	// The name, strength and notes can be corrected freely.
	if _, err := r.PutDrug(Drug{ID: "tab-a", Name: "Tablet A (renamed)", Strength: "10 mg", Form: "tablet", Unit: "tablet"}); err != nil {
		t.Fatalf("renaming a drug with history: %v", err)
	}
	// The unit cannot, because the quantities already recorded are counted in it.
	_, err := r.PutDrug(Drug{ID: "tab-a", Name: "Tablet A", Unit: "mg"})
	if err == nil || !strings.Contains(err.Error(), "cannot be changed") {
		t.Fatalf("changing the unit of a drug with history: %v", err)
	}
	// And the drug itself cannot be deleted.
	if err := r.RemoveDrug("tab-a"); err == nil || !strings.Contains(err.Error(), "Retire it instead") {
		t.Fatalf("removing a drug with history: %v", err)
	}
	if err := r.RetireDrug("tab-a", true); err != nil {
		t.Fatalf("retiring it: %v", err)
	}
	if d, _ := r.Drug("tab-a"); !d.Retired {
		t.Error("the drug was not retired")
	}
	if r.Balance("tab-a") != MustParseQty("10") {
		t.Error("retiring a drug changed its balance")
	}

	// A drug nobody has recorded against can be deleted outright.
	if err := r.RemoveDrug("inj-b"); err != nil {
		t.Fatalf("removing an unused drug: %v", err)
	}
	if _, ok := r.Drug("inj-b"); ok {
		t.Error("the unused drug is still on the list")
	}
	if err := r.RemoveDrug("inj-b"); err == nil {
		t.Error("removing it twice was accepted")
	}

	// Renaming never restates history: the entry carries its own snapshot.
	e, _ := r.EntryBySeq(1)
	if e.DrugName != "Tablet A" {
		t.Errorf("entry 1 now names the drug %q; the snapshot must not follow the list", e.DrugName)
	}
	if v := r.Verify(""); !v.OK {
		t.Errorf("editing the drug list broke the chain: %s", v.Reason)
	}
}

func TestDrugCSVRoundTrip(t *testing.T) {
	original := []Drug{
		{ID: "tab-a", Name: "Tablet A", Strength: "10 mg", Form: "tablet", Unit: "tablet", Schedule: "per our licence", ScheduleSource: "circular, as supplied", Notes: "kept in the cabinet"},
		{ID: "inj-b", Name: "Injection B", Strength: "100 mg/2 mL", Form: "ampoule", Unit: "ampoule"},
		{ID: "old-c", Name: "Withdrawn C", Unit: "tablet", Retired: true},
	}
	var out strings.Builder
	if err := WriteDrugCSV(&out, original); err != nil {
		t.Fatalf("WriteDrugCSV: %v", err)
	}
	back, warnings, err := ReadDrugCSV(strings.NewReader(out.String()))
	if err != nil {
		t.Fatalf("ReadDrugCSV: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings on our own output: %v", warnings)
	}
	if len(back) != len(original) {
		t.Fatalf("%d drugs back, want %d", len(back), len(original))
	}
	for i := range original {
		if back[i] != original[i] {
			t.Errorf("drug %d came back as %+v, want %+v", i, back[i], original[i])
		}
	}
}

func TestReadDrugCSVHandlesRealFiles(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		wantIDs   []string
		wantWarns []string
		wantErr   bool
	}{
		{
			name:    "a header in a different column order",
			in:      "name,unit,id\nTablet A,tablet,tab-a\n",
			wantIDs: []string{"tab-a"},
		},
		{
			name:    "no header at all falls back to this tool's own order",
			in:      "tab-a,Tablet A,10 mg,tablet,tablet,,,\n",
			wantIDs: []string{"tab-a"},
		},
		{
			name:    "our own template notice line is skipped",
			in:      "\"" + DrugTemplateNotice + "\"\nid,name,strength,form,unit,schedule,schedule_source,notes,retired\ntab-a,Tablet A,,,tablet,,,,\n",
			wantIDs: []string{"tab-a"},
		},
		{
			name:      "a bad line warns and the rest still loads",
			in:        "id,name,unit\ntab-a,Tablet A,tablet\n,Nameless,tablet\ninj-b,Injection B,ampoule\n",
			wantIDs:   []string{"tab-a", "inj-b"},
			wantWarns: []string{"line 3 skipped"},
		},
		{
			name:      "a repeated short code is skipped once",
			in:        "id,name,unit\ntab-a,Tablet A,tablet\ntab-a,Tablet A again,tablet\n",
			wantIDs:   []string{"tab-a"},
			wantWarns: []string{"already used earlier"},
		},
		{
			name:      "a schedule with no source warns but loads",
			in:        "id,name,unit,schedule\ntab-a,Tablet A,tablet,Schedule X\n",
			wantIDs:   []string{"tab-a"},
			wantWarns: []string{"no source recorded"},
		},
		{
			name:    "retired is read from several spellings",
			in:      "id,name,unit,retired\ntab-a,Tablet A,tablet,yes\ninj-b,Injection B,ampoule,TRUE\nliq-c,Solution C,mL,\n",
			wantIDs: []string{"tab-a", "inj-b", "liq-c"},
		},
		{
			name:    "a file with nothing usable in it",
			in:      "id,name,unit\n,,\n",
			wantErr: true,
		},
		{
			name:    "an empty file",
			in:      "",
			wantErr: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			drugs, warnings, err := ReadDrugCSV(strings.NewReader(c.in))
			if c.wantErr {
				if err == nil {
					t.Fatalf("wanted an error, got %d drugs", len(drugs))
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadDrugCSV: %v", err)
			}
			var ids []string
			for _, d := range drugs {
				ids = append(ids, d.ID)
			}
			if strings.Join(ids, ",") != strings.Join(c.wantIDs, ",") {
				t.Errorf("ids %v, want %v", ids, c.wantIDs)
			}
			for _, want := range c.wantWarns {
				found := false
				for _, got := range warnings {
					if strings.Contains(got, want) {
						found = true
					}
				}
				if !found {
					t.Errorf("warnings %v do not mention %q", warnings, want)
				}
			}
		})
	}

	// Retired flags from the last case.
	drugs, _, err := ReadDrugCSV(strings.NewReader("id,name,unit,retired\ntab-a,Tablet A,tablet,yes\ninj-b,Injection B,ampoule,\n"))
	if err != nil {
		t.Fatalf("ReadDrugCSV: %v", err)
	}
	if !drugs[0].Retired || drugs[1].Retired {
		t.Errorf("retired flags read as %v and %v", drugs[0].Retired, drugs[1].Retired)
	}
}

func TestWriteDrugTemplateCarriesNoInventedDrug(t *testing.T) {
	var out strings.Builder
	if err := WriteDrugTemplate(&out); err != nil {
		t.Fatalf("WriteDrugTemplate: %v", err)
	}
	records, err := csv.NewReader(strings.NewReader(out.String())).ReadAll()
	if err != nil {
		// A one-cell notice line followed by a nine-cell header is uneven by
		// design; read it the lenient way.
		lenient := csv.NewReader(strings.NewReader(out.String()))
		lenient.FieldsPerRecord = -1
		records, err = lenient.ReadAll()
		if err != nil {
			t.Fatalf("the template is not readable: %v", err)
		}
	}
	if len(records) != 2 {
		t.Fatalf("the template has %d rows; it must be the notice and the header and nothing else", len(records))
	}
	if !strings.Contains(records[0][0], "ships no drug list") {
		t.Errorf("the notice does not say the list is the user's own: %q", records[0][0])
	}
	if strings.Join(records[1], ",") != strings.Join(DrugCSVColumns, ",") {
		t.Errorf("header %v", records[1])
	}
}

func TestRegisterExportLayout(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "100", "Pharmacist"), at(19, 9))
	wrong := mustAppend(t, r, issue("tab-a", "7", "Pharmacist"), at(19, 10))
	if _, err := r.Reverse(wrong.Seq, "five issued, seven entered", "Pharmacist", at(19, 11)); err != nil {
		t.Fatalf("Reverse: %v", err)
	}
	mustAppend(t, r, receipt("liq-c", "500", "Pharmacist"), at(20, 9))

	var out strings.Builder
	if err := WriteRegisterCSV(&out, r, ExportOptions{Identify: true}); err != nil {
		t.Fatalf("WriteRegisterCSV: %v", err)
	}
	reader := csv.NewReader(strings.NewReader(out.String()))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("the export is not readable as CSV: %v", err)
	}

	// Notice, header, four entries, head hash, exported-at.
	if len(records) != 8 {
		t.Fatalf("%d rows in the export, want 8: %v", len(records), records)
	}
	if !strings.Contains(records[0][0], "NOT A PRESCRIBED REGISTER FORMAT") {
		t.Errorf("the export does not open by saying the layout is this tool's own: %q", records[0][0])
	}
	if !strings.Contains(records[0][0], "not legal advice") {
		t.Errorf("the export notice does not disclaim legal advice: %q", records[0][0])
	}
	if strings.Join(records[1], ",") != strings.Join(RegisterCSVColumns, ",") {
		t.Errorf("header %v", records[1])
	}

	column := map[string]int{}
	for i, name := range RegisterCSVColumns {
		column[name] = i
	}
	wantBalances := []string{"100.000", "93.000", "100.000", "500.000"}
	for i, want := range wantBalances {
		got := records[2+i][column["balance_after"]]
		if got != want {
			t.Errorf("row %d balance_after = %q, want %q", i, got, want)
		}
	}
	if got := records[3][column["corrected_by_entry_no"]]; got != "3" {
		t.Errorf("the reversed entry does not name its correction: %q", got)
	}
	if got := records[4][column["corrects_entry_no"]]; got != "2" {
		t.Errorf("the correction does not name what it corrects: %q", got)
	}
	if got := records[3][column["patient"]]; got != "Patient One" {
		t.Errorf("patient column = %q", got)
	}
	if got := records[len(records)-2]; got[0] != "register_head_hash" || got[1] != r.HeadHash() {
		t.Errorf("the export does not end with the head hash: %v", got)
	}
	// The hashes travel with the rows, so an export can be checked against the
	// register it came from.
	if got := records[2][column["entry_hash"]]; got != r.Entries[0].Hash {
		t.Errorf("entry_hash = %q, want %q", got, r.Entries[0].Hash)
	}
}

func TestRegisterExportFilters(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "100", "Pharmacist"), at(19, 9))
	mustAppend(t, r, issue("tab-a", "7", "Pharmacist"), at(20, 10))
	mustAppend(t, r, receipt("liq-c", "500", "Pharmacist"), at(21, 9))
	mustAppend(t, r, issue("tab-a", "3", "Pharmacist"), at(22, 10))

	read := func(opts ExportOptions) [][]string {
		t.Helper()
		var out strings.Builder
		if err := WriteRegisterCSV(&out, r, opts); err != nil {
			t.Fatalf("WriteRegisterCSV: %v", err)
		}
		reader := csv.NewReader(strings.NewReader(out.String()))
		reader.FieldsPerRecord = -1
		records, err := reader.ReadAll()
		if err != nil {
			t.Fatalf("export unreadable: %v", err)
		}
		return records[2 : len(records)-2]
	}

	column := map[string]int{}
	for i, name := range RegisterCSVColumns {
		column[name] = i
	}

	oneDrug := read(ExportOptions{DrugID: "tab-a", Identify: true})
	if len(oneDrug) != 3 {
		t.Errorf("one-drug export has %d rows, want 3", len(oneDrug))
	}

	// A filtered export still shows the true balance, not one restarted at
	// nought — the replay runs over every entry and only the printing is cut.
	window := read(ExportOptions{From: "2026-03-20", To: "2026-03-21", Identify: true})
	if len(window) != 2 {
		t.Fatalf("windowed export has %d rows, want 2", len(window))
	}
	if got := window[0][column["balance_after"]]; got != "93.000" {
		t.Errorf("the first row of a windowed export shows %q, want the real running balance 93.000", got)
	}

	redactedRows := read(ExportOptions{})
	for _, row := range redactedRows {
		for _, name := range []string{"prescriber", "patient", "patient_ref", "prescription_ref", "prescriber_reg_no"} {
			if value := row[column[name]]; value != "" && value != redacted {
				t.Errorf("%s survived redaction as %q", name, value)
			}
		}
		if row[column["drug_name"]] == "" {
			t.Error("redaction removed the drug as well")
		}
	}
}

func TestMergeDrugsReportsWhatItCouldNotApply(t *testing.T) {
	r := fixture(t)
	mustAppend(t, r, receipt("tab-a", "10", "Pharmacist"), at(23, 9))

	warnings := r.MergeDrugs([]Drug{
		{ID: "tab-a", Name: "Tablet A", Unit: "mg"},                 // unit change, refused
		{ID: "new-d", Name: "New D", Unit: "tablet"},                // added
		{ID: "inj-b", Name: "Injection B renamed", Unit: "ampoule"}, // updated
	})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "cannot be changed") {
		t.Errorf("warnings = %v", warnings)
	}
	if _, ok := r.Drug("new-d"); !ok {
		t.Error("the new drug was not added")
	}
	if d, _ := r.Drug("inj-b"); d.Name != "Injection B renamed" {
		t.Error("the renamed drug was not updated")
	}
	if d, _ := r.Drug("tab-a"); d.Unit != "tablet" {
		t.Errorf("the unit changed to %q despite the refusal", d.Unit)
	}
}
