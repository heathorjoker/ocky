package btree

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heathorjoker/ocky/page"
	"github.com/heathorjoker/ocky/pager"
)

func newTree(t *testing.T) *Tree {
	t.Helper()
	pg, err := pager.Open(filepath.Join(t.TempDir(), "tree.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.Close() })
	tree, err := Create(pg)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func mustPut(t *testing.T, tree *Tree, key, value string) {
	t.Helper()
	if err := tree.Put([]byte(key), []byte(value)); err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
}

func wantGet(t *testing.T, tree *Tree, key, want string) {
	t.Helper()
	got, err := tree.Get([]byte(key))
	if err != nil || string(got) != want {
		t.Fatalf("Get(%q) = %q, %v; want %q", key, got, err, want)
	}
}

func TestPutGet(t *testing.T) {
	tree := newTree(t)
	mustPut(t, tree, "carol", "oslo")
	mustPut(t, tree, "alice", "rome")
	mustPut(t, tree, "bob", "paris")

	wantGet(t, tree, "alice", "rome")
	wantGet(t, tree, "bob", "paris")
	wantGet(t, tree, "carol", "oslo")
	if _, err := tree.Get([]byte("dave")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(dave) error = %v, want ErrNotFound", err)
	}
}

func TestPutReplaces(t *testing.T) {
	tree := newTree(t)
	mustPut(t, tree, "alice", "rome")
	mustPut(t, tree, "bob", "paris")
	for _, v := range []string{"a much longer value than before", "x", ""} {
		mustPut(t, tree, "alice", v)
		wantGet(t, tree, "alice", v)
		wantGet(t, tree, "bob", "paris")
	}
	leaf, err := tree.readNode(tree.Root())
	if err != nil || leaf.numKeys() != 2 {
		t.Fatalf("leaf has %d keys, %v; want 2", leaf.numKeys(), err)
	}
}

// TestReopen closes the file and opens it again: the data is in the pages,
// not in RAM.
func TestReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tree.db")
	pg, err := pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Create(pg)
	if err != nil {
		t.Fatal(err)
	}
	mustPut(t, tree, "alice", "rome")
	root := tree.Root()
	if err := pg.Close(); err != nil {
		t.Fatal(err)
	}

	pg, err = pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	tree, err = Open(pg, root)
	if err != nil {
		t.Fatal(err)
	}
	wantGet(t, tree, "alice", "rome")
}

// checkTree walks the whole tree and fails unless every rule holds: keys
// sorted and inside their parent's range, every leaf at the same depth, and
// the leaf links visiting the leaves from left to right. It returns the
// number of levels and the keys in order.
func checkTree(t *testing.T, tree *Tree) (levels int, keys []string) {
	t.Helper()
	type leafInfo struct{ id, next pager.PageID }
	var leaves []leafInfo
	var visit func(id pager.PageID, depth int, low, high []byte)
	visit = func(id pager.PageID, depth int, low, high []byte) {
		n, err := tree.readNode(id)
		if err != nil {
			t.Fatal(err)
		}
		if n.numKeys() == 0 && id != tree.Root() {
			t.Fatalf("page %d is empty", id)
		}
		var prev []byte
		for i := range n.numKeys() {
			k, err := n.keyAt(i)
			if err != nil {
				t.Fatal(err)
			}
			if i > 0 && bytes.Compare(prev, k) >= 0 {
				t.Fatalf("page %d: %q before %q", id, prev, k)
			}
			if (low != nil && bytes.Compare(k, low) < 0) || (high != nil && bytes.Compare(k, high) >= 0) {
				t.Fatalf("page %d: key %q outside [%q, %q)", id, k, low, high)
			}
			prev = k
			if n.typ() == Leaf {
				keys = append(keys, string(k))
			}
		}
		if n.typ() == Leaf {
			if levels == 0 {
				levels = depth
			}
			if depth != levels {
				t.Fatalf("leaf %d at depth %d, others at %d", id, depth, levels)
			}
			leaves = append(leaves, leafInfo{id, n.link()})
			return
		}
		child := n.link()
		for i := range n.numKeys() {
			k, next, err := n.innerAt(i)
			if err != nil {
				t.Fatal(err)
			}
			visit(child, depth+1, low, k)
			child, low = next, k
		}
		visit(child, depth+1, low, high)
	}
	visit(tree.Root(), 1, nil, nil)
	for i, l := range leaves {
		want := pager.PageID(0)
		if i+1 < len(leaves) {
			want = leaves[i+1].id
		}
		if l.next != want {
			t.Fatalf("leaf %d links to %d, want %d", l.id, l.next, want)
		}
	}
	return levels, keys
}

// TestFirstSplit fills the only leaf with 40 records. The 41st splits it.
func TestFirstSplit(t *testing.T) {
	tree := newTree(t)
	value := strings.Repeat("v", 90) // 4080 / (4 + 2 + 6 + 90) = 40 fit
	for n := range 40 {
		mustPut(t, tree, fmt.Sprintf("key%03d", n), value)
	}
	if levels, _ := checkTree(t, tree); levels != 1 || tree.Root() != 1 {
		t.Fatalf("before: %d levels, root %d; want 1, 1", levels, tree.Root())
	}

	mustPut(t, tree, "key040", value)
	levels, keys := checkTree(t, tree)
	if levels != 2 || len(keys) != 41 {
		t.Fatalf("after: %d levels, %d keys; want 2, 41", levels, len(keys))
	}
	// Page 1 keeps the left half, page 2 is the right half, page 3 the root.
	if tree.Root() != 3 {
		t.Fatalf("root = page %d, want 3", tree.Root())
	}
	root, err := tree.readNode(3)
	if err != nil {
		t.Fatal(err)
	}
	sep, right, err := root.innerAt(0)
	if err != nil || root.numKeys() != 1 || root.link() != 1 || right != 2 {
		t.Fatalf("root: %d keys, children %d and %d, %v", root.numKeys(), root.link(), right, err)
	}
	// The separator is a copy: the record itself is still in the right leaf.
	leaf, err := tree.readNode(2)
	if err != nil {
		t.Fatal(err)
	}
	if first, err := leaf.keyAt(0); err != nil || !bytes.Equal(first, sep) {
		t.Fatalf("right leaf starts with %q, %v; separator is %q", first, err, sep)
	}
	wantGet(t, tree, string(sep), value)
}

// TestRandomPuts compares the tree with a map after thousands of inserts and
// updates in random order, with values of very different sizes.
func TestRandomPuts(t *testing.T) {
	tree := newTree(t)
	rng := rand.New(rand.NewSource(1))
	want := map[string]string{}
	for range 5000 {
		key := fmt.Sprintf("k%d", rng.Intn(2000))
		size := rng.Intn(60)
		if rng.Intn(20) == 0 {
			size = rng.Intn(1000)
		}
		value := strings.Repeat(string(rune('a'+rng.Intn(26))), size)
		mustPut(t, tree, key, value)
		want[key] = value
	}
	levels, keys := checkTree(t, tree)
	if levels != 2 || len(keys) != len(want) {
		t.Fatalf("%d levels, %d keys; want 2, %d", levels, len(keys), len(want))
	}
	for k, v := range want {
		wantGet(t, tree, k, v)
	}
	if _, err := tree.Get([]byte("k2000")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key error = %v, want ErrNotFound", err)
	}
}

// TestUpdateSplits replaces a value with a longer one that no longer fits.
func TestUpdateSplits(t *testing.T) {
	tree := newTree(t)
	for n := range 40 {
		mustPut(t, tree, fmt.Sprintf("key%03d", n), strings.Repeat("v", 90))
	}
	long := strings.Repeat("b", 500)
	mustPut(t, tree, "key007", long)
	if levels, keys := checkTree(t, tree); levels != 2 || len(keys) != 40 {
		t.Fatalf("%d levels, %d keys; want 2, 40", levels, len(keys))
	}
	wantGet(t, tree, "key007", long)
}

// TestFullRoot fills the root with long separators. Until inner nodes can
// split, the Put that needs one more must fail and change nothing.
func TestFullRoot(t *testing.T) {
	tree := newTree(t)
	key := func(n int) string { return fmt.Sprintf("%0500d", n) }
	n := 0
	for ; ; n++ {
		pages := tree.pg.NumPages()
		err := tree.Put([]byte(key(n)), []byte("value"))
		if errors.Is(err, page.ErrPageFull) {
			if tree.pg.NumPages() != pages {
				t.Fatal("the failed Put added a page")
			}
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	levels, keys := checkTree(t, tree)
	if levels != 2 || len(keys) != n {
		t.Fatalf("%d levels, %d keys; want 2, %d", levels, len(keys), n)
	}
	for i := range n {
		wantGet(t, tree, key(i), "value")
	}
}

func TestCutEvenly(t *testing.T) {
	rec := func(sizes ...int) (recs [][]byte) {
		for _, s := range sizes {
			recs = append(recs, make([]byte, s))
		}
		return recs
	}
	for _, c := range []struct {
		recs [][]byte
		want int
	}{
		{rec(100, 100, 100, 100), 2},
		{rec(1000, 100, 100, 100), 1}, // one big record balances three small
		{rec(100, 100, 100, 1000), 3},
		{rec(5, 5), 1},
	} {
		if got := cutEvenly(c.recs); got != c.want {
			t.Errorf("cutEvenly = %d, want %d", got, c.want)
		}
	}
}

// TestWalkStopsOnLoop gives the root itself as its child, as damage could.
func TestWalkStopsOnLoop(t *testing.T) {
	tree := newTree(t)
	loop := initNode(make([]byte, pager.UsableSize), Inner)
	loop.setLink(tree.Root())
	if err := tree.pg.WritePage(tree.Root(), loop.buf); err != nil {
		t.Fatal(err)
	}
	if _, err := tree.Get([]byte("x")); !errors.Is(err, ErrCorruptNode) {
		t.Fatalf("Get error = %v, want ErrCorruptNode", err)
	}
}

func TestPutTooLarge(t *testing.T) {
	tree := newTree(t)
	if err := tree.Put([]byte("k"), make([]byte, 2000)); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Put error = %v, want ErrRecordTooLarge", err)
	}
}

func TestOpenRejectsNonNode(t *testing.T) {
	tree := newTree(t)
	blank, err := tree.pg.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(tree.pg, blank); !errors.Is(err, ErrCorruptNode) {
		t.Fatalf("Open(blank page) error = %v, want ErrCorruptNode", err)
	}
}
