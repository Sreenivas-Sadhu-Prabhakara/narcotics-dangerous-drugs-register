package register

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// ExportNotice is written as the first line of every export this tool
// produces, and repeated in the interface, the README and the explainer.
//
// It is here because the alternative is worse. A prescribed register format
// exists — the NDPS Rules in India and the FDA's dangerous drugs rules in the
// Philippines both require controlled substances to be recorded — but this tool
// does not reproduce either prescribed layout, because we could not source the
// current prescribed field order and inventing one that merely looks official
// is how a pharmacy ends up handing an inspector the wrong document.
const ExportNotice = "THIS LAYOUT IS THIS TOOL'S OWN WORKING LAYOUT AND IS NOT A PRESCRIBED REGISTER FORMAT. " +
	"Check it against the register format currently prescribed for you before relying on it. " +
	"This file is a record-keeping aid, not legal advice, and does not make anyone compliant."

// RegisterCSVColumns is the tool's own working column order for the register
// export. It is not taken from any prescribed form.
var RegisterCSVColumns = []string{
	"entry_no",
	"recorded_at_utc",
	"kind",
	"drug_id",
	"drug_name",
	"drug_strength",
	"drug_form",
	"unit",
	"quantity",
	"balance_after",
	"asserted_movement_date_user_stated",
	"supplier",
	"invoice_ref",
	"prescriber",
	"prescriber_reg_no",
	"patient",
	"patient_ref",
	"prescription_ref",
	"recorded_by",
	"witness",
	"note",
	"correction_reason",
	"corrects_entry_no",
	"corrected_by_entry_no",
	"prev_hash",
	"entry_hash",
}

// ExportOptions decide what goes into a register export.
type ExportOptions struct {
	// DrugID exports one drug only; empty exports the whole register.
	DrugID string
	// Identify carries the prescriber and patient columns. Turn it off for a
	// copy that leaves the building: a register export without them is useless
	// to an inspector and harmless to everybody else.
	Identify bool
	// From and To bound the export by recording date, in YYYY-MM-DD. Empty
	// means unbounded. The bound is on the recording date, never on the
	// user-asserted movement date, because the recording date is the one this
	// tool observed.
	From string
	To   string
}

const redacted = "[withheld from this copy]"

// WriteRegisterCSV writes the register in this tool's own working layout.
//
// The balance column is derived on the way out exactly as it is on screen: the
// replayed running balance after each entry. It is written as a column so that
// the export can be read, not because the number is stored anywhere.
func WriteRegisterCSV(w io.Writer, r *Register, opts ExportOptions) error {
	out := csv.NewWriter(w)
	if err := out.Write([]string{ExportNotice}); err != nil {
		return err
	}
	if err := out.Write(RegisterCSVColumns); err != nil {
		return err
	}

	reversals := r.reversedIndex()
	index := r.bySeq()
	running := map[string]Qty{}

	for _, e := range r.Entries {
		var original *Entry
		if e.Kind == Reversal {
			if o, ok := index[e.ReversesSeq]; ok {
				original = &o
			}
		}
		// The running balance is accumulated over every entry, including the
		// ones the filter will drop, so a one-drug or one-month export still
		// shows the true balance rather than one that starts from nought.
		running[e.DrugID] += e.Effect(original)

		if opts.DrugID != "" && e.DrugID != strings.ToLower(strings.TrimSpace(opts.DrugID)) {
			continue
		}
		recorded := e.RecordedAt.UTC().Format("2006-01-02")
		if opts.From != "" && recorded < opts.From {
			continue
		}
		if opts.To != "" && recorded > opts.To {
			continue
		}

		prescriber, regNo, patient, patientRef, prescriptionRef := e.Prescriber, e.PrescriberRegNo, e.Patient, e.PatientRef, e.PrescriptionRef
		if !opts.Identify {
			for _, field := range []*string{&prescriber, &regNo, &patient, &patientRef, &prescriptionRef} {
				if *field != "" {
					*field = redacted
				}
			}
		}
		correctedBy := ""
		if rev, ok := reversals[e.Seq]; ok {
			correctedBy = strconv.Itoa(rev.Seq)
		}
		correctsNo := ""
		if e.ReversesSeq != 0 {
			correctsNo = strconv.Itoa(e.ReversesSeq)
		}

		row := []string{
			strconv.Itoa(e.Seq),
			e.RecordedAt.UTC().Format(time.RFC3339),
			string(e.Kind),
			e.DrugID,
			e.DrugName,
			e.DrugStrength,
			e.DrugForm,
			e.Unit,
			e.Quantity.Canonical(),
			running[e.DrugID].Canonical(),
			e.AssertedDate,
			e.Supplier,
			e.InvoiceRef,
			prescriber,
			regNo,
			patient,
			patientRef,
			prescriptionRef,
			e.RecordedBy,
			e.Witness,
			e.Note,
			e.Reason,
			correctsNo,
			correctedBy,
			e.PrevHash,
			e.Hash,
		}
		if len(row) != len(RegisterCSVColumns) {
			return fmt.Errorf("internal: %d values for %d columns", len(row), len(RegisterCSVColumns))
		}
		if err := out.Write(row); err != nil {
			return err
		}
	}

	// The head hash goes at the foot, so that a printed or filed export
	// commits to the state of the whole register at the moment it was taken.
	if err := out.Write([]string{"register_head_hash", r.HeadHash()}); err != nil {
		return err
	}
	if err := out.Write([]string{"exported_at_utc", time.Now().UTC().Format(time.RFC3339)}); err != nil {
		return err
	}
	out.Flush()
	return out.Error()
}

