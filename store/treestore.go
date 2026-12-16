package store

import (
	"errors"
	"fmt"
	"sync"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/pager"
)

// TreeStore is a key-value store that keeps everything in a B+ tree on disk.
// Nothing is loaded at startup and nothing is kept in RAM: every call reads
// the pages it needs.
//
// Every change is on disk when Set or Delete returns. But changing pages in
// place is not crash-safe yet: a power cut during a write can damage pages
// that held older records. The log-backed Store does not have that problem;
// a WAL will bring the same safety here.
//
// It is safe to use from many goroutines at once, as long as only one
// process has the file open.
type TreeStore struct {
	mu   sync.RWMutex
	pg   *pager.Pager
	tree *btree.Tree

	// failed is the first write error. A change that stopped halfway leaves
	// a tree that is safe to read but not to change, so later writes are
	// refused.
	failed error
}

// OpenTree opens the database in the page file at path, creating the file if
// it does not exist.
func OpenTree(path string) (*TreeStore, error) {
	pg, err := pager.Open(path)
	if err != nil {
		return nil, err
	}
	tree, err := btree.Open(pg)
	if err == nil {
		err = pg.Sync() // a new file just got its first leaf
	}
	if err != nil {
		pg.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &TreeStore{pg: pg, tree: tree}, nil
}

// RecoveredBytes reports how many bytes of a partial last page were cut off
// when the file was opened, or 0 if it was clean.
func (s *TreeStore) RecoveredBytes() int64 { return s.pg.RecoveredBytes() }

// Close closes the file. The TreeStore must not be used afterwards.
func (s *TreeStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pg.Close()
}

// Set stores value under key, replacing any previous value.
func (s *TreeStore) Set(key, value string) error {
	return s.change(func() error { return s.tree.Put([]byte(key), []byte(value)) })
}

// Delete removes key, or returns ErrNotFound if it was not there.
func (s *TreeStore) Delete(key string) error {
	return s.change(func() error { return s.tree.Delete([]byte(key)) })
}

// change runs one change to the tree and makes sure it is on disk.
func (s *TreeStore) change(do func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed != nil {
		return fmt.Errorf("read-only after an earlier write failed: %w", s.failed)
	}
	err := do()
	switch {
	case errors.Is(err, btree.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, btree.ErrRecordTooLarge):
		return err // refused before anything was written
	case err == nil:
		err = s.pg.Sync()
	}
	s.failed = err
	return err
}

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
