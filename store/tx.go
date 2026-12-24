package store

import (
	"errors"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/wal"
)

// ErrTxDone means the transaction was already committed or rolled back.
var ErrTxDone = errors.New("transaction already ended")

// ErrTxFailed means a change inside the transaction failed halfway. Only
// Rollback is possible then.
var ErrTxFailed = errors.New("transaction failed; roll it back")

// Tx is a transaction: changes that count together, all or nothing.
//
// All its pages collect in one basket, in RAM. Commit writes them to the log
// with a single commit mark and a single fsync. Rollback throws the basket
// away. Until Commit, nothing reaches the disk.
//
// A Tx is used by one goroutine at a time.
type Tx struct {
	s      *TreeStore
	basket *wal.Basket
	tree   *btree.Tree // on the basket: sees the transaction's own changes
	failed error
	done   bool
}

// Begin starts a transaction. Only one runs at a time; Begin waits until the
// one before has ended. Readers are not held up: until Commit, they see the
// state before the transaction.
func (s *TreeStore) Begin() (*Tx, error) {
	s.writer.Lock()
	b := wal.NewBasket(s.db.View)
	tree, err := btree.Open(b)
	if err != nil {
		s.writer.Unlock()
		return nil, err
	}
	return &Tx{s: s, basket: b, tree: tree}, nil
}

// Set stores value under key, inside the transaction.
func (tx *Tx) Set(key, value string) error {
	return tx.change(func() error { return tx.tree.Put([]byte(key), []byte(value)) })
}

// Delete removes key inside the transaction, or returns ErrNotFound.
func (tx *Tx) Delete(key string) error {
	return tx.change(func() error { return tx.tree.Delete([]byte(key)) })
}

func (tx *Tx) change(do func() error) error {
	if err := tx.usable(); err != nil {
		return err
	}
	err := do()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, btree.ErrNotFound):
		return ErrNotFound // nothing was changed
	case errors.Is(err, btree.ErrRecordTooLarge):
		return err // refused before anything was changed
	}
	tx.failed = err // the tree in the basket may be half changed
	return err
}

func (tx *Tx) usable() error {
	if tx.done {
		return ErrTxDone
	}
	if tx.failed != nil {
		return errors.Join(ErrTxFailed, tx.failed)
	}
	return nil
}

// Get returns the value under key as the transaction sees it, its own
// changes included.
func (tx *Tx) Get(key string) (string, error) {
	if err := tx.usable(); err != nil {
		return "", err
	}
	return get(tx.tree, key)
}

// Scan is TreeStore.Scan as the transaction sees it.
func (tx *Tx) Scan(from, to string, fn func(key, value string) bool) error {
	if err := tx.usable(); err != nil {
		return err
	}
	return scan(tx.tree, from, to, fn)
}

// Commit makes all the transaction's changes count, with one commit mark and
// one fsync. After an error, none of them count.
func (tx *Tx) Commit() error {
	if err := tx.usable(); err != nil {
		if !tx.done {
			tx.Rollback()
		}
		return err
	}
	tx.done = true
	defer tx.s.writer.Unlock()
	tx.s.mu.Lock() // readers wait only for this moment
	defer tx.s.mu.Unlock()
	return tx.s.db.View.Commit(tx.basket)
}

// Rollback throws all the transaction's changes away. It returns ErrTxDone if
// the transaction had already ended.
func (tx *Tx) Rollback() error {
	if tx.done {
		return ErrTxDone
	}
	tx.done = true
	tx.basket.Discard()
	tx.s.writer.Unlock()
	return nil
}
