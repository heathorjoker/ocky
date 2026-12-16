package page

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"github.com/heathorjoker/ocky/pager"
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

func TestDelete(t *testing.T) {
	p := newPage()
	p.Insert([]byte("alice=rome"))
	p.Insert([]byte("bob=paris"))
	p.Insert([]byte("carol=oslo"))
	before := p.FreeSpace()

	if err := p.Delete(1); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Get(1); !errors.Is(err, ErrDeleted) {
		t.Fatalf("Get(1) after delete: err = %v, want ErrDeleted", err)
	}
	// The other records keep their slot numbers.
	for i, want := range map[int]string{0: "alice=rome", 2: "carol=oslo"} {
		if got, err := p.Get(i); err != nil || string(got) != want {
			t.Fatalf("Get(%d) = %q, %v; want %q", i, got, err, want)
		}
	}
	// The slot stays; the record's 9 bytes become reusable.
	if p.NumSlots() != 3 {
		t.Fatalf("NumSlots = %d, want 3", p.NumSlots())
	}
	if p.FreeSpace() != before+9 {
		t.Fatalf("FreeSpace = %d, want %d", p.FreeSpace(), before+9)
	}
	if err := p.Delete(1); !errors.Is(err, ErrDeleted) {
		t.Fatalf("second Delete(1): err = %v, want ErrDeleted", err)
	}
	if err := p.Delete(3); !errors.Is(err, ErrBadSlot) {
		t.Fatalf("Delete(3): err = %v, want ErrBadSlot", err)
	}
}

// TestCompactExactBytes: delete alice from the notes example and compact.
// bob slides to the end of the page; slot 1 still finds it.
func TestCompactExactBytes(t *testing.T) {
	buf := make([]byte, pager.UsableSize)
	p := Init(buf)
	p.Insert([]byte("alice=rome")) // slot 0: 4082..4092
	p.Insert([]byte("bob=paris"))  // slot 1: 4073..4082
	p.Delete(0)
	p.Compact()

	wantHead := []byte{
		0x00, 0x02, // numSlots = 2: the empty slot stays
		0x0F, 0xF3, // freeEnd  = 4083
		0x00, 0x00, 0x00, 0x00, // slot 0 = empty
		0x0F, 0xF3, 0x00, 0x09, // slot 1 = (4083, 9)
	}
	if !bytes.Equal(buf[:12], wantHead) {
		t.Fatalf("header + slots = % x\nwant             % x", buf[:12], wantHead)
	}
	if string(buf[4083:]) != "bob=paris" {
		t.Fatalf("record area = %q", buf[4083:])
	}
	// The old bytes are zeroed: nothing of alice is left in the page.
	if !bytes.Equal(buf[12:4083], make([]byte, 4083-12)) {
		t.Fatal("freed bytes were not zeroed")
	}
	if got, _ := p.Get(1); string(got) != "bob=paris" {
		t.Fatalf("Get(1) = %q", got)
	}
}

func TestInsertReusesEmptySlot(t *testing.T) {
	p := newPage()
	p.Insert([]byte("alice"))
	p.Insert([]byte("bob"))
	p.Delete(0)

	slot, err := p.Insert([]byte("carol"))
	if err != nil {
		t.Fatal(err)
	}
	if slot != 0 || p.NumSlots() != 2 {
		t.Fatalf("Insert = slot %d with %d slots, want slot 0 with 2 slots", slot, p.NumSlots())
	}
	if got, _ := p.Get(0); string(got) != "carol" {
		t.Fatalf("Get(0) = %q, want carol", got)
	}
}

// fullPage returns a page with 40 records and no free bytes: 39 of 100
// bytes ('a', 'b', ...) and one of 28.
func fullPage(t *testing.T) Page {
	t.Helper()
	p := newPage()
	for i := range 39 {
		p.Insert(bytes.Repeat([]byte{'a' + byte(i%26)}, 100))
	}
	p.Insert(make([]byte, 28))
	if p.FreeSpace() != 0 {
		t.Fatalf("setup: FreeSpace = %d, want 0", p.FreeSpace())
	}
	return p
}

// TestInsertCompactsWhenNeeded is the example from the notes: a full page,
// one 100-byte record deleted in the middle, then a 50-byte insert. The gap
// is 0, so Insert must compact to use the hole.
func TestInsertCompactsWhenNeeded(t *testing.T) {
	p := fullPage(t)
	p.Delete(5)
	if p.gap() != 0 || p.FreeSpace() != 100 {
		t.Fatalf("gap %d, free %d; want 0 and 100", p.gap(), p.FreeSpace())
	}

	slot, err := p.Insert(bytes.Repeat([]byte{'Z'}, 50))
	if err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if slot != 5 {
		t.Fatalf("Insert = slot %d, want 5 (the empty slot)", slot)
	}
	if p.FreeSpace() != 50 {
		t.Fatalf("FreeSpace = %d, want 50", p.FreeSpace())
	}
	// Every record survived the move under its old slot number.
	for i := range 39 {
		want := bytes.Repeat([]byte{'a' + byte(i%26)}, 100)
		if i == 5 {
			want = bytes.Repeat([]byte{'Z'}, 50)
		}
		if got, _ := p.Get(i); !bytes.Equal(got, want) {
			t.Fatalf("slot %d changed after compaction", i)
		}
	}
}

