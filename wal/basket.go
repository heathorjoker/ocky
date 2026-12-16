package wal

import (
	"bytes"
	"fmt"

	"github.com/heathorjoker/ocky/pager"
)

// Source is the database as it was before a change. *pager.Pager is one.
type Source interface {
	UsableSize() int
	NumPages() uint32
	ReadPage(id pager.PageID) ([]byte, error)
	Root() pager.PageID
}

// Basket collects everything one change does to the database, in RAM.
//
// The tree uses it like the real pages: it can read, write and add them. But
// writes and new pages stay in the basket, and Source is never touched. When
// the change is complete, all of it can be handed over at once. If it fails,
// Discard forgets it.
type Basket struct {
	src      Source
	pages    map[pager.PageID][]byte
	order    []pager.PageID // the keys of pages, in the order they came in
	numPages uint32
	root     pager.PageID
}

// NewBasket returns an empty basket on top of src.
func NewBasket(src Source) *Basket {
	b := &Basket{src: src}
	b.Discard()
	return b
}

// Discard empties the basket, so that it shows src as it is now.
func (b *Basket) Discard() {
	b.pages = map[pager.PageID][]byte{}
	b.order = nil
	b.numPages = b.src.NumPages()
	b.root = b.src.Root()
}

// UsableSize returns how many bytes of each page can be used.
func (b *Basket) UsableSize() int { return b.src.UsableSize() }

// NumPages returns how many pages the database has, new ones included.
func (b *Basket) NumPages() uint32 { return b.numPages }

// Root returns the root's page ID as this change sees it.
func (b *Basket) Root() pager.PageID { return b.root }

// RootChanged reports whether page 0 has to change too.
func (b *Basket) RootChanged() bool { return b.root != b.src.Root() }

// Empty reports whether the change did nothing so far.
func (b *Basket) Empty() bool { return len(b.order) == 0 && !b.RootChanged() }

// Changed returns the pages in the basket, in the order they came in. A page
// written twice is there once, with its newest contents.
func (b *Basket) Changed() []pager.PageID { return b.order }

// ReadPage returns a copy of a page: from the basket if it is in there, since
// a change must see its own writes, and from the source otherwise.
func (b *Basket) ReadPage(id pager.PageID) ([]byte, error) {
	if data, ok := b.pages[id]; ok {
		return bytes.Clone(data), nil
	}
	return b.src.ReadPage(id)
}

// WritePage puts a copy of data into the basket.
func (b *Basket) WritePage(id pager.PageID, data []byte) error {
	if len(data) != b.UsableSize() {
		return fmt.Errorf("write page %d: %w (got %d bytes, want %d)", id, pager.ErrBadPageSize, len(data), b.UsableSize())
	}
	if id == pager.HeaderPage {
		return pager.ErrHeaderPage
	}
	if uint32(id) >= b.numPages {
		return fmt.Errorf("write page %d: %w (there are %d pages)", id, pager.ErrPageOutOfRange, b.numPages)
	}
	b.put(id, bytes.Clone(data))
	return nil
}

func (b *Basket) put(id pager.PageID, data []byte) {
	if _, ok := b.pages[id]; !ok {
		b.order = append(b.order, id)
	}
	b.pages[id] = data
}

// Allocate gives out the next free page number. The database file does not
// grow yet; the new page, all zeros, is only in the basket.
func (b *Basket) Allocate() (pager.PageID, error) {
	id := pager.PageID(b.numPages)
	b.numPages++
	b.put(id, make([]byte, b.UsableSize()))
	return id, nil
}

// SetRoot changes the root for this change only.
func (b *Basket) SetRoot(id pager.PageID) error {
	if id == pager.HeaderPage || uint32(id) >= b.numPages {
		return fmt.Errorf("set root to page %d: %w (there are %d pages)", id, pager.ErrPageOutOfRange, b.numPages)
	}
	b.root = id
	return nil
}
