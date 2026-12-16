package btree

import (
	"bytes"
	"fmt"

	"github.com/heathorjoker/ocky/pager"
)

// Scan calls fn for every record with from <= key < to, in key order, until
// fn returns false. A nil from starts at the first key, a nil to goes on to
// the last one.
//
// Only the first leaf is found by walking down from the root. From there
// Scan follows the links from leaf to leaf, so it holds one page at a time,
// however long the range is.
//
// fn may keep key and value, but must not change the tree.
func (t *Tree) Scan(from, to []byte, fn func(key, value []byte) bool) error {
	path, err := t.walk(from) // nil sorts before every key: the first leaf
	if err != nil {
		return err
	}
	at := path[len(path)-1]
	i, _, err := at.node.search(from) // the first key >= from
	if err != nil {
		return err
	}

	var last []byte // the previous key; nil before the first one
	empty := map[pager.PageID]bool{}
	for {
		for ; i < at.node.numKeys(); i++ {
			key, value, err := at.node.leafAt(i)
			if err != nil {
				return err
			}
			if to != nil && bytes.Compare(key, to) >= 0 {
				return nil
			}
			// Keys that do not go up mean damaged links, perhaps in a circle.
			if last != nil && bytes.Compare(key, last) <= 0 {
				return fmt.Errorf("page %d: %w: key %q after %q", at.id, ErrCorruptNode, key, last)
			}
			last = key
			if !fn(key, value) {
				return nil
			}
		}
		if at.node.numKeys() == 0 { // a circle of empty leaves has no keys to check
			if empty[at.id] {
				return fmt.Errorf("page %d: %w: leaf links go in a circle", at.id, ErrCorruptNode)
			}
			empty[at.id] = true
		}

		next := at.node.link()
		if next == 0 {
			return nil // that was the last leaf
		}
		n, err := t.readNode(next)
		if err != nil {
			return err
		}
		if n.typ() != Leaf {
			return fmt.Errorf("page %d: %w: a leaf links to this %v node", next, ErrCorruptNode, n.typ())
		}
		at, i = step{next, n}, 0
	}
}
