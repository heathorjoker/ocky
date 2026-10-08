package pager

import (
	"bytes"
	"encoding/binary"
	"errors"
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

// page returns a full page filled with byte b.
func page(b byte) []byte {
	return bytes.Repeat([]byte{b}, PageSize)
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
	if raw[2*PageSize] != 'z' || raw[2*PageSize-1] != 0 {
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

func TestPartialPageFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pages.db")
	os.WriteFile(path, append(encodeHeader(), make([]byte, 100)...), 0o644) // header + 100 stray bytes

	if _, err := Open(path); !errors.Is(err, ErrPartialPage) {
		t.Fatalf("err = %v, want ErrPartialPage", err)
	}
}

func TestBadHeader(t *testing.T) {
	withVersion := encodeHeader()
	binary.BigEndian.PutUint32(withVersion[8:12], 2)
	withPageSize := encodeHeader()
	binary.BigEndian.PutUint32(withPageSize[12:16], 8192)
	logFile := make([]byte, PageSize)
	copy(logFile, "OCKY\x00\x00\x00\x01") // an ocky log file, not a page file

	cases := []struct {
		name    string
		content []byte
		want    error
	}{
		{"zeros", make([]byte, PageSize), ErrNotPageFile},
		{"log file", logFile, ErrNotPageFile},
		{"future version", withVersion, ErrUnsupportedVersion},
		{"8 KB pages", withPageSize, ErrPageSizeMismatch},
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "pages.db")
		os.WriteFile(path, c.content, 0o644)
		if _, err := Open(path); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}
