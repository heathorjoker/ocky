package btree

import (
	"errors"
	"fmt"

	"github.com/heathorjoker/ocky/pager"
)

// ErrNotFound is returned by Get when the key is not in the tree.
var ErrNotFound = errors.New("key not found")

// Tree is a B+ tree stored in a page file.
//
// For now the whole tree is a single leaf, which is also the root. When
// that page is full, Put returns page.ErrPageFull; splitting comes next.
//
// A Tree is not safe for use from several goroutines at once.
type Tree struct {
	pg   *pager.Pager
	root pager.PageID
}

// Create adds a new, empty tree to the page file: one empty leaf.
func Create(pg *pager.Pager) (*Tree, error) {
	id, err := pg.Allocate()
	if err != nil {
		return nil, err
	}
	leaf := initNode(make([]byte, pager.UsableSize), Leaf)
	if err := pg.WritePage(id, leaf.buf); err != nil {
		return nil, err
	}
	return &Tree{pg: pg, root: id}, nil
}

// Open returns the tree whose root is page root. The caller has to remember
// the root's page ID until it is stored in the file itself.
func Open(pg *pager.Pager, root pager.PageID) (*Tree, error) {
	t := &Tree{pg: pg, root: root}
	if _, err := t.readNode(root); err != nil {
		return nil, err
	}
	return t, nil
}

// Root returns the page ID of the root.
func (t *Tree) Root() pager.PageID { return t.root }

// Get returns the value stored under key, or ErrNotFound.
func (t *Tree) Get(key []byte) ([]byte, error) {
	leaf, err := t.readLeaf(t.root)
	if err != nil {
		return nil, err
	}
	i, found, err := leaf.search(key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	_, value, err := leaf.leafAt(i)
	return value, err
}

// Put stores value under key, replacing any previous value.
//
// It changes a copy of the page in RAM and writes the page only if every
// change worked, so a failed Put leaves the file as it was.
//
// Put does not fsync: call the pager's Sync to make it survive a power cut.
func (t *Tree) Put(key, value []byte) error {
	rec, err := leafRecord(key, value)
	if err != nil {
		return err
	}
	leaf, err := t.readLeaf(t.root)
	if err != nil {
		return err
	}
	i, found, err := leaf.search(key)
	if err != nil {
		return err
	}
	if found { // an update: take the old record out first
		if err := leaf.page.RemoveAt(i); err != nil {
			return err
		}
	}
	if err := leaf.page.InsertAt(i, rec); err != nil {
		return err
	}
	return t.pg.WritePage(t.root, leaf.buf)
}

// readNode reads page id from the file and checks that it holds a node.
func (t *Tree) readNode(id pager.PageID) (node, error) {
	buf, err := t.pg.ReadPage(id)
	if err != nil {
		return node{}, err
	}
	n, err := wrapNode(buf)
	if err != nil {
		return node{}, fmt.Errorf("page %d: %w", id, err)
	}
	return n, nil
}

// readLeaf is readNode for a page that must be a leaf.
func (t *Tree) readLeaf(id pager.PageID) (node, error) {
	n, err := t.readNode(id)
	if err != nil {
		return node{}, err
	}
	if n.typ() != Leaf {
		return node{}, fmt.Errorf("page %d: %w: %v node, want leaf", id, ErrCorruptNode, n.typ())
	}
	return n, nil
}
