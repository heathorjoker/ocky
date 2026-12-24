package wal

import (
	"errors"
	"fmt"

	"github.com/heathorjoker/ocky/pager"
)

// DB is a database file together with its write-ahead log, ready to use: put
// a Basket on View, change it, and commit through View.
type DB struct {
	File *pager.Pager
	Log  *Log
	View *View

	// What OpenDB found and repaired.
	Repair Repair
}

// Repair says what OpenDB found after an earlier stop.
type Repair struct {
	Changes        int   // complete changes in the log, copied into the file
	DroppedBytes   int64 // an unfinished change at the end of the log, thrown away
	HeaderRepaired bool  // page 0 was damaged and was taken from the log
	CheckpointErr  error // copying failed; the log still has everything
}

// Needed reports whether the database was not closed properly.
func (r Repair) Needed() bool {
	return r.Changes > 0 || r.DroppedBytes > 0 || r.HeaderRepaired
}

// OpenDB opens the database at path and its log at path + "-wal", creating
// both if needed, and repairs what a power cut or crash left behind:
//
//  1. The log is read from the start. An unfinished change at its end is cut
//     off; it never got an OK.
//  2. If the database file's page 0 is damaged, the newest copy in the log
//     takes its place. (Every other page is read from the log anyway.)
//  3. A checkpoint copies everything into the database file and empties the
//     log.
//
// If the power goes out during this, the next OpenDB does it all again. That
// is safe, because the log holds whole pages, not steps: copying the same
// page twice gives the same page.
//
// If step 3 fails, the database still opens: reads use the log until a later
// checkpoint works. Repair.CheckpointErr says so.
func OpenDB(path string) (*DB, error) {
	log, err := Open(path+"-wal", pager.UsableSize)
	if err != nil {
		return nil, err
	}
	db := &DB{Log: log}
	db.Repair.Changes = len(log.Changes())
	db.Repair.DroppedBytes = log.DroppedBytes()

	db.File, err = pager.Open(path)
	if errors.Is(err, pager.ErrChecksum) {
		if db.Repair.HeaderRepaired, err = repairHeader(path, log); err == nil {
			db.File, err = pager.Open(path)
		}
	}
	if err == nil {
		db.View, err = NewView(db.File, log)
	}
	if err != nil {
		log.Close()
		if db.File != nil {
			db.File.Close()
		}
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	db.Repair.CheckpointErr = db.View.Checkpoint()
	return db, nil
}

// repairHeader puts the newest page 0 from the log into the file and opens it
// again. Without one, the damage stays an error: guessing would be worse.
func repairHeader(path string, log *Log) (bool, error) {
	var newest *PageCopy
	for _, change := range log.Changes() {
		for i, c := range change.Pages {
			if c.ID == pager.HeaderPage {
				newest = &change.Pages[i]
			}
		}
	}
	if newest == nil {
		return false, fmt.Errorf("page 0 is damaged and the log has no copy of it: %w", pager.ErrChecksum)
	}
	data, err := log.ReadPage(*newest)
	if err == nil {
		err = pager.RepairHeader(path, data)
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Close does a last checkpoint and closes both files.
func (db *DB) Close() error {
	return errors.Join(db.View.Close(), db.File.Close())
}
