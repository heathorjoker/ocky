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
//	help                show commands
//	exit                quit
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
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

	in := bufio.NewScanner(os.Stdin)

	fmt.Printf("ocky — %s — type 'help' for commands\n", *path)
	for {
		fmt.Print("ocky> ")
		if !in.Scan() {
			fmt.Println()
			return // EOF (Ctrl-D)
		}
		if quit := run(db, in.Text()); quit {
			return
		}
	}
}

// run executes one line of input and reports whether the shell should exit.
func run(db *store.TreeStore, line string) bool {
	// SplitN with 3 keeps everything after the key together,
	// so `set greeting hello world` stores "hello world".
	parts := strings.SplitN(strings.TrimSpace(line), " ", 3)
	cmd := strings.ToLower(parts[0])

	switch cmd {
	case "":
		// empty line, do nothing
	case "set":
		if len(parts) < 3 {
			fmt.Println("usage: set <key> <value>")
			return false
		}
		if err := db.Set(parts[1], parts[2]); err != nil {
			fmt.Println("error:", err)
			return false
		}
		fmt.Println("OK")
	case "get":
		if len(parts) != 2 {
			fmt.Println("usage: get <key>")
			return false
		}
		v, err := db.Get(parts[1])
		if errors.Is(err, store.ErrNotFound) {
			fmt.Println("(nil)")
			return false
		}
		if err != nil {
			fmt.Println("error:", err)
			return false
		}
		fmt.Println(v)
	case "del":
		if len(parts) != 2 {
			fmt.Println("usage: del <key>")
			return false
		}
		if err := db.Delete(parts[1]); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				fmt.Println("(nil)")
			} else {
				fmt.Println("error:", err)
			}
			return false
		}
		fmt.Println("OK")
	case "count":
		n, err := db.Count()
		if err != nil {
			fmt.Println("error:", err)
			return false
		}
		fmt.Println(n)
	case "keys":
		from, to := "", ""
		if len(parts) > 1 {
			from = parts[1]
		}
		if len(parts) > 2 {
			to = parts[2]
		}
		found := false
		err := db.Scan(from, to, func(key, _ string) bool {
			fmt.Println(key)
			found = true
			return true
		})
		if err != nil {
			fmt.Println("error:", err)
		} else if !found {
			fmt.Println("(empty)")
		}
	case "stats":
		s := db.PoolStats()
		fmt.Printf("buffer pool: %d of %d pages in use (%d KB)\n", s.Pages, s.Size, s.Pages*pager.PageSize/1024)
		fmt.Printf("reads: %d from RAM, %d from disk (%.1f%% from RAM)\n", s.Hits, s.Misses, 100*s.HitRate())
		fmt.Printf("pages that left to make room: %d\n", s.Evictions)
	case "help":
		fmt.Println(helpText)
	case "exit", "quit":
		return true
	default:
		fmt.Printf("unknown command %q — type 'help'\n", cmd)
	}
	return false
}
