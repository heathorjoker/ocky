package wal

import (
	"errors"
	"fmt"
	"path/filepath"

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
	CutBytes       int64 // a partial page at the end of the database file, cut off
}

// Needed reports whether the database was not closed properly.
func (r Repair) Needed() bool {
	return r.Changes > 0 || r.DroppedBytes > 0 || r.HeaderRepaired || r.CutBytes > 0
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
	db := &DB{}
	err := db.open(path)
	if err != nil {
		if db.Log != nil {
			db.Log.Close()
		}
		if db.File != nil {
			db.File.Close()
		}
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	db.Repair.CheckpointErr = db.View.Checkpoint()
	return db, nil
}

func (db *DB) open(path string) error {
	// The database file comes first, so that a file that is not ours is
	// refused before a log is created next to it.
	file, fileErr := pager.Open(path)
	if fileErr != nil && !errors.Is(fileErr, pager.ErrChecksum) {
		return fileErr
	}
	log, err := Open(path+"-wal", pager.UsableSize)
	if err != nil {
		return err
	}
	db.Log = log
	db.Repair.Changes = len(log.Changes())
	db.Repair.DroppedBytes = log.DroppedBytes()
	if fileErr != nil {
		if db.Repair.HeaderRepaired, err = repairHeader(path, log); err != nil {
			return err
		}
		if file, err = pager.Open(path); err != nil {
			return err
		}
	}
	db.File = file
	db.Repair.CutBytes = file.RecoveredBytes()
	// A new database file's name must be safe too, not only its contents.
	if err := syncDir(filepath.Dir(path)); err != nil {
		return err
	}
	db.View, err = NewView(file, log)
	return err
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
