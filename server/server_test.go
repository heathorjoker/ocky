package server

import (
	"bufio"
	"fmt"
	"math/rand"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/heathorjoker/ocky/store"
)

// start runs a server on a free port and returns its address.
func start(t *testing.T) (string, *store.TreeStore) {
	t.Helper()
	db, err := store.OpenTree(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := New(db)
	go s.Serve(ln)
	t.Cleanup(func() { s.Shutdown(); db.Close() })
	return ln.Addr().String(), db
}

// rawClient speaks the protocol by hand.
type rawClient struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
}

func dial(t *testing.T, addr string) *rawClient {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return &rawClient{t: t, conn: conn, r: bufio.NewReader(conn)}
}

// ask sends a line and returns the answer as compact text.
func (c *rawClient) ask(line string) string {
	c.t.Helper()
	if _, err := fmt.Fprintf(c.conn, "%s\n", line); err != nil {
		c.t.Fatal(err)
	}
	a, err := ReadAnswer(c.r)
	if err != nil {
		c.t.Fatal(err)
	}
	out := strings.Join(a.Lines, ",")
	if a.Err != "" {
		out += fmt.Sprintf(" !%d %s", a.ErrPos, a.Err)
	}
	if a.InTx {
		out += " *"
	}
	if a.Bye {
		out += " bye"
	}
	return out
}

func TestServer(t *testing.T) {
	addr, _ := start(t)
	c := dial(t, addr)
	for _, x := range []struct{ line, want string }{
		{"set name alice; get name", "OK,alice"},
		{"begin; set name bob", "OK,OK *"},
		{"get name", "bob *"},
		{"rollback; get name", "OK,alice"},
		{"set a hello world", ` !12 unexpected "world" after SET; use quotes for text with spaces, or ; between statements`},
		{"scan", "name = alice"},
		{"exit", " bye"},
	} {
		if got := c.ask(x.line); got != x.want {
			t.Errorf("%s\n got %q\nwant %q", x.line, got, x.want)
		}
	}
}

// TestTwoClients: each client has its own session and transaction.
func TestTwoClients(t *testing.T) {
	addr, _ := start(t)
	anna, ben := dial(t, addr), dial(t, addr)
	anna.ask("set balance 100")
	anna.ask("begin; set balance 70")
	if got := ben.ask("get balance"); got != "100" {
		t.Fatalf("ben sees %q during anna's transaction, want 100", got)
	}
	anna.ask("commit")
	if got := ben.ask("get balance"); got != "70" {
		t.Fatalf("ben sees %q after anna's commit, want 70", got)
	}
}

// TestDisconnectRollsBack: a client vanishes with an open transaction. Its
// changes are thrown away, and other writers are not blocked.
func TestDisconnectRollsBack(t *testing.T) {
	addr, db := start(t)
	gone := dial(t, addr)
	gone.ask("begin; set ghost 1")
	gone.conn.Close()

	other := dial(t, addr)
	done := make(chan string)
	go func() { done <- other.ask("set alive 1") }()
	select {
	case got := <-done:
		if got != "OK" {
			t.Fatalf("set after disconnect: %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a writer is still blocked by the vanished client")
	}
	if _, err := db.Get("ghost"); err == nil {
		t.Fatal("the vanished client's change was committed")
	}
}

func TestNonsense(t *testing.T) {
	addr, _ := start(t)
	c := dial(t, addr)
	if got := c.ask("hello there"); !strings.Contains(got, `unknown command "hello"`) {
		t.Fatalf("got %q", got)
	}
	if got := c.ask(""); got != "" {
		t.Fatalf("empty line: %q", got)
	}
}

func TestClient(t *testing.T) {
	addr, _ := start(t)
	c, err := Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a, err := c.Ask("set 'my key' 'two words'; scan")
	if err != nil || strings.Join(a.Lines, ",") != "OK,my key = two words" {
		t.Fatalf("answer %+v, %v", a, err)
	}
	if _, err := c.Ask("get a\nset b 1"); err == nil {
		t.Fatal("a request with a line break was sent")
	}
}

// TestManyClients runs 20 clients at once: 15 move money between accounts in
// transactions, 5 keep adding up all accounts. The total must never change.
func TestManyClients(t *testing.T) {
	addr, db := start(t)
	const accounts, start = 10, 1000
	setup := dial(t, addr)
	for a := range accounts {
		setup.ask(fmt.Sprintf("set acct%d %d", a, start))
	}
	var wg sync.WaitGroup
	errs := make(chan error, 100)
	for w := range 15 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := Dial(addr)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			rng := rand.New(rand.NewSource(int64(w)))
			for range 20 {
				from, to := rng.Intn(accounts), rng.Intn(accounts)
				if from == to {
					continue
				}
				a, err := c.Ask(fmt.Sprintf("begin; get acct%d; get acct%d", from, to))
				if err != nil || a.Err != "" || len(a.Lines) != 3 {
					errs <- fmt.Errorf("begin: %+v %v", a, err)
					return
				}
				x, _ := strconv.Atoi(a.Lines[1])
				y, _ := strconv.Atoi(a.Lines[2])
				n := rng.Intn(50)
				a, err = c.Ask(fmt.Sprintf("set acct%d %d; set acct%d %d; commit", from, x-n, to, y+n))
				if err != nil || a.Err != "" {
					errs <- fmt.Errorf("transfer: %+v %v", a, err)
					return
				}
			}
		}()
	}
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := Dial(addr)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			for range 30 {
				a, err := c.Ask("scan from acct to acct~")
				if err != nil || len(a.Lines) != accounts {
					errs <- fmt.Errorf("scan: %+v %v", a, err)
					return
				}
				total := 0
				for _, line := range a.Lines {
					_, v, _ := strings.Cut(line, " = ")
					n, _ := strconv.Atoi(v)
					total += n
				}
				if total != accounts*start {
					errs <- fmt.Errorf("a reader saw a total of %d", total)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	total := 0
	db.Scan("acct", "acct~", func(_, v string) bool {
		n, _ := strconv.Atoi(v)
		total += n
		return true
	})
	if total != accounts*start {
		t.Fatalf("final total %d", total)
	}
}

// TestShutdown stops the server while one client has a transaction open and
// another is waiting to write. Both connections end; nothing half-done stays.
func TestShutdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stop.db")
	db, err := store.OpenTree(path)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := New(db)
	served := make(chan error)
	go func() { served <- s.Serve(ln) }()

	open := dial(t, ln.Addr().String())
	open.ask("set kept 1; begin; set lost 1")
	waiting := dial(t, ln.Addr().String())
	fmt.Fprintf(waiting.conn, "set also-lost 1\n") // waits for the writer lock

	time.Sleep(100 * time.Millisecond)
	s.Shutdown()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if _, err := net.Dial("tcp", ln.Addr().String()); err == nil {
		t.Fatal("the server still accepts connections")
	}
	if _, err := ReadAnswer(open.r); err == nil {
		t.Fatal("the connection with the open transaction is still there")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.OpenTree(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Repair().Needed() {
		t.Fatalf("the database was not closed cleanly: %+v", db.Repair())
	}
	if _, err := db.Get("kept"); err != nil {
		t.Fatal("a committed change is gone")
	}
	if _, err := db.Get("lost"); err == nil {
		t.Fatal("an uncommitted change was saved")
	}
}
