package btree

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"github.com/heathorjoker/ocky/pager"
)

// bound turns "" into nil, which means no limit.
func bound(s string) []byte {
	if s == "" {
		return nil
	}
	return []byte(s)
}

func scanKeys(t *testing.T, tree *Tree, from, to string) []string {
	t.Helper()
	var keys []string
	err := tree.Scan(bound(from), bound(to), func(key, _ []byte) bool {
		keys = append(keys, string(key))
		return true
	})
	if err != nil {
		t.Fatalf("Scan(%q, %q): %v", from, to, err)
	}
	return keys
}

func TestScan(t *testing.T) {
	tree := tinyTree(t, 84) // about four records per leaf
	if got := scanKeys(t, tree, "", ""); len(got) != 0 {
		t.Fatalf("empty tree gave %v", got)
	}
	for _, k := range []string{"mia", "bob", "kate", "alice", "gus", "dave", "erin"} {
		mustPut(t, tree, k, "v-"+k)
	}
	for _, c := range []struct {
		from, to string
		want     []string
	}{
		{"", "", []string{"alice", "bob", "dave", "erin", "gus", "kate", "mia"}},
		{"bob", "kate", []string{"bob", "dave", "erin", "gus"}}, // kate is left out
		{"carol", "harry", []string{"dave", "erin", "gus"}},     // neither exists
		{"", "bob", []string{"alice"}},
		{"gus", "", []string{"gus", "kate", "mia"}},
		{"zoe", "", nil},
		{"dave", "dave", nil},
		{"kate", "bob", nil}, // the wrong way round
	} {
		if got := scanKeys(t, tree, c.from, c.to); !slices.Equal(got, c.want) {
			t.Errorf("Scan(%q, %q) = %v, want %v", c.from, c.to, got, c.want)
		}
	}

	// Values come along, and returning false stops the scan.
	var got []string
	err := tree.Scan(nil, nil, func(key, value []byte) bool {
		got = append(got, string(key)+"="+string(value))
		return len(got) < 2
	})
	if want := []string{"alice=v-alice", "bob=v-bob"}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
}

// TestScanRandomRanges compares ranges of a tall tree with a sorted list,
// while deletes make leaves merge.
func TestScanRandomRanges(t *testing.T) {
	tree := tinyTree(t, 128)
	rng := rand.New(rand.NewSource(6))
	const n = 600
	key := func(k int) string { return fmt.Sprintf("key%03d", k) }
	var keys []string
	for _, k := range rng.Perm(n) {
		mustPut(t, tree, key(k), "v")
	}
	for k := range n {
		keys = append(keys, key(k))
	}
	for len(keys) > 0 {
		for range 5 {
			from, to := key(rng.Intn(n)), key(rng.Intn(n))
			lo, _ := slices.BinarySearch(keys, from)
			hi, _ := slices.BinarySearch(keys, to)
			want := keys[lo:max(lo, hi)]
			if got := scanKeys(t, tree, from, to); !slices.Equal(got, want) {
				t.Fatalf("Scan(%q, %q) = %v, want %v", from, to, got, want)
			}
		}
		i := rng.Intn(len(keys))
		mustDelete(t, tree, keys[i])
		keys = slices.Delete(keys, i, i+1)
	}
	if got := scanKeys(t, tree, "", ""); len(got) != 0 {
		t.Fatalf("emptied tree gave %v", got)
	}
}

// countingPages counts the pages read.
type countingPages struct {
	*tinyPages
	reads int
}

func (p *countingPages) ReadPage(id pager.PageID) ([]byte, error) {
	p.reads++
	return p.tinyPages.ReadPage(id)
}

// TestScanReadsFewPages checks the point of the leaf links: one walk down,
// then one read per leaf.
func TestScanReadsFewPages(t *testing.T) {
	pages := &countingPages{tinyPages: &tinyPages{size: 128, pages: make([][]byte, 1)}}
	tree, err := Open(pages)
	if err != nil {
		t.Fatal(err)
	}
	for k := range 600 {
		mustPut(t, tree, fmt.Sprintf("key%03d", k), "v")
	}
	levels, _ := checkTree(t, tree)

	leaves := map[pager.PageID]bool{}
	for k := 200; k < 300; k++ {
		path, err := tree.walk([]byte(fmt.Sprintf("key%03d", k)))
		if err != nil {
			t.Fatal(err)
		}
		leaves[path[len(path)-1].id] = true
	}
	pages.reads = 0
	if got := scanKeys(t, tree, "key200", "key300"); len(got) != 100 {
		t.Fatalf("%d keys, want 100", len(got))
	}
	// One more leaf may be read to find that the range is over.
	if limit := levels - 1 + len(leaves) + 1; pages.reads > limit {
		t.Fatalf("read %d pages, want at most %d", pages.reads, limit)
	}
}

// TestScanDamagedLinks points leaf links at wrong pages. Scan must report it
// and not run forever.
func TestScanDamagedLinks(t *testing.T) {
	all := func(tree *Tree) error {
		return tree.Scan(nil, nil, func(_, _ []byte) bool { return true })
	}
	relink := func(tree *Tree, id, next pager.PageID) {
		n, err := tree.readNode(id)
		if err != nil {
			t.Fatal(err)
		}
		n.setLink(next)
		if err := tree.pg.WritePage(id, n.buf); err != nil {
			t.Fatal(err)
		}
	}

	tree := tinyTree(t, 128)
	relink(tree, tree.Root(), tree.Root()) // one empty leaf, linked to itself
	if err := all(tree); !errors.Is(err, ErrCorruptNode) {
		t.Fatalf("circle of empty leaves: error = %v, want ErrCorruptNode", err)
	}

	tree = tinyTree(t, 128)
	for levels := 1; levels < 2; levels, _ = checkTree(t, tree) {
		mustPut(t, tree, fmt.Sprintf("key%03d", len(scanKeys(t, tree, "", ""))), "v")
	}
	path, err := tree.walk(nil)
	if err != nil {
		t.Fatal(err)
	}
	first := path[len(path)-1].id
	for _, next := range []pager.PageID{first, tree.Root()} { // a circle; an inner node
		relink(tree, first, next)
		if err := all(tree); !errors.Is(err, ErrCorruptNode) {
			t.Fatalf("link to page %d: error = %v, want ErrCorruptNode", next, err)
		}
	}
}
