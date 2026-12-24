package store

import (
	"errors"
	"fmt"
	"sync"

	"github.com/heathorjoker/ocky/btree"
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
	mu     sync.RWMutex
	db     *wal.DB
	basket *wal.Basket // empty between changes
	tree   *btree.Tree
}

// OpenTree opens the database at path, and its log at path + "-wal",
// creating them if needed. If ocky was not closed properly, it repairs the
// database from the log first; Repair says what it did.
func OpenTree(path string) (*TreeStore, error) {
	db, err := wal.OpenDB(path)
	if err != nil {
		return nil, err
	}
	s := &TreeStore{db: db, basket: wal.NewBasket(db.View)}
	s.tree, err = btree.Open(s.basket)
	if err == nil {
		err = db.View.Commit(s.basket) // a new database just got its first leaf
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
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.Close()
}

// Set stores value under key, replacing any previous value.
func (s *TreeStore) Set(key, value string) error {
	return s.change(func() error { return s.tree.Put([]byte(key), []byte(value)) })
}

// Delete removes key, or returns ErrNotFound if it was not there.
func (s *TreeStore) Delete(key string) error {
	return s.change(func() error { return s.tree.Delete([]byte(key)) })
}

// change runs one change to the tree. Its pages collect in the basket and go
// to the log together. If anything fails, the basket is thrown away and the
// change never happened.
func (s *TreeStore) change(do func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := do(); err != nil {
		s.basket.Discard()
		if errors.Is(err, btree.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	return s.db.View.Commit(s.basket)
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

// Get returns the value stored under key, or ErrNotFound.
func (s *TreeStore) Get(key string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, err := s.tree.Get([]byte(key))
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
	var end []byte // nil: no limit
	if to != "" {
		end = []byte(to)
	}
	return s.tree.Scan([]byte(from), end, func(key, value []byte) bool {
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
