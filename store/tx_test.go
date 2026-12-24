package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heathorjoker/ocky/btree"
)

func begin(t *testing.T, s *TreeStore) *Tx {
	t.Helper()
	tx, err := s.Begin()
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func txSet(t *testing.T, tx *Tx, key, value string) {
	t.Helper()
	if err := tx.Set(key, value); err != nil {
		t.Fatal(err)
	}
}

func TestTxCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tx.db")
	s := openTree(t, path)
	if err := s.Set("anna", "100"); err != nil {
		t.Fatal(err)
	}
	tx := begin(t, s)
	txSet(t, tx, "anna", "70")
	txSet(t, tx, "ben", "80")
	if v, err := tx.Get("anna"); err != nil || v != "70" {
		t.Fatalf("inside: anna = %q, %v; want its own change", v, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); !errors.Is(err, ErrTxDone) {
		t.Fatalf("second commit: %v, want ErrTxDone", err)
	}
	s.Close()
	s = openTree(t, path)
	wantValue(t, s, "anna", "70")
	wantValue(t, s, "ben", "80")
}

func TestTxRollback(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tx.db"))
	if err := s.Set("anna", "100"); err != nil {
		t.Fatal(err)
	}
	tx := begin(t, s)
	// Enough records to split pages: a rollback must undo that too.
	for n := range 200 {
		txSet(t, tx, fmt.Sprint("key", n), strings.Repeat("v", 100))
	}
	if err := tx.Delete("anna"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	wantValue(t, s, "anna", "100")
	if n, err := s.Count(); err != nil || n != 1 {
		t.Fatalf("Count = %d, %v; want 1", n, err)
	}
	if err := tx.Set("x", "y"); !errors.Is(err, ErrTxDone) {
		t.Fatalf("Set after Rollback: %v, want ErrTxDone", err)
	}
}

// TestTxErrors: "not found" and "too large" change nothing, so the
// transaction goes on.
func TestTxErrors(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tx.db"))
	tx := begin(t, s)
	txSet(t, tx, "a", "1")
	if err := tx.Delete("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
	if err := tx.Set("big", strings.Repeat("v", 5000)); !errors.Is(err, btree.ErrRecordTooLarge) {
		t.Fatalf("error = %v, want ErrRecordTooLarge", err)
	}
	txSet(t, tx, "b", "2")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wantValue(t, s, "a", "1")
	wantValue(t, s, "b", "2")
}

// TestTxCrash copies the files in the middle of a transaction, as a crash
// would leave them, and right after its commit.
func TestTxCrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tx.db")
	s := openTree(t, path)
	if err := s.Set("anna", "100"); err != nil {
		t.Fatal(err)
	}
	tx := begin(t, s)
	for n := range 300 {
		txSet(t, tx, fmt.Sprint("key", n), strings.Repeat("v", 200))
	}
	txSet(t, tx, "anna", "70")
	middle := crashCopy(t, path)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	after := crashCopy(t, path)

	m := openTree(t, middle)
	wantValue(t, m, "anna", "100")
	if n, _ := m.Count(); n != 1 {
		t.Fatalf("crash in the middle: %d keys, want 1", n)
	}
	a := openTree(t, after)
	wantValue(t, a, "anna", "70")
	if n, _ := a.Count(); n != 301 {
		t.Fatalf("crash after commit: %d keys, want 301", n)
	}
}
