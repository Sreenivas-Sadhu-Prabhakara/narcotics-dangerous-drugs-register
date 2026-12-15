package main

import (
	"encoding/csv"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/narcotics-dangerous-drugs-register/internal/register"
)

// testServer builds a server over a data file in the test's own temp directory,
// with a clock that moves one hour per entry so the chain is deterministic.
func testServer(t *testing.T) (*Server, *Store) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "register.json"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!doctype html><title>t</title>")}}
	s := NewServer(store, fs.FS(ui))

	tick := 0
	s.now = func() time.Time {
		tick++
		return time.Date(2026, time.April, 1, 8, 0, 0, 0, time.UTC).Add(time.Duration(tick) * time.Hour)
	}
	return s, store
}

func do(t *testing.T, s *Server, method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var reader *strings.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = strings.NewReader(string(raw))
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)

	out := map[string]any{}
	if strings.Contains(rec.Header().Get("Content-Type"), "json") {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s returned unparseable JSON: %v\n%s", method, path, err, rec.Body.String())
		}
	}
	return rec, out
}

func addDrug(t *testing.T, s *Server, id, name, unit string) {
	t.Helper()
	rec, out := do(t, s, "PUT", "/api/drug", map[string]any{"id": id, "name": name, "unit": unit})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/drug %s: %d %v", id, rec.Code, out)
	}
}

func postEntry(t *testing.T, s *Server, payload map[string]any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	return do(t, s, "POST", "/api/entry", payload)
}

func receiptPayload(drug, qty string) map[string]any {
	return map[string]any{"kind": "receipt", "drugId": drug, "quantity": qty, "supplier": "Wholesaler", "recordedBy": "Pharmacist"}
}

func issuePayload(drug, qty string) map[string]any {
	return map[string]any{
		"kind": "issue", "drugId": drug, "quantity": qty,
		"prescriber": "Dr Example", "patient": "Patient One", "prescriptionRef": "RX-1", "recordedBy": "Pharmacist",
	}
}

func TestAPIRecordsAndDerivesTheBalance(t *testing.T) {
	s, _ := testServer(t)
	addDrug(t, s, "tab-a", "Tablet A", "tablet")

	if rec, out := postEntry(t, s, receiptPayload("tab-a", "100")); rec.Code != http.StatusOK {
		t.Fatalf("receipt: %d %v", rec.Code, out)
	}
	rec, out := postEntry(t, s, issuePayload("tab-a", "12.5"))
	if rec.Code != http.StatusOK {
		t.Fatalf("issue: %d %v", rec.Code, out)
	}
	if got := out["balance"]; got != "87.5" {
		t.Errorf("balance after the issue is %v, want the string \"87.5\"", got)
	}
	// A quantity must come back as a JSON string, so no browser turns it into
	// a float on the way to the screen.
	if !strings.Contains(rec.Body.String(), `"balance":"87.5"`) {
		t.Errorf("balance was not sent as a string: %s", rec.Body.String())
	}

	_, state := do(t, s, "GET", "/api/state", nil)
	stock := state["stock"].([]any)
	if len(stock) != 1 {
		t.Fatalf("%d stock rows", len(stock))
	}
	row := stock[0].(map[string]any)
	if row["balance"] != "87.5" {
		t.Errorf("state balance = %v", row["balance"])
	}
	if verify := state["verify"].(map[string]any); verify["ok"] != true {
		t.Errorf("state reports the chain as %v", verify)
	}
	if notice, _ := state["exportNotice"].(string); !strings.Contains(notice, "NOT A PRESCRIBED REGISTER FORMAT") {
		t.Errorf("state does not carry the export notice: %q", notice)
	}
}

