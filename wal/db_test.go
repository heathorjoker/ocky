package wal

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/pager"
)

// openReal opens path with OpenDB and returns the tree on it.
func openReal(t *testing.T, path string) (*DB, *Basket, *btree.Tree) {
	t.Helper()
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Log.Close(); db.File.Close() })
	b := NewBasket(db.View)
	tree, err := btree.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.View.Commit(b); err != nil {
		t.Fatal(err)
	}
	return db, b, tree
}

// copyFiles copies a database and its log, as a power cut would leave them,
// to a fresh folder.
func copyFiles(t *testing.T, path string) string {
	t.Helper()
	to := filepath.Join(t.TempDir(), "copy.db")
	for _, ext := range []string{"", "-wal"} {
		raw, err := os.ReadFile(path + ext)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to+ext, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return to
}

func TestOpenDBNewAndClean(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.db")
	db, b, tree := openReal(t, path)
	put(t, tree, "dave", "cairo")
	if err := db.View.Commit(b); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	again, _, tree := openReal(t, path)
	if again.Repair.Needed() {
		t.Fatalf("a properly closed database needed repair: %+v", again.Repair)
	}
	checkRecords(t, "after Close", records(t, tree), map[string]string{"dave": "cairo"})
}

// TestOpenDBAfterCrash leaves the files as a crash would: changes only in the
// log, and an unfinished one at its end. OpenDB must copy everything into the
// file and empty the log.
func TestOpenDBAfterCrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crash.db")
	db, b, tree := openReal(t, path)
	want := map[string]string{}
	for n := range 30 {
		key := fmt.Sprint("key", n)
		want[key] = fmt.Sprintf("%0500d", n)
		put(t, tree, key, want[key])
		if err := db.View.Commit(b); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Log.AppendPage(1, make([]byte, pager.UsableSize)); err != nil {
		t.Fatal(err)
	}
	crashed := copyFiles(t, path)

	again, _, tree := openReal(t, crashed)
	r := again.Repair
	if r.Changes != 31 || r.DroppedBytes == 0 || r.HeaderRepaired || r.CheckpointErr != nil {
		t.Fatalf("repair = %+v; want 31 changes and dropped bytes", r)
	}
	if size := len(read(t, crashed+"-wal")); size != headerSize {
		t.Fatalf("the log still has %d bytes", size)
	}
	checkRecords(t, "after repair", records(t, tree), want)
}

// TestTornHeader damages page 0 halfway through a checkpoint. The log has a
// good copy, so nothing is lost.
func TestTornHeader(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "torn.db"))
	want := map[string]string{}
	for n := range 12 { // enough to split the root, so page 0 changes
		key := fmt.Sprint("key", n)
		want[key] = fmt.Sprintf("%0900d", n)
		put(t, db.tree, key, want[key])
		db.commit(t)
	}
	f := db.breakFile()
	f.callsLeft = 1 // the file grows by a page first, then page 0 is torn
	f.onCall = func(what string) {}
	tearHeader := func() {
		raw := read(t, db.path)
		copy(raw[2000:pager.PageSize], bytes.Repeat([]byte{0xEE}, pager.PageSize-2000))
		if err := os.WriteFile(db.path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.view.Checkpoint(); !errors.Is(err, errStop) {
		t.Fatal(err)
	}
	tearHeader()
	if _, err := pager.Open(copyFiles(t, db.path)); !errors.Is(err, pager.ErrChecksum) {
		t.Fatalf("the test did not damage page 0: %v", err)
	}

	again, _, tree := openReal(t, copyFiles(t, db.path))
	if !again.Repair.HeaderRepaired {
		t.Fatalf("repair = %+v; want page 0 repaired", again.Repair)
	}
	checkRecords(t, "after repair", records(t, tree), want)

	// Without the log, a damaged page 0 stays an error.
	alone := copyFiles(t, db.path)
	if err := os.Remove(alone + "-wal"); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenDB(alone); !errors.Is(err, pager.ErrChecksum) {
		t.Fatalf("error = %v, want ErrChecksum", err)
	}
}

// TestRepairStoppedAgain cuts the power during the repair itself, at every
// point. Every next start must still get everything back.
func TestRepairStoppedAgain(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "again.db"))
	want := map[string]string{}
	for n := range 25 {
		key := fmt.Sprint("key", n%15)
		want[key] = fmt.Sprintf("%0700d", n)
		put(t, db.tree, key, want[key])
		db.commit(t)
	}
	crashed := copyFiles(t, db.path)
	for stopAt := 0; ; stopAt++ {
		path := copyFiles(t, crashed)
		// The first repair, stopped after stopAt calls to the file.
		first := openDB(t, path)
		f := first.breakFile()
		f.callsLeft = stopAt
		err := first.view.Checkpoint()
		first.pg.Close()
		first.log.Close()

		again, _, tree := openReal(t, path)
		if again.Repair.CheckpointErr != nil {
			t.Fatal(again.Repair.CheckpointErr)
		}
		checkRecords(t, fmt.Sprintf("stopped after %d calls", stopAt), records(t, tree), want)
		if err == nil {
			return
		}
	}
}
