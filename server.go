package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/narcotics-dangerous-drugs-register/internal/register"
)

// maxBodyBytes caps every request body. The interface never sends anything
// large, and a drug list of a few hundred lines is well inside this.
const maxBodyBytes = 4 << 20 // 4 MiB

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same loopback address. There is no other origin involved and
// no outbound request of any kind.
//
// Note what is absent. There is no handler that edits an entry and none that
// deletes one, because the register has no such operation to expose. The only
// ways in are POST /api/entry and POST /api/correction, and both of them append.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	// now is the clock, swapped in tests.
	now func() time.Time
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A local tool still sets the headers that stop a stray page in another
	// tab from reading somebody's patient details.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/ledger", s.handleLedger)
	s.mux.HandleFunc("GET /api/verify", s.handleVerify)
	s.mux.HandleFunc("GET /api/check", s.handleCheck)
	s.mux.HandleFunc("GET /api/register.csv", s.handleExportRegister)
	s.mux.HandleFunc("GET /api/drugs.csv", s.handleExportDrugs)
	s.mux.HandleFunc("GET /api/drugs-template.csv", s.handleDrugTemplate)

	s.mux.HandleFunc("POST /api/entry", s.handleAppendEntry)
	s.mux.HandleFunc("POST /api/correction", s.handleCorrection)
	s.mux.HandleFunc("PUT /api/drug", s.handlePutDrug)
	s.mux.HandleFunc("POST /api/drug/retire", s.handleRetireDrug)
	s.mux.HandleFunc("DELETE /api/drug", s.handleRemoveDrug)
	s.mux.HandleFunc("PUT /api/facility", s.handlePutFacility)
	s.mux.HandleFunc("POST /api/drugs.csv", s.handleImportDrugs)
}

// ---------- reads ----------

type stateResponse struct {
	DataFile string                `json:"dataFile"`
	Now      string                `json:"now"`
	Today    string                `json:"today"`
	Facility register.Facility     `json:"facility"`
	Drugs    []register.Drug       `json:"drugs"`
	Stock    []register.StockRow   `json:"stock"`
	Totals   register.Totals       `json:"totals"`
	Verify   register.Verification `json:"verify"`
	Warnings []string              `json:"warnings"`
	// ExportNotice is repeated to the interface so the warning next to the
	// download button is the same words as the one inside the file.
	ExportNotice string `json:"exportNotice"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	now := s.now().UTC()
	out := stateResponse{
		DataFile:     s.store.Path(),
		Now:          now.Format(time.RFC3339),
		Today:        now.Format("2006-01-02"),
		Drugs:        []register.Drug{},
		Stock:        []register.StockRow{},
		Warnings:     []string{},
		ExportNotice: register.ExportNotice,
	}
	s.store.Read(func(reg *register.Register) {
		out.Facility = reg.Facility
		out.Drugs = append(out.Drugs, reg.Drugs()...)
		out.Stock = append(out.Stock, reg.Stock()...)
		out.Totals = register.Summarise(out.Stock)
		out.Verify = reg.Verify(strings.TrimSpace(r.URL.Query().Get("head")))
		for _, d := range out.Drugs {
			out.Warnings = append(out.Warnings, d.DrugWarnings()...)
		}
	})
	writeJSON(w, http.StatusOK, out)
}

type ledgerResponse struct {
	DrugID  string               `json:"drugId"`
	Drug    register.Drug        `json:"drug"`
	Balance register.Qty         `json:"balance"`
	Rows    []register.LedgerRow `json:"rows"`
}

func (s *Server) handleLedger(w http.ResponseWriter, r *http.Request) {
	drugID := strings.TrimSpace(r.URL.Query().Get("drug"))
	if drugID == "" {
		writeError(w, http.StatusBadRequest, errors.New("which drug's register do you want? Pass drug=<short code>"))
		return
	}
	out := ledgerResponse{DrugID: drugID, Rows: []register.LedgerRow{}}
	var found bool
	s.store.Read(func(reg *register.Register) {
		out.Drug, found = reg.Drug(drugID)
		out.Rows = append(out.Rows, reg.Ledger(drugID)...)
		out.Balance = reg.Balance(drugID)
	})
	if !found && len(out.Rows) == 0 {
		writeError(w, http.StatusNotFound, fmt.Errorf("no drug with the short code %q is on your drug list", drugID))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	var out register.Verification
	s.store.Read(func(reg *register.Register) {
		out = reg.Verify(strings.TrimSpace(r.URL.Query().Get("head")))
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCheck(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	counted, err := register.ParseQty(query.Get("counted"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if counted < 0 {
		writeError(w, http.StatusBadRequest, errors.New("a physical count cannot be negative"))
		return
	}
	var out register.Discrepancy
	var checkErr error
	s.store.Read(func(reg *register.Register) {
		out, checkErr = reg.Check(query.Get("drug"), counted)
	})
	if checkErr != nil {
		writeError(w, http.StatusBadRequest, checkErr)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleExportRegister(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	opts := register.ExportOptions{
		DrugID:   strings.TrimSpace(query.Get("drug")),
		Identify: !isFalse(query.Get("identify")),
	}
	var err error
	if opts.From, err = register.ParseAssertedDate(query.Get("from")); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("from: %w", err))
		return
	}
	if opts.To, err = register.ParseAssertedDate(query.Get("to")); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("to: %w", err))
		return
	}

	// A filter naming a drug that is not on the list would otherwise download a
	// register with no entries in it, which looks like an empty register rather
	// than a mistyped filter.
	if opts.DrugID != "" {
		var known bool
		s.store.Read(func(reg *register.Register) { _, known = reg.Drug(opts.DrugID) })
		if !known {
			writeError(w, http.StatusBadRequest, fmt.Errorf("no drug with the short code %q is on your drug list, so there is nothing to export for it", opts.DrugID))
			return
		}
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="controlled-drugs-register.csv"`)
	// The status line goes out with the first byte, so a write that fails
	// part-way can only stop. Nothing is lost: an export does not touch the
	// data file and the keeper simply downloads it again.
	s.store.Read(func(reg *register.Register) {
		_ = register.WriteRegisterCSV(w, reg, opts)
	})
}

