package btree

import (
	"errors"
	"fmt"

	"github.com/heathorjoker/ocky/page"
	"github.com/heathorjoker/ocky/pager"
)

// maxDepth is far more levels than a real tree needs. A walk that goes
// deeper is following damaged page IDs in a circle.
const maxDepth = 32

// ErrNotFound is returned by Get when the key is not in the tree.
var ErrNotFound = errors.New("key not found")

// Pages is where a tree keeps its nodes. *pager.Pager is the real one; tests
// use tiny pages in RAM, so that a few records make a tall tree.
type Pages interface {
	// UsableSize returns the size of every page's usable bytes.
	UsableSize() int
	// ReadPage returns a copy of page id that the caller may change.
	ReadPage(id pager.PageID) ([]byte, error)
	WritePage(id pager.PageID, data []byte) error
	// Allocate adds a page and returns its ID, which is never 0.
	Allocate() (pager.PageID, error)
}

// Tree is a B+ tree stored in pages.
//
// It starts as a single leaf, which is also the root. A full node splits in
// two and hands a separator key to its parent, which may have to split too.
// When the root splits, a new root is put above it: the tree only ever grows
// at the top, so every leaf is always at the same depth.
//
// A Tree is not safe for use from several goroutines at once.
type Tree struct {
	pg   Pages
	root pager.PageID
}

// Create adds a new, empty tree to the page file: one empty leaf.
func Create(pg Pages) (*Tree, error) {
	id, err := pg.Allocate()
	if err != nil {
		return nil, err
	}
	leaf := initNode(make([]byte, pg.UsableSize()), Leaf)
	if err := pg.WritePage(id, leaf.buf); err != nil {
		return nil, err
	}
	return &Tree{pg: pg, root: id}, nil
}

// Open returns the tree whose root is page root. The caller has to remember
// the root's page ID until it is stored in the file itself.
func Open(pg Pages, root pager.PageID) (*Tree, error) {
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

// Put stores value under key, replacing any previous value. Full nodes on
// the way back up to the root split.
//
// Every changed node is prepared in RAM first and written at the end. A
// crash between the writes of a split can still lose data until there is a
// WAL.
//
// Put does not fsync: call the pager's Sync to make it survive a power cut.
func (t *Tree) Put(key, value []byte) error {
	if err := checkSize(maxRecordSize(t.pg.UsableSize()), key, value); err != nil {
		return err
	}
	path, err := t.walk(key)
	if err != nil {
		return err
	}
	leaf := path[len(path)-1].node
	i, found, err := leaf.search(key)
	if err != nil {
		return err
	}
	if found { // an update: take the old record out first
		if err := leaf.page.RemoveAt(i); err != nil {
			return err
		}
	}
	return t.insert(path, i, leafRecord(key, value))
}

// insert puts rec in slot i of the last node in path. While the node is
// full, it splits, and the loop goes on one level up with the new separator.
func (t *Tree) insert(path []step, i int, rec []byte) error {
	root := t.root
	var changed []step // new pages come before the pages that point to them

	for level := len(path) - 1; ; level-- {
		at := path[level]
		err := at.node.page.InsertAt(i, rec)
		if err == nil {
			changed = append(changed, at)
			break // it fit: nothing above has to change
		}
		if !errors.Is(err, page.ErrPageFull) {
			return err
		}

		// Full: the left half stays in this page, the right half gets a new one.
		split := splitInner
		if at.node.typ() == Leaf {
			split = splitLeaf
		}
		left, right, sep, err := split(at.node, i, rec)
		if err != nil {
			return err
		}
		rightID, err := t.pg.Allocate()
		if err != nil {
			return err
		}
		if left.typ() == Leaf {
			left.setLink(rightID) // old leaf → new leaf → what came after
		}
		changed = append(changed, step{rightID, right}, step{at.id, left})

		// The level above gets the separator: keys from sep on go right.
		rec = innerRecord(sep, rightID)
		if level == 0 {
			top, err := nodeWith(t.pg.UsableSize(), Inner, [][]byte{rec})
			if err != nil {
				return err
			}
			top.setLink(at.id)
			if root, err = t.pg.Allocate(); err != nil {
				return err
			}
			changed = append(changed, step{root, top})
			break
		}
		if i, _, err = path[level-1].node.search(sep); err != nil {
			return err
		}
	}

	for _, c := range changed {
		if err := t.pg.WritePage(c.id, c.node.buf); err != nil {
			return err
		}
	}
	t.root = root
	return nil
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
