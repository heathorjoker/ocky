// Command ocky starts an interactive shell for the ocky database.
//
// Usage:
//
//	ocky [-db path]     open (or create) the database file, default ocky-tree.db,
//	                    and its write-ahead log next to it (ocky-tree.db-wal)
//
// Commands:
//
//	set <key> <value>   store a value (value may contain spaces)
//	get <key>           print a value
//	del <key>           delete a key
//	count               number of keys stored
//	keys [from [to]]    list keys in order, from included, to not
//	stats               what the buffer pool did
//	begin               start a transaction
//	commit              make its changes count, all together
//	rollback            throw its changes away
//	help                show commands
//	exit                quit
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/heathorjoker/ocky/pager"
	"github.com/heathorjoker/ocky/store"
)

const helpText = `commands:
  set <key> <value>   store a value
  get <key>           print a value
  del <key>           delete a key
  count               number of keys stored
  keys                list all keys, sorted
  keys <from>         list the keys from <from> on
  keys <from> <to>    the same, but stop before <to>
  stats               what the buffer pool did
  begin               start a transaction: the next changes count together
  commit              make all changes of the transaction count
  rollback            throw all changes of the transaction away
  help                show this help
  exit                quit`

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

	sh := &shell{db: db, out: os.Stdout}
	defer sh.end()
	in := bufio.NewScanner(os.Stdin)

	fmt.Printf("ocky — %s — type 'help' for commands\n", *path)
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

// shell runs commands against the database, inside a transaction if one was
// begun.
type shell struct {
	db  *store.TreeStore
	tx  *store.Tx // nil outside a transaction
	out io.Writer
}

func (sh *shell) prompt() string {
	if sh.tx != nil {
		return "ocky*> " // the * says: a transaction is open
	}
	return "ocky> "
}

func (sh *shell) say(format string, args ...any) { fmt.Fprintf(sh.out, format+"\n", args...) }

// end rolls back a transaction that is still open when the shell stops.
func (sh *shell) end() {
	if sh.tx != nil {
		sh.tx.Rollback()
		sh.tx = nil
		sh.say("transaction rolled back: it was never committed")
	}
}

// write runs one change: inside the open transaction, or as a transaction of
// its own.
func (sh *shell) write(change func(*store.Tx) error) error {
	if sh.tx != nil {
		return change(sh.tx)
	}
	tx, err := sh.db.Begin()
	if err != nil {
		return err
	}
	if err := change(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (sh *shell) get(key string) (string, error) {
	if sh.tx != nil {
		return sh.tx.Get(key)
	}
	return sh.db.Get(key)
}

func (sh *shell) scan(from, to string, fn func(key, value string) bool) error {
	if sh.tx != nil {
		return sh.tx.Scan(from, to, fn)
	}
	return sh.db.Scan(from, to, fn)
}

// run executes one line of input and reports whether the shell should exit.
func (sh *shell) run(line string) bool {
	// SplitN with 3 keeps everything after the key together,
	// so `set greeting hello world` stores "hello world".
	parts := strings.SplitN(strings.TrimSpace(line), " ", 3)
	cmd := strings.ToLower(parts[0])

	switch cmd {
	case "":
		// empty line, do nothing
	case "set":
		if len(parts) < 3 {
			sh.say("usage: set <key> <value>")
			return false
		}
		sh.result(sh.write(func(tx *store.Tx) error { return tx.Set(parts[1], parts[2]) }))
	case "get":
		if len(parts) != 2 {
			sh.say("usage: get <key>")
			return false
		}
		v, err := sh.get(parts[1])
		if err == nil {
			sh.say("%s", v)
		} else {
			sh.result(err)
		}
	case "del":
		if len(parts) != 2 {
			sh.say("usage: del <key>")
			return false
		}
		sh.result(sh.write(func(tx *store.Tx) error { return tx.Delete(parts[1]) }))
	case "count":
		n := 0
		err := sh.scan("", "", func(_, _ string) bool { n++; return true })
		if err == nil {
			sh.say("%d", n)
		} else {
			sh.result(err)
		}
	case "keys":
		from, to := "", ""
		if len(parts) > 1 {
			from = parts[1]
		}
		if len(parts) > 2 {
			to = parts[2]
		}
		found := false
		err := sh.scan(from, to, func(key, _ string) bool {
			sh.say("%s", key)
			found = true
			return true
		})
		if err != nil {
			sh.result(err)
		} else if !found {
			sh.say("(empty)")
		}
	case "begin":
		if sh.tx != nil {
			sh.say("error: a transaction is already open; commit or rollback first")
			return false
		}
		tx, err := sh.db.Begin()
		if err != nil {
			sh.result(err)
			return false
		}
		sh.tx = tx
		sh.say("OK")
	case "commit", "rollback":
		if sh.tx == nil {
			sh.say("error: no transaction is open; use begin first")
			return false
		}
		tx := sh.tx
		sh.tx = nil
		if cmd == "commit" {
			sh.result(tx.Commit())
		} else {
			sh.result(tx.Rollback())
		}
	case "stats":
		s := sh.db.PoolStats()
		sh.say("buffer pool: %d of %d pages in use (%d KB)", s.Pages, s.Size, s.Pages*pager.PageSize/1024)
		sh.say("reads: %d from RAM, %d from disk (%.1f%% from RAM)", s.Hits, s.Misses, 100*s.HitRate())
		sh.say("pages that left to make room: %d", s.Evictions)
	case "help":
		sh.say(helpText)
	case "exit", "quit":
		return true
	default:
		sh.say("unknown command %q — type 'help'", cmd)
	}
	return false
}

// result prints OK, (nil) for a missing key, or the error.
func (sh *shell) result(err error) {
	switch {
	case err == nil:
		sh.say("OK")
	case errors.Is(err, store.ErrNotFound):
		sh.say("(nil)")
	default:
		sh.say("error: %v", err)
	}
}