// DrugCSVColumns is the drug list's own column order. The drug list is the
// user's data, so it goes out and comes back the same way.
var DrugCSVColumns = []string{"id", "name", "strength", "form", "unit", "schedule", "schedule_source", "notes", "retired"}

// DrugTemplateNotice heads the blank drug-list template.
const DrugTemplateNotice = "Fill this in from your own records. This tool ships no drug list and asserts no schedule classification: " +
	"which substances sit in which schedule is set by notification and changes. Put the classification you are working to in the schedule column, " +
	"and in schedule_source put the instrument, notification or circular you took it from, so the next person can check it. " +
	"unit is the smallest thing you count the drug in (tablet, capsule, ampoule, mL, patch) and every quantity you record will be in that unit."

// WriteDrugCSV writes the drug list.
func WriteDrugCSV(w io.Writer, drugs []Drug) error {
	out := csv.NewWriter(w)
	if err := out.Write(DrugCSVColumns); err != nil {
		return err
	}
	for _, d := range drugs {
		retired := ""
		if d.Retired {
			retired = "yes"
		}
		if err := out.Write([]string{d.ID, d.Name, d.Strength, d.Form, d.Unit, d.Schedule, d.ScheduleSource, d.Notes, retired}); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

// WriteDrugTemplate writes a blank drug list: the notice, the header and
// nothing else. No example row, because an invented example of a scheduled drug
// is exactly the thing this tool will not put in front of a pharmacist.
func WriteDrugTemplate(w io.Writer) error {
	out := csv.NewWriter(w)
	if err := out.Write([]string{DrugTemplateNotice}); err != nil {
		return err
	}
	if err := out.Write(DrugCSVColumns); err != nil {
		return err
	}
	out.Flush()
	return out.Error()
}

// ReadDrugCSV reads a drug list back. A bad line produces a warning naming the
// line and is skipped; the rest of the file still loads, because a pharmacist
// with one typo in a fifty-line list should not be handed a refused file.
func ReadDrugCSV(src io.Reader) ([]Drug, []string, error) {
	reader := csv.NewReader(src)
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true

	records, err := reader.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("that file is not readable as CSV: %w", err)
	}

	var drugs []Drug
	var warnings []string
	seen := map[string]bool{}
	header := map[string]int{}

	for line, record := range records {
		if len(record) == 0 {
			continue
		}
		if len(record) == 1 && strings.TrimSpace(record[0]) == "" {
			continue
		}
		// The notice line of our own template is one long cell; skip anything
		// that is a single cell and not a header.
		if len(record) == 1 {
			continue
		}
		if len(header) == 0 {
			lower := make([]string, len(record))
			for i, cell := range record {
				lower[i] = strings.ToLower(strings.TrimSpace(cell))
			}
			if isDrugHeader(lower) {
				for i, name := range lower {
					header[name] = i
				}
				continue
			}
			// No header row: fall back to this tool's own column order.
			for i, name := range DrugCSVColumns {
				header[name] = i
			}
		}

		get := func(name string) string {
			i, ok := header[name]
			if !ok || i >= len(record) {
				return ""
			}
			return strings.TrimSpace(record[i])
		}
		d := NormaliseDrug(Drug{
			ID:             get("id"),
			Name:           get("name"),
			Strength:       get("strength"),
			Form:           get("form"),
			Unit:           get("unit"),
			Schedule:       get("schedule"),
			ScheduleSource: get("schedule_source"),
			Notes:          get("notes"),
		})
		switch strings.ToLower(get("retired")) {
		case "yes", "y", "true", "1":
			d.Retired = true
		}
		if err := d.Validate(); err != nil {
			warnings = append(warnings, fmt.Sprintf("line %d skipped: %v", line+1, err))
			continue
		}
		if seen[d.ID] {
			warnings = append(warnings, fmt.Sprintf("line %d skipped: the short code %q is already used earlier in the file", line+1, d.ID))
			continue
		}
		seen[d.ID] = true
		warnings = append(warnings, prefixAll(fmt.Sprintf("line %d: ", line+1), d.DrugWarnings())...)
		drugs = append(drugs, d)
	}

	if len(drugs) == 0 {
		return nil, warnings, fmt.Errorf("no drug lines were found in that file. The columns are: %s", strings.Join(DrugCSVColumns, ", "))
	}
	return drugs, warnings, nil
}

// isDrugHeader decides whether a row names columns rather than holding data. A
// spreadsheet comes back with the columns in whatever order the user dragged
// them into, so the row is matched by what it says and not by its first cell.
func isDrugHeader(cells []string) bool {
	known := map[string]bool{}
	for _, name := range DrugCSVColumns {
		known[name] = true
	}
	named := 0
	for _, cell := range cells {
		if cell == "" {
			continue
		}
		if !known[cell] {
			return false
		}
		named++
	}
	return named >= 2
}

func prefixAll(prefix string, lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, prefix+line)
	}
	return out
}

// MergeDrugs puts an imported list into the register, keeping anything already
// recorded against a drug intact. A drug whose unit would change is reported
// rather than applied: the quantities already in the register are counted in
// the old unit.
func (r *Register) MergeDrugs(incoming []Drug) []string {
	var warnings []string
	for _, d := range incoming {
		if _, err := r.PutDrug(d); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	return warnings
}
