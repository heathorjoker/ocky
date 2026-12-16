package btree

import (
	"slices"

	"github.com/heathorjoker/ocky/pager"
)

// Splitting happens entirely in RAM: each function takes a full node and the
// record that did not fit, and returns two new nodes plus the separator key
// for the parent. The caller gives the right one a page and writes both.

// splitLeaf shares a leaf's records, plus rec in slot i, between two leaves.
//
// The separator is the right leaf's first key. It is COPIED up: the leaf
// keeps it, because leaves hold every real record.
func splitLeaf(n node, i int, rec []byte) (left, right node, sep []byte, err error) {
	recs, err := n.records()
	if err != nil {
		return
	}
	recs = slices.Insert(recs, i, rec)
	cut := cutLeaf(recs)
	if left, err = nodeWith(len(n.buf), Leaf, recs[:cut]); err != nil {
		return
	}
	if right, err = nodeWith(len(n.buf), Leaf, recs[cut:]); err != nil {
		return
	}
	right.setLink(n.link()) // the next leaf; left's link needs right's page ID
	sep, err = right.keyAt(0)
	return
}

// splitInner shares an inner node's separators, plus rec in slot i, between
// two inner nodes.
//
// The middle separator MOVES up: it is only a signpost, so neither half
// keeps it. Its child holds the keys from that separator on, which makes it
// the leftmost child of the right half.
func splitInner(n node, i int, rec []byte) (left, right node, sep []byte, err error) {
	recs, err := n.records()
	if err != nil {
		return
	}
	recs = slices.Insert(recs, i, rec)
	mid := cutInner(recs)
	if left, err = nodeWith(len(n.buf), Inner, recs[:mid]); err != nil {
		return
	}
	if right, err = nodeWith(len(n.buf), Inner, recs[mid+1:]); err != nil {
		return
	}
	// Decode the middle record by putting it in a node of its own.
	middle, err := nodeWith(len(n.buf), Inner, recs[mid:mid+1])
	if err != nil {
		return
	}
	var child pager.PageID
	if sep, child, err = middle.innerAt(0); err != nil {
		return
	}
	left.setLink(n.link())
	right.setLink(child)
	return
}

// cutLeaf returns where to cut recs so that recs[:cut] and recs[cut:] are as
// even in bytes as possible. Records differ in size, so half the bytes is
// not always half the records.
func cutLeaf(recs [][]byte) int {
	return evenest(recs, 1, len(recs)-1, func(left, _, right int) int {
		return max(left, right)
	})
}

// cutInner returns which record moves up so that the ones before it and the
// ones after it are as even in bytes as possible.
func cutInner(recs [][]byte) int {
	return evenest(recs, 1, len(recs)-2, func(left, at, right int) int {
		return max(left, right-at)
	})
}

// evenest returns the i in first..last with the lowest cost. cost gets the
// bytes before record i, the bytes of record i, and the bytes from record i
// to the end.
func evenest(recs [][]byte, first, last int, cost func(left, at, right int) int) int {
	total := 0
	for _, r := range recs {
		total += entrySize(r)
	}
	best, bestCost := first, -1
	left := 0
	for i, r := range recs {
		if i >= first && i <= last {
			if c := cost(left, entrySize(r), total-left); bestCost < 0 || c < bestCost {
				best, bestCost = i, c
			}
		}
		left += entrySize(r)
	}
	return best
}
