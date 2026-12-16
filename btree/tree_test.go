package btree

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/ocnow/ockyDatbase/page"
	"github.com/ocnow/ockyDatbase/pager"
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
	leaf, err := tree.readLeaf(tree.Root())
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

// TestFullLeaf fills the only page. The Put that does not fit must fail
// without changing anything on disk.
func TestFullLeaf(t *testing.T) {
	tree := newTree(t)
	value := string(bytes.Repeat([]byte("v"), 90))
	n := 0
	for ; ; n++ {
		err := tree.Put([]byte(fmt.Sprintf("key%03d", n)), []byte(value))
		if errors.Is(err, page.ErrPageFull) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	// 4080 bytes / (4 slot + 2 key length + 6 key + 90 value) = 40 records.
	if n != 40 {
		t.Fatalf("%d records fit, want 40", n)
	}
	for i := range n {
		wantGet(t, tree, fmt.Sprintf("key%03d", i), value)
	}

	// An update that does not fit: Put has already removed the old record
	// from its copy when it finds out, but the file still has it.
	big := bytes.Repeat([]byte("b"), 500)
	if err := tree.Put([]byte("key007"), big); !errors.Is(err, page.ErrPageFull) {
		t.Fatalf("big update error = %v, want ErrPageFull", err)
	}
	wantGet(t, tree, "key007", value)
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
