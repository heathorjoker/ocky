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
// position, so a record can move inside the page (step 6, compaction) while
// its slot number, and so its record ID (page, slot), stays the same.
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

// FreeSpace returns the number of unused bytes between the slot array and
// the records. Inserting a record of n bytes needs n + 4 of them: the
// record plus its slot.
func (p Page) FreeSpace() int {
	return p.freeEnd() - (headerSize + p.NumSlots()*slotSize)
}

// Insert stores rec in the page and returns its slot number. Slot numbers
// count up from 0 in insertion order.
func (p Page) Insert(rec []byte) (int, error) {
	need := len(rec) + slotSize
	if free := p.FreeSpace(); need > free {
		return 0, fmt.Errorf("%w: need %d bytes, %d free", ErrPageFull, need, free)
	}
	n := p.NumSlots()
	off := p.freeEnd() - len(rec) // the record goes just before the last one
	copy(p.buf[off:], rec)
	p.setSlot(n, off, len(rec))
	p.setFreeEnd(off)
	p.setNumSlots(n + 1)
	return n, nil
}

// Get returns a copy of the record in slot i.
//
// It copies so the caller can keep the record after the page buffer is
// reused or changed.
func (p Page) Get(i int) ([]byte, error) {
	if i < 0 || i >= p.NumSlots() {
		return nil, fmt.Errorf("%w: slot %d, page has %d", ErrBadSlot, i, p.NumSlots())
	}
	off, length := p.slot(i)
	rec := make([]byte, length)
	copy(rec, p.buf[off:off+length])
	return rec, nil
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

func (p Page) setSlot(i, off, length int) {
	s := p.buf[slotPos(i):]
	binary.BigEndian.PutUint16(s[0:2], uint16(off))
	binary.BigEndian.PutUint16(s[2:4], uint16(length))
}