func (s *Server) handleExportDrugs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="drug-list.csv"`)
	s.store.Read(func(reg *register.Register) {
		_ = register.WriteDrugCSV(w, reg.Drugs())
	})
}

func (s *Server) handleDrugTemplate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="drug-list-template.csv"`)
	_ = register.WriteDrugTemplate(w)
}

// ---------- the two ways in, both of which append ----------

type entryRequest struct {
	Kind            string       `json:"kind"`
	DrugID          string       `json:"drugId"`
	Quantity        register.Qty `json:"quantity"`
	AssertedDate    string       `json:"assertedDate"`
	Supplier        string       `json:"supplier"`
	InvoiceRef      string       `json:"invoiceRef"`
	Prescriber      string       `json:"prescriber"`
	PrescriberRegNo string       `json:"prescriberRegNo"`
	Patient         string       `json:"patient"`
	PatientRef      string       `json:"patientRef"`
	PrescriptionRef string       `json:"prescriptionRef"`
	RecordedBy      string       `json:"recordedBy"`
	Witness         string       `json:"witness"`
	Note            string       `json:"note"`
}

type entryResponse struct {
	Entry   register.Entry        `json:"entry"`
	Balance register.Qty          `json:"balance"`
	Verify  register.Verification `json:"verify"`
}

