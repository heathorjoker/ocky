package btree

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/heathorjoker/ocky/pager"
)

func newTree(t *testing.T) *Tree {
	t.Helper()
	pg, err := pager.Open(filepath.Join(t.TempDir(), "tree.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.Close() })
	tree, err := Open(pg)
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
	tree, err := Open(pg)
	if err != nil {
		t.Fatal(err)
	}
	mustPut(t, tree, "alice", "rome")
	if err := pg.Close(); err != nil {
		t.Fatal(err)
	}

	pg, err = pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	tree, err = Open(pg)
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
		if n.numKeys() == 0 && n.typ() == Inner && id == tree.Root() {
			t.Fatalf("root %d has only one child", id)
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

// tinyPages keeps pages in RAM and makes them as small as a test wants, so
// that a few records are enough for a tall tree.
type tinyPages struct {
	size  int
	pages [][]byte // pages[0] is unused, like the pager's header page
	root  pager.PageID

	limited    bool // if set, only writesLeft more writes work
	writesLeft int
}

var errCrash = errors.New("simulated crash")

// write counts one write and reports whether it may happen.
func (p *tinyPages) write() error {
	if !p.limited {
		return nil
	}
	if p.writesLeft == 0 {
		return errCrash
	}
	p.writesLeft--
	return nil
}

func (p *tinyPages) Root() pager.PageID { return p.root }

func (p *tinyPages) SetRoot(id pager.PageID) error {
	if err := p.write(); err != nil {
		return err
	}
	p.root = id
	return nil
}

func (p *tinyPages) UsableSize() int { return p.size }

func (p *tinyPages) Allocate() (pager.PageID, error) {
	p.pages = append(p.pages, make([]byte, p.size))
	return pager.PageID(len(p.pages) - 1), nil
}

func (p *tinyPages) ReadPage(id pager.PageID) ([]byte, error) {
	if int(id) >= len(p.pages) || id == 0 {
		return nil, pager.ErrPageOutOfRange
	}
	return bytes.Clone(p.pages[id]), nil
}

func (p *tinyPages) WritePage(id pager.PageID, data []byte) error {
	if int(id) >= len(p.pages) || id == 0 {
		return pager.ErrPageOutOfRange
	}
	if len(data) != p.size {
		return pager.ErrBadPageSize
	}
	if err := p.write(); err != nil {
		return err
	}
	p.pages[id] = bytes.Clone(data)
	return nil
}

func tinyTree(t *testing.T, size int) *Tree {
	t.Helper()
	tree, err := Open(&tinyPages{size: size, pages: make([][]byte, 1)})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// TestTallTree builds trees of many levels from tiny pages and checks every
// rule after every single Put.
func TestTallTree(t *testing.T) {
	const n = 600
	up := make([]int, n)
	down := make([]int, n)
	for i := range n {
		up[i], down[i] = i, n-1-i
	}
	orders := map[string][]int{
		"ascending":  up,
		"descending": down,
		"random":     rand.New(rand.NewSource(2)).Perm(n),
	}
	for name, order := range orders {
		t.Run(name, func(t *testing.T) {
			tree := tinyTree(t, 128)
			top := 1
			for count, k := range order {
				mustPut(t, tree, fmt.Sprintf("key%03d", k), fmt.Sprintf("v%d", k))
				levels, keys := checkTree(t, tree)
				if len(keys) != count+1 {
					t.Fatalf("%d keys after %d puts", len(keys), count+1)
				}
				if levels != top && levels != top+1 {
					t.Fatalf("went from %d to %d levels in one Put", top, levels)
				}
				top = levels
			}
			if top < 4 {
				t.Fatalf("only %d levels, want at least 4", top)
			}
			for k := range n {
				wantGet(t, tree, fmt.Sprintf("key%03d", k), fmt.Sprintf("v%d", k))
			}
			if _, err := tree.Get([]byte("key")); !errors.Is(err, ErrNotFound) {
				t.Fatalf("missing key error = %v, want ErrNotFound", err)
			}
		})
	}
}

// TestTallTreeRandomSizes mixes inserts and updates with keys and values of
// every allowed size, for several page sizes.
func TestTallTreeRandomSizes(t *testing.T) {
	for _, size := range []int{64, 100, 128, 256, 1000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			tree := tinyTree(t, size)
			limit := maxRecordSize(size)
			rng := rand.New(rand.NewSource(int64(size)))
			want := map[string]string{}
			for n := range 3000 {
				key := make([]byte, 1+rng.Intn(limit-keyLenSize-childSize))
				for i := range key {
					key[i] = byte('a' + rng.Intn(4))
				}
				value := strings.Repeat("v", rng.Intn(limit-keyLenSize-len(key)+1))
				mustPut(t, tree, string(key), value)
				want[string(key)] = value
				if n%100 == 0 {
					checkTree(t, tree)
				}
			}
			if _, keys := checkTree(t, tree); len(keys) != len(want) {
				t.Fatalf("%d keys, want %d", len(keys), len(want))
			}
			for k, v := range want {
				wantGet(t, tree, k, v)
			}
		})
	}
}

// TestRootSplitMovesKeyUp stops at the first split of an inner root and
// checks that the new root's separator is in neither half.
func TestRootSplitMovesKeyUp(t *testing.T) {
	tree := tinyTree(t, 128)
	levels := 1
	for n := 0; levels < 3; n++ {
		mustPut(t, tree, fmt.Sprintf("key%03d", n), "v")
		levels, _ = checkTree(t, tree)
	}
	root, err := tree.readNode(tree.Root())
	if err != nil {
		t.Fatal(err)
	}
	sep, right, err := root.innerAt(0)
	if err != nil || root.numKeys() != 1 {
		t.Fatalf("new root has %d keys, %v; want 1", root.numKeys(), err)
	}
	for _, id := range []pager.PageID{root.link(), right} {
		half, err := tree.readNode(id)
		if err != nil {
			t.Fatal(err)
		}
		if half.typ() != Inner {
			t.Fatalf("page %d is a %v node, want inner", id, half.typ())
		}
		if _, found, err := half.search(sep); err != nil || found {
			t.Fatalf("separator %q is still in page %d (%v)", sep, id, err)
		}
	}
	wantGet(t, tree, string(sep), "v") // the record itself is in a leaf
}

// TestTallTreeInFile grows a tree past two levels in a real page file, using
// long keys so that the 4 KB root fills up soon, and reopens it.
func TestTallTreeInFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tall.db")
	pg, err := pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Open(pg)
	if err != nil {
		t.Fatal(err)
	}
	key := func(n int) string { return fmt.Sprintf("%0500d", n) }
	for n := range 300 {
		mustPut(t, tree, key(n), "value")
	}
	if err := pg.Close(); err != nil {
		t.Fatal(err)
	}

	if pg, err = pager.Open(path); err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if tree, err = Open(pg); err != nil {
		t.Fatal(err)
	}
	levels, keys := checkTree(t, tree)
	if levels < 3 || len(keys) != 300 {
		t.Fatalf("%d levels, %d keys; want at least 3, 300", levels, len(keys))
	}
	wantGet(t, tree, key(123), "value")
}

// TestStoppedHalfway stops every single Put after 0, 1, 2, ... writes, as if
// the program was killed there, and opens what is left. No record that was
// stored before may be missing, however many levels were splitting.
func TestStoppedHalfway(t *testing.T) {
	good := &tinyPages{size: 128, pages: make([][]byte, 1)}
	tree, err := Open(good)
	if err != nil {
		t.Fatal(err)
	}
	most := 0
	for n, k := range rand.New(rand.NewSource(3)).Perm(300) {
		key := []byte(fmt.Sprintf("key%03d", k))
		for writes := 0; ; writes++ {
			// Writes replace whole pages, so sharing the old ones is safe.
			crashed := &tinyPages{size: 128, pages: slices.Clone(good.pages), root: good.root, limited: true, writesLeft: writes}
			broken, err := Open(crashed)
			if err != nil {
				t.Fatal(err)
			}
			putErr := broken.Put(key, []byte("v"))
			if putErr != nil && !errors.Is(putErr, errCrash) {
				t.Fatal(putErr)
			}
			reopened, err := Open(crashed)
			if err != nil {
				t.Fatalf("put %d stopped after %d writes: %v", n, writes, err)
			}
			_, keys := checkTree(t, tree)
			for _, old := range keys {
				wantGet(t, reopened, old, "v")
			}
			// A scan sees each of them once too, with or without the new key.
			scanned := slices.DeleteFunc(scanKeys(t, reopened, "", ""), func(k string) bool { return k == string(key) })
			if !slices.Equal(scanned, keys) {
				t.Fatalf("put of %q stopped after %d writes: scan gave %v, want %v", key, writes, scanned, keys)
			}
			if putErr == nil {
				most = max(most, writes)
				break
			}
		}
		if err := tree.Put(key, []byte("v")); err != nil {
			t.Fatal(err)
		}
	}
	if most < 6 {
		t.Fatalf("biggest Put made %d writes; the test should cover a split of several levels", most)
	}
}

func TestCuts(t *testing.T) {
	for _, c := range []struct {
		sizes       []int
		leaf, inner int
	}{
		{[]int{100, 100, 100, 100}, 2, 1},
		{[]int{100, 100, 100, 100, 100}, 2, 2},
		{[]int{1000, 100, 100, 100}, 1, 1}, // one big record balances three small
		{[]int{100, 100, 100, 1000}, 3, 2},
	} {
		var recs [][]byte
		for _, s := range c.sizes {
			recs = append(recs, make([]byte, s))
		}
		if got := cutLeaf(recs); got != c.leaf {
			t.Errorf("cutLeaf(%v) = %d, want %d", c.sizes, got, c.leaf)
		}
		if got := cutInner(recs); got != c.inner {
			t.Errorf("cutInner(%v) = %d, want %d", c.sizes, got, c.inner)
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
	if err := tree.Put([]byte("k"), make([]byte, maxRecordSize(pager.UsableSize))); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("Put error = %v, want ErrRecordTooLarge", err)
	}
}

func TestOpenRejectsNonNode(t *testing.T) {
	tree := newTree(t)
	blank, err := tree.pg.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.pg.SetRoot(blank); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(tree.pg); !errors.Is(err, ErrCorruptNode) {
		t.Fatalf("Open(blank page) error = %v, want ErrCorruptNode", err)
	}
}
