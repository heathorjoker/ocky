package btree

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ocnow/ockyDatbase/page"
	"github.com/ocnow/ockyDatbase/pager"
)

func newNode(t NodeType) node {
	return initNode(make([]byte, pager.UsableSize), t)
}

// putLeaf inserts key=value at the slot search finds, keeping order.
// Step 3 turns this into the tree's Put.
func putLeaf(t *testing.T, n node, key, value string) {
	t.Helper()
	i, found, err := n.search([]byte(key))
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatalf("key %q already in the node", key)
	}
	rec, err := leafRecord([]byte(key), []byte(value))
	if err != nil {
		t.Fatal(err)
	}
	if err := n.page.InsertAt(i, rec); err != nil {
		t.Fatal(err)
	}
}

func TestLeafKeepsKeysSorted(t *testing.T) {
	n := newNode(Leaf)
	for _, kv := range [][2]string{{"erin", "lima"}, {"alice", "rome"}, {"carol", "oslo"}, {"bob", "paris"}} {
		putLeaf(t, n, kv[0], kv[1])
	}
	want := [][2]string{{"alice", "rome"}, {"bob", "paris"}, {"carol", "oslo"}, {"erin", "lima"}}
	if n.numKeys() != len(want) {
		t.Fatalf("numKeys = %d, want %d", n.numKeys(), len(want))
	}
	for i, w := range want {
		k, v, err := n.leafAt(i)
		if err != nil {
			t.Fatal(err)
		}
		if string(k) != w[0] || string(v) != w[1] {
			t.Fatalf("slot %d = %s=%s, want %s=%s", i, k, v, w[0], w[1])
		}
	}
}

func TestSearch(t *testing.T) {
	n := newNode(Leaf)
	for _, k := range []string{"bob", "dave", "kate"} {
		putLeaf(t, n, k, "")
	}
	cases := []struct {
		key   string
		slot  int
		found bool
	}{
		{"alice", 0, false},
		{"bob", 0, true},
		{"carol", 1, false},
		{"dave", 1, true},
		{"kate", 2, true},
		{"zoe", 3, false},
		{"", 0, false},
	}
	for _, c := range cases {
		i, found, err := n.search([]byte(c.key))
		if err != nil {
			t.Fatal(err)
		}
		if i != c.slot || found != c.found {
			t.Errorf("search(%q) = %d, %v; want %d, %v", c.key, i, found, c.slot, c.found)
		}
	}
}

func TestSearchEmptyNode(t *testing.T) {
	i, found, err := newNode(Leaf).search([]byte("x"))
	if err != nil || i != 0 || found {
		t.Fatalf("search on empty node = %d, %v, %v; want 0, false, nil", i, found, err)
	}
}

// TestInnerExactBytes pins down the layout with the root from the notes:
// [ dave | kate ] with children 2, 5, 7.
func TestInnerExactBytes(t *testing.T) {
	buf := make([]byte, pager.UsableSize)
	n := initNode(buf, Inner)
	n.setLink(2)
	for i, e := range []struct {
		key   string
		child pager.PageID
	}{{"dave", 5}, {"kate", 7}} {
		rec, err := innerRecord([]byte(e.key), e.child)
		if err != nil {
			t.Fatal(err)
		}
		if err := n.page.InsertAt(i, rec); err != nil {
			t.Fatal(err)
		}
	}

	wantHead := []byte{
		0x02,             // type = inner
		0x00, 0x00, 0x00, // reserved
		0x00, 0x00, 0x00, 0x02, // link = leftmost child, page 2
	}
	if !bytes.Equal(buf[:nodeHeaderSize], wantHead) {
		t.Fatalf("node header = % x, want % x", buf[:nodeHeaderSize], wantHead)
	}
	// Records: 2 + 4 + 4 = 10 bytes each, newest first from the end.
	end := len(buf)
	wantRecs := []byte{
		0x00, 0x04, 'k', 'a', 't', 'e', 0x00, 0x00, 0x00, 0x07,
		0x00, 0x04, 'd', 'a', 'v', 'e', 0x00, 0x00, 0x00, 0x05,
	}
	if got := buf[end-20:]; !bytes.Equal(got, wantRecs) {
		t.Fatalf("records = % x, want % x", got, wantRecs)
	}

	w, err := wrapNode(buf)
	if err != nil {
		t.Fatal(err)
	}
	if w.typ() != Inner || w.link() != 2 || w.numKeys() != 2 {
		t.Fatalf("wrapped node: type %v, link %d, %d keys", w.typ(), w.link(), w.numKeys())
	}
	k, child, err := w.innerAt(1)
	if err != nil || string(k) != "kate" || child != 7 {
		t.Fatalf("innerAt(1) = %q, %d, %v; want kate, 7", k, child, err)
	}
}

func TestLeafLink(t *testing.T) {
	n := newNode(Leaf)
	if n.link() != 0 {
		t.Fatalf("new leaf link = %d, want 0 (no next leaf)", n.link())
	}
	n.setLink(42)
	if n.link() != 42 {
		t.Fatalf("link = %d, want 42", n.link())
	}
}

func TestWrapRejectsBadType(t *testing.T) {
	buf := make([]byte, pager.UsableSize)
	initNode(buf, Leaf)
	buf[0] = 9
	if _, err := wrapNode(buf); !errors.Is(err, ErrCorruptNode) {
		t.Fatalf("wrapNode error = %v, want ErrCorruptNode", err)
	}
	// An all-zero page (never written) is not a node either.
	if _, err := wrapNode(make([]byte, pager.UsableSize)); !errors.Is(err, ErrCorruptNode) {
		t.Fatalf("wrapNode(zeros) error = %v, want ErrCorruptNode", err)
	}
}

