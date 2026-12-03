package page

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ocnow/ockyDatbase/pager"
)

func newPage() Page {
	return Init(make([]byte, pager.UsableSize))
}

func TestEmptyPage(t *testing.T) {
	p := newPage()
	if p.NumSlots() != 0 {
		t.Fatalf("NumSlots = %d, want 0", p.NumSlots())
	}
	// 4092 bytes minus the 4-byte header.
	if p.FreeSpace() != pager.UsableSize-headerSize {
		t.Fatalf("FreeSpace = %d, want %d", p.FreeSpace(), pager.UsableSize-headerSize)
	}
}

func TestInsertGet(t *testing.T) {
	p := newPage()
	recs := []string{"alice=rome", "bob=paris", "", "carol=oslo"}
	for want, r := range recs {
		slot, err := p.Insert([]byte(r))
		if err != nil {
			t.Fatal(err)
		}
		if slot != want {
			t.Fatalf("Insert(%q) = slot %d, want %d", r, slot, want)
		}
	}
	for i, want := range recs {
		got, err := p.Get(i)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("Get(%d) = %q, want %q", i, got, want)
		}
	}
}

// TestExactBytes pins down the layout with the example from the notes.
func TestExactBytes(t *testing.T) {
	buf := make([]byte, pager.UsableSize)
	p := Init(buf)
	p.Insert([]byte("alice=rome")) // 10 bytes → 4082..4092
	p.Insert([]byte("bob=paris"))  // 9 bytes  → 4073..4082

	wantHead := []byte{
		0x00, 0x02, // numSlots = 2
		0x0F, 0xE9, // freeEnd  = 4073
		0x0F, 0xF2, 0x00, 0x0A, // slot 0 = (4082, 10)
		0x0F, 0xE9, 0x00, 0x09, // slot 1 = (4073, 9)
	}
	if !bytes.Equal(buf[:12], wantHead) {
		t.Fatalf("header + slots = % x\nwant             % x", buf[:12], wantHead)
	}
	if string(buf[4073:]) != "bob=parisalice=rome" {
		t.Fatalf("record area = %q", buf[4073:])
	}
	if p.FreeSpace() != 4073-12 {
		t.Fatalf("FreeSpace = %d, want %d", p.FreeSpace(), 4073-12)
	}
}

func TestPageFull(t *testing.T) {
	p := newPage()
	rec := bytes.Repeat([]byte{'x'}, 100) // needs 104 bytes with its slot

	// 4088 free / 104 = 39 records, leaving 32 bytes.
	for i := range 39 {
		if _, err := p.Insert(rec); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	if p.FreeSpace() != 32 {
		t.Fatalf("FreeSpace = %d, want 32", p.FreeSpace())
	}
	if _, err := p.Insert(rec); !errors.Is(err, ErrPageFull) {
		t.Fatalf("40th insert: err = %v, want ErrPageFull", err)
	}
	// The failed insert changed nothing.
	if p.NumSlots() != 39 || p.FreeSpace() != 32 {
		t.Fatalf("failed insert changed the page: %d slots, %d free", p.NumSlots(), p.FreeSpace())
	}
	// A record that fits exactly (28 + 4 = 32) still goes in.
	if _, err := p.Insert(make([]byte, 28)); err != nil {
		t.Fatalf("exact fit: %v", err)
	}
	if p.FreeSpace() != 0 {
		t.Fatalf("FreeSpace = %d, want 0", p.FreeSpace())
	}
}

func TestBadSlot(t *testing.T) {
	p := newPage()
	p.Insert([]byte("a"))
	for _, i := range []int{-1, 1, 99} {
		if _, err := p.Get(i); !errors.Is(err, ErrBadSlot) {
			t.Fatalf("Get(%d): err = %v, want ErrBadSlot", i, err)
		}
	}
}

func TestGetReturnsCopy(t *testing.T) {
	p := newPage()
	p.Insert([]byte("alice"))
	got, _ := p.Get(0)
	got[0] = 'X'
	again, _ := p.Get(0)
	if string(again) != "alice" {
		t.Fatalf("changing the returned record changed the page: %q", again)
	}
}

func TestWrap(t *testing.T) {
	buf := make([]byte, pager.UsableSize)
	p := Init(buf)
	p.Insert([]byte("alice=rome"))

	w, err := Wrap(buf)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := w.Get(0); string(got) != "alice=rome" {
		t.Fatalf("Get(0) = %q", got)
	}
}

func TestWrapRejectsBadPages(t *testing.T) {
	// A fresh page from Allocate is all zeros: freeEnd = 0, never Init'ed.
	zeros := make([]byte, pager.UsableSize)

	slotPastEnd := make([]byte, pager.UsableSize)
	Init(slotPastEnd).Insert([]byte("alice"))
	slotPastEnd[4], slotPastEnd[5] = 0x0F, 0xFF // slot 0 offset = 4095

	tooManySlots := make([]byte, pager.UsableSize)
	Init(tooManySlots)
	tooManySlots[0], tooManySlots[1] = 0x04, 0x00 // 1024 slots would cross freeEnd

	for name, buf := range map[string][]byte{
		"zeros":          zeros,
		"slot past end":  slotPastEnd,
		"too many slots": tooManySlots,
	} {
		if _, err := Wrap(buf); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: err = %v, want ErrCorrupt", name, err)
		}
	}
}

// TestThroughPager stores a slotted page in a file and reads it back after
// reopening: the count and slots live in the page bytes, so nothing else is
// needed.
func TestThroughPager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pages.db")
	pg, err := pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := pg.Allocate()
	buf := make([]byte, pager.UsableSize)
	p := Init(buf)
	p.Insert([]byte("alice=rome"))
	p.Insert([]byte("bob=paris"))
	if err := pg.WritePage(id, buf); err != nil {
		t.Fatal(err)
	}
	pg.Sync()
	pg.Close()

	pg, err = pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	raw, err := pg.ReadPage(id)
	if err != nil {
		t.Fatal(err)
	}
	p, err = Wrap(raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.NumSlots() != 2 {
		t.Fatalf("NumSlots after reopen = %d, want 2", p.NumSlots())
	}
	for i, want := range []string{"alice=rome", "bob=paris"} {
		if got, _ := p.Get(i); string(got) != want {
			t.Fatalf("Get(%d) = %q, want %q", i, got, want)
		}
	}
}
