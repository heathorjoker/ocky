package btree

import (
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/heathorjoker/ocky/pager"
)

func mustDelete(t *testing.T, tree *Tree, key string) {
	t.Helper()
	if err := tree.Delete([]byte(key)); err != nil {
		t.Fatalf("Delete(%q): %v", key, err)
	}
}

func wantMissing(t *testing.T, tree *Tree, key string) {
	t.Helper()
	if _, err := tree.Get([]byte(key)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get(%q) error = %v, want ErrNotFound", key, err)
	}
}

func TestDeleteOneLeaf(t *testing.T) {
	tree := tinyTree(t, 128)
	mustPut(t, tree, "alice", "rome")
	mustPut(t, tree, "bob", "paris")
	mustDelete(t, tree, "alice")
	wantMissing(t, tree, "alice")
	wantGet(t, tree, "bob", "paris")
	for _, key := range []string{"alice", "zoe"} {
		if err := tree.Delete([]byte(key)); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Delete(%q) error = %v, want ErrNotFound", key, err)
		}
	}
	mustDelete(t, tree, "bob") // an empty leaf is a fine tree
	mustPut(t, tree, "alice", "oslo")
	wantGet(t, tree, "alice", "oslo")
}

// TestDeletedKeyStaysAsSeparator deletes a key that is also a signpost. The
// signpost stays and lookups around it still work.
func TestDeletedKeyStaysAsSeparator(t *testing.T) {
	tree := tinyTree(t, 256)
	levels := 1
	for n := 0; levels < 2; n++ {
		mustPut(t, tree, fmt.Sprintf("key%03d", n), "v")
		levels, _ = checkTree(t, tree)
	}
	root, err := tree.readNode(tree.Root())
	if err != nil {
		t.Fatal(err)
	}
	sep, err := root.keyAt(0)
	if err != nil {
		t.Fatal(err)
	}
	_, before := checkTree(t, tree)
	mustDelete(t, tree, string(sep))
	wantMissing(t, tree, string(sep))

	if root, err = tree.readNode(tree.Root()); err != nil {
		t.Fatal(err)
	}
	if _, found, err := root.search(sep); err != nil || !found {
		t.Fatalf("separator %q is gone (%v)", sep, err)
	}
	for _, k := range before {
		if k != string(sep) {
			wantGet(t, tree, k, "v")
		}
	}
	mustPut(t, tree, string(sep), "back")
	wantGet(t, tree, string(sep), "back")
}

// TestDeleteAll empties a tall tree in several orders, checking every rule
// after every Delete. In the end one empty leaf is left.
func TestDeleteAll(t *testing.T) {
	const n = 600
	up := make([]int, n)
	down := make([]int, n)
	for i := range n {
		up[i], down[i] = i, n-1-i
	}
	for name, order := range map[string][]int{
		"ascending":  up,
		"descending": down,
		"random":     rand.New(rand.NewSource(4)).Perm(n),
	} {
		t.Run(name, func(t *testing.T) {
			tree := tinyTree(t, 128)
			for k := range n {
				mustPut(t, tree, fmt.Sprintf("key%03d", k), "v")
			}
			if levels, _ := checkTree(t, tree); levels < 4 {
				t.Fatalf("only %d levels to start with", levels)
			}
			for count, k := range order {
				key := fmt.Sprintf("key%03d", k)
				mustDelete(t, tree, key)
				wantMissing(t, tree, key)
				if _, keys := checkTree(t, tree); len(keys) != n-count-1 {
					t.Fatalf("%d keys after %d deletes", len(keys), count+1)
				}
			}
			if levels, _ := checkTree(t, tree); levels != 1 {
				t.Fatalf("empty tree has %d levels, want 1", levels)
			}
			mustPut(t, tree, "again", "v")
			wantGet(t, tree, "again", "v")
		})
	}
}