func TestCorruptRecord(t *testing.T) {
	n := newNode(Leaf)
	n.page.InsertAt(0, []byte{0x00, 0x09, 'a'}) // claims a 9-byte key, has 1
	if _, err := n.keyAt(0); !errors.Is(err, ErrCorruptNode) {
		t.Fatalf("keyAt error = %v, want ErrCorruptNode", err)
	}
	if _, _, err := n.search([]byte("a")); !errors.Is(err, ErrCorruptNode) {
		t.Fatalf("search error = %v, want ErrCorruptNode", err)
	}
}

func TestNodeFillsUp(t *testing.T) {
	n := newNode(Leaf)
	// 4092 - 8 node header - 4 page header = 4080 bytes for slots and records.
	// Each entry: 4 slot + 2 key len + 3 key + 5 value = 14 bytes → 291 fit.
	count := 0
	for {
		key := []byte{byte('a' + count/26/26%26), byte('a' + count/26%26), byte('a' + count%26)}
		rec, _ := leafRecord(key, []byte("value"))
		i, _, _ := n.search(key)
		if err := n.page.InsertAt(i, rec); err != nil {
			if !errors.Is(err, page.ErrPageFull) {
				t.Fatal(err)
			}
			break
		}
		count++
	}
	if count != 291 {
		t.Fatalf("%d entries fit, want 291", count)
	}
}

// TestChildFor routes keys through the root from the notes:
// [ dave | kate ] with children 2, 5, 7.
func TestChildFor(t *testing.T) {
	n := newNode(Inner)
	n.setLink(2)
	for i, e := range []struct {
		key   string
		child pager.PageID
	}{{"dave", 5}, {"kate", 7}} {
		rec, err := innerRecord([]byte(e.key), e.child)
		if err != nil {
			t.Fatal(err)
		}
		if err := n.page.InsertAt(i, rec); err != nil {
			t.Fatal(err)
		}
	}
	for key, want := range map[string]pager.PageID{
		"alice": 2, "dan": 2, // below dave
		"dave": 5, "erin": 5, "kat": 5, // dave up to, not including, kate
		"kate": 7, "zoe": 7, // kate and above
	} {
		got, err := n.childFor([]byte(key))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("childFor(%q) = page %d, want page %d", key, got, want)
		}
	}
}

// TestByteOrder shows the two surprises of comparing keys as raw bytes.
func TestByteOrder(t *testing.T) {
	n := newNode(Leaf)
	for _, k := range []string{"alice", "9", "Bob", "10"} {
		putLeaf(t, n, k, "")
	}
	for i, want := range []string{"10", "9", "Bob", "alice"} {
		if k, err := n.keyAt(i); err != nil || string(k) != want {
			t.Errorf("slot %d = %q, %v; want %q", i, k, err, want)
		}
	}
}

func TestRecordSizeLimit(t *testing.T) {
	if maxRecord != 1016 {
		t.Fatalf("maxRecord = %d, want 1016", maxRecord)
	}
	b := func(n int) []byte { return make([]byte, n) }
	cases := []struct {
		key, value int
		ok         bool
	}{
		{5, 1009, true}, // 2 + 5 + 1009 = 1016
		{5, 1010, false},
		{1010, 0, true}, // as an inner record: 2 + 1010 + 4 = 1016
		{1011, 0, false},
	}
	for _, c := range cases {
		rec, err := leafRecord(b(c.key), b(c.value))
		if c.ok && (err != nil || len(rec) != keyLenSize+c.key+c.value) {
			t.Errorf("key %d, value %d: %d bytes, %v", c.key, c.value, len(rec), err)
		}
		if !c.ok && !errors.Is(err, ErrRecordTooLarge) {
			t.Errorf("key %d, value %d: error = %v, want ErrRecordTooLarge", c.key, c.value, err)
		}
	}
	if _, err := innerRecord(b(1011), 1); !errors.Is(err, ErrRecordTooLarge) {
		t.Errorf("innerRecord error = %v, want ErrRecordTooLarge", err)
	}
}

// TestNodeThroughPager writes a leaf to a file, reopens the file, and finds
// a key in it: everything the node needs is in the page's own bytes.
func TestNodeThroughPager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "node.db")
	pg, err := pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := pg.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	n := newNode(Leaf)
	n.setLink(7)
	putLeaf(t, n, "erin", "lima")
	putLeaf(t, n, "dave", "kiev")
	if err := pg.WritePage(id, n.buf); err != nil {
		t.Fatal(err)
	}
	if err := pg.Close(); err != nil {
		t.Fatal(err)
	}

	pg, err = pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	buf, err := pg.ReadPage(id)
	if err != nil {
		t.Fatal(err)
	}
	n, err = wrapNode(buf)
	if err != nil {
		t.Fatal(err)
	}
	if n.typ() != Leaf || n.link() != 7 {
		t.Fatalf("type %v, link %d; want leaf, 7", n.typ(), n.link())
	}
	i, found, err := n.search([]byte("erin"))
	if err != nil || !found {
		t.Fatalf("search(erin) = %d, %v, %v", i, found, err)
	}
	if _, v, err := n.leafAt(i); err != nil || string(v) != "lima" {
		t.Fatalf("erin = %q, %v; want lima", v, err)
	}
}
