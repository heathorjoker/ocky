package pager

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
)

func openTemp(t *testing.T) (*Pager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pages.db")
	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return p, path
}

// page returns one page of usable bytes, all set to b.
func page(b byte) []byte {
	return bytes.Repeat([]byte{b}, UsableSize)
}

func TestNewFileHasHeaderPage(t *testing.T) {
	p, path := openTemp(t)
	p.Close()

	if p.NumPages() != 1 {
		t.Fatalf("NumPages = %d, want 1 (the header page)", p.NumPages())
	}
	raw, _ := os.ReadFile(path)
	if len(raw) != PageSize {
		t.Fatalf("new file is %d bytes, want %d", len(raw), PageSize)
	}
	want := []byte{'O', 'C', 'K', 'Y', 'P', 'A', 'G', 'E', 0, 0, 0, 1, 0, 0, 0x10, 0}
	if !bytes.Equal(raw[:16], want) {
		t.Fatalf("header = % x, want % x", raw[:16], want)
	}
}

func TestAllocate(t *testing.T) {
	p, path := openTemp(t)
	defer p.Close()

	// Page 0 is the header, so data pages start at 1.
	for want := PageID(1); want <= 3; want++ {
		id, err := p.Allocate()
		if err != nil {
			t.Fatal(err)
		}
		if id != want {
			t.Fatalf("Allocate = %d, want %d", id, want)
		}
	}
	if p.NumPages() != 4 {
		t.Fatalf("NumPages = %d, want 4", p.NumPages())
	}
	info, _ := os.Stat(path)
	if info.Size() != 4*PageSize {
		t.Fatalf("file size = %d, want %d", info.Size(), 4*PageSize)
	}

	// A fresh page is all zeros.
	got, _ := p.ReadPage(2)
	if !bytes.Equal(got, page(0)) {
		t.Fatal("new page is not zero-filled")
	}
}

func TestWriteReadPage(t *testing.T) {
	p, _ := openTemp(t)
	defer p.Close()
	for i := 0; i < 3; i++ {
		p.Allocate()
	}

	p.WritePage(1, page('a'))
	p.WritePage(3, page('c'))
	p.WritePage(2, page('b'))
	p.WritePage(1, page('A')) // overwrite in place

	for id, want := range map[PageID]byte{1: 'A', 2: 'b', 3: 'c'} {
		got, err := p.ReadPage(id)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, page(want)) {
			t.Fatalf("page %d starts with %q, want all %q", id, got[0], want)
		}
	}
}

// TestPageOffsets checks the core promise: page N is at byte N × PageSize.
func TestPageOffsets(t *testing.T) {
	p, path := openTemp(t)
	for i := 0; i < 3; i++ {
		p.Allocate()
	}
	p.WritePage(2, page('z'))
	p.Sync()
	p.Close()

	raw, _ := os.ReadFile(path)
	// Page 2's data starts exactly at 2 × 4096; the last usable byte of
	// page 1 (just before page 1's checksum) is still zero.
	if raw[2*PageSize] != 'z' || raw[2*PageSize-checksumSize-1] != 0 {
		t.Fatalf("page 2 is not at byte %d", 2*PageSize)
	}
}

func TestReopen(t *testing.T) {
	p, path := openTemp(t)
	p.Allocate()
	p.Allocate()
	p.WritePage(2, page('x'))
	p.Sync()
	p.Close()

	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.NumPages() != 3 {
		t.Fatalf("NumPages after reopen = %d, want 3", p.NumPages())
	}
	got, _ := p.ReadPage(2)
	if !bytes.Equal(got, page('x')) {
		t.Fatal("page 2 lost after reopen")
	}
}

func TestOutOfRange(t *testing.T) {
	p, _ := openTemp(t)
	defer p.Close()
	p.Allocate() // pages 0 (header) and 1

	if _, err := p.ReadPage(2); !errors.Is(err, ErrPageOutOfRange) {
		t.Fatalf("ReadPage(2): err = %v, want ErrPageOutOfRange", err)
	}
	if err := p.WritePage(5, page('x')); !errors.Is(err, ErrPageOutOfRange) {
		t.Fatalf("WritePage(5): err = %v, want ErrPageOutOfRange", err)
	}
}

func TestBadPageSize(t *testing.T) {
	p, _ := openTemp(t)
	defer p.Close()
	p.Allocate()

	if err := p.WritePage(1, []byte("too short")); !errors.Is(err, ErrBadPageSize) {
		t.Fatalf("err = %v, want ErrBadPageSize", err)
	}
}

