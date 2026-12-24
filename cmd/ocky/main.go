// Command ocky starts an interactive shell for the ocky database.
//
// Usage:
//
//	ocky [-db path]     open (or create) the database file, default ocky-tree.db,
//	                    and its write-ahead log next to it (ocky-tree.db-wal)
//
// The query language (brick 9):
//
//	SET key value                  store a value; quote text with spaces
//	GET key                        print a value
//	DEL key                        delete a key
//	KEYS [FROM a] [TO b] [LIMIT n] list keys in order, from a included, to b not
//	SCAN [FROM a] [TO b] [LIMIT n] the same, with values
//	COUNT [FROM a] [TO b]          count keys
//	BEGIN, COMMIT, ROLLBACK        transactions
//	STATS                          what the buffer pool did
//	HELP, EXIT
//
// Keywords may be lower case. Several statements go on one line, separated
// by semicolons. See package query.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/heathorjoker/ocky/pager"
	"github.com/heathorjoker/ocky/query"
	"github.com/heathorjoker/ocky/store"
)

func main() {
	path := flag.String("db", "ocky-tree.db", "path to the database file")
	flag.Parse()

	db, err := store.OpenTree(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ocky:", err)
		if errors.Is(err, pager.ErrNotPageFile) {
			fmt.Fprintln(os.Stderr, "ocky: files made before brick 5 are logs and cannot be opened any more; the file was not changed")
		}
		os.Exit(1)
	}
	defer db.Close()

	if r := db.Repair(); r.Needed() {
		fmt.Fprintf(os.Stderr, "ocky: was not closed properly; repaired the database from its log (%d changes copied", r.Changes)
		if r.DroppedBytes > 0 {
			fmt.Fprintf(os.Stderr, ", an unfinished change of %d bytes dropped; it never got its OK", r.DroppedBytes)
		}
		if r.HeaderRepaired {
			fmt.Fprint(os.Stderr, ", damaged page 0 restored")
		}
		fmt.Fprintln(os.Stderr, ")")
		if r.CheckpointErr != nil {
			fmt.Fprintln(os.Stderr, "ocky: warning: could not copy the log into the database file yet:", r.CheckpointErr)
		}
	}

	sh := &shell{sess: query.NewSession(db), out: os.Stdout}
	defer sh.end()
	in := bufio.NewScanner(os.Stdin)

	fmt.Printf("ocky — %s — type HELP for the language\n", *path)
	for {
		fmt.Print(sh.prompt())
		if !in.Scan() {
			fmt.Println()
			return // EOF (Ctrl-D)
		}
		if quit := sh.run(in.Text()); quit {
			return
		}
	}
}

// shell reads lines of the query language and prints what they give back.
type shell struct {
	sess *query.Session
	out  io.Writer
}

func (sh *shell) prompt() string {
	if sh.sess.InTx() {
		return "ocky*> " // the * says: a transaction is open
	}
	return "ocky> "
}

func (sh *shell) say(format string, args ...any) { fmt.Fprintf(sh.out, format+"\n", args...) }

// end rolls back a transaction that is still open when the shell stops.
func (sh *shell) end() {
	if sh.sess.Close() {
		sh.say("transaction rolled back: it was never committed")
	}
}

// run executes one line and reports whether the shell should exit.
func (sh *shell) run(line string) bool {
	results, err := sh.sess.Run(line)
	for _, r := range results {
		if r.Kind == query.Quit {
			return true
		}
		for _, text := range r.Text() {
			sh.say("%s", text)
		}
	}
	var mistake *query.Error
	switch {
	case errors.As(err, &mistake):
		// Point at the mistake: the line again, and ^ under the column.
		prompt := sh.prompt()
		column := utf8.RuneCountInString(line[:mistake.Pos])
		sh.say("%s^ %s", strings.Repeat(" ", len(prompt)+column), mistake.Msg)
	case err != nil:
		sh.say("error: %v", err)
	}
	return false
}
