// Command ocky starts an interactive shell for the ocky database.
//
// Usage:
//
//	ocky [-db path]     open (or create) the database file, default ocky.db
//
// Commands:
//
//	set <key> <value>   store a value (value may contain spaces)
//	get <key>           print a value
//	del <key>           delete a key
//	count               number of keys stored
//	keys                list all keys, sorted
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

	"github.com/heathorjoker/ocky/store"
)

const helpText = `commands:
  set <key> <value>   store a value
  get <key>           print a value
  del <key>           delete a key
  count               number of keys stored
  keys                list all keys, sorted
  help                show this help
  exit                quit`

func main() {
	path := flag.String("db", "ocky.db", "path to the database file")
	flag.Parse()

	db, err := store.Open(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ocky:", err)
		os.Exit(1)
	}
	defer db.Close()

	if r := db.Recovery(); r != nil {
		fmt.Fprintf(os.Stderr, "ocky: warning: recovered from a damaged end of file: %v. "+
			"Dropped %d bytes from byte %d onward (most likely an unfinished last write).\n",
			r.Reason, r.DroppedBytes, r.TruncatedAt)
	}

	in := bufio.NewScanner(os.Stdin)

	fmt.Printf("ocky — %s, %d keys loaded — type 'help' for commands\n", *path, db.Len())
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
func run(db *store.Store, line string) bool {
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
		fmt.Println(db.Len())
	case "keys":
		keys := db.Keys()
		if len(keys) == 0 {
			fmt.Println("(empty)")
		}
		for _, k := range keys {
			fmt.Println(k)
		}
	case "help":
		fmt.Println(helpText)
	case "exit", "quit":
		return true
	default:
		fmt.Printf("unknown command %q — type 'help'\n", cmd)
	}
	return false
}
