// Package page arranges variable-size records inside one fixed-size page:
// the slotted page layout used by SQLite, Postgres and InnoDB.
//
// It works on a byte slice (normally the UsableSize bytes the pager returns)
// and never touches a file. Everything it needs, including the record count,
// is stored inside those bytes, so a page written to disk and read back later
// is understood again without any extra state.
//
// Layout (all numbers big-endian uint16):
//
//	offset 0   numSlots   how many slots exist
//	offset 2   freeEnd    where the record area starts
//	offset 4   slot 0     offset(2) + length(2)
//	offset 8   slot 1
//	...
//	           free space
//	freeEnd    records, newest first, growing toward the start
//	len(buf)   end of page
//
//	┌────────┬──────────────────┬─────── free ───────┬──────────┬──────────┐
//	│ header │ slot0 slot1 ...→ │                    │ ←record1 │ record0  │
//	└────────┴──────────────────┴────────────────────┴──────────┴──────────┘
//
// The slot array grows forward and the records grow backward, so the page is
// full only when the two meet, however many or however big the records are.
//
// A record is reached by its slot number. The slot holds the record's
// position, so a record can move inside the page (compaction) while its slot
// number, and so its record ID (page, slot), stays the same.
//
// Deleting a record sets its slot to (0, 0), an empty slot, and leaves a hole
// where the record was. The slot stays so the numbers of later slots do not
// shift; a later Insert reuses it. Holes are only reclaimed when an Insert
// needs them: if the record does not fit in the free gap but would fit in
// gap + holes, Insert first compacts the page, sliding the live records
// together at the end so all free bytes form one gap again.
package page

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	headerSize = 4 // numSlots(2) + freeEnd(2)
	slotSize   = 4 // offset(2) + length(2)
)

var (
	// ErrPageFull means the record plus its slot does not fit in the free
	// space. The caller puts the record in another page.
	ErrPageFull = errors.New("page full")

	// ErrBadSlot means a slot number that does not exist in this page.
	ErrBadSlot = errors.New("no such slot")

	// ErrDeleted means the slot exists but its record was deleted.
	ErrDeleted = errors.New("slot is deleted")

	// ErrCorrupt means the page's header or slots point outside the page.
	// A checksum catches damage on disk; this catches a page that was never
	// initialized as a slotted page, or a bug that wrote nonsense.
	ErrCorrupt = errors.New("corrupt slotted page")
)

// Page is a view of one slotted page. It holds no state of its own: every
// method reads or writes the underlying bytes directly.
type Page struct {
	buf []byte
}

// Init formats buf as an empty slotted page and returns it. Any previous
// contents are erased.
//
// buf must be at least the header size and at most 65535 bytes, because
// offsets are stored as uint16.
func Init(buf []byte) Page {
	if len(buf) < headerSize || len(buf) > math.MaxUint16 {
		panic(fmt.Sprintf("page: buffer of %d bytes cannot hold a slotted page", len(buf)))
	}
	clear(buf)
	p := Page{buf: buf}
	p.setNumSlots(0)
	p.setFreeEnd(len(buf))
	return p
}

// Wrap returns a view of a slotted page that was initialized earlier, for
// example one just read back from disk. It checks that the header and every
// slot point inside the page, so later methods can trust them.
func Wrap(buf []byte) (Page, error) {
	if len(buf) < headerSize || len(buf) > math.MaxUint16 {
		return Page{}, fmt.Errorf("%w: buffer of %d bytes", ErrCorrupt, len(buf))
	}
	p := Page{buf: buf}
	n := p.NumSlots()
	slotsEnd := headerSize + n*slotSize
	freeEnd := p.freeEnd()
	if freeEnd < slotsEnd || freeEnd > len(buf) {
		return Page{}, fmt.Errorf("%w: freeEnd %d outside [%d, %d]", ErrCorrupt, freeEnd, slotsEnd, len(buf))
	}
	for i := range n {
		off, length := p.slot(i)
		if off == 0 && length == 0 {
			continue // empty slot
		}
		if off < freeEnd || off+length > len(buf) {
			return Page{}, fmt.Errorf("%w: slot %d points to bytes %d..%d, record area is %d..%d",
				ErrCorrupt, i, off, off+length, freeEnd, len(buf))
		}
	}
	return p, nil
}

