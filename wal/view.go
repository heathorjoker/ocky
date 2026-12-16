package wal

import (
	"fmt"

	"github.com/heathorjoker/ocky/pager"
)

// View is the newest state of the database: the database file, with the pages
// in the log laid over it. It is a Source, so a Basket can be put on top.
//
// It keeps no pages in RAM, only a list of where each page's newest copy is
// in the log. Only complete changes get into that list.
type View struct {
	file     Source
	log      *Log
	newest   map[pager.PageID]PageCopy
	numPages uint32
	root     pager.PageID
}

// NewView returns the newest state made of file and the changes that Open
// found in the log. Call it before the log takes any new change, and from
// then on commit only through the View.
func NewView(file Source, log *Log) (*View, error) {
	v := &View{
		file:     file,
		log:      log,
		newest:   map[pager.PageID]PageCopy{},
		numPages: file.NumPages(),
		root:     file.Root(),
	}
	for _, change := range log.Changes() {
		v.add(change.Pages, change.NumPages)
	}
	if c, ok := v.newest[pager.HeaderPage]; ok {
		data, err := log.ReadPage(c)
		if err != nil {
			return nil, err
		}
		if v.root, err = pager.HeaderRoot(data); err != nil {
			return nil, fmt.Errorf("page 0 in the log: %w", err)
		}
	}
	return v, nil
}

// add notes the pages of one complete change. Changes come in the order they
// were made, so a later copy simply replaces an earlier one.
func (v *View) add(copies []PageCopy, numPages uint32) {
	for _, c := range copies {
		v.newest[c.ID] = c
	}
	v.numPages = numPages
}

// Commit writes the change in b, a basket on top of v, to the log. Only when
// it is safely on disk do reads see it.
//
// The basket is empty afterwards. After an error it shows the state before
// the change; see Log.Commit for what an error means.
func (v *View) Commit(b *Basket) error {
	defer b.Discard()
	if b.Empty() {
		return nil
	}
	copies, err := v.log.Commit(b)
	if err != nil {
		return err
	}
	v.add(copies, b.NumPages())
	v.root = b.Root()
	return nil
}

// ReadPage returns the newest committed copy of a page: from the log if there
// is one, and from the database file otherwise.
//
// A damaged copy in the log is an error. The file may still have an older
// version of the page, but that would be a wrong answer.
func (v *View) ReadPage(id pager.PageID) ([]byte, error) {
	if c, ok := v.newest[id]; ok && id != pager.HeaderPage {
		return v.log.ReadPage(c)
	}
	return v.file.ReadPage(id)
}

// UsableSize returns how many bytes of each page can be used.
func (v *View) UsableSize() int { return v.file.UsableSize() }

// NumPages returns how many pages the database has. The file may have fewer:
// new pages are only in the log at first.
func (v *View) NumPages() uint32 { return v.numPages }

// Root returns the root's page ID, 0 if there is no tree yet.
func (v *View) Root() pager.PageID { return v.root }
