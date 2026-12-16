// Package store holds ocky's storage engines: the part of the database
// that actually keeps keys and values.
//
// TreeStore (treestore.go) is the one the shell uses: a B+ tree on disk.
// Store is the older one, kept because its log comes back as the WAL.
//
// In a Store, every change is appended to a log file on disk (see log.go). The map in
// memory is only a fast index: on startup it is rebuilt by replaying the log.
package store

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

// ErrNotFound is returned by Get and Delete when a key does not exist.
var ErrNotFound = errors.New("key not found")

// RecoveryReport describes a repair Open made to the database file.
type RecoveryReport struct {
	TruncatedAt  int64 // the file was cut back to this many bytes
	DroppedBytes int64 // how many bytes were removed from the end
	Reason       error // what was wrong with them
}

// Store is a key-value store backed by an append-only log.
//
// It is safe to use from many goroutines at once: a read-write mutex lets
// many readers in together, but a writer gets exclusive access.
type Store struct {
	mu       sync.RWMutex
	data     map[string]string
	log      *appendLog      // nil for a memory-only store
	recovery *RecoveryReport // non-nil if Open had to repair the file
}

// New creates an empty, memory-only Store. Nothing is written to disk.
func New() *Store {
	return &Store{data: make(map[string]string)}
}

// Open opens the database stored in the log file at path, creating the
// file if it does not exist. Existing records are replayed to rebuild
// the in-memory map before Open returns.
//
// If the last record is torn or damaged, that is what a crash during
// the last write looks like: the write never completed, so Open cuts it
// off, keeps everything before it, and reports it via Recovery.
// Damage with valid-looking data after it cannot come from a crash, so
// Open refuses to guess and returns an error instead.
func Open(path string) (*Store, error) {
	data, goodEnd, err := replay(path)
	var report *RecoveryReport
	if err != nil {
		var ce *corruptionError
		if !errors.As(err, &ce) {
			return nil, err // not a bad record: wrong file, version, I/O error
		}
		if errors.Is(ce, errUnknownOp) {
			return nil, fmt.Errorf("%w; the file was written by a newer or buggy ocky, refusing to open", err)
		}
		if !ce.atTail() {
			return nil, fmt.Errorf("%w; %d bytes of data follow it, so this is not a torn write. "+
				"Refusing to open: replaying past it could give wrong values", err, ce.fileSize-ce.end)
		}
		if err := truncateFile(path, goodEnd); err != nil {
			return nil, fmt.Errorf("recovering %s: %w", path, err)
		}
		report = &RecoveryReport{
			TruncatedAt:  goodEnd,
			DroppedBytes: ce.fileSize - goodEnd,
			Reason:       ce.err,
		}
	}

	l, err := openLog(path)
	if err != nil {
		return nil, err
	}
	return &Store{data: data, log: l, recovery: report}, nil
}

// Recovery reports what Open repaired, or nil if the file was clean.
func (s *Store) Recovery() *RecoveryReport {
	return s.recovery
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
