package pool

import (
	"bytes"
	"testing"

	"github.com/heathorjoker/ocky/pager"
)

func page(c byte) []byte { return bytes.Repeat([]byte{c}, 8) }

func TestGetPutDrop(t *testing.T) {
	p := New(2)
	if _, ok := p.Get(1); ok {
		t.Fatal("an empty pool has page 1")
	}
	p.Put(1, page('a'))
	p.Put(2, page('b'))
	p.Put(1, page('A')) // replaces, needs no new slot
	if got, ok := p.Get(1); !ok || !bytes.Equal(got, page('A')) {
		t.Fatalf("page 1 = %q, %v", got, ok)
	}
	p.Drop(2)
	if _, ok := p.Get(2); ok || p.Len() != 1 {
		t.Fatalf("page 2 still there after Drop, %d pages", p.Len())
	}
	p.Put(3, page('c')) // uses the slot page 2 left
	if got, ok := p.Get(3); !ok || !bytes.Equal(got, page('c')) {
		t.Fatalf("page 3 = %q, %v", got, ok)
	}
}

// TestCopies checks that nobody can change the pool's page from outside.
func TestCopies(t *testing.T) {
	p := New(1)
	data := page('a')
	p.Put(1, data)
	data[0] = 'x'
	got, _ := p.Get(1)
	got[1] = 'y'
	if again, _ := p.Get(1); !bytes.Equal(again, page('a')) {
		t.Fatalf("pool page changed to %q", again)
	}
}

func TestFull(t *testing.T) {
	p := New(2)
	for id := range pager.PageID(5) {
		p.Put(id, page(byte('a'+id)))
	}
	if p.Len() != 2 {
		t.Fatalf("%d pages in a pool of 2", p.Len())
	}
	if _, ok := p.Get(4); !ok {
		t.Fatal("the newest page did not get in")
	}
}

// TestSecondChance follows the clock by hand with three slots.
func TestSecondChance(t *testing.T) {
	p := New(3)
	p.Put(1, page('a'))
	p.Put(2, page('b'))
	p.Put(3, page('c'))
	p.Get(1) // page 1 is marked as used
	p.Put(4, page('d'))
	if _, ok := p.Get(2); ok {
		t.Fatal("page 2 should have left: page 1 had a second chance")
	}
	for _, id := range []pager.PageID{1, 3, 4} {
		if _, ok := p.Get(id); !ok {
			t.Fatalf("page %d left", id)
		}
	}
}

// TestHotPageStays reads one page between every new page. Hundreds of pages
// pass through a small pool, and the hot one is never thrown out.
func TestHotPageStays(t *testing.T) {
	p := New(8)
	p.Put(0, page('r'))
	for id := pager.PageID(1); id < 500; id++ {
		if _, ok := p.Get(0); !ok {
			t.Fatalf("the hot page left after %d other pages", id-1)
		}
		p.Put(id, page('x'))
	}
}

func TestZeroSize(t *testing.T) {
	p := New(0)
	p.Put(1, page('a'))
	if _, ok := p.Get(1); ok {
		t.Fatal("a pool of size 0 kept a page")
	}
}

func TestStats(t *testing.T) {
	p := New(2)
	p.Get(1)            // miss
	p.Put(1, page('a')) //
	p.Get(1)            // hit
	p.Put(2, page('b'))
	p.Put(3, page('c')) // one page leaves
	s := p.Stats()
	if s.Hits != 1 || s.Misses != 1 || s.Evictions != 1 || s.Pages != 2 || s.Size != 2 || s.HitRate() != 0.5 {
		t.Fatalf("stats = %+v", s)
	}
}