func TestAPIRefusesAnIssueOverTheBalanceWith409(t *testing.T) {
	s, _ := testServer(t)
	addDrug(t, s, "tab-a", "Tablet A", "tablet")
	postEntry(t, s, receiptPayload("tab-a", "10"))

	rec, out := postEntry(t, s, issuePayload("tab-a", "10.001"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409", rec.Code)
	}
	message, _ := out["error"].(string)
	if !strings.Contains(message, "REFUSED") || !strings.Contains(message, "Nothing has been recorded") {
		t.Errorf("error %q", message)
	}

	_, ledger := do(t, s, "GET", "/api/ledger?drug=tab-a", nil)
	if rows := ledger["rows"].([]any); len(rows) != 1 {
		t.Errorf("%d ledger rows after a refusal, want 1", len(rows))
	}
	if ledger["balance"] != "10" {
		t.Errorf("balance %v, want 10", ledger["balance"])
	}
}

// Nothing in the API edits or deletes an entry. This test states that as a
// property of the router, so adding such a route would break the build.
func TestThereIsNoWayToChangeAnEntry(t *testing.T) {
	s, _ := testServer(t)
	addDrug(t, s, "tab-a", "Tablet A", "tablet")
	postEntry(t, s, receiptPayload("tab-a", "10"))

	for _, attempt := range []struct{ method, path string }{
		{"PUT", "/api/entry"},
		{"PATCH", "/api/entry"},
		{"DELETE", "/api/entry?seq=1"},
		{"POST", "/api/entry/1"},
		{"PUT", "/api/ledger"},
		{"DELETE", "/api/ledger?drug=tab-a"},
		{"POST", "/api/balance"},
		{"PUT", "/api/balance"},
	} {
		rec, _ := do(t, s, attempt.method, attempt.path, map[string]any{"quantity": "1"})
		if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Errorf("%s %s answered %d; there must be no way to change an entry", attempt.method, attempt.path, rec.Code)
		}
	}

	_, ledger := do(t, s, "GET", "/api/ledger?drug=tab-a", nil)
	if ledger["balance"] != "10" {
		t.Errorf("balance %v after the attempts, want 10", ledger["balance"])
	}
}

func TestAPICorrectionAppendsAndKeepsTheChainIntact(t *testing.T) {
	s, _ := testServer(t)
	addDrug(t, s, "inj-b", "Injection B", "ampoule")
	postEntry(t, s, receiptPayload("inj-b", "20"))
	postEntry(t, s, issuePayload("inj-b", "5"))

	rec, out := do(t, s, "POST", "/api/correction", map[string]any{"seq": 2, "reason": "two issued, five entered", "recordedBy": "Pharmacist"})
	if rec.Code != http.StatusOK {
		t.Fatalf("correction: %d %v", rec.Code, out)
	}
	if out["balance"] != "20" {
		t.Errorf("balance after the correction is %v, want 20", out["balance"])
	}
	entry := out["entry"].(map[string]any)
	if entry["kind"] != "reversal" || entry["reversesSeq"].(float64) != 2 {
		t.Errorf("correction entry = %v", entry)
	}
	if verify := out["verify"].(map[string]any); verify["ok"] != true {
		t.Errorf("the chain broke: %v", verify)
	}

	// A correction with no reason is refused.
	rec, out = do(t, s, "POST", "/api/correction", map[string]any{"seq": 1, "reason": "  ", "recordedBy": "Pharmacist"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a reasonless correction answered %d", rec.Code)
	}
	if message, _ := out["error"].(string); !strings.Contains(message, "has to say why") {
		t.Errorf("error %q", message)
	}
}

func TestAPIVerifyReportsTheBreakAfterTheFileIsTampered(t *testing.T) {
	s, store := testServer(t)
	addDrug(t, s, "tab-a", "Tablet A", "tablet")
	postEntry(t, s, receiptPayload("tab-a", "100"))
	postEntry(t, s, issuePayload("tab-a", "5"))
	postEntry(t, s, receiptPayload("tab-a", "50"))

	_, before := do(t, s, "GET", "/api/verify", nil)
	head, _ := before["headHash"].(string)
	if before["ok"] != true || len(head) != 64 {
		t.Fatalf("verify before tampering: %v", before)
	}

	// Tamper with the register in memory the way a hand-edited file would, then
	// ask the running tool.
	store.Read(func(reg *register.Register) {
		reg.Entries[1].Quantity = register.MustParseQty("1")
	})
	_, after := do(t, s, "GET", "/api/verify", nil)
	if after["ok"] != false {
		t.Fatalf("verify after tampering: %v", after)
	}
	if after["breakAtSeq"].(float64) != 2 {
		t.Errorf("break at entry %v, want 2", after["breakAtSeq"])
	}

	// And a head hash recorded earlier catches a register that has been cut
	// short, which the chain alone cannot.
	store.Read(func(reg *register.Register) {
		reg.Entries[1].Quantity = register.MustParseQty("5") // put it back
		reg.Entries = reg.Entries[:2]
	})
	_, truncated := do(t, s, "GET", "/api/verify?head="+head, nil)
	if truncated["ok"] != false || truncated["headMatches"] != false {
		t.Errorf("a truncated register verified against the recorded head: %v", truncated)
	}
}

func TestAPIStockCheckRecordsNothing(t *testing.T) {
	s, _ := testServer(t)
	addDrug(t, s, "tab-a", "Tablet A", "tablet")
	postEntry(t, s, receiptPayload("tab-a", "100"))
	postEntry(t, s, issuePayload("tab-a", "12"))

	_, out := do(t, s, "GET", "/api/check?drug=tab-a&counted=86", nil)
	if out["difference"] != "-2" || out["agrees"] != false {
		t.Errorf("check = %v", out)
	}
	if verdict, _ := out["verdict"].(string); !strings.Contains(verdict, "SHORT") {
		t.Errorf("verdict %q", verdict)
	}

	_, ledger := do(t, s, "GET", "/api/ledger?drug=tab-a", nil)
	if rows := ledger["rows"].([]any); len(rows) != 2 {
		t.Errorf("a stock check added %d entries", len(rows)-2)
	}

	rec, _ := do(t, s, "GET", "/api/check?drug=tab-a&counted=-1", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a negative count answered %d", rec.Code)
	}
	rec, _ = do(t, s, "GET", "/api/check?drug=tab-a&counted=abc", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a count of \"abc\" answered %d", rec.Code)
	}
}

