package wal

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/pager"
)

var _ btree.Pages = (*Basket)(nil)

// newDB returns a tree on a basket on a real database file.
func newDB(t *testing.T) (path string, pg *pager.Pager, b *Basket, tree *btree.Tree) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "basket.db")
	pg, err := pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.Close() })
	b = NewBasket(pg)
	if tree, err = btree.Open(b); err != nil {
		t.Fatal(err)
	}
	return path, pg, b, tree
}

// handOver writes the basket straight to the file, without a log. Only good
// enough for tests.
func handOver(t *testing.T, b *Basket, pg *pager.Pager) {
	t.Helper()
	for pg.NumPages() < b.NumPages() {
		if _, err := pg.Allocate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range b.Changed() {
		data, err := b.ReadPage(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := pg.WritePage(id, data); err != nil {
			t.Fatal(err)
		}
	}
	if b.RootChanged() {
		if err := pg.SetRoot(b.Root()); err != nil {
			t.Fatal(err)
		}
	}
	b.Discard()
}

func put(t *testing.T, tree *btree.Tree, key, value string) {
	t.Helper()
	if err := tree.Put([]byte(key), []byte(value)); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func records(t *testing.T, tree *btree.Tree) map[string]string {
	t.Helper()
	all := map[string]string{}
	err := tree.Scan(nil, nil, func(k, v []byte) bool {
		all[string(k)] = string(v)
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// TestBasketHoldsWholeSplit follows one Put that splits the root: every page
// it changes is in the basket, and the file does not change at all.
func TestBasketHoldsWholeSplit(t *testing.T) {
	path, pg, b, tree := newDB(t)
	value := string(make([]byte, 1000)) // four of these fill a page
	for n := range 4 {
		put(t, tree, fmt.Sprint("key", n), value)
	}
	handOver(t, b, pg)
	before := read(t, path)

	put(t, tree, "key3", value) // fits: an update
	if got := b.Changed(); !slices.Equal(got, []pager.PageID{1}) || b.RootChanged() {
		t.Fatalf("update changed pages %v, root %v; want [1], false", got, b.RootChanged())
	}
	b.Discard()

	put(t, tree, "key4", value)
	got := slices.Clone(b.Changed())
	slices.Sort(got)
	if !slices.Equal(got, []pager.PageID{1, 2, 3}) || !b.RootChanged() || b.Root() != 3 || b.NumPages() != 4 {
		t.Fatalf("split changed pages %v, root %d, %d pages; want [1 2 3], 3, 4", got, b.Root(), b.NumPages())
	}
	if v, err := tree.Get([]byte("key4")); err != nil || string(v) != value {
		t.Fatalf("the change does not see its own record: %v", err)
	}
	if !bytes.Equal(read(t, path), before) {
		t.Fatal("the database file changed")
	}
}

// TestBasketDiscard throws every other change away and compares with a map.
// The tree must go on as if that change never happened, also when it split or
// merged pages or moved the root.
func TestBasketDiscard(t *testing.T) {
	path, pg, b, tree := newDB(t)
	handOver(t, b, pg)
	rng := rand.New(rand.NewSource(7))
	want := map[string]string{}
	rootMoves := 0
	for n := range 3000 {
		key := fmt.Sprintf("key%03d", rng.Intn(300))
		value := fmt.Sprintf("%0*d", 1+rng.Intn(900), n)
		_, exists := want[key]
		remove := exists && rng.Intn(10) < 1+n/400 // more and more deletes
		if remove {
			if err := tree.Delete([]byte(key)); err != nil {
				t.Fatal(err)
			}
		} else {
			put(t, tree, key, value)
		}
		if n%2 == 1 {
			if b.RootChanged() {
				rootMoves++
			}
			before := read(t, path)
			b.Discard()
			if !bytes.Equal(read(t, path), before) {
				t.Fatal("Discard changed the file")
			}
		} else {
			handOver(t, b, pg)
			if remove {
				delete(want, key)
			} else {
				want[key] = value
			}
		}
		if n%50 < 2 {
			if got := records(t, tree); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("after %d changes: %d records, want %d", n+1, len(got), len(want))
			}
		}
	}
	if rootMoves == 0 {
		t.Fatal("no discarded change moved the root; the test should cover that")
	}

	// What was handed over is a complete tree in the file.
	direct, err := btree.Open(pg)
	if err != nil {
		t.Fatal(err)
	}
	if got := records(t, direct); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("file holds %d records, want %d", len(got), len(want))
	}
}

func TestBasketCopies(t *testing.T) {
	_, _, b, _ := newDB(t)
	data := make([]byte, b.UsableSize())
	if err := b.WritePage(1, data); err != nil {
		t.Fatal(err)
	}
	data[0] = 'x' // the caller goes on using its buffer
	got, err := b.ReadPage(1)
	if err != nil || got[0] != 0 {
		t.Fatalf("the basket shares the caller's buffer (%v)", err)
	}
	got[0] = 'y'
	if again, _ := b.ReadPage(1); again[0] != 0 {
		t.Fatal("ReadPage hands out the basket's own buffer")
	}
}

func TestBasketRefuses(t *testing.T) {
	_, _, b, _ := newDB(t)
	page := make([]byte, b.UsableSize())
	for _, c := range []struct {
		name string
		err  error
		want error
	}{
		{"page 0", b.WritePage(0, page), pager.ErrHeaderPage},
		{"unknown page", b.WritePage(99, page), pager.ErrPageOutOfRange},
		{"short page", b.WritePage(1, page[:10]), pager.ErrBadPageSize},
		{"root 0", b.SetRoot(0), pager.ErrPageOutOfRange},
		{"unknown root", b.SetRoot(99), pager.ErrPageOutOfRange},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: error = %v, want %v", c.name, c.err, c.want)
		}
	}
	if _, err := b.ReadPage(99); !errors.Is(err, pager.ErrPageOutOfRange) {
		t.Errorf("read unknown page: error = %v", err)
	}
}
