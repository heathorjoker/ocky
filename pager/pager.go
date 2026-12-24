// Package pager treats a file as an array of fixed-size pages.
//
// Page N lives at byte offset N × PageSize, so any page can be read or
// written directly without scanning. Higher layers (the B+ tree) refer to
// pages by their PageID, the way programs refer to memory by address.
//
// Every page ends with a 4-byte CRC32-C of the rest of the page:
//
//	┌──────────────────────────────────┬───────┐
//	│        usable bytes (4092)       │ crc32 │
//	└──────────────────────────────────┴───────┘
//
// Callers only ever see the usable bytes; the pager adds the checksum on
// write and verifies it on read.
//
// Page 0 is the header page and belongs to the pager itself. Its usable
// bytes start with:
//
//	offset 0   "OCKYPAGE"   8 bytes   magic
//	offset 8   version      4 bytes   big-endian, currently 1
//	offset 12  page size    4 bytes   big-endian, 4096
//	offset 16  root page    4 bytes   the B+ tree's root, 0 = no tree yet
//	offset 20  zeros                  reserved for later fields
//
// Data pages start at 1.
package pager

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

// PageSize is the size of every page in bytes. 4 KB matches the operating
// system's page size and SQLite's default.
const PageSize = 4096

// checksumSize is the CRC32-C stored at the end of every page.
const checksumSize = 4

// UsableSize is how many bytes of each page callers can use.
const UsableSize = PageSize - checksumSize

// PageID numbers the pages of a file, starting at 0. A uint32 allows
// 4 billion pages, i.e. files up to 16 TB at 4 KB per page.
type PageID uint32

// HeaderPage is the ID of the pager's own header page.
const HeaderPage PageID = 0

const (
	fileMagic   = "OCKYPAGE"
	fileVersion = 1
)

// crcTable selects the CRC32-C (Castagnoli) polynomial, as in the log.
var crcTable = crc32.MakeTable(crc32.Castagnoli)

var (
	// ErrPageOutOfRange means a page ID beyond the end of the file.
	ErrPageOutOfRange = errors.New("page out of range")

	// ErrBadPageSize means a write was given a buffer that is not
	// exactly UsableSize bytes.
	ErrBadPageSize = errors.New("buffer is not exactly one page of usable bytes")

	// ErrChecksum means a page's bytes do not match its stored CRC:
	// the page was damaged after it was written, or torn while being
	// written.
	ErrChecksum = errors.New("page checksum mismatch")

	// ErrNotPageFile means page 0 does not start with the magic bytes.
	ErrNotPageFile = errors.New("not an ocky page file")

	// ErrUnsupportedVersion means the header page has a version this
	// build does not understand.
	ErrUnsupportedVersion = errors.New("unsupported page file version")

	// ErrPageSizeMismatch means the file was written with a different
	// page size than this build uses.
	ErrPageSizeMismatch = errors.New("page size mismatch")

	// ErrHeaderPage means a caller tried to overwrite page 0, which only
	// the pager itself may write.
	ErrHeaderPage = errors.New("page 0 is the header page")

	// ErrReadOnly means a write on a pager opened with OpenReadOnly.
	ErrReadOnly = errors.New("pager is read-only")
)

// Pager reads and writes pages of one file.
//
// A Pager is not safe for concurrent use; the layer above it is
// expected to hold a lock.
type Pager struct {
	f              File
	numPages       uint32
	root           PageID // from the header page; 0 = none
	readOnly       bool
	recoveredBytes int64 // bytes of a partial last page cut off by Open
	strayBytes     int64 // bytes of a partial last page left alone by OpenReadOnly
}

// Open opens the page file at path, creating it if it does not exist.
// A new file gets its header page written and synced; an existing file
// must have a valid header page.
//
// If the file ends with a partial page, Open cuts it off. Only Allocate
// (and header creation) ever grows the file, so a partial page is an
// allocation that was interrupted before it returned: no caller ever got
// that page ID, and nothing is lost by removing it. RecoveredBytes reports
// how much was cut.
//
// Unlike the log, the file is opened WITHOUT O_APPEND: pages are written
// at their own offsets, anywhere in the file.
func Open(path string) (*Pager, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	p, err := open(f, false)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return p, nil
}

// File is what the pager needs from a file. *os.File is one; tests use files
// that pretend to lose writes in a power cut.
type File interface {
	io.ReaderAt
	io.WriterAt
	Stat() (os.FileInfo, error)
	Truncate(size int64) error
	Sync() error
	Close() error
}

// OpenFile is Open for a file that is already open.
func OpenFile(f File) (*Pager, error) { return open(f, false) }

// OpenReadOnly opens an existing page file for reading only, for tools that
// look at a file without changing it.
//
// The file is opened O_RDONLY, so the operating system itself refuses
// writes. Nothing is repaired: a partial last page stays in the file and is
// reported by StrayBytes instead of being cut off. A missing file is an
// error, not created. WritePage, Allocate and Sync return ErrReadOnly.
func OpenReadOnly(path string) (*Pager, error) {
	f, err := os.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	p, err := open(f, true)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return p, nil
}