// TestRandomMix compares the tree with a map over many random inserts,
// updates and deletes of records of every allowed size. The tree grows for a
// while, then shrinks, then grows again.
func TestRandomMix(t *testing.T) {
	for _, size := range []int{64, 128, 256, 1000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			tree := tinyTree(t, size)
			limit := maxRecordSize(size)
			rng := rand.New(rand.NewSource(int64(size)))
			want := map[string]string{}
			for n := range 9000 {
				key := make([]byte, 1+rng.Intn(limit-keyLenSize-childSize))
				for i := range key {
					key[i] = byte('a' + rng.Intn(4))
				}
				deletes := 2 // in 10
				if n/3000 == 1 {
					deletes = 9
				}
				if rng.Intn(10) < deletes && len(want) > 0 {
					// Mostly a key that exists: the first one from key on.
					_, keys := checkTree(t, tree)
					i, _ := slices.BinarySearch(keys, string(key))
					victim := keys[i%len(keys)]
					mustDelete(t, tree, victim)
					delete(want, victim)
					wantMissing(t, tree, victim)
					continue
				}
				value := strings.Repeat("v", rng.Intn(limit-keyLenSize-len(key)+1))
				mustPut(t, tree, string(key), value)
				want[string(key)] = value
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

// TestDeleteStoppedHalfway stops every Delete after 0, 1, 2, ... writes. Only
// the key being deleted may be missing from what is left.
func TestDeleteStoppedHalfway(t *testing.T) {
	good := &tinyPages{size: 128, pages: make([][]byte, 1)}
	tree, err := Open(good)
	if err != nil {
		t.Fatal(err)
	}
	const n = 300
	for k := range n {
		mustPut(t, tree, fmt.Sprintf("key%03d", k), "v")
	}
	most := 0
	for _, k := range rand.New(rand.NewSource(5)).Perm(n) {
		key := fmt.Sprintf("key%03d", k)
		_, keys := checkTree(t, tree)
		for writes := 0; ; writes++ {
			crashed := &tinyPages{size: 128, pages: slices.Clone(good.pages), root: good.root, limited: true, writesLeft: writes}
			broken, err := Open(crashed)
			if err != nil {
				t.Fatal(err)
			}
			delErr := broken.Delete([]byte(key))
			if delErr != nil && !errors.Is(delErr, errCrash) {
				t.Fatal(delErr)
			}
			reopened, err := Open(crashed)
			if err != nil {
				t.Fatalf("delete of %q stopped after %d writes: %v", key, writes, err)
			}
			for _, old := range keys {
				if old != key {
					wantGet(t, reopened, old, "v")
				}
			}
			same := func(k string) bool { return k == key }
			got := slices.DeleteFunc(scanKeys(t, reopened, "", ""), same)
			if want := slices.DeleteFunc(slices.Clone(keys), same); !slices.Equal(got, want) {
				t.Fatalf("delete of %q stopped after %d writes: scan gave %v, want %v", key, writes, got, want)
			}
			if delErr == nil {
				most = max(most, writes)
				break
			}
		}
		mustDelete(t, tree, key)
	}
	if most < 4 {
		t.Fatalf("biggest Delete made %d writes; the test should cover merges on several levels", most)
	}
}

// TestNoMergeSplitLoop deletes and reinserts one key right after a split.
// That must not merge and split the same pages each time.
func TestNoMergeSplitLoop(t *testing.T) {
	pages := &tinyPages{size: 256, pages: make([][]byte, 1)}
	tree, err := Open(pages)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for levels := 1; levels < 2; n++ {
		mustPut(t, tree, fmt.Sprintf("key%03d", n), "v")
		levels, _ = checkTree(t, tree)
	}
	before := len(pages.pages)
	for range 20 {
		mustDelete(t, tree, "key000")
		mustPut(t, tree, "key000", "v")
	}
	if got := len(pages.pages); got != before {
		t.Fatalf("file grew from %d to %d pages", before, got)
	}
}

func TestDeleteInFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "delete.db")
	pg, err := pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := Open(pg)
	if err != nil {
		t.Fatal(err)
	}
	for n := range 2000 {
		mustPut(t, tree, fmt.Sprintf("key%04d", n), "value")
	}
	for n := range 1990 {
		mustDelete(t, tree, fmt.Sprintf("key%04d", n))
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
	if levels != 1 || len(keys) != 10 {
		t.Fatalf("%d levels, %d keys; want 1, 10", levels, len(keys))
	}
	wantGet(t, tree, "key1995", "value")
}