// NumSlots returns how many slots the page has.
func (p Page) NumSlots() int {
	return int(binary.BigEndian.Uint16(p.buf[0:2]))
}

// FreeSpace returns how many bytes an Insert can use: the gap between the
// slot array and the records, plus the holes left by deleted records.
// Inserting a record of n bytes needs n of them, plus 4 for a new slot
// unless an empty slot is reused.
func (p Page) FreeSpace() int {
	return p.gap() + p.holes()
}

// gap returns the unused bytes between the slot array and the records:
// the only place Insert writes to.
func (p Page) gap() int {
	return p.freeEnd() - (headerSize + p.NumSlots()*slotSize)
}

// holes returns the bytes inside the record area that belong to no live
// record: the record area's size minus the live records' lengths.
func (p Page) holes() int {
	live := 0
	for i := range p.NumSlots() {
		_, length := p.slot(i)
		live += length
	}
	return len(p.buf) - p.freeEnd() - live
}

// Insert stores rec in the page and returns its slot number. It reuses the
// first empty slot if there is one; otherwise it adds a slot, so slot
// numbers count up from 0 in insertion order.
//
// If the record does not fit in the gap but does fit once the holes are
// counted, Insert compacts the page first.
func (p Page) Insert(rec []byte) (int, error) {
	slot, reuse := p.emptySlot()
	need := len(rec)
	if !reuse {
		need += slotSize
	}
	if free := p.FreeSpace(); need > free {
		return 0, fmt.Errorf("%w: need %d bytes, %d free", ErrPageFull, need, free)
	}
	if need > p.gap() {
		p.Compact()
	}
	off := p.freeEnd() - len(rec) // the record goes just before the last one
	copy(p.buf[off:], rec)
	p.setFreeEnd(off)
	if !reuse {
		p.setNumSlots(slot + 1)
	}
	p.setSlot(slot, off, len(rec))
	return slot, nil
}

// emptySlot returns the first empty slot and true, or the next new slot
// number and false if every slot is in use.
func (p Page) emptySlot() (int, bool) {
	n := p.NumSlots()
	for i := range n {
		if p.isEmpty(i) {
			return i, true
		}
	}
	return n, false
}

// Delete removes the record in slot i. The slot becomes empty and stays, so
// other slot numbers do not change; the record's bytes become a hole until
// the page is compacted.
func (p Page) Delete(i int) error {
	if err := p.checkSlot(i); err != nil {
		return err
	}
	p.setSlot(i, 0, 0)
	return nil
}

// Compact slides all live records together at the end of the page, so the
// holes left by deletes join the gap. Records keep their slot numbers; only
// the offsets stored in the slots change. Freed bytes are zeroed, so deleted
// data does not linger in the file.
//
// Insert calls Compact when it needs the space; callers rarely need to.
func (p Page) Compact() {
	n := p.NumSlots()
	tmp := make([]byte, len(p.buf))
	off := len(p.buf)
	for i := range n {
		if p.isEmpty(i) {
			continue
		}
		old, length := p.slot(i)
		off -= length
		copy(tmp[off:], p.buf[old:old+length])
		p.setSlot(i, off, length)
	}
	slotsEnd := headerSize + n*slotSize
	clear(p.buf[slotsEnd:off])
	copy(p.buf[off:], tmp[off:])
	p.setFreeEnd(off)
}

// Get returns a copy of the record in slot i.
//
// It copies so the caller can keep the record after the page buffer is
// reused or changed.
func (p Page) Get(i int) ([]byte, error) {
	if err := p.checkSlot(i); err != nil {
		return nil, err
	}
	off, length := p.slot(i)
	rec := make([]byte, length)
	copy(rec, p.buf[off:off+length])
	return rec, nil
}

