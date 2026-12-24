package query

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heathorjoker/ocky/store"
)

func newSession(t *testing.T) (*Session, *store.TreeStore) {
	t.Helper()
	db, err := store.OpenTree(filepath.Join(t.TempDir(), "q.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewSession(db), db
}

// run returns the text of all results, one line each, with "|" between
// statements.
func run(t *testing.T, s *Session, text string) string {
	t.Helper()
	results, err := s.Run(text)
	if err != nil {
		t.Fatalf("Run(%q): %v", text, err)
	}
	var parts []string
	for _, r := range results {
		parts = append(parts, strings.Join(r.Text(), ","))
	}
	return strings.Join(parts, " | ")
}

func TestSession(t *testing.T) {
	s, _ := newSession(t)
	for _, c := range []struct{ text, want string }{
		{"set bob paris; set alice oslo; set 'kate m' 'lima, peru'", "OK | OK | OK"},
		{"get 'kate m'; get nobody", "lima, peru | (nil)"},
		{"keys", "alice,bob,kate m"},
		{"scan from b limit 1", "bob = paris"},
		{"keys from c to z", "kate m"},
		{"keys from x", "(empty)"},
		{"count; count to c", "3 | 2"},
		{"del bob; del bob; count", "OK | (nil) | 2"},
		{"begin; set alice rome; get alice; count", "OK | OK | rome | 2"},
		{"rollback; get alice", "OK | oslo"},
		{"BEGIN; SET a 1; SET b 2; COMMIT; COUNT", "OK | OK | OK | OK | 4"},
		{"exit; set never x", ""},
	} {
		if got := run(t, s, c.text); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.text, got, c.want)
		}
	}
	if _, err := s.Run("get never"); err != nil {
		t.Fatal(err)
	}
}

func TestSessionErrors(t *testing.T) {
	s, db := newSession(t)
	if _, err := s.Run("commit"); !errors.Is(err, ErrNoTx) {
		t.Fatalf("commit: %v", err)
	}
	// A mistake in the text: nothing runs, not even the first statement.
	if _, err := s.Run("set a 1; set b"); err == nil {
		t.Fatal("no error")
	}
	if _, err := db.Get("a"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("the first statement ran although the text had a mistake")
	}
	// An error while running: results up to there.
	results, err := s.Run("begin; set a 1; begin")
	if !errors.Is(err, ErrTxOpen) || len(results) != 2 {
		t.Fatalf("%d results, %v", len(results), err)
	}
	if !s.InTx() || !s.Close() || s.InTx() {
		t.Fatal("Close did not end the open transaction")
	}
	if _, err := db.Get("a"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("a rolled back change is visible")
	}
}
