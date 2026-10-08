package pager

import (
	"bytes"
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

func TestNewFileIsEmpty(t *testing.T) {
	p, _ := openTemp(t)
	defer p.Close()
	if p.NumPages() != 0 {
		t.Fatalf("NumPages = %d, want 0", p.NumPages())
	}
}

func TestAllocate(t *testing.T) {
	p, path := openTemp(t)
	defer p.Close()

	for want := PageID(0); want < 3; want++ {
		id, err := p.Allocate()
		if err != nil {
			t.Fatal(err)
		}
		if id != want {
			t.Fatalf("Allocate = %d, want %d", id, want)
		}
	}
	if p.NumPages() != 3 {
		t.Fatalf("NumPages = %d, want 3", p.NumPages())
	}
	info, _ := os.Stat(path)
	if info.Size() != 3*PageSize {
		t.Fatalf("file size = %d, want %d", info.Size(), 3*PageSize)
	}

	// A fresh page is all zeros.
	got, _ := p.ReadPage(1)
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

	p.WritePage(0, page('a'))
	p.WritePage(2, page('c'))
	p.WritePage(1, page('b'))
	p.WritePage(0, page('A')) // overwrite in place

	for id, want := range map[PageID]byte{0: 'A', 1: 'b', 2: 'c'} {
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
	p.WritePage(1, page('x'))
	p.Sync()
	p.Close()

	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.NumPages() != 2 {
		t.Fatalf("NumPages after reopen = %d, want 2", p.NumPages())
	}
	got, _ := p.ReadPage(1)
	if !bytes.Equal(got, page('x')) {
		t.Fatal("page 1 lost after reopen")
	}
}

func TestOutOfRange(t *testing.T) {
	p, _ := openTemp(t)
	defer p.Close()
	p.Allocate()

	if _, err := p.ReadPage(1); !errors.Is(err, ErrPageOutOfRange) {
		t.Fatalf("ReadPage(1): err = %v, want ErrPageOutOfRange", err)
	}
	if err := p.WritePage(5, page('x')); !errors.Is(err, ErrPageOutOfRange) {
		t.Fatalf("WritePage(5): err = %v, want ErrPageOutOfRange", err)
	}
}

func TestBadPageSize(t *testing.T) {
	p, _ := openTemp(t)
	defer p.Close()
	p.Allocate()

	if err := p.WritePage(0, []byte("too short")); !errors.Is(err, ErrBadPageSize) {
		t.Fatalf("err = %v, want ErrBadPageSize", err)
	}
}

func TestPartialPageFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pages.db")
	os.WriteFile(path, make([]byte, PageSize+100), 0o644) // 1 page + 100 stray bytes

	if _, err := Open(path); !errors.Is(err, ErrPartialPage) {
		t.Fatalf("err = %v, want ErrPartialPage", err)
	}
}
