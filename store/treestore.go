package store

import (
	"errors"
	"fmt"
	"sync"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/pager"
	"github.com/heathorjoker/ocky/pool"
	"github.com/heathorjoker/ocky/wal"
)

// TreeStore is a key-value store that keeps everything in a B+ tree on disk,
// protected by a write-ahead log.
//
// Every change goes to the log first, as complete pages followed by a commit
// mark, and Set or Delete return only once it is safe on disk. A power cut
// can lose at most the change that was running, and never leaves half of
// one. Now and then a checkpoint copies the pages into the database file.
//
// It is safe to use from many goroutines at once, as long as only one
// process has the files open.
type TreeStore struct {
	// writer is held by the one transaction that is running, from Begin to
	// Commit or Rollback. Other writers wait for it; readers don't.
	writer sync.Mutex

	// mu protects the committed state. Readers share it. A commit takes it
	// alone, only for the moment it takes to write the log and switch to the
	// new state, so a reader sees all of a transaction or nothing.
	mu   sync.RWMutex
	db   *wal.DB
	tree *btree.Tree // on the committed state; for reads outside transactions
}

// readOnly lets a tree read the committed state. It never needs to write: a
// tree that already exists does not write when it is opened or read.
type readOnly struct{ *wal.View }

func (readOnly) WritePage(pager.PageID, []byte) error { return errReadOnly }
func (readOnly) Allocate() (pager.PageID, error)      { return 0, errReadOnly }
func (readOnly) SetRoot(pager.PageID) error           { return errReadOnly }

var errReadOnly = errors.New("read-only view of the database")

// OpenTree opens the database at path, and its log at path + "-wal",
// creating them if needed. If ocky was not closed properly, it repairs the
// database from the log first; Repair says what it did.
func OpenTree(path string) (*TreeStore, error) {
	db, err := wal.OpenDB(path)
	if err != nil {
		return nil, err
	}
	s := &TreeStore{db: db}
	if db.View.Root() == 0 { // a new database gets its first, empty leaf
		b := wal.NewBasket(db.View)
		if _, err = btree.Open(b); err == nil {
			err = db.View.Commit(b)
		}
	}
	if err == nil {
		s.tree, err = btree.Open(readOnly{db.View})
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return s, nil
}

// Repair reports what OpenTree found and repaired after an earlier stop.
func (s *TreeStore) Repair() wal.Repair { return s.db.Repair }

// Close copies everything into the database file, empties the log and
// closes both. The TreeStore must not be used afterwards.
func (s *TreeStore) Close() error {
	s.writer.Lock()
	defer s.writer.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

// Set stores value under key, replacing any previous value. It is a
// transaction of its own.
func (s *TreeStore) Set(key, value string) error {
	return s.alone(func(tx *Tx) error { return tx.Set(key, value) })
}

// Delete removes key, or returns ErrNotFound if it was not there.
func (s *TreeStore) Delete(key string) error {
	return s.alone(func(tx *Tx) error { return tx.Delete(key) })
}

// alone runs one change as a transaction of its own.
func (s *TreeStore) alone(do func(*Tx) error) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	if err := do(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// CheckpointErr returns why the last automatic checkpoint failed, or nil.
// The changes are safe in the log either way.
func (s *TreeStore) CheckpointErr() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.db.View.CheckpointErr()
}

// PoolStats returns what the buffer pool did so far.
func (s *TreeStore) PoolStats() pool.Stats { return s.db.View.PoolStats() }

// Get returns the committed value stored under key, or ErrNotFound.
func (s *TreeStore) Get(key string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return get(s.tree, key)
}

func get(tree *btree.Tree, key string) (string, error) {
	v, err := tree.Get([]byte(key))
	if errors.Is(err, btree.ErrNotFound) {
		return "", ErrNotFound
	}
	return string(v), err
}

// Scan calls fn for every key from <= key < to, in order, until fn returns
// false. An empty from or to means no limit on that side. fn must not call
// the TreeStore.
func (s *TreeStore) Scan(from, to string, fn func(key, value string) bool) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return scan(s.tree, from, to, fn)
}

func scan(tree *btree.Tree, from, to string, fn func(key, value string) bool) error {
	var end []byte // nil: no limit
	if to != "" {
		end = []byte(to)
	}
	return tree.Scan([]byte(from), end, func(key, value []byte) bool {
		return fn(string(key), string(value))
	})
}

// Count returns the number of keys. It reads every leaf, because the tree
// does not keep a total.
func (s *TreeStore) Count() (int, error) {
	n := 0
	err := s.Scan("", "", func(_, _ string) bool {
		n++
		return true
	})
	return n, err
}
