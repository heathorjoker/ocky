package btree

import (
	"errors"
	"fmt"
	"slices"

	"github.com/heathorjoker/ocky/page"
	"github.com/heathorjoker/ocky/pager"
)

// maxDepth is far more levels than a real tree needs. A walk that goes
// deeper is following damaged page IDs in a circle.
const maxDepth = 32

// ErrNotFound is returned by Get when the key is not in the tree.
var ErrNotFound = errors.New("key not found")

// Tree is a B+ tree stored in a page file.
//
// It starts as a single leaf, which is also the root. A full leaf splits in
// two, and the first split puts a new root above them. Inner nodes do not
// split yet: when the root has no room for another separator, Put returns
// page.ErrPageFull.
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

// step is one node on the way from the root to a leaf.
type step struct {
	id   pager.PageID
	node node
}

// walk follows key down from the root, reading one page per level, and
// returns every node it passed: the root first, the leaf last.
func (t *Tree) walk(key []byte) ([]step, error) {
	var path []step
	id := t.root
	for len(path) < maxDepth {
		n, err := t.readNode(id)
		if err != nil {
			return nil, err
		}
		path = append(path, step{id, n})
		if n.typ() == Leaf {
			return path, nil
		}
		if id, err = n.childFor(key); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%w: no leaf after %d levels", ErrCorruptNode, maxDepth)
}

// Get returns the value stored under key, or ErrNotFound.
func (t *Tree) Get(key []byte) ([]byte, error) {
	path, err := t.walk(key)
	if err != nil {
		return nil, err
	}
	leaf := path[len(path)-1].node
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

// Put stores value under key, replacing any previous value. If the leaf is
// full, it splits.
//
// Changes are made to copies of the pages in RAM and written at the end, so
// a Put that returns page.ErrPageFull leaves the file as it was. A crash
// between the writes of a split can still lose data until there is a WAL.
//
// Put does not fsync: call the pager's Sync to make it survive a power cut.
func (t *Tree) Put(key, value []byte) error {
	rec, err := leafRecord(key, value)
	if err != nil {
		return err
	}
	path, err := t.walk(key)
	if err != nil {
		return err
	}
	leaf := path[len(path)-1]
	i, found, err := leaf.node.search(key)
	if err != nil {
		return err
	}
	if found { // an update: take the old record out first
		if err := leaf.node.page.RemoveAt(i); err != nil {
			return err
		}
	}
	err = leaf.node.page.InsertAt(i, rec)
	if errors.Is(err, page.ErrPageFull) {
		return t.splitLeaf(path, i, rec)
	}
	if err != nil {
		return err
	}
	return t.pg.WritePage(leaf.id, leaf.node.buf)
}

// splitLeaf handles a record that does not fit in the last node of path.
// The leaf's records plus rec, which belongs in slot i, are shared between
// the leaf and a new page to its right. The new page's first key is copied
// up into the parent, or into a new root if the leaf was the root.
func (t *Tree) splitLeaf(path []step, i int, rec []byte) error {
	old := path[len(path)-1]

	// 1. All records in key order, the new one included.
	recs, err := old.node.records()
	if err != nil {
		return err
	}
	recs = slices.Insert(recs, i, rec)
	cut := cutEvenly(recs)

	// 2. Two fresh leaves in RAM, each with its share.
	left, err := nodeWith(Leaf, recs[:cut])
	if err != nil {
		return err
	}
	right, err := nodeWith(Leaf, recs[cut:])
	if err != nil {
		return err
	}
	sep, err := right.keyAt(0)
	if err != nil {
		return err
	}

	// 3. If there is a parent, check it has room before touching the file.
	if len(path) > 1 {
		if err := path[len(path)-2].node.roomFor(sep); err != nil {
			return err
		}
	}

	// 4. The left half stays in the old page; the right half gets a new one.
	rightID, err := t.pg.Allocate()
	if err != nil {
		return err
	}
	right.setLink(old.node.link()) // old leaf → right → what came after
	left.setLink(rightID)

	// 5. Write the new page first, then the pages that point to it.
	if err := t.pg.WritePage(rightID, right.buf); err != nil {
		return err
	}
	if len(path) == 1 {
		return t.newRoot(old.id, left, sep, rightID)
	}
	if err := t.pg.WritePage(old.id, left.buf); err != nil {
		return err
	}
	parent := path[len(path)-2]
	if err := parent.node.addChild(sep, rightID); err != nil {
		return err
	}
	return t.pg.WritePage(parent.id, parent.node.buf)
}

// newRoot puts a root above the two halves of the old root: keys below sep
// go left, the rest go right. This is the only way the tree gets taller.
func (t *Tree) newRoot(leftID pager.PageID, left node, sep []byte, rightID pager.PageID) error {
	rootID, err := t.pg.Allocate()
	if err != nil {
		return err
	}
	root := initNode(make([]byte, pager.UsableSize), Inner)
	root.setLink(leftID)
	if err := root.addChild(sep, rightID); err != nil {
		return err
	}
	if err := t.pg.WritePage(rootID, root.buf); err != nil {
		return err
	}
	if err := t.pg.WritePage(leftID, left.buf); err != nil {
		return err
	}
	t.root = rootID
	return nil
}

// cutEvenly returns where to cut recs so that the two halves are as even in
// bytes as possible. Records differ in size, so half the bytes is not always
// half the records.
func cutEvenly(recs [][]byte) int {
	total := 0
	for _, r := range recs {
		total += entrySize(r)
	}
	best, bestMax := 1, total
	left := 0
	for i := 1; i < len(recs); i++ {
		left += entrySize(recs[i-1])
		if bigger := max(left, total-left); bigger < bestMax {
			best, bestMax = i, bigger
		}
	}
	return best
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
