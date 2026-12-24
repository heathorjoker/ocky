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
}
