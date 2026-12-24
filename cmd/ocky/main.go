// Command ocky starts an interactive shell for the ocky database.
//
// Usage:
//
//	ocky [-db path]               open (or create) the database file, default
//	                              ocky-tree.db, and its write-ahead log next to
//	                              it (ocky-tree.db-wal), and start a shell
//	ocky [-db path] -serve :7070  let clients use the database over TCP instead
//	ocky -connect host:7070       a shell on a database served elsewhere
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
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/heathorjoker/ocky/pager"
	"github.com/heathorjoker/ocky/query"
	"github.com/heathorjoker/ocky/server"
	"github.com/heathorjoker/ocky/store"
)

func main() {
	path := flag.String("db", "ocky-tree.db", "path to the database file")
	serve := flag.String("serve", "", "serve the database over TCP at this address, such as :7070")
	connect := flag.String("connect", "", "connect to an ocky server at this address, such as localhost:7070")
	flag.Parse()

	if *connect != "" {
		c, err := server.Dial(*connect)
		if err != nil {
			fail(err)
		}
		defer c.Close()
		runShell(c, *connect)
		return
	}

	db := openDB(*path)
	defer db.Close()
	if *serve != "" {
		serveDB(db, *serve)
		return
	}
	sess := query.NewSession(db)
	defer func() {
		if sess.Close() {
			fmt.Println("transaction rolled back: it was never committed")
		}
	}()
	runShell(local{sess}, *path)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "ocky:", err)
	os.Exit(1)
}

// openDB opens the database and reports a repair after a crash.
func openDB(path string) *store.TreeStore {
	db, err := store.OpenTree(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ocky:", err)
		if errors.Is(err, pager.ErrNotPageFile) {
			fmt.Fprintln(os.Stderr, "ocky: files made before brick 5 are logs and cannot be opened any more; the file was not changed")
		}
		os.Exit(1)
	}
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
	return db
}

// serveDB lets clients use db over TCP until the program is stopped.
func serveDB(db *store.TreeStore, addr string) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fail(err)
	}
	s := server.New(db)
	s.Log = log.New(os.Stderr, "ocky: ", log.LstdFlags)
	s.Log.Printf("serving on %s; Ctrl-C stops", ln.Addr())

	// Ctrl-C or a kill: stop cleanly instead of dying in the middle.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		s.Log.Printf("stopping: closing connections, rolling back open transactions")
		s.Shutdown()
	}()
	if err := s.Serve(ln); err != nil {
		fail(err)
	}
	s.Shutdown() // waits for the connections, if Serve ended by itself
	s.Log.Printf("stopped; the database is closed with a checkpoint")
}

// asker answers one line of the query language: a local session, or a
// server over the network.
type asker interface {
	Ask(line string) (server.Answer, error)
}

// local runs lines in this program.
type local struct{ sess *query.Session }

func (l local) Ask(line string) (server.Answer, error) {
	results, err := l.sess.Run(line)
	return server.AnswerFor(results, err, l.sess.InTx()), nil
}

func runShell(db asker, name string) {
	sh := &shell{db: db, out: os.Stdout}
	in := bufio.NewScanner(os.Stdin)
	fmt.Printf("ocky — %s — type HELP for the language\n", name)
	for {
		fmt.Print(sh.prompt())
		if !in.Scan() {
			fmt.Println()
			return // EOF (Ctrl-D)
		}
		quit, err := sh.run(in.Text())
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			fail(errors.New("the server closed the connection; an open transaction was rolled back"))
		}
		if err != nil {
			fail(err)
		}
		if quit {
			return
		}
	}
}

// shell reads lines of the query language and prints the answers.
type shell struct {
	db   asker
	out  io.Writer
	inTx bool // after the last answer
}

func (sh *shell) prompt() string {
	if sh.inTx {
		return "ocky*> " // the * says: a transaction is open
	}
	return "ocky> "
}

func (sh *shell) say(format string, args ...any) { fmt.Fprintf(sh.out, format+"\n", args...) }

// run executes one line and reports whether the shell should exit. An error
// means the database could not be asked at all, such as a lost connection.
func (sh *shell) run(line string) (bool, error) {
	prompt := sh.prompt()
	a, err := sh.db.Ask(line)
	if err != nil {
		return true, err
	}
	sh.inTx = a.InTx
	for _, text := range a.Lines {
		sh.say("%s", text)
	}
	switch {
	case a.Err != "" && a.ErrPos >= 0 && a.ErrPos <= len(line):
		// Point at the mistake: ^ under its column.
		column := utf8.RuneCountInString(line[:a.ErrPos])
		sh.say("%s^ %s", strings.Repeat(" ", len(prompt)+column), a.Err)
	case a.Err != "":
		sh.say("error: %s", a.Err)
	}
	return a.Bye, nil
}
