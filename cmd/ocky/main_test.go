package main

import (
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heathorjoker/ocky/query"
	"github.com/heathorjoker/ocky/server"
	"github.com/heathorjoker/ocky/store"
)

// script runs lines through a shell and returns everything it printed, as a
// terminal would show it.
func script(t *testing.T, db *store.TreeStore, lines ...string) string {
	t.Helper()
	var out strings.Builder
	sess := query.NewSession(db)
	sh := &shell{db: local{sess}, out: &out}
	for _, line := range lines {
		out.WriteString(sh.prompt() + line + "\n")
		if quit, err := sh.run(line); err != nil || quit {
			break
		}
	}
	if sess.Close() {
		out.WriteString("transaction rolled back: it was never committed\n")
	}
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

func TestShell(t *testing.T) {
	db := open(t)
	got := script(t, db,
		"set anna 100",
		"BEGIN; set anna 70; set ben 80; get anna",
		"rollback",
		"get anna; get ben",
		"set greeting hello world",
		"set greeting 'hello world'; scan",
		"keys from b limit 1",
		"commit",
		"sett x 1",
	)
	want := `ocky> set anna 100
OK
ocky> BEGIN; set anna 70; set ben 80; get anna
OK
OK
OK
70
ocky*> rollback
OK
ocky> get anna; get ben
100
(nil)
ocky> set greeting hello world
                         ^ unexpected "world" after SET; use quotes for text with spaces, or ; between statements
ocky> set greeting 'hello world'; scan
OK
anna = 100
greeting = hello world
ocky> keys from b limit 1
greeting
ocky> commit
error: no transaction is open; use BEGIN first
ocky> sett x 1
      ^ unknown command "sett"; type HELP
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestShellRemote runs the same kind of shell against a server.
func TestShellRemote(t *testing.T) {
	db := open(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go server.New(db).Serve(ln)
	c, err := server.Dial(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var out strings.Builder
	sh := &shell{db: c, out: &out}
	for _, line := range []string{"begin; set a 'x y'", "get a", "commit; set b", "exit"} {
		out.WriteString(sh.prompt() + line + "\n")
		if quit, err := sh.run(line); err != nil || quit {
			break
		}
	}
	want := `ocky> begin; set a 'x y'
OK
OK
ocky*> get a
x y
ocky*> commit; set b
                    ^ expected a value after the key; use quotes for text with spaces, found end of input
ocky*> exit
`
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestShellExitRollsBack(t *testing.T) {
	db := open(t)
	got := script(t, db, "begin; set anna 1", "begin", "exit")
	if !strings.Contains(got, "already open") || !strings.HasSuffix(got, "transaction rolled back: it was never committed\n") {
		t.Fatalf("got:\n%s", got)
	}
	if _, err := db.Get("anna"); err == nil {
		t.Fatal("anna was saved without commit")
	}
}
