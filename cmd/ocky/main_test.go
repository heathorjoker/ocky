package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/heathorjoker/ocky/store"
)

// script runs lines through a shell and returns everything it printed.
func script(t *testing.T, db *store.TreeStore, lines ...string) string {
	t.Helper()
	var out strings.Builder
	sh := &shell{db: db, out: &out}
	for _, line := range lines {
		out.WriteString(sh.prompt() + line + "\n")
		if sh.run(line) {
			break
		}
	}
	sh.end()
	return out.String()
}

func open(t *testing.T) *store.TreeStore {
	t.Helper()
	db, err := store.OpenTree(filepath.Join(t.TempDir(), "shell.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestShellTransaction(t *testing.T) {
	db := open(t)
	got := script(t, db,
		"set anna 100",
		"begin",
		"set anna 70",
		"set ben 80",
		"get anna",
		"rollback",
		"get anna",
		"get ben",
		"begin",
		"set anna 70",
		"set ben 80",
		"commit",
		"get ben",
		"commit",
	)
	want := `ocky> set anna 100
OK
ocky> begin
OK
ocky*> set anna 70
OK
ocky*> set ben 80
OK
ocky*> get anna
70
ocky*> rollback
OK
ocky> get anna
100
ocky> get ben
(nil)
ocky> begin
OK
ocky*> set anna 70
OK
ocky*> set ben 80
OK
ocky*> commit
OK
ocky> get ben
80
ocky> commit
error: no transaction is open; use begin first
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestShellExitRollsBack(t *testing.T) {
	db := open(t)
	got := script(t, db, "begin", "set anna 1", "begin", "exit")
	if !strings.Contains(got, "already open") || !strings.HasSuffix(got, "transaction rolled back: it was never committed\n") {
		t.Fatalf("got:\n%s", got)
	}
	if _, err := db.Get("anna"); err == nil {
		t.Fatal("anna was saved without commit")
	}
}
