// Package btree is a B+ tree stored in pages: one node per page, child
// pointers are page IDs.
//
// A node is a brick 4 slotted page with an 8-byte node header in front:
//
//	offset 0   type      1 byte    1 = leaf, 2 = inner
//	offset 1   reserved  3 bytes   zeros
//	offset 4   link      4 bytes   leaf: next leaf's page ID (0 = none)
//	                               inner: leftmost child's page ID
//	offset 8   slotted page
//
// Slots are kept sorted by key (InsertAt and RemoveAt, never Insert and
// Delete), so a binary search over slot numbers finds a key.
//
// Records inside a node, numbers big-endian:
//
//	leaf:   key len (2) | key | value
//	inner:  key len (2) | key | child page ID (4)
//
// An inner node with n records has n+1 children: link holds the keys below
// record 0's key, and record i's child holds the keys from record i's key up
// to (not including) record i+1's key.
//
// Keys are compared as raw bytes, so "Bob" < "alice" and "10" < "9".
package btree

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/heathorjoker/ocky/page"
	"github.com/heathorjoker/ocky/pager"
)

// NodeType says whether a node is a leaf or an inner node.
type NodeType byte

const (
	Leaf  NodeType = 1
	Inner NodeType = 2
)

func (t NodeType) String() string {
	switch t {
	case Leaf:
		return "leaf"
	case Inner:
		return "inner"
	}
	return fmt.Sprintf("NodeType(%d)", byte(t))
}

const (
	nodeHeaderSize = 8 // type(1) + reserved(3) + link(4)
	keyLenSize     = 2
	childSize      = 4
	slotSize       = 4 // what the slotted page adds per record

	// maxRecord is the biggest record a node accepts. A record and its
	// 4-byte slot may take at most a quarter of the node's 4080 bytes (what
	// is left after the node header and the 4-byte slotted page header), so
	// a full node can always be split into two halves with room to spare.
	maxRecord = (pager.UsableSize-nodeHeaderSize-4)/4 - slotSize
)

var (
	// ErrCorruptNode means a page does not hold a valid node: an unknown
	// type, or a record too short for its own key length.
	ErrCorruptNode = errors.New("corrupt b+ tree node")

	// ErrRecordTooLarge means a key and value that together take more than
	// a quarter of a page.
	ErrRecordTooLarge = errors.New("record too large")
)

// node is a view of one node's bytes, like page.Page: it holds no state
// of its own.
type node struct {
	buf  []byte
	page page.Page
}

// initNode formats buf (normally pager.UsableSize bytes) as an empty node
// of type t. Any previous contents are erased.
func initNode(buf []byte, t NodeType) node {
	clear(buf[:nodeHeaderSize])
	buf[0] = byte(t)
	return node{buf: buf, page: page.Init(buf[nodeHeaderSize:])}
}

// wrapNode returns a view of a node read back from disk, checking its type
// and its slotted page.
func wrapNode(buf []byte) (node, error) {
	if len(buf) < nodeHeaderSize {
		return node{}, fmt.Errorf("%w: buffer of %d bytes", ErrCorruptNode, len(buf))
	}
	if t := NodeType(buf[0]); t != Leaf && t != Inner {
		return node{}, fmt.Errorf("%w: type byte %d", ErrCorruptNode, buf[0])
	}
	p, err := page.Wrap(buf[nodeHeaderSize:])
	if err != nil {
		return node{}, err
	}
	return node{buf: buf, page: p}, nil
}

func (n node) typ() NodeType { return NodeType(n.buf[0]) }

// link returns the next leaf (leaf) or the leftmost child (inner).
func (n node) link() pager.PageID {
	return pager.PageID(binary.BigEndian.Uint32(n.buf[4:8]))
}

func (n node) setLink(id pager.PageID) {
	binary.BigEndian.PutUint32(n.buf[4:8], uint32(id))
}

// numKeys returns how many records the node holds.
func (n node) numKeys() int { return n.page.NumSlots() }

// record returns the raw record in slot i and splits off its key.
func (n node) record(i int) (key, rest []byte, err error) {
	rec, err := n.page.Get(i)
	if err != nil {
		return nil, nil, err
	}
	if len(rec) < keyLenSize {
		return nil, nil, fmt.Errorf("%w: slot %d is %d bytes", ErrCorruptNode, i, len(rec))
	}
	kl := int(binary.BigEndian.Uint16(rec))
	if keyLenSize+kl > len(rec) {
		return nil, nil, fmt.Errorf("%w: slot %d key length %d, record %d bytes", ErrCorruptNode, i, kl, len(rec))
	}
	return rec[keyLenSize : keyLenSize+kl], rec[keyLenSize+kl:], nil
}

// keyAt returns the key in slot i.
func (n node) keyAt(i int) ([]byte, error) {
	key, _, err := n.record(i)
	return key, err
}