func TestAPIExportCarriesTheNoticeAndTheHashes(t *testing.T) {
	s, _ := testServer(t)
	addDrug(t, s, "tab-a", "Tablet A", "tablet")
	postEntry(t, s, receiptPayload("tab-a", "100"))
	postEntry(t, s, issuePayload("tab-a", "5"))

	req := httptest.NewRequest("GET", "/api/register.csv", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("export: %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Errorf("Content-Type %q", ct)
	}
	reader := csv.NewReader(strings.NewReader(rec.Body.String()))
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("export unreadable: %v", err)
	}
	if !strings.Contains(records[0][0], "NOT A PRESCRIBED REGISTER FORMAT") {
		t.Errorf("first line %q", records[0][0])
	}
	if records[len(records)-2][0] != "register_head_hash" {
		t.Errorf("foot %v", records[len(records)-2])
	}

	// A filter naming a drug that is not on the list is refused, rather than
	// downloading an empty file that reads like an empty register.
	rec, out := do(t, s, "GET", "/api/register.csv?drug=Every+drug", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown drug filter answered %d, want 400", rec.Code)
	}
	if message, _ := out["error"].(string); !strings.Contains(message, "nothing to export") {
		t.Errorf("error %q", message)
	}

	// identify=no withholds the prescriber and patient columns.
	req = httptest.NewRequest("GET", "/api/register.csv?identify=no", nil)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "Patient One") || strings.Contains(rec.Body.String(), "Dr Example") {
		t.Error("identify=no still carried the patient and prescriber")
	}
	if !strings.Contains(rec.Body.String(), "withheld from this copy") {
		t.Error("identify=no did not mark the withheld columns")
	}
}