func (s *Server) handleAppendEntry(w http.ResponseWriter, r *http.Request) {
	var in entryRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	draft := register.Entry{
		Kind:            register.Kind(strings.ToLower(strings.TrimSpace(in.Kind))),
		DrugID:          in.DrugID,
		Quantity:        in.Quantity,
		AssertedDate:    in.AssertedDate,
		Supplier:        in.Supplier,
		InvoiceRef:      in.InvoiceRef,
		Prescriber:      in.Prescriber,
		PrescriberRegNo: in.PrescriberRegNo,
		Patient:         in.Patient,
		PatientRef:      in.PatientRef,
		PrescriptionRef: in.PrescriptionRef,
		RecordedBy:      in.RecordedBy,
		Witness:         in.Witness,
		Note:            in.Note,
	}

	var out entryResponse
	if err := s.store.Write(func(reg *register.Register) error {
		saved, err := reg.Append(draft, s.now())
		if err != nil {
			return err
		}
		out.Entry = saved
		return nil
	}); err != nil {
		// An issue larger than the balance is a refusal about the state of the
		// register, not a malformed request. 409 says so, and the interface
		// shows it differently from a typo.
		status := http.StatusBadRequest
		var insufficient *register.InsufficientBalanceError
		if errors.As(err, &insufficient) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	s.store.Read(func(reg *register.Register) {
		out.Balance = reg.Balance(out.Entry.DrugID)
		out.Verify = reg.Verify("")
	})
	writeJSON(w, http.StatusOK, out)
}

type correctionRequest struct {
	Seq        int    `json:"seq"`
	Reason     string `json:"reason"`
	RecordedBy string `json:"recordedBy"`
}

func (s *Server) handleCorrection(w http.ResponseWriter, r *http.Request) {
	var in correctionRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out entryResponse
	if err := s.store.Write(func(reg *register.Register) error {
		saved, err := reg.Reverse(in.Seq, in.Reason, in.RecordedBy, s.now())
		if err != nil {
			return err
		}
		out.Entry = saved
		return nil
	}); err != nil {
		status := http.StatusBadRequest
		var insufficient *register.InsufficientBalanceError
		if errors.As(err, &insufficient) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	s.store.Read(func(reg *register.Register) {
		out.Balance = reg.Balance(out.Entry.DrugID)
		out.Verify = reg.Verify("")
	})
	writeJSON(w, http.StatusOK, out)
}

// ---------- the drug list, which is reference data and not the ledger ----------

type drugResponse struct {
	Drug     register.Drug `json:"drug"`
	Warnings []string      `json:"warnings"`
}

func (s *Server) handlePutDrug(w http.ResponseWriter, r *http.Request) {
	var in register.Drug
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := drugResponse{Warnings: []string{}}
	if err := s.store.Write(func(reg *register.Register) error {
		saved, err := reg.PutDrug(in)
		if err != nil {
			return err
		}
		out.Drug = saved
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out.Warnings = append(out.Warnings, out.Drug.DrugWarnings()...)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRetireDrug(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	retired := !isFalse(query.Get("retired"))
	if err := s.store.Write(func(reg *register.Register) error {
		return reg.RetireDrug(query.Get("drug"), retired)
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"drug": query.Get("drug"), "retired": retired})
}

func (s *Server) handleRemoveDrug(w http.ResponseWriter, r *http.Request) {
	drugID := r.URL.Query().Get("drug")
	if err := s.store.Write(func(reg *register.Register) error {
		return reg.RemoveDrug(drugID)
	}); err != nil {
		// A drug with entries cannot be removed at all; that is a conflict with
		// the register's history, not a bad request.
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "Retire it instead") {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": drugID})
}

func (s *Server) handlePutFacility(w http.ResponseWriter, r *http.Request) {
	var in register.Facility
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(reg *register.Register) error {
		reg.Facility = in
		reg.Normalise()
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

type importResponse struct {
	Drugs    int      `json:"drugs"`
	Warnings []string `json:"warnings"`
}

func (s *Server) handleImportDrugs(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("that file is too large to import: %w", err))
		return
	}
	imported, warnings, err := register.ReadDrugCSV(strings.NewReader(string(body)))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := importResponse{Warnings: warnings}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	if err := s.store.Write(func(reg *register.Register) error {
		out.Warnings = append(out.Warnings, reg.MergeDrugs(imported)...)
		return nil
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.store.Read(func(reg *register.Register) { out.Drugs = len(reg.DrugList) })
	writeJSON(w, http.StatusOK, out)
}

// ---------- plumbing ----------

func isFalse(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "no", "false", "0", "off":
		return true
	}
	return false
}

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
