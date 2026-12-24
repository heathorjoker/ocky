package wal

import (
	"errors"
	"fmt"
	"slices"

	"github.com/heathorjoker/ocky/pager"
	"github.com/heathorjoker/ocky/pool"
)

// checkpointPages is how many page copies the log may hold before a commit
// also does a checkpoint: about 4 MB, the same as SQLite. A bigger log means
// fewer writes to the database file, but more to repair after a power cut.
const checkpointPages = 1000

// PoolPages is how many pages the buffer pool keeps in RAM: 1 MB.
const PoolPages = 256

// File is the database file. *pager.Pager is one.
type File interface {
	Source
	WritePage(id pager.PageID, data []byte) error
	Allocate() (pager.PageID, error)
	SetRoot(id pager.PageID) error
	Sync() error
}

// View is the newest state of the database: the database file, with the pages
// in the log laid over it. It is a Source, so a Basket can be put on top.
//
// It keeps no pages in RAM, only a list of where each page's newest copy is
// in the log. Only complete changes get into that list.
type View struct {
	file     File
	log      *Log
	newest   map[pager.PageID]PageCopy
	pool     *pool.Pool // pages of this state, kept in RAM
	numPages uint32
	root     pager.PageID

	logged        int   // page copies in the log, old ones included
	limit         int   // how many of them start a checkpoint
	nextTry       int   // the same, but later after a failed checkpoint
	checkpointErr error // why the last automatic checkpoint failed
}

// NewView returns the newest state made of file and the changes that Open
// found in the log. Call it before the log takes any new change, and from
// then on commit only through the View.
func NewView(file File, log *Log) (*View, error) {
	v := &View{
		file:     file,
		log:      log,
		newest:   map[pager.PageID]PageCopy{},
		pool:     pool.New(PoolPages),
		numPages: file.NumPages(),
		root:     file.Root(),
		limit:    checkpointPages,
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
	v.logged += len(copies)
}

// Commit writes the change in b, a basket on top of v, to the log. Only when
// it is safely on disk do reads see it.
//
// The basket is empty afterwards. After an error it shows the state before
// the change; see Log.Commit for what an error means.
//
// When the log has become big enough, Commit also does a checkpoint. If that
// fails, Commit still returns nil, since the change itself is safe in the
// log. CheckpointErr tells, and a later commit tries again.
func (v *View) Commit(b *Basket) error {
	defer b.Discard()
	if b.Empty() {
		return nil
	}
	copies, err := v.log.Commit(b)
	if err != nil {
		return err
	}
	for _, id := range b.Changed() {
		// The new version goes straight into the pool, replacing the old
		// one: pages just changed are likely to be read again soon.
		v.pool.Put(id, b.pages[id])
	}
	v.add(copies, b.NumPages())
	v.root = b.Root()
	if v.logged >= max(v.limit, v.nextTry) {
		if v.checkpointErr = v.Checkpoint(); v.checkpointErr != nil {
			v.nextTry = v.logged + v.limit // not again at every commit
		}
	}
	return nil
}

// CheckpointErr returns why the last checkpoint done by Commit failed, or nil.
func (v *View) CheckpointErr() error { return v.checkpointErr }

// Checkpoint copies the newest version of every page in the log into the
// database file and then empties the log.
//
// The order makes it safe: the log is emptied only after the database file is
// synced. Until then the log still has everything, so it does not matter if
// the file is left with some new pages, some old ones, and a torn one. Reads
// keep using the log, and the next checkpoint writes all the pages again.
//
// Writing all of them again is also what makes it right to go on after a
// failed fsync: the system may have forgotten the pages it could not save.
func (v *View) Checkpoint() error {
	if v.logged == 0 {
		return nil
	}
	if err := v.copyPages(); err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	if err := v.file.Sync(); err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	// From here on the file has everything, even if emptying the log fails.
	clear(v.newest)
	v.logged, v.nextTry = 0, 0
	return v.log.Reset()
}

func (v *View) copyPages() error {
	for v.file.NumPages() < v.numPages {
		if _, err := v.file.Allocate(); err != nil {
			return err
		}
	}
	ids := make([]pager.PageID, 0, len(v.newest))
	for id := range v.newest {
		ids = append(ids, id)
	}
	slices.Sort(ids) // front to back through the file
	for _, id := range ids {
		if id == pager.HeaderPage {
			if err := v.file.SetRoot(v.root); err != nil {
				return err
			}
			continue
		}
		data, err := v.log.ReadPage(v.newest[id])
		if err != nil {
			return err
		}
		if err := v.file.WritePage(id, data); err != nil {
			return err
		}
	}
	return nil
}

// Close does a last checkpoint, so that the database file alone is complete,
// and closes the log. The database file stays open.
func (v *View) Close() error {
	return errors.Join(v.Checkpoint(), v.log.Close())
}

// ReadPage returns the newest committed copy of a page: from the buffer pool
// if it is there, else from the log if that has a copy, and else from the
// database file. A page read from a file is kept in the pool.
//
// A damaged copy in the log is an error. The file may still have an older
// version of the page, but that would be a wrong answer.
func (v *View) ReadPage(id pager.PageID) ([]byte, error) {
	if data, ok := v.pool.Get(id); ok {
		return data, nil
	}
	var data []byte
	var err error
	if c, ok := v.newest[id]; ok && id != pager.HeaderPage {
		data, err = v.log.ReadPage(c)
	} else {
		data, err = v.file.ReadPage(id)
	}
	if err != nil {
		return nil, err
	}
	v.pool.Put(id, data)
	return data, nil
}

// PoolStats returns what the buffer pool did so far.
func (v *View) PoolStats() pool.Stats { return v.pool.Stats() }

// UsableSize returns how many bytes of each page can be used.
func (v *View) UsableSize() int { return v.file.UsableSize() }

// NumPages returns how many pages the database has. The file may have fewer:
// new pages are only in the log at first.
func (v *View) NumPages() uint32 { return v.numPages }

// Root returns the root's page ID, 0 if there is no tree yet.
func (v *View) Root() pager.PageID { return v.root }
