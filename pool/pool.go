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
	used bool   // read since the clock hand last passed: gets a second chance
}

// Pool holds up to a fixed number of pages. It is safe for use from several
// goroutines at once.
type Pool struct {
	mu    sync.Mutex
	slots []slot
	table map[pager.PageID]int // page ID → its slot: the "page table"
	free  []int                // slots with no page
	hand  int                  // the clock hand: the next slot to look at
	stats Stats
}

// Stats counts what the pool did.
type Stats struct {
	Hits      int64 // Get found the page
	Misses    int64 // Get did not
	Evictions int64 // a page left to make room
	Pages     int   // pages in the pool now
	Size      int   // room for this many
}

// HitRate returns the share of Gets that found their page, from 0 to 1.
func (s Stats) HitRate() float64 {
	if s.Hits+s.Misses == 0 {
		return 0
	}
	return float64(s.Hits) / float64(s.Hits+s.Misses)
}

// Stats returns the counts so far.
func (p *Pool) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.stats
	s.Pages, s.Size = len(p.table), len(p.slots)
	return s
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
		p.stats.Misses++
		return nil, false
	}
	p.stats.Hits++
	p.slots[i].used = true
	return bytes.Clone(p.slots[i].data), true
}

// Put keeps a copy of a page, replacing an older one. If every slot is taken,
// a page that was not used recently makes room; see evict.
func (p *Pool) Put(id pager.PageID, data []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i, ok := p.table[id]; ok {
		p.slots[i].data = bytes.Clone(data)
		return
	}
	if len(p.free) == 0 {
		if len(p.slots) == 0 {
			return
		}
		p.evict()
	}
	i := p.free[len(p.free)-1]
	p.free = p.free[:len(p.free)-1]
	p.slots[i] = slot{id: id, data: bytes.Clone(data)}
	p.table[id] = i
}

// evict frees one slot with the clock algorithm. The hand goes round the
// slots like the hand of a clock. A page that was used since the hand last
// passed gets a second chance: its mark is cleared and the hand moves on. The
// first page without a mark leaves.
//
// So a page that is read often, like the root, always has its mark again by
// the time the hand comes back, and stays. The hand goes round at most twice:
// the first round clears every mark.
func (p *Pool) evict() {
	for {
		s := &p.slots[p.hand]
		i := p.hand
		p.hand = (p.hand + 1) % len(p.slots)
		if s.used {
			s.used = false
			continue
		}
		delete(p.table, s.id)
		p.stats.Evictions++
		*s = slot{}
		p.free = append(p.free, i)
		return
	}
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