// leafAt returns the key and value in slot i of a leaf.
func (n node) leafAt(i int) (key, value []byte, err error) {
	return n.record(i)
}

// innerAt returns the key and child page ID in slot i of an inner node.
func (n node) innerAt(i int) (key []byte, child pager.PageID, err error) {
	key, rest, err := n.record(i)
	if err != nil {
		return nil, 0, err
	}
	if len(rest) != childSize {
		return nil, 0, fmt.Errorf("%w: slot %d has %d bytes after the key, want %d", ErrCorruptNode, i, len(rest), childSize)
	}
	return key, pager.PageID(binary.BigEndian.Uint32(rest)), nil
}

// search looks for key with a binary search over the sorted slots.
//
// If key is in the node it returns its slot and true. If not, it returns
// false and the slot where key belongs: the first slot with a bigger key,
// or numKeys() if every key is smaller.
func (n node) search(key []byte) (int, bool, error) {
	lo, hi := 0, n.numKeys() // the answer is always in lo..hi
	for lo < hi {
		mid := (lo + hi) / 2
		k, err := n.keyAt(mid)
		if err != nil {
			return 0, false, err
		}
		switch bytes.Compare(key, k) {
		case 0:
			return mid, true, nil
		case -1: // key is smaller: it belongs at mid or to the left
			hi = mid
		case 1: // key is bigger: it belongs to the right of mid
			lo = mid + 1
		}
	}
	return lo, false, nil
}

// childFor returns the child of an inner node to follow when looking for
// key: the child of the last separator <= key, or the leftmost child if
// key is smaller than every separator.
func (n node) childFor(key []byte) (pager.PageID, error) {
	i, found, err := n.search(key)
	if err != nil {
		return 0, err
	}
	if !found {
		i-- // search gave the first bigger separator; we want the one before
	}
	if i < 0 {
		return n.link(), nil
	}
	_, child, err := n.innerAt(i)
	return child, err
}

// records returns a copy of every record, in slot order.
func (n node) records() ([][]byte, error) {
	recs := make([][]byte, n.numKeys())
	for i := range recs {
		rec, err := n.page.Get(i)
		if err != nil {
			return nil, err
		}
		recs[i] = rec
	}
	return recs, nil
}

// nodeWith builds a new node in RAM holding recs, which must be sorted.
func nodeWith(t NodeType, recs [][]byte) (node, error) {
	n := initNode(make([]byte, pager.UsableSize), t)
	for i, rec := range recs {
		if err := n.page.InsertAt(i, rec); err != nil {
			return node{}, err
		}
	}
	return n, nil
}

// entrySize is what a record takes up in a page, its slot included.
func entrySize(rec []byte) int { return len(rec) + slotSize }

// roomFor returns page.ErrPageFull unless an inner node has room for one
// more separator key and its child.
func (n node) roomFor(sep []byte) error {
	need := keyLenSize + len(sep) + childSize + slotSize
	if free := n.page.FreeSpace(); need > free {
		return fmt.Errorf("inner node: %w: need %d bytes, %d free", page.ErrPageFull, need, free)
	}
	return nil
}

// addChild adds a separator to an inner node: child holds the keys from sep
// up to the next separator.
func (n node) addChild(sep []byte, child pager.PageID) error {
	i, found, err := n.search(sep)
	if err != nil {
		return err
	}
	if found {
		return fmt.Errorf("%w: separator %q already there", ErrCorruptNode, sep)
	}
	rec, err := innerRecord(sep, child)
	if err != nil {
		return err
	}
	return n.page.InsertAt(i, rec)
}

// checkSize returns an error unless key and value make a record of at most
// maxRecord bytes. The key alone must also fit in an inner record, because a
// leaf split copies a key up into the parent.
func checkSize(key, value []byte) error {
	if size := keyLenSize + len(key) + max(len(value), childSize); size > maxRecord {
		return fmt.Errorf("%w: key %d bytes, value %d bytes", ErrRecordTooLarge, len(key), len(value))
	}
	return nil
}

// leafRecord encodes a leaf record: key len | key | value.
func leafRecord(key, value []byte) ([]byte, error) {
	if err := checkSize(key, value); err != nil {
		return nil, err
	}
	return encodeRecord(key, value), nil
}

// innerRecord encodes an inner record: key len | key | child page ID.
func innerRecord(key []byte, child pager.PageID) ([]byte, error) {
	if err := checkSize(key, nil); err != nil {
		return nil, err
	}
	return encodeRecord(key, binary.BigEndian.AppendUint32(nil, uint32(child))), nil
}

func encodeRecord(key, rest []byte) []byte {
	rec := make([]byte, 0, keyLenSize+len(key)+len(rest))
	rec = binary.BigEndian.AppendUint16(rec, uint16(len(key)))
	rec = append(rec, key...)
	return append(rec, rest...)
}
