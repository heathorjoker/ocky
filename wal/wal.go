// Package wal is ocky's write-ahead log: a file next to the database file
// that gets every change first.
//
// The log is a header followed by entries, only ever added at the end. An
// entry is either a full copy of a changed page, or a commit mark that says
// "the change made of the pages before me is complete".
//
//	header:  "OCKYWAL\0" 8 | version 4 | page size 4 | log id 8 | crc 4
//	page:    kind=1 1 | page ID 4 | page bytes | crc 4
//	commit:  kind=2 1 | pages in the database 4 | crc 4
//
// Every checksum continues from the one before it, starting with the
// header's. So an entry is only valid right after the entries it was written
// after, in the same log. Bytes left over from an older log never fit,
// because each log has its own random id in the header.
package wal

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"

	"github.com/heathorjoker/ocky/pager"
)

const (
	magic   = "OCKYWAL\x00"
	version = 1

	headerSize = 28
	crcSize    = 4
	startSize  = 5 // kind(1) + page ID or page count(4)
)

const (
	kindPage   = 1
	kindCommit = 2
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

var (
	// ErrNotLog means the file is not an ocky write-ahead log.
	ErrNotLog = errors.New("not an ocky write-ahead log")

	// ErrVersion means the log was written by a different version of ocky.
	ErrVersion = errors.New("unsupported write-ahead log version")

	// ErrPageSize means the log holds pages of another size, or that a page
	// of the wrong size was given to AppendPage.
	ErrPageSize = errors.New("wrong page size")

	// ErrDamaged means bytes that were already checked once no longer match
	// their checksum.
	ErrDamaged = errors.New("damaged write-ahead log")
)

// PageCopy says where in the log a copy of a page is.
type PageCopy struct {
	ID     pager.PageID
	offset int64 // of the entry
}

// Change is one complete change: the pages it wrote, in order.
type Change struct {
	Pages    []PageCopy
	NumPages uint32 // how many pages the database has after this change
}

// Log is an open write-ahead log. It is not safe for use from several
// goroutines at once.
type Log struct {
	f        file
	pageSize int
	end      int64  // where the next entry goes
	crc      uint32 // checksum of the last entry, which the next one continues

	changes []Change // found by Open
	dropped int64
	failed  error // set when it is unknown what the disk has saved
}

// file is the part of *os.File the log uses. Tests put a failing disk here.
type file interface {
	io.ReaderAt
	io.WriterAt
	Name() string
	Stat() (os.FileInfo, error)
	Truncate(size int64) error
	Sync() error
	Close() error
}

// Open opens the log at path, or creates an empty one. pageSize is how many
// bytes of each page are logged.
//
// It reads the log from the start and stops at the first entry that is
// damaged or incomplete. Everything after the last commit mark before that
// point is cut off: a power cut during a write leaves exactly such an end,
// and that change was never confirmed.
func Open(path string, pageSize int) (*Log, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	l := &Log{f: f, pageSize: pageSize}
	if err := l.load(); err != nil {
		f.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return l, nil
}

func (l *Log) load() error {
	info, err := l.f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	started, err := l.readHeader(size)
	if err != nil {
		return err
	}
	if !started {
		return l.writeHeader()
	}
	if err := l.scan(size); err != nil {
		return err
	}
	if l.dropped = size - l.end; l.dropped > 0 {
		if err := l.f.Truncate(l.end); err != nil {
			return err
		}
		return l.f.Sync()
	}
	return nil
}

// writeHeader starts an empty log and waits until it is on disk.
func (l *Log) writeHeader() error {
	h := make([]byte, 0, headerSize)
	h = append(h, magic...)
	h = binary.BigEndian.AppendUint32(h, version)
	h = binary.BigEndian.AppendUint32(h, uint32(l.pageSize))
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	h = append(h, id[:]...)
	crc := crc32.Checksum(h, crcTable)
	h = binary.BigEndian.AppendUint32(h, crc)

	if err := l.f.Truncate(0); err != nil {
		return err
	}
	if _, err := l.f.WriteAt(h, 0); err != nil {
		return err
	}
	if err := l.f.Sync(); err != nil {
		return err
	}
	l.end, l.crc = headerSize, crc
	return syncDir(filepath.Dir(l.f.Name()))
}

// syncDir makes a new file's name safe. The name is stored in the directory,
// not in the file, so syncing only the file could lose the whole file.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Reset empties the log and starts it again with a new id. Everything in it
// must be safe in the database file by then.
//
// The empty file is synced before the new header is written. So after a power
// cut the log is the complete old one, or empty, or has an unfinished header,
// but never a mix of old and new.
//
// After an error the log takes no more changes until it is opened again.
func (l *Log) Reset() error {
	err := l.f.Truncate(0)
	if err == nil {
		err = l.f.Sync()
	}
	if err == nil {
		err = l.writeHeader()
	}
	if err != nil {
		l.failed = err
		return fmt.Errorf("empty the write-ahead log: %w", err)
	}
	l.changes, l.dropped = nil, 0
	return nil
}

// readHeader checks the header. It returns false if the log was never
// started: the file is new, or the power went out while the header was being
// written. Nothing can have been committed to such a log.
func (l *Log) readHeader(size int64) (started bool, err error) {
	h := make([]byte, min(size, headerSize))
	if _, err := l.f.ReadAt(h, 0); err != nil && err != io.EOF {
		return false, err
	}
	if size <= headerSize && bytes.Equal(h, make([]byte, len(h))) {
		return false, nil // empty, or only zeros
	}
	if n := min(len(h), len(magic)); !bytes.Equal(h[:n], []byte(magic[:n])) {
		return false, fmt.Errorf("%w: first bytes are %q", ErrNotLog, h[:n])
	}
	if size < headerSize {
		return false, nil
	}
	crc := binary.BigEndian.Uint32(h[24:])
	if crc32.Checksum(h[:24], crcTable) != crc {
		if size == headerSize {
			return false, nil
		}
		return false, fmt.Errorf("%w: bad header checksum", ErrDamaged)
	}
	if v := binary.BigEndian.Uint32(h[8:]); v != version {
		return false, fmt.Errorf("%w: %d, want %d", ErrVersion, v, version)
	}
	if ps := binary.BigEndian.Uint32(h[12:]); ps != uint32(l.pageSize) {
		return false, fmt.Errorf("%w: log has %d-byte pages, want %d", ErrPageSize, ps, l.pageSize)
	}
	l.end, l.crc = headerSize, crc
	return true, nil
}

// scan reads entries until the first bad one. l.end and l.crc move forward
// only at commit marks, so afterwards they stand at the end of the last
// complete change.
func (l *Log) scan(size int64) error {
	r := bufio.NewReader(io.NewSectionReader(l.f, headerSize, size-headerSize))
	buf := make([]byte, startSize+l.pageSize+crcSize)
	at, crc := l.end, l.crc
	var pages []PageCopy
	for {
		next, err := r.Peek(1)
		if err == io.EOF {
			return nil // the end, right after an entry
		}
		if err != nil {
			return err
		}
		entry := buf
		kind := next[0] // copied: next is only good until the next read
		switch kind {
		case kindPage:
		case kindCommit:
			entry = buf[:startSize+crcSize]
		default:
			return nil
		}
		if _, err := io.ReadFull(r, entry); err == io.ErrUnexpectedEOF {
			return nil // cut off in the middle of an entry
		} else if err != nil {
			return err
		}
		if !valid(crc, entry) {
			return nil
		}
		crc = storedCRC(entry)
		number := binary.BigEndian.Uint32(entry[1:])
		if kind == kindPage {
			pages = append(pages, PageCopy{ID: pager.PageID(number), offset: at})
		}
		at += int64(len(entry))
		if kind == kindCommit {
			l.changes = append(l.changes, Change{Pages: pages, NumPages: number})
			l.end, l.crc, pages = at, crc, nil
		}
	}
}

func storedCRC(entry []byte) uint32 {
	return binary.BigEndian.Uint32(entry[len(entry)-crcSize:])
}

// valid checks an entry that follows an entry with checksum prev.
func valid(prev uint32, entry []byte) bool {
	return crc32.Update(prev, crcTable, entry[:len(entry)-crcSize]) == storedCRC(entry)
}

// Changes returns the complete changes Open found, oldest first.
func (l *Log) Changes() []Change { return l.changes }

// DroppedBytes reports how many bytes of unfinished or damaged entries Open
// cut off the end.
func (l *Log) DroppedBytes() int64 { return l.dropped }

// AppendPage adds a copy of a page. It counts only once AppendCommit and
// Sync have returned.
func (l *Log) AppendPage(id pager.PageID, data []byte) (PageCopy, error) {
	if len(data) != l.pageSize {
		return PageCopy{}, fmt.Errorf("log page %d: %w: got %d bytes, want %d", id, ErrPageSize, len(data), l.pageSize)
	}
	c := PageCopy{ID: id, offset: l.end}
	return c, l.append(kindPage, uint32(id), data)
}

// AppendCommit marks the pages added since the last commit as one complete
// change. numPages is the number of pages in the database after it.
func (l *Log) AppendCommit(numPages uint32) error {
	return l.append(kindCommit, numPages, nil)
}

func (l *Log) append(kind byte, number uint32, data []byte) error {
	entry := make([]byte, 0, startSize+len(data)+crcSize)
	entry = append(entry, kind)
	entry = binary.BigEndian.AppendUint32(entry, number)
	entry = append(entry, data...)
	crc := crc32.Update(l.crc, crcTable, entry)
	entry = binary.BigEndian.AppendUint32(entry, crc)
	if _, err := l.f.WriteAt(entry, l.end); err != nil {
		return fmt.Errorf("write-ahead log: %w", err) // l.end stays: not part of the log
	}
	l.end += int64(len(entry))
	l.crc = crc
	return nil
}

// Sync waits until everything added so far is on disk. One Sync after the
// commit mark is enough: if the disk saved the mark but not a page before
// it, the checksums show that.
func (l *Log) Sync() error { return l.f.Sync() }

// ReadPage reads a page copy back and checks it again. The checksum it
// continues from is stored right before the entry.
func (l *Log) ReadPage(c PageCopy) ([]byte, error) {
	buf := make([]byte, crcSize+startSize+l.pageSize+crcSize)
	if _, err := l.f.ReadAt(buf, c.offset-crcSize); err != nil {
		return nil, fmt.Errorf("page %d in the log: %w", c.ID, err)
	}
	prev, entry := binary.BigEndian.Uint32(buf), buf[crcSize:]
	if entry[0] != kindPage || binary.BigEndian.Uint32(entry[1:]) != uint32(c.ID) || !valid(prev, entry) {
		return nil, fmt.Errorf("page %d at byte %d: %w", c.ID, c.offset, ErrDamaged)
	}
	return entry[startSize : startSize+l.pageSize], nil
}

// Close closes the file without syncing.
func (l *Log) Close() error { return l.f.Close() }
