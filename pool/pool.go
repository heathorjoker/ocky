// Package pool is ocky's buffer pool: a fixed number of pages kept in RAM, so
// that reading them again needs no disk.
//
// The pool only remembers pages that are safe somewhere else already (in the
// write-ahead log or the database file). So any page can leave at any time
// without being written first.
package pool

import (
	"bytes"
	"sync"

	"github.com/heathorjoker/ocky/pager"
)

// slot is one place for a page.
type slot struct {
	id   pager.PageID
	data []byte // nil: the slot is free
}

// Pool holds up to a fixed number of pages. It is safe for use from several
// goroutines at once.
type Pool struct {
	mu    sync.Mutex
	slots []slot
	table map[pager.PageID]int // page ID → its slot: the "page table"
	free  []int                // slots with no page
}

// New returns an empty pool with room for size pages.
func New(size int) *Pool {
	p := &Pool{slots: make([]slot, size), table: make(map[pager.PageID]int, size)}
	for i := size - 1; i >= 0; i-- {
		p.free = append(p.free, i)
	}
	return p
}

// Size returns how many pages fit.
func (p *Pool) Size() int { return len(p.slots) }

// Len returns how many pages are in the pool.
func (p *Pool) Len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.table)
}

// Get returns a copy of a page if the pool has it. A copy, because callers may
// change what they get, and the pool's page must stay as it is on disk.
func (p *Pool) Get(id pager.PageID) ([]byte, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, ok := p.table[id]
	if !ok {
		return nil, false
	}
	return bytes.Clone(p.slots[i].data), true
}

// Put keeps a copy of a page, replacing an older one. If every slot is taken,
// the page is not kept.
func (p *Pool) Put(id pager.PageID, data []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i, ok := p.table[id]; ok {
		p.slots[i].data = bytes.Clone(data)
		return
	}
	if len(p.free) == 0 {
		return
	}
	i := p.free[len(p.free)-1]
	p.free = p.free[:len(p.free)-1]
	p.slots[i] = slot{id: id, data: bytes.Clone(data)}
	p.table[id] = i
}

// Drop forgets a page, for example because a newer version exists.
func (p *Pool) Drop(id pager.PageID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i, ok := p.table[id]; ok {
		delete(p.table, id)
		p.slots[i] = slot{}
		p.free = append(p.free, i)
	}
}
