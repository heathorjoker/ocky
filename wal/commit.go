package wal

import (
	"errors"
	"fmt"

	"github.com/heathorjoker/ocky/pager"
)

// ErrLogFailed means an earlier fsync of the log failed. What is on disk is
// then unknown, so the log takes no more changes until it is opened again.
var ErrLogFailed = errors.New("write-ahead log failed earlier")

// Commit writes one complete change to the log: a copy of every page in the
// basket, page 0 if the root moved, and a commit mark. When it returns
// without an error, the change is on disk and survives a power cut.
//
// It returns where the copies are in the log. The basket is left as it is.
//
// An error means the change does not count:
//
//   - If writing failed, say on a full disk, there is no commit mark. The log
//     goes back to where it was and can be used again.
//   - If the final fsync failed, nobody knows what the disk has saved. The
//     change may turn up after a restart or not, and the log refuses any
//     further change with ErrLogFailed.
func (l *Log) Commit(b *Basket) ([]PageCopy, error) {
	if l.failed != nil {
		return nil, fmt.Errorf("%w: %w", ErrLogFailed, l.failed)
	}
	if b.Empty() {
		return nil, nil
	}
	end, crc := l.end, l.crc
	copies, err := l.add(b)
	if err != nil {
		l.end, l.crc = end, crc
		// Only tidying up, so an error does not matter: without a commit mark
		// the leftovers do not count, and the next change overwrites them.
		l.f.Truncate(end)
		return nil, err
	}
	if err := l.Sync(); err != nil {
		l.failed = err
		return nil, fmt.Errorf("write-ahead log: %w", err)
	}
	return copies, nil
}

// add writes the entries of one change without waiting for the disk.
func (l *Log) add(b *Basket) ([]PageCopy, error) {
	var copies []PageCopy
	for _, id := range b.Changed() {
		c, err := l.AppendPage(id, b.pages[id])
		if err != nil {
			return nil, err
		}
		copies = append(copies, c)
	}
	if b.RootChanged() {
		c, err := l.AppendPage(pager.HeaderPage, pager.HeaderBytes(b.Root()))
		if err != nil {
			return nil, err
		}
		copies = append(copies, c)
	}
	return copies, l.AppendCommit(b.NumPages())
}