// checkSlot returns an error unless slot i exists and holds a record.
func (p Page) checkSlot(i int) error {
	if i < 0 || i >= p.NumSlots() {
		return fmt.Errorf("%w: slot %d, page has %d", ErrBadSlot, i, p.NumSlots())
	}
	if p.isEmpty(i) {
		return fmt.Errorf("%w: slot %d", ErrDeleted, i)
	}
	return nil
}

// InsertAt stores rec in a new slot at position i, shifting slots i, i+1,
// ... one place to the right. Only the 4-byte slots move; the record bytes
// stay where they are.
//
// This is for callers that keep slots in an order of their own, such as a
// B+ tree node keeping them sorted by key. Unlike Insert it never reuses an
// empty slot, and it changes the slot numbers of every record after i, so
// (page, slot) is no longer a stable record ID for those records. Mixing it
// with Insert and Delete on the same page breaks the order; use RemoveAt.
//
// i may be NumSlots(), to append.
func (p Page) InsertAt(i int, rec []byte) error {
	n := p.NumSlots()
	if i < 0 || i > n {
		return fmt.Errorf("%w: insert at %d, page has %d", ErrBadSlot, i, n)
	}
	need := len(rec) + slotSize
	if free := p.FreeSpace(); need > free {
		return fmt.Errorf("%w: need %d bytes, %d free", ErrPageFull, need, free)
	}
	if need > p.gap() {
		p.Compact()
	}
	off := p.freeEnd() - len(rec)
	copy(p.buf[off:], rec)
	p.setFreeEnd(off)
	// Open a hole at slot i by moving slots i..n-1 one slot to the right.
	copy(p.buf[slotPos(i+1):slotPos(n+1)], p.buf[slotPos(i):slotPos(n)])
	p.setNumSlots(n + 1)
	p.setSlot(i, off, len(rec))
	return nil
}

// RemoveAt deletes the record in slot i and shifts the later slots one place
// to the left, so no empty slot is left behind and the remaining slots keep
// their order. The record's bytes become a hole, as with Delete.
//
// It is the counterpart of InsertAt: it renumbers every record after i.
func (p Page) RemoveAt(i int) error {
	if err := p.checkSlot(i); err != nil {
		return err
	}
	n := p.NumSlots()
	copy(p.buf[slotPos(i):slotPos(n-1)], p.buf[slotPos(i+1):slotPos(n)])
	clear(p.buf[slotPos(n-1):slotPos(n)])
	p.setNumSlots(n - 1)
	return nil
}

// --- raw field access -------------------------------------------------

func (p Page) setNumSlots(n int) {
	binary.BigEndian.PutUint16(p.buf[0:2], uint16(n))
}

func (p Page) freeEnd() int {
	return int(binary.BigEndian.Uint16(p.buf[2:4]))
}

func (p Page) setFreeEnd(off int) {
	binary.BigEndian.PutUint16(p.buf[2:4], uint16(off))
}

// slotPos returns where slot i's 4 bytes start.
func slotPos(i int) int {
	return headerSize + i*slotSize
}

func (p Page) slot(i int) (off, length int) {
	s := p.buf[slotPos(i):]
	return int(binary.BigEndian.Uint16(s[0:2])), int(binary.BigEndian.Uint16(s[2:4]))
}

// isEmpty reports whether slot i is empty (deleted). A live record's offset
// is never 0, because offset 0 is the page header.
func (p Page) isEmpty(i int) bool {
	off, length := p.slot(i)
	return off == 0 && length == 0
}

func (p Page) setSlot(i, off, length int) {
	s := p.buf[slotPos(i):]
	binary.BigEndian.PutUint16(s[0:2], uint16(off))
	binary.BigEndian.PutUint16(s[2:4], uint16(length))
}
