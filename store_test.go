package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/narcotics-dangerous-drugs-register/internal/register"
)

func clock(n int) time.Time {
	return time.Date(2026, time.May, 1, 8, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Hour)
}

func TestStoreDoesNotCreateAFileUntilSomethingIsRecorded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "register.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	store.Read(func(r *register.Register) {
		if len(r.Entries) != 0 || len(r.DrugList) != 0 {
			t.Error("a fresh register is not empty")
		}
	})
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("opening the register created a file before anything was recorded")
	}
}

func TestStoreRoundTripKeepsTheChainVerifiable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "register.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	var head string
	if err := store.Write(func(r *register.Register) error {
		if _, err := r.PutDrug(register.Drug{ID: "tab-a", Name: "Tablet A", Unit: "tablet"}); err != nil {
			return err
		}
		if _, err := r.Append(register.Entry{
			Kind: register.Receipt, DrugID: "tab-a", Quantity: register.MustParseQty("100"),
			Supplier: "Wholesaler", RecordedBy: "Pharmacist",
		}, clock(1)); err != nil {
			return err
		}
		_, err := r.Append(register.Entry{
			Kind: register.Issue, DrugID: "tab-a", Quantity: register.MustParseQty("2.5"),
			Prescriber: "Dr Example", Patient: "Patient One", RecordedBy: "Pharmacist",
		}, clock(2))
		head = r.HeadHash()
		return err
	}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the data file was not written: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the data file is mode %v; it holds patient details and must be owner-only", info.Mode().Perm())
	}

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	reopened.Read(func(r *register.Register) {
		if got := r.Balance("tab-a"); got != register.MustParseQty("97.5") {
			t.Errorf("balance after reload is %s, want 97.5", got)
		}
		v := r.Verify(head)
		if !v.OK || !v.HeadMatches {
			t.Errorf("the chain did not survive a round trip: %+v", v)
		}
	})
}

// A write that cannot reach the disk must not leave an entry in memory. An
// entry the running program believes in and the file does not is a phantom
// movement, and in this register that is a discrepancy somebody has to explain.
func TestFailedSaveRollsBackTheEntry(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "register.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if err := store.Write(func(r *register.Register) error {
		_, err := r.PutDrug(register.Drug{ID: "tab-a", Name: "Tablet A", Unit: "tablet"})
		return err
	}); err != nil {
		t.Fatalf("seeding the drug list: %v", err)
	}
	if err := store.Write(func(r *register.Register) error {
		_, err := r.Append(register.Entry{
			Kind: register.Receipt, DrugID: "tab-a", Quantity: register.MustParseQty("10"),
			Supplier: "Wholesaler", RecordedBy: "Pharmacist",
		}, clock(1))
		return err
	}); err != nil {
		t.Fatalf("first entry: %v", err)
	}

	// Make the directory unwritable so the temporary file cannot be created.
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not work this way on Windows")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	err = store.Write(func(r *register.Register) error {
		_, appendErr := r.Append(register.Entry{
			Kind: register.Issue, DrugID: "tab-a", Quantity: register.MustParseQty("4"),
			Prescriber: "Dr Example", Patient: "Patient One", RecordedBy: "Pharmacist",
		}, clock(2))
		return appendErr
	})
	if err == nil {
		t.Fatal("the write succeeded with an unwritable directory")
	}

	store.Read(func(r *register.Register) {
		if len(r.Entries) != 1 {
			t.Errorf("%d entries in memory after a failed save, want 1", len(r.Entries))
		}
		if got := r.Balance("tab-a"); got != register.MustParseQty("10") {
			t.Errorf("balance in memory is %s after a failed save, want 10", got)
		}
		if v := r.Verify(""); !v.OK {
			t.Errorf("the rolled-back register does not verify: %s", v.Reason)
		}
	})
}

// A file whose chain has been broken still loads, exactly as it was found. The
// tool has to report the break; a tool that silently re-hashed what it found
// would destroy the only evidence there was.
func TestATamperedFileLoadsUnrepaired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "register.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if err := store.Write(func(r *register.Register) error {
		if _, err := r.PutDrug(register.Drug{ID: "tab-a", Name: "Tablet A", Unit: "tablet"}); err != nil {
			return err
		}
		for i := 1; i <= 3; i++ {
			if _, err := r.Append(register.Entry{
				Kind: register.Receipt, DrugID: "tab-a", Quantity: register.MustParseQty("10"),
				Supplier: "Wholesaler", RecordedBy: "Pharmacist",
			}, clock(i)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("Write: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var file map[string]any
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	file["entries"].([]any)[1].(map[string]any)["quantity"] = "1000"
	tampered, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, tampered, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatalf("a tampered file refused to load: %v", err)
	}
	reopened.Read(func(r *register.Register) {
		v := r.Verify("")
		if v.OK {
			t.Fatal("a tampered file loaded and verified")
		}
		if v.BreakAtSeq != 2 {
			t.Errorf("break at entry %d, want 2", v.BreakAtSeq)
		}
		if r.Entries[1].Quantity != register.MustParseQty("1000") {
			t.Error("the tampered value was repaired on load; the evidence has been destroyed")
		}
	})
}

func TestStoreRefusesNonsenseFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "register.json")
	if err := os.WriteFile(path, []byte("this is not JSON"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, err := OpenStore(path)
	if err == nil {
		t.Fatal("a file that is not JSON loaded as a register")
	}
	if !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("error %q", err.Error())
	}

	// An empty file is treated as a fresh register, which is what a touched
	// file or an interrupted first write leaves behind.
	empty := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := OpenStore(empty); err != nil {
		t.Errorf("an empty file: %v", err)
	}
}
