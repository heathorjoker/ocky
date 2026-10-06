// Package store holds ocky's storage engine: the part of the database
// that actually keeps keys and values.
//
// Every change is appended to a log file on disk (see log.go). The map in
// memory is only a fast index: on startup it is rebuilt by replaying the log.
package store

import (
	"errors"
	"sort"
	"sync"
)

// ErrNotFound is returned by Get and Delete when a key does not exist.
var ErrNotFound = errors.New("key not found")

// Store is a key-value store backed by an append-only log.
//
// It is safe to use from many goroutines at once: a read-write mutex lets
// many readers in together, but a writer gets exclusive access.
type Store struct {
	mu   sync.RWMutex
	data map[string]string
	log  *appendLog // nil for a memory-only store
}

// New creates an empty, memory-only Store. Nothing is written to disk.
func New() *Store {
	return &Store{data: make(map[string]string)}
}

// Open opens the database stored in the log file at path, creating the
// file if it does not exist. Existing records are replayed to rebuild
// the in-memory map before Open returns.
func Open(path string) (*Store, error) {
	data, err := replay(path)
	if err != nil {
		return nil, err
	}
	l, err := openLog(path)
	if err != nil {
		return nil, err
	}
	return &Store{data: data, log: l}, nil
}

// Close closes the log file. The Store must not be used afterwards.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.log == nil {
		return nil
	}
	return s.log.close()
}

// Set stores value under key, replacing any previous value.
//
// The change is written to the log first and only then applied to the
// map. If the log write fails, the map is left untouched, so memory
// never holds something the disk does not.
func (s *Store) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.log != nil {
		if err := s.log.append(opSet, key, value); err != nil {
			return err
		}
	}
	s.data[key] = value
	return nil
}

// Get returns the value stored under key, or ErrNotFound.
// Reads never touch the disk: the map always holds the current state.
func (s *Store) Get(key string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.data[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

// Delete removes key, or returns ErrNotFound if it was not there.
// Like Set, it logs the change before applying it.
func (s *Store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data[key]; !ok {
		return ErrNotFound // nothing to delete, so nothing to log
	}
	if s.log != nil {
		if err := s.log.append(opDelete, key, ""); err != nil {
			return err
		}
	}
	delete(s.data, key)
	return nil
}

// Len returns the number of keys stored.
func (s *Store) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.data)
}

// Keys returns all keys in sorted order.
//
// It returns a copy: handing out the map itself would let callers read
// it without holding the lock.
func (s *Store) Keys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.data))
	for k := range s.data {
		keys = append(keys, k)
	}
	// Go deliberately randomizes map iteration order, so sort for
	// stable, readable output.
	sort.Strings(keys)
	return keys
}
