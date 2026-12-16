package btree

import (
	"github.com/heathorjoker/ocky/pager"
)

// Delete removes key, or returns ErrNotFound.
//
// The record is taken out of its leaf. If that leaves the leaf nearly empty,
// it is merged with a neighbor, which takes a separator out of the parent,
// which may then be nearly empty too, and so on up. When the root is left
// with a single child, that child becomes the root: like growing, shrinking
// happens at the top, so every leaf stays at the same depth.
//
// The key may live on as a separator in an inner node. That is fine: it
// still tells smaller keys from bigger ones.
//
// Pages emptied by a merge are not reused yet, so the file does not shrink.
// As with Put, nothing is fsynced.
func (t *Tree) Delete(key []byte) error {
	path, err := t.walk(key)
	if err != nil {
		return err
	}
	leaf := path[len(path)-1].node
	i, found, err := leaf.search(key)
	if err != nil {
		return err
	}
	if !found {
		return ErrNotFound
	}
	if err := leaf.page.RemoveAt(i); err != nil {
		return err
	}

	var changed []step // from the leaf up
	level := len(path) - 1
	for ; level > 0; level-- {
		at, merged, err := t.mergeSmall(path[level], path[level-1].node, key)
		if err != nil {
			return err
		}
		changed = append(changed, at)
		if !merged {
			break // the parent did not change
		}
	}

	oldRoot := t.Root()
	root := oldRoot
	if level == 0 { // the change reached the root
		top := path[0]
		for top.node.typ() == Inner && top.node.numKeys() == 0 {
			// One child left: the root is a signpost with no choice on it.
			only := top.node.link()
			top, err = t.latest(only, changed)
			if err != nil {
				return err
			}
			root = only
		}
		if root == oldRoot {
			changed = append(changed, top)
		}
	}

	// From the leaf up, the opposite of a split: a page takes over its
	// neighbor's records before the parent stops pointing to that neighbor.
	// The neighbor itself is never written, so stopping halfway hides no
	// record.
	for _, c := range changed {
		if err := t.pg.WritePage(c.id, c.node.buf); err != nil {
			return err
		}
	}
	if root != oldRoot {
		return t.pg.SetRoot(root)
	}
	return nil
}

// latest returns node id as it will be after changed is written.
func (t *Tree) latest(id pager.PageID, changed []step) (step, error) {
	for _, c := range changed {
		if c.id == id {
			return c, nil
		}
	}
	n, err := t.readNode(id)
	return step{id, n}, err
}

// mergeSmall merges at, the child of parent on the way to key, with its
// neighbors for as long as it is nearly empty and the result fits in a page.
// It returns the node that holds at's records in the end, and whether it
// merged anything, in which case separators are gone from parent (in RAM).
//
// A nearly empty node whose neighbors are too full simply stays, as in
// Postgres: lookups still work, it only wastes some space.
func (t *Tree) mergeSmall(at step, parent node, key []byte) (step, bool, error) {
	merged := false
	for {
		small, err := at.node.nearlyEmpty()
		if err != nil || !small {
			return at, merged, err
		}
		i, err := parent.childIndex(key)
		if err != nil {
			return at, merged, err
		}

		// Slot s is the separator between a left and a right neighbor.
		// Try the neighbor on the left first, then the one on the right.
		done := false
		for _, s := range []int{i, i + 1} {
			if s < 0 || s >= parent.numKeys() {
				continue
			}
			left, right := at, at
			if s == i {
				left, err = t.child(parent, i-1)
			} else {
				right, err = t.child(parent, i+1)
			}
			if err != nil {
				return at, merged, err
			}
			sep, err := parent.keyAt(s)
			if err != nil {
				return at, merged, err
			}
			both, fits, err := mergeNodes(left.node, right.node, sep)
			if err != nil {
				return at, merged, err
			}
			if !fits {
				continue
			}
			if err := parent.page.RemoveAt(s); err != nil {
				return at, merged, err
			}
			at = step{left.id, both} // the right page is not used any more
			merged, done = true, true
			break
		}
		if !done {
			return at, merged, nil
		}
	}
}

// child reads child i of parent, where -1 is the leftmost one.
func (t *Tree) child(parent node, i int) (step, error) {
	id := parent.link()
	if i >= 0 {
		var err error
		if _, id, err = parent.innerAt(i); err != nil {
			return step{}, err
		}
	}
	n, err := t.readNode(id)
	return step{id, n}, err
}

// mergeNodes returns one node with the records of both, or false if they do
// not fit in a page. sep is the parent's separator between them.
//
// It undoes a split. Between leaves sep is only a copy and is dropped.
// Between inner nodes it comes back down, because right's leftmost child
// needs a separator again.
func mergeNodes(left, right node, sep []byte) (node, bool, error) {
	recs, err := left.records()
	if err != nil {
		return node{}, false, err
	}
	rest, err := right.records()
	if err != nil {
		return node{}, false, err
	}
	link := right.link() // leaves: what comes after right
	if left.typ() == Inner {
		recs = append(recs, innerRecord(sep, right.link()))
		link = left.link()
	}
	recs = append(recs, rest...)
	if entriesSize(recs) > capacity(len(left.buf)) {
		return node{}, false, nil
	}
	both, err := nodeWith(len(left.buf), left.typ(), recs)
	if err != nil {
		return node{}, false, err
	}
	both.setLink(link)
	return both, true, nil
}

// nearlyEmpty reports whether less than a quarter of the node is in use.
//
// A split leaves two nodes that are about half full. If merging started at
// half, one Delete and one Put in turn could merge and split the same page
// over and over.
func (n node) nearlyEmpty() (bool, error) {
	recs, err := n.records()
	return entriesSize(recs) < capacity(len(n.buf))/4, err
}