// TestPageFullCountsHoles: holes count, but only as many bytes as they hold.
func TestPageFullCountsHoles(t *testing.T) {
	p := fullPage(t)
	p.Delete(5) // 100 bytes free, slot 5 reusable

	if _, err := p.Insert(make([]byte, 101)); !errors.Is(err, ErrPageFull) {
		t.Fatalf("101 bytes: err = %v, want ErrPageFull", err)
	}
	if _, err := p.Insert(make([]byte, 100)); err != nil {
		t.Fatalf("100 bytes: %v", err)
	}
}

func TestWrapAcceptsEmptySlot(t *testing.T) {
	buf := make([]byte, pager.UsableSize)
	p := Init(buf)
	p.Insert([]byte("alice"))
	p.Insert([]byte("bob"))
	p.Delete(0)

	w, err := Wrap(buf)
	if err != nil {
		t.Fatalf("Wrap: %v", err)
	}
	if _, err := w.Get(0); !errors.Is(err, ErrDeleted) {
		t.Fatalf("Get(0): err = %v, want ErrDeleted", err)
	}

	// Offset 0 with a nonzero length is not an empty slot: it points into
	// the header.
	buf[6], buf[7] = 0x00, 0x05 // slot 0 = (0, 5)
	if _, err := Wrap(buf); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("slot (0, 5): err = %v, want ErrCorrupt", err)
	}
}

// slotsAsStrings returns every record in slot order.
func slotsAsStrings(t *testing.T, p Page) []string {
	t.Helper()
	var out []string
	for i := range p.NumSlots() {
		rec, err := p.Get(i)
		if err != nil {
			t.Fatalf("Get(%d): %v", i, err)
		}
		out = append(out, string(rec))
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestInsertAtKeepsOrder(t *testing.T) {
	p := newPage()
	// Insert out of order, each at the position that keeps the slots sorted.
	steps := []struct {
		at  int
		rec string
	}{
		{0, "carol"}, // carol
		{0, "alice"}, // alice carol
		{2, "erin"},  // alice carol erin
		{1, "bob"},   // alice bob carol erin
	}
	for _, s := range steps {
		if err := p.InsertAt(s.at, []byte(s.rec)); err != nil {
			t.Fatalf("InsertAt(%d, %q): %v", s.at, s.rec, err)
		}
	}
	want := []string{"alice", "bob", "carol", "erin"}
	if got := slotsAsStrings(t, p); !equalStrings(got, want) {
		t.Fatalf("slots = %q, want %q", got, want)
	}
	if _, err := Wrap(p.buf); err != nil {
		t.Fatalf("Wrap after InsertAt: %v", err)
	}
}

func TestInsertAtBadPosition(t *testing.T) {
	p := newPage()
	p.InsertAt(0, []byte("a"))
	for _, i := range []int{-1, 2} {
		if err := p.InsertAt(i, []byte("x")); !errors.Is(err, ErrBadSlot) {
			t.Fatalf("InsertAt(%d) error = %v, want ErrBadSlot", i, err)
		}
	}
}

func TestRemoveAtShiftsSlots(t *testing.T) {
	p := newPage()
	for i, r := range []string{"alice", "bob", "carol", "erin"} {
		p.InsertAt(i, []byte(r))
	}
	if err := p.RemoveAt(1); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveAt(2); err != nil { // erin, now at 2
		t.Fatal(err)
	}
	want := []string{"alice", "carol"}
	if got := slotsAsStrings(t, p); !equalStrings(got, want) {
		t.Fatalf("slots = %q, want %q", got, want)
	}
	if err := p.RemoveAt(2); !errors.Is(err, ErrBadSlot) {
		t.Fatalf("RemoveAt(2) error = %v, want ErrBadSlot", err)
	}
	// The removed slots' bytes are zeroed, so the slot array really shrank.
	for b := slotPos(2); b < slotPos(4); b++ {
		if p.buf[b] != 0 {
			t.Fatalf("byte %d = %#x after RemoveAt, want 0", b, p.buf[b])
		}
	}
}

// TestInsertAtCompacts fills a page, removes records from the middle, and
// checks that InsertAt reuses their space by compacting, keeping the order.
func TestInsertAtCompacts(t *testing.T) {
	p := newPage()
	rec := bytes.Repeat([]byte("x"), 96) // 96 + 4-byte slot = 100 per record
	n := 0
	for {
		r := append([]byte{byte(n)}, rec...)
		if err := p.InsertAt(n, r); err != nil {
			if !errors.Is(err, ErrPageFull) {
				t.Fatal(err)
			}
			break
		}
		n++
	}
	if err := p.RemoveAt(5); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveAt(5); err != nil {
		t.Fatal(err)
	}
	big := append([]byte{0xFF}, bytes.Repeat([]byte("y"), 150)...)
	if err := p.InsertAt(5, big); err != nil {
		t.Fatalf("InsertAt after RemoveAt: %v", err)
	}
	got, _ := p.Get(5)
	if !bytes.Equal(got, big) {
		t.Fatal("slot 5 does not hold the new record")
	}
	for i := range p.NumSlots() {
		r, _ := p.Get(i)
		want := byte(i)
		switch {
		case i == 5:
			continue
		case i > 5:
			want = byte(i + 1) // two removed, one added
		}
		if r[0] != want {
			t.Fatalf("slot %d starts with %d, want %d", i, r[0], want)
		}
	}
}