func TestHeaderPageIsProtected(t *testing.T) {
	p, _ := openTemp(t)
	defer p.Close()

	if err := p.WritePage(HeaderPage, page('x')); !errors.Is(err, ErrHeaderPage) {
		t.Fatalf("WritePage(0): err = %v, want ErrHeaderPage", err)
	}
	got, _ := p.ReadPage(HeaderPage)
	if string(got[:8]) != fileMagic {
		t.Fatal("header page was modified")
	}
}

// TestPartialPageRecovered: a crash during Allocate leaves part of a page
// at the end. Open cuts it off; the page was never handed out.
func TestPartialPageRecovered(t *testing.T) {
	p, path := openTemp(t)
	p.Allocate()
	p.WritePage(1, page('k'))
	p.Sync()
	p.Close()
	f, _ := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	f.Write(make([]byte, 100)) // 100 bytes of an unfinished page 2
	f.Close()

	p, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer p.Close()
	if p.RecoveredBytes() != 100 || p.NumPages() != 2 {
		t.Fatalf("recovered %d bytes, %d pages; want 100 bytes, 2 pages", p.RecoveredBytes(), p.NumPages())
	}
	if info, _ := os.Stat(path); info.Size() != 2*PageSize {
		t.Fatalf("file size = %d, want %d", info.Size(), 2*PageSize)
	}
	if got, err := p.ReadPage(1); err != nil || got[0] != 'k' {
		t.Fatalf("page 1 lost: %v", err)
	}
}

// TestTornHeaderRecovered: a crash while creating the file leaves less
// than one page. Nothing was ever stored, so start a fresh file.
func TestTornHeaderRecovered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pages.db")
	os.WriteFile(path, []byte("OCKYPA"), 0o644)

	p, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer p.Close()
	if p.RecoveredBytes() != 6 || p.NumPages() != 1 {
		t.Fatalf("recovered %d bytes, %d pages; want 6 bytes, 1 page", p.RecoveredBytes(), p.NumPages())
	}
}

// TestChecksumStored checks the last 4 bytes of a page on disk are the
// CRC32-C of the other 4092.
func TestChecksumStored(t *testing.T) {
	p, path := openTemp(t)
	p.Allocate()
	p.WritePage(1, page('q'))
	p.Sync()
	p.Close()

	raw, _ := os.ReadFile(path)
	pg := raw[PageSize : 2*PageSize]
	want := crc32.Checksum(pg[:UsableSize], crcTable)
	if got := binary.BigEndian.Uint32(pg[UsableSize:]); got != want {
		t.Fatalf("stored crc %08x, want %08x", got, want)
	}
}

// TestChecksumDetectsDamage flips one byte of a data page on disk.
func TestChecksumDetectsDamage(t *testing.T) {
	p, path := openTemp(t)
	p.Allocate()
	p.Allocate()
	p.WritePage(1, page('a'))
	p.WritePage(2, page('b'))
	p.Sync()
	p.Close()

	f, _ := os.OpenFile(path, os.O_WRONLY, 0)
	f.WriteAt([]byte{'X'}, PageSize+1000) // inside page 1
	f.Close()

	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.ReadPage(1); !errors.Is(err, ErrChecksum) {
		t.Fatalf("ReadPage(1): err = %v, want ErrChecksum", err)
	}
	if _, err := p.ReadPage(2); err != nil {
		t.Fatalf("ReadPage(2) should be unaffected: %v", err)
	}
}

