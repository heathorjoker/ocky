package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/pager"
)

func openTree(t *testing.T, path string) *TreeStore {
	t.Helper()
	s, err := OpenTree(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func wantValue(t *testing.T, s *TreeStore, key, want string) {
	t.Helper()
	if got, err := s.Get(key); err != nil || got != want {
		t.Fatalf("Get(%q) = %q, %v; want %q", key, got, err, want)
	}
}

func TestTreeStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tree.db")
	s := openTree(t, path)
	for k, v := range map[string]string{"bob": "paris", "alice": "oslo", "kate": "lima", "empty": ""} {
		if err := s.Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Set("alice", "rome"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("bob"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("bob"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: error = %v, want ErrNotFound", err)
	}
	if _, err := s.Get("bob"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(bob) error = %v, want ErrNotFound", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openTree(t, path)
	wantValue(t, s, "alice", "rome")
	wantValue(t, s, "empty", "")
	if n, err := s.Count(); err != nil || n != 3 {
		t.Fatalf("Count = %d, %v; want 3", n, err)
	}
	var keys []string
	if err := s.Scan("b", "kate", func(k, _ string) bool { keys = append(keys, k); return true }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, []string{"empty"}) {
		t.Fatalf("Scan(b, kate) = %v, want [empty]", keys)
	}
}

// TestTreeStoreTooLarge checks that a refused record does not block later
// writes.
func TestTreeStoreTooLarge(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tree.db"))
	if err := s.Set("k", strings.Repeat("v", 2000)); !errors.Is(err, btree.ErrRecordTooLarge) {
		t.Fatalf("error = %v, want ErrRecordTooLarge", err)
	}
	if err := s.Set("k", "small"); err != nil {
		t.Fatal(err)
	}
	wantValue(t, s, "k", "small")
}

// TestTreeStoreFailedWrite makes writing the log fail. The change must not
// count, and what was there before stays readable.
func TestTreeStoreFailedWrite(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tree.db"))
	if err := s.Set("k", "old"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.View.Checkpoint(); err != nil { // so reads need only the file
		t.Fatal(err)
	}
	s.db.Log.Close()
	if err := s.Set("k", "new"); err == nil {
		t.Fatal("Set with a closed log worked")
	}
	wantValue(t, s, "k", "old")
}

// TestTreeStoreCrash copies the files while the store is still open, as a
// crash would leave them, and opens the copy.
func TestTreeStoreCrash(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tree.db")
	s := openTree(t, path)
	for n := range 300 {
		if err := s.Set(fmt.Sprintf("key%03d", n), strings.Repeat("v", n)); err != nil {
			t.Fatal(err)
		}
	}
	c := openTree(t, crashCopy(t, path))
	if !c.Repair().Needed() {
		t.Fatal("no repair after a crash")
	}
	if n, err := c.Count(); err != nil || n != 300 {
		t.Fatalf("Count = %d, %v; want 300", n, err)
	}
	wantValue(t, c, "key299", strings.Repeat("v", 299))
}

// TestTreeStoreRefusesLogFile opens a file of the old log-backed Store. It
// must be refused and stay readable by that Store.
func TestTreeStoreRefusesLogFile(t *testing.T) {
	path := setupDB(t)
	before := fileSize(t, path)
	if _, err := OpenTree(path); !errors.Is(err, pager.ErrNotPageFile) {
		t.Fatalf("error = %v, want ErrNotPageFile", err)
	}
	if got := fileSize(t, path); got != before {
		t.Fatalf("log file went from %d to %d bytes", before, got)
	}
	if _, err := os.Stat(path + "-wal"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a write-ahead log was created next to it: %v", err)
	}
}

func TestTreeStoreConcurrent(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tree.db"))
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				key := fmt.Sprintf("g%d-%02d", g, i)
				if err := s.Set(key, "v"); err != nil {
					t.Error(err)
				}
				if v, err := s.Get(key); err != nil || v != "v" {
					t.Errorf("Get(%q) = %q, %v", key, v, err)
				}
			}
		}()
	}
	wg.Wait()
	if n, err := s.Count(); err != nil || n != 200 {
		t.Fatalf("Count = %d, %v; want 200", n, err)
	}
}

// crashCopy copies a database and its log while they are open, as a crash
// would leave them.
func crashCopy(t *testing.T, path string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), "crashed.db")
	for _, ext := range []string{"", "-wal"} {
		raw, err := os.ReadFile(path + ext)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to+ext, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return to
}
