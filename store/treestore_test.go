package store

import (
	"errors"
	"fmt"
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

// TestTreeStoreStopsAfterFailedWrite makes one write fail by closing the
// file underneath. After that, no change may be tried again.
func TestTreeStoreStopsAfterFailedWrite(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tree.db"))
	s.pg.Close()
	first := s.Set("k", "v")
	if first == nil {
		t.Fatal("Set on a closed file worked")
	}
	if err := s.Set("k", "v"); !errors.Is(err, s.failed) || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("second Set error = %v, want read-only", err)
	}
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
