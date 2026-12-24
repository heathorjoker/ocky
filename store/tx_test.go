package store

import (
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/heathorjoker/ocky/btree"
)

func begin(t *testing.T, s *TreeStore) *Tx {
	t.Helper()
	tx, err := s.Begin()
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func txSet(t *testing.T, tx *Tx, key, value string) {
	t.Helper()
	if err := tx.Set(key, value); err != nil {
		t.Fatal(err)
	}
}

func TestTxCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tx.db")
	s := openTree(t, path)
	if err := s.Set("anna", "100"); err != nil {
		t.Fatal(err)
	}
	tx := begin(t, s)
	txSet(t, tx, "anna", "70")
	txSet(t, tx, "ben", "80")
	if v, err := tx.Get("anna"); err != nil || v != "70" {
		t.Fatalf("inside: anna = %q, %v; want its own change", v, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); !errors.Is(err, ErrTxDone) {
		t.Fatalf("second commit: %v, want ErrTxDone", err)
	}
	s.Close()
	s = openTree(t, path)
	wantValue(t, s, "anna", "70")
	wantValue(t, s, "ben", "80")
}

func TestTxRollback(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tx.db"))
	if err := s.Set("anna", "100"); err != nil {
		t.Fatal(err)
	}
	tx := begin(t, s)
	// Enough records to split pages: a rollback must undo that too.
	for n := range 200 {
		txSet(t, tx, fmt.Sprint("key", n), strings.Repeat("v", 100))
	}
	if err := tx.Delete("anna"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	wantValue(t, s, "anna", "100")
	if n, err := s.Count(); err != nil || n != 1 {
		t.Fatalf("Count = %d, %v; want 1", n, err)
	}
	if err := tx.Set("x", "y"); !errors.Is(err, ErrTxDone) {
		t.Fatalf("Set after Rollback: %v, want ErrTxDone", err)
	}
}

// TestTxErrors: "not found" and "too large" change nothing, so the
// transaction goes on.
func TestTxErrors(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tx.db"))
	tx := begin(t, s)
	txSet(t, tx, "a", "1")
	if err := tx.Delete("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
	if err := tx.Set("big", strings.Repeat("v", 5000)); !errors.Is(err, btree.ErrRecordTooLarge) {
		t.Fatalf("error = %v, want ErrRecordTooLarge", err)
	}
	txSet(t, tx, "b", "2")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wantValue(t, s, "a", "1")
	wantValue(t, s, "b", "2")
}

// TestTxCrash copies the files in the middle of a transaction, as a crash
// would leave them, and right after its commit.
func TestTxCrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tx.db")
	s := openTree(t, path)
	if err := s.Set("anna", "100"); err != nil {
		t.Fatal(err)
	}
	tx := begin(t, s)
	for n := range 300 {
		txSet(t, tx, fmt.Sprint("key", n), strings.Repeat("v", 200))
	}
	txSet(t, tx, "anna", "70")
	middle := crashCopy(t, path)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	after := crashCopy(t, path)

	m := openTree(t, middle)
	wantValue(t, m, "anna", "100")
	if n, _ := m.Count(); n != 1 {
		t.Fatalf("crash in the middle: %d keys, want 1", n)
	}
	a := openTree(t, after)
	wantValue(t, a, "anna", "70")
	if n, _ := a.Count(); n != 301 {
		t.Fatalf("crash after commit: %d keys, want 301", n)
	}
}

// TestTxReadersDontWait reads while a transaction is open: the reader sees the
// old value at once. A second writer has to wait for the commit.
func TestTxReadersDontWait(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tx.db"))
	if err := s.Set("anna", "100"); err != nil {
		t.Fatal(err)
	}
	tx := begin(t, s)
	txSet(t, tx, "anna", "70")

	got := make(chan string)
	go func() {
		v, _ := s.Get("anna")
		got <- v
	}()
	select {
	case v := <-got:
		if v != "100" {
			t.Fatalf("reader saw %q during the transaction, want 100", v)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the reader waited for the transaction")
	}

	written := make(chan error)
	go func() { written <- s.Set("ben", "1") }()
	select {
	case <-written:
		t.Fatal("a second writer did not wait")
	case <-time.After(100 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	wantValue(t, s, "anna", "70")
}

// TestTxTransfers moves money between ten accounts in many transactions while
// readers add up all accounts. The total must never change: a reader never
// sees half a transfer.
func TestTxTransfers(t *testing.T) {
	s := openTree(t, filepath.Join(t.TempDir(), "tx.db"))
	const accounts, start = 10, 100
	for a := range accounts {
		if err := s.Set(fmt.Sprint("acct", a), fmt.Sprint(start)); err != nil {
			t.Fatal(err)
		}
	}
	stop := make(chan struct{})
	var readers sync.WaitGroup
	sums := make(chan int, 100000)
	for range 3 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				sum := 0
				err := s.Scan("acct", "acct~", func(_, v string) bool {
					n, _ := strconv.Atoi(v)
					sum += n
					return true
				})
				if err != nil {
					t.Error(err)
					return
				}
				sums <- sum
			}
		}()
	}
	rng := rand.New(rand.NewSource(3))
	for range 150 {
		from, to := fmt.Sprint("acct", rng.Intn(accounts)), fmt.Sprint("acct", rng.Intn(accounts))
		tx := begin(t, s)
		a, _ := tx.Get(from)
		b, _ := tx.Get(to)
		na, _ := strconv.Atoi(a)
		nb, _ := strconv.Atoi(b)
		amount := rng.Intn(10)
		txSet(t, tx, from, fmt.Sprint(na-amount))
		if from != to {
			txSet(t, tx, to, fmt.Sprint(nb+amount))
		} else {
			txSet(t, tx, to, fmt.Sprint(na))
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	readers.Wait()
	close(sums)
	n := 0
	for sum := range sums {
		n++
		if sum != accounts*start {
			t.Fatalf("a reader saw a total of %d, want %d", sum, accounts*start)
		}
	}
	if n < 10 {
		t.Fatalf("only %d sums read", n)
	}
}