func open(f File, readOnly bool) (*Pager, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	p := &Pager{f: f, numPages: uint32(size / PageSize), readOnly: readOnly}

	// Before cutting anything off, make sure this is our file and not, say,
	// an ocky log that someone passed by mistake.
	if err := checkStart(f, size); err != nil {
		return nil, err
	}

	if partial := size % PageSize; partial != 0 {
		if readOnly {
			p.strayBytes = partial // report it, leave the file alone
		} else {
			if err := f.Truncate(size - partial); err != nil {
				return nil, err
			}
			if err := f.Sync(); err != nil {
				return nil, err
			}
			p.recoveredBytes = partial
		}
	}

	switch {
	case p.numPages > 0:
		err = p.checkHeader()
	case readOnly:
		// A new file gets its header written, but read-only cannot write.
		err = fmt.Errorf("%w: file is %d bytes, smaller than one page", ErrNotPageFile, size)
	default:
		err = p.writeHeader()
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// RepairHeader writes a known good header page over a damaged one and waits
// until it is on disk. usable is its usable bytes, as HeaderBytes builds them,
// taken from somewhere safe such as a write-ahead log.
//
// It still refuses a file that does not start like an ocky page file.
func RepairHeader(path string, usable []byte) error {
	if _, err := HeaderRoot(usable); err != nil {
		return fmt.Errorf("repair header: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err := checkStart(f, info.Size()); err != nil {
		return err
	}
	if _, err := f.WriteAt(seal(usable), 0); err != nil {
		return fmt.Errorf("repair header: %w", err)
	}
	return f.Sync()
}

// checkStart looks only at the first bytes of the file. They must be the
// magic, or as much of it as was written before a crash: header creation
// that was interrupted can leave a short file or zeros.
func checkStart(f File, size int64) error {
	start := make([]byte, min(size, int64(len(fileMagic))))
	if _, err := f.ReadAt(start, 0); err != nil {
		return err
	}
	if size < PageSize && bytes.Equal(start, make([]byte, len(start))) {
		return nil
	}
	if !bytes.HasPrefix([]byte(fileMagic), start) {
		return fmt.Errorf("%w: first bytes are %q", ErrNotPageFile, start)
	}
	return nil
}

// RecoveredBytes reports how many bytes of a partial last page Open cut
// off, or 0 if the file was clean.
func (p *Pager) RecoveredBytes() int64 {
	return p.recoveredBytes
}

// StrayBytes reports how many bytes of a partial last page OpenReadOnly
// found and left in the file, or 0 if the file was clean. Open would cut
// them off.
func (p *Pager) StrayBytes() int64 {
	return p.strayBytes
}

// seal returns a full page: the usable bytes followed by their CRC.
func seal(usable []byte) []byte {
	buf := make([]byte, PageSize)
	copy(buf, usable)
	binary.BigEndian.PutUint32(buf[UsableSize:], crc32.Checksum(buf[:UsableSize], crcTable))
	return buf
}

// verify checks a full page's CRC and returns its usable bytes.
func verify(id PageID, buf []byte) ([]byte, error) {
	stored := binary.BigEndian.Uint32(buf[UsableSize:])
	computed := crc32.Checksum(buf[:UsableSize], crcTable)
	if stored != computed {
		return nil, fmt.Errorf("page %d: %w: stored %08x, computed %08x", id, ErrChecksum, stored, computed)
	}
	return buf[:UsableSize], nil
}

// encodeHeader builds the usable bytes of the header page.
func encodeHeader(root PageID) []byte {
	buf := make([]byte, UsableSize)
	copy(buf[0:8], fileMagic)
	binary.BigEndian.PutUint32(buf[8:12], fileVersion)
	binary.BigEndian.PutUint32(buf[12:16], PageSize)
	binary.BigEndian.PutUint32(buf[16:20], uint32(root))
	return buf
}

// HeaderBytes returns what page 0 holds when the tree's root is root, for a
// log that keeps copies of changed pages.
func HeaderBytes(root PageID) []byte { return encodeHeader(root) }

// writeHeader turns a brand-new empty file into a one-page file holding
// the header page, and makes sure it is on disk.
func (p *Pager) writeHeader() error {
	if _, err := p.f.WriteAt(seal(encodeHeader(0)), 0); err != nil {
		return err
	}
	p.numPages = 1
	return p.f.Sync()
}

// checkHeader validates page 0 of an existing file.
//
// The magic is checked before the checksum, so that opening some
// unrelated file says "not an ocky page file" rather than "checksum
// mismatch".
func (p *Pager) checkHeader() error {
	raw, err := p.readRaw(HeaderPage)
	if err != nil {
		return err
	}
	if !bytes.Equal(raw[0:8], []byte(fileMagic)) {
		return fmt.Errorf("%w: first bytes are %q", ErrNotPageFile, raw[0:8])
	}
	buf, err := verify(HeaderPage, raw)
	if err != nil {
		return err
	}
	p.root, err = HeaderRoot(buf)
	return err
}

// HeaderRoot checks the usable bytes of a header page and returns the root's
// page ID stored there, or 0 if there is no tree yet. It is the counterpart
// of HeaderBytes.
func HeaderRoot(buf []byte) (PageID, error) {
	if len(buf) != UsableSize {
		return 0, fmt.Errorf("header page: %w (got %d bytes, want %d)", ErrBadPageSize, len(buf), UsableSize)
	}
	if !bytes.Equal(buf[0:8], []byte(fileMagic)) {
		return 0, fmt.Errorf("%w: first bytes are %q", ErrNotPageFile, buf[0:8])
	}
	if v := binary.BigEndian.Uint32(buf[8:12]); v != fileVersion {
		return 0, fmt.Errorf("%w: file is version %d, this build reads version %d", ErrUnsupportedVersion, v, fileVersion)
	}
	if ps := binary.BigEndian.Uint32(buf[12:16]); ps != PageSize {
		return 0, fmt.Errorf("%w: file uses %d-byte pages, this build uses %d", ErrPageSizeMismatch, ps, PageSize)
	}
	// Files from before this field existed have zeros here: no tree.
	return PageID(binary.BigEndian.Uint32(buf[16:20])), nil
}

// Root returns the page ID of the tree's root as stored in the header page,
// or 0 if the file holds no tree yet.
func (p *Pager) Root() PageID { return p.root }

// SetRoot stores the root's page ID in the header page. Like WritePage, it
// does not fsync.
func (p *Pager) SetRoot(id PageID) error {
	if p.readOnly {
		return ErrReadOnly
	}
	if id == HeaderPage || uint32(id) >= p.numPages {
		return fmt.Errorf("set root to page %d: %w (file has %d pages)", id, ErrPageOutOfRange, p.numPages)
	}
	if _, err := p.f.WriteAt(seal(encodeHeader(id)), offset(HeaderPage)); err != nil {
		return fmt.Errorf("set root to page %d: %w", id, err)
	}
	p.root = id
	return nil
}

// NumPages returns how many pages the file holds, including the header
// page.
func (p *Pager) NumPages() uint32 {
	return p.numPages
}

// UsableSize returns how many bytes of each page callers can use.
func (p *Pager) UsableSize() int { return UsableSize }

// offset returns where page id starts in the file.
func offset(id PageID) int64 {
	return int64(id) * PageSize
}

// readRaw returns the full page id, checksum included, unverified.
func (p *Pager) readRaw(id PageID) ([]byte, error) {
	if uint32(id) >= p.numPages {
		return nil, fmt.Errorf("read page %d: %w (file has %d pages)", id, ErrPageOutOfRange, p.numPages)
	}
	buf := make([]byte, PageSize)
	// ReadAt reads at an absolute offset without moving any file cursor.
	// Unlike Read, it returns an error whenever it reads fewer bytes than
	// asked, so no io.ReadFull loop is needed.
	if _, err := p.f.ReadAt(buf, offset(id)); err != nil {
		return nil, fmt.Errorf("read page %d: %w", id, err)
	}
	return buf, nil
}

// ReadPage returns the UsableSize bytes of page id, after checking the
// page's CRC.
func (p *Pager) ReadPage(id PageID) ([]byte, error) {
	raw, err := p.readRaw(id)
	if err != nil {
		return nil, err
	}
	return verify(id, raw)
}

// WritePage overwrites page id with data, which must be exactly
// UsableSize bytes; the pager appends the checksum. The page must already
// exist; use Allocate to add pages. Page 0 is the header page and cannot
// be written through WritePage.
//
// WritePage does not fsync. The caller decides when data must be durable
// (later, only after the matching WAL record is on disk) and calls Sync.
func (p *Pager) WritePage(id PageID, data []byte) error {
	if p.readOnly {
		return ErrReadOnly
	}
	if len(data) != UsableSize {
		return fmt.Errorf("write page %d: %w (got %d bytes, want %d)", id, ErrBadPageSize, len(data), UsableSize)
	}
	if id == HeaderPage {
		return ErrHeaderPage
	}
	if uint32(id) >= p.numPages {
		return fmt.Errorf("write page %d: %w (file has %d pages)", id, ErrPageOutOfRange, p.numPages)
	}
	if _, err := p.f.WriteAt(seal(data), offset(id)); err != nil {
		return fmt.Errorf("write page %d: %w", id, err)
	}
	return nil
}

// Allocate adds a new zero-filled page at the end of the file and
// returns its ID. The new page carries a valid checksum, so it can be
// read right away.
func (p *Pager) Allocate() (PageID, error) {
	if p.readOnly {
		return 0, ErrReadOnly
	}
	id := PageID(p.numPages)
	if _, err := p.f.WriteAt(seal(make([]byte, UsableSize)), offset(id)); err != nil {
		return 0, fmt.Errorf("allocate page %d: %w", id, err)
	}
	p.numPages++
	return id, nil
}

// Sync forces all written pages to disk.
func (p *Pager) Sync() error {
	if p.readOnly {
		return ErrReadOnly
	}
	return p.f.Sync()
}

// Close closes the file. It does not sync; call Sync first if needed.
func (p *Pager) Close() error {
	return p.f.Close()
}
