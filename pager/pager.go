// Package pager treats a file as an array of fixed-size pages.
//
// Page N lives at byte offset N × PageSize, so any page can be read or
// written directly without scanning. Higher layers (the B+ tree) refer to
// pages by their PageID, the way programs refer to memory by address.
package pager

import (
	"errors"
	"fmt"
	"os"
)

// PageSize is the size of every page in bytes. 4 KB matches the operating
// system's page size and SQLite's default.
const PageSize = 4096

// PageID numbers the pages of a file, starting at 0. A uint32 allows
// 4 billion pages, i.e. files up to 16 TB at 4 KB per page.
type PageID uint32

var (
	// ErrPageOutOfRange means a page ID beyond the end of the file.
	ErrPageOutOfRange = errors.New("page out of range")

	// ErrBadPageSize means a write was given a buffer that is not
	// exactly PageSize bytes.
	ErrBadPageSize = errors.New("buffer is not exactly one page")

	// ErrPartialPage means the file length is not a whole number of
	// pages, typically because a crash cut off the last page while it
	// was being added.
	ErrPartialPage = errors.New("file ends with a partial page")
)

// Pager reads and writes pages of one file.
//
// A Pager is not safe for concurrent use; the layer above it is
// expected to hold a lock.
type Pager struct {
	f        *os.File
	numPages uint32
}

// Open opens the page file at path, creating it if it does not exist.
//
// Unlike the log, the file is opened WITHOUT O_APPEND: pages are written
// at their own offsets, anywhere in the file.
func Open(path string) (*Pager, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	size := info.Size()
	if size%PageSize != 0 {
		f.Close()
		return nil, fmt.Errorf("open %s: %w (%d bytes, %d past the last whole page)",
			path, ErrPartialPage, size, size%PageSize)
	}
	return &Pager{f: f, numPages: uint32(size / PageSize)}, nil
}

// NumPages returns how many pages the file holds.
func (p *Pager) NumPages() uint32 {
	return p.numPages
}

// offset returns where page id starts in the file.
func offset(id PageID) int64 {
	return int64(id) * PageSize
}

// ReadPage returns a copy of page id.
func (p *Pager) ReadPage(id PageID) ([]byte, error) {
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

// WritePage overwrites page id with data, which must be exactly PageSize
// bytes. The page must already exist; use Allocate to add pages.
//
// WritePage does not fsync. The caller decides when data must be durable
// (later, only after the matching WAL record is on disk) and calls Sync.
func (p *Pager) WritePage(id PageID, data []byte) error {
	if len(data) != PageSize {
		return fmt.Errorf("write page %d: %w (got %d bytes)", id, ErrBadPageSize, len(data))
	}
	if uint32(id) >= p.numPages {
		return fmt.Errorf("write page %d: %w (file has %d pages)", id, ErrPageOutOfRange, p.numPages)
	}
	if _, err := p.f.WriteAt(data, offset(id)); err != nil {
		return fmt.Errorf("write page %d: %w", id, err)
	}
	return nil
}

// Allocate adds a new zero-filled page at the end of the file and
// returns its ID.
func (p *Pager) Allocate() (PageID, error) {
	id := PageID(p.numPages)
	if _, err := p.f.WriteAt(make([]byte, PageSize), offset(id)); err != nil {
		return 0, fmt.Errorf("allocate page %d: %w", id, err)
	}
	p.numPages++
	return id, nil
}

// Sync forces all written pages to disk.
func (p *Pager) Sync() error {
	return p.f.Sync()
}

// Close closes the file. It does not sync; call Sync first if needed.
func (p *Pager) Close() error {
	return p.f.Close()
}