func TestAPIDrugListLifecycle(t *testing.T) {
	s, _ := testServer(t)

	// A schedule with no source is accepted and warned about, never refused.
	rec, out := do(t, s, "PUT", "/api/drug", map[string]any{"id": "tab-a", "name": "Tablet A", "unit": "tablet", "schedule": "per our licence"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT drug: %d %v", rec.Code, out)
	}
	warnings := out["warnings"].([]any)
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "no source recorded") {
		t.Errorf("warnings = %v", warnings)
	}

	// A drug with no unit is refused.
	rec, out = do(t, s, "PUT", "/api/drug", map[string]any{"id": "bad", "name": "No unit"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a drug with no unit answered %d", rec.Code)
	}
	if message, _ := out["error"].(string); !strings.Contains(message, "needs a unit") {
		t.Errorf("error %q", message)
	}

	// Once it has history it cannot be removed, only retired.
	postEntry(t, s, receiptPayload("tab-a", "10"))
	rec, out = do(t, s, "DELETE", "/api/drug?drug=tab-a", nil)
	if rec.Code != http.StatusConflict {
		t.Errorf("deleting a drug with history answered %d, want 409", rec.Code)
	}
	if message, _ := out["error"].(string); !strings.Contains(message, "Retire it instead") {
		t.Errorf("error %q", message)
	}
	if rec, _ := do(t, s, "POST", "/api/drug/retire?drug=tab-a", nil); rec.Code != http.StatusOK {
		t.Errorf("retiring answered %d", rec.Code)
	}
	_, state := do(t, s, "GET", "/api/state", nil)
	if drug := state["drugs"].([]any)[0].(map[string]any); drug["retired"] != true {
		t.Errorf("the drug was not retired: %v", drug)
	}

	// An unused drug can be deleted outright.
	addDrug(t, s, "inj-b", "Injection B", "ampoule")
	if rec, out := do(t, s, "DELETE", "/api/drug?drug=inj-b", nil); rec.Code != http.StatusOK {
		t.Errorf("deleting an unused drug: %d %v", rec.Code, out)
	}
}

func TestAPIDrugCSVRoundTripThroughTheServer(t *testing.T) {
	s, _ := testServer(t)

	req := httptest.NewRequest("GET", "/api/drugs-template.csv", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ships no drug list") {
		t.Fatalf("template: %d %q", rec.Code, rec.Body.String())
	}

	body := "id,name,strength,form,unit,schedule,schedule_source\ntab-a,Tablet A,10 mg,tablet,tablet,X,a circular\nbadline,,,,\n"
	req = httptest.NewRequest("POST", "/api/drugs.csv", strings.NewReader(body))
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}
	var imported importResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &imported); err != nil {
		t.Fatalf("import response: %v", err)
	}
	if imported.Drugs != 1 {
		t.Errorf("%d drugs imported, want 1", imported.Drugs)
	}
	if len(imported.Warnings) == 0 {
		t.Error("the bad line produced no warning")
	}

	req = httptest.NewRequest("GET", "/api/drugs.csv", nil)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "tab-a,Tablet A,10 mg") {
		t.Errorf("export: %q", rec.Body.String())
	}
}

func TestAPIRejectsMalformedRequests(t *testing.T) {
	s, _ := testServer(t)
	addDrug(t, s, "tab-a", "Tablet A", "tablet")

	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{name: "a quantity that is not a number", body: map[string]any{"kind": "receipt", "drugId": "tab-a", "quantity": "lots", "supplier": "W", "recordedBy": "P"}, want: "not a quantity"},
		{name: "a quantity in exponent form", body: map[string]any{"kind": "receipt", "drugId": "tab-a", "quantity": "1e3", "supplier": "W", "recordedBy": "P"}, want: "exponent"},
		{name: "a drug that is not on the list", body: receiptPayload("nope", "1"), want: "drug list"},
		{name: "a kind that does not exist", body: map[string]any{"kind": "adjust", "drugId": "tab-a", "quantity": "1", "recordedBy": "P"}, want: "not a receipt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec, out := postEntry(t, s, c.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400: %v", rec.Code, out)
			}
			if message, _ := out["error"].(string); !strings.Contains(message, c.want) {
				t.Errorf("error %q does not mention %q", message, c.want)
			}
		})
	}

	// An unknown field is refused rather than silently dropped: a typo in a
	// field name must not quietly lose a prescriber.
	req := httptest.NewRequest("POST", "/api/entry", strings.NewReader(`{"kind":"receipt","drugId":"tab-a","quantity":"1","prescriberr":"Dr Typo"}`))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown field answered %d", rec.Code)
	}
}

func TestSecurityHeadersAndNoOutboundReferences(t *testing.T) {
	s, _ := testServer(t)
	req := httptest.NewRequest("GET", "/api/state", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"Cache-Control":          "no-store",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}