func TestBadHeader(t *testing.T) {
	withVersion := encodeHeader(0)
	binary.BigEndian.PutUint32(withVersion[8:12], 2)
	withPageSize := encodeHeader(0)
	binary.BigEndian.PutUint32(withPageSize[12:16], 8192)
	logFile := make([]byte, PageSize)
	copy(logFile, "OCKY\x00\x00\x00\x01") // an ocky log file, not a page file
	damaged := seal(encodeHeader(0))
	damaged[100] = 0xFF // valid magic, bad checksum

	cases := []struct {
		name    string
		content []byte
		want    error
	}{
		{"zeros", make([]byte, PageSize), ErrNotPageFile},
		{"log file", logFile, ErrNotPageFile},
		{"damaged header", damaged, ErrChecksum},
		{"future version", seal(withVersion), ErrUnsupportedVersion},
		{"8 KB pages", seal(withPageSize), ErrPageSizeMismatch},
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "pages.db")
		os.WriteFile(path, c.content, 0o644)
		if _, err := Open(path); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

// fileWithStrayBytes writes a 2-page file (header + page 1 of 'k') and then
// 100 bytes of an unfinished page 2.
func fileWithStrayBytes(t *testing.T) string {
	t.Helper()
	p, path := openTemp(t)
	p.Allocate()
	p.WritePage(1, page('k'))
	p.Sync()
	p.Close()
	f, _ := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	f.Write(make([]byte, 100))
	f.Close()
	return path
}

// TestReadOnlyLeavesStrayBytes: OpenReadOnly reports the partial page but,
// unlike Open, does not cut it off.
func TestReadOnlyLeavesStrayBytes(t *testing.T) {
	path := fileWithStrayBytes(t)

	p, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if p.StrayBytes() != 100 || p.RecoveredBytes() != 0 || p.NumPages() != 2 {
		t.Fatalf("stray %d, recovered %d, pages %d; want 100, 0, 2",
			p.StrayBytes(), p.RecoveredBytes(), p.NumPages())
	}
	if got, err := p.ReadPage(1); err != nil || got[0] != 'k' {
		t.Fatalf("ReadPage(1): %v", err)
	}
	p.Close()
	if info, _ := os.Stat(path); info.Size() != 2*PageSize+100 {
		t.Fatalf("file size = %d, want %d (unchanged)", info.Size(), 2*PageSize+100)
	}

	// A normal Open still repairs it.
	p, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.RecoveredBytes() != 100 {
		t.Fatalf("Open recovered %d bytes, want 100", p.RecoveredBytes())
	}
}

func TestReadOnlyRefusesWrites(t *testing.T) {
	p, path := openTemp(t)
	p.Allocate()
	p.Sync()
	p.Close()
	before, _ := os.ReadFile(path)

	p, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.WritePage(1, page('x')); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("WritePage: err = %v, want ErrReadOnly", err)
	}
	if _, err := p.Allocate(); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Allocate: err = %v, want ErrReadOnly", err)
	}
	if err := p.Sync(); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("Sync: err = %v, want ErrReadOnly", err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("file changed")
	}
}

func TestReadOnlyMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nothere.db")
	if _, err := OpenReadOnly(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want os.ErrNotExist", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("OpenReadOnly created the file")
	}
}

// TestReadOnlyTooSmall: Open would start a fresh file; read-only cannot
// write a header, so it refuses and leaves the bytes alone.
func TestReadOnlyTooSmall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pages.db")
	os.WriteFile(path, []byte("OCKYPA"), 0o644)

	if _, err := OpenReadOnly(path); !errors.Is(err, ErrNotPageFile) {
		t.Fatalf("err = %v, want ErrNotPageFile", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "OCKYPA" {
		t.Fatalf("file changed to %q", got)
	}
}

func TestReadOnlyChecksHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pages.db")
	os.WriteFile(path, make([]byte, PageSize), 0o644)
	if _, err := OpenReadOnly(path); !errors.Is(err, ErrNotPageFile) {
		t.Fatalf("err = %v, want ErrNotPageFile", err)
	}
}

func TestRootSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "root.db")
	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if p.Root() != 0 {
		t.Fatalf("new file has root %d, want 0", p.Root())
	}
	id, err := p.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []PageID{0, id + 1} {
		if err := p.SetRoot(bad); !errors.Is(err, ErrPageOutOfRange) {
			t.Fatalf("SetRoot(%d) error = %v, want ErrPageOutOfRange", bad, err)
		}
	}
	if err := p.SetRoot(id); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.BigEndian.Uint32(raw[16:20]); got != uint32(id) {
		t.Fatalf("bytes 16..20 hold %d, want %d", got, id)
	}

	if p, err = OpenReadOnly(path); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Root() != id {
		t.Fatalf("root after reopen = %d, want %d", p.Root(), id)
	}
	if err := p.SetRoot(id); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only SetRoot error = %v, want ErrReadOnly", err)
	}
}

// TestOtherFilesAreNotCut opens files that are not page files. Their length
// is no multiple of a page, but Open must not "repair" them.
func TestOtherFilesAreNotCut(t *testing.T) {
	for _, size := range []int{30, PageSize + 100} {
		path := filepath.Join(t.TempDir(), "log.db")
		log := append([]byte("OCKY\x00\x00\x00\x01"), bytes.Repeat([]byte("x"), size-8)...)
		if err := os.WriteFile(path, log, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); !errors.Is(err, ErrNotPageFile) {
			t.Fatalf("%d bytes: error = %v, want ErrNotPageFile", size, err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, log) {
			t.Fatalf("%d bytes: Open changed the file (%v)", size, err)
		}
	}
}
