package wal

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/pager"
)

var _ File = (*pager.Pager)(nil)

var errStop = errors.New("stopped")

// badFile is a database file that fails after some calls. The page being
// written then is left torn: half new, half junk.
type badFile struct {
	*pager.Pager
	path      string
	callsLeft int // -1: no limit
	syncErr   error
	onCall    func(what string)
}

func (f *badFile) call(what string) error {
	if f.onCall != nil {
		f.onCall(what)
	}
	if f.callsLeft == 0 {
		return errStop
	}
	f.callsLeft--
	return nil
}

func (f *badFile) WritePage(id pager.PageID, data []byte) error {
	if err := f.call("write"); err != nil {
		raw, openErr := os.OpenFile(f.path, os.O_RDWR, 0)
		if openErr != nil {
			return openErr
		}
		defer raw.Close()
		torn := append(bytes.Clone(data[:2000]), bytes.Repeat([]byte{0xEE}, 2000)...)
		if _, err := raw.WriteAt(torn, int64(id)*pager.PageSize); err != nil {
			return err
		}
		return err
	}
	return f.Pager.WritePage(id, data)
}

func (f *badFile) Allocate() (pager.PageID, error) {
	if err := f.call("write"); err != nil {
		return 0, err
	}
	return f.Pager.Allocate()
}

func (f *badFile) SetRoot(id pager.PageID) error {
	if err := f.call("write"); err != nil {
		return err
	}
	return f.Pager.SetRoot(id)
}

func (f *badFile) Sync() error {
	if err := f.call("sync"); err != nil {
		return err
	}
	if f.syncErr != nil {
		return f.syncErr
	}
	return f.Pager.Sync()
}

// breakFile puts a badFile under the view.
func (db *walDB) breakFile() *badFile {
	f := &badFile{Pager: db.pg, path: db.path, callsLeft: -1}
	db.view.file = f
	return f
}

// fileAlone reads the records from a copy of the database file without its
// log.
func (db *walDB) fileAlone(t *testing.T) map[string]string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "alone.db")
	if err := os.WriteFile(path, read(t, db.path), 0o644); err != nil {
		t.Fatal(err)
	}
	pg, err := pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	tree, err := btree.Open(pg)
	if err != nil {
		t.Fatal(err)
	}
	return records(t, tree)
}

func checkRecords(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s: %d records, want %d", what, len(got), len(want))
	}
}

// TestAutomaticCheckpoint makes random changes with a small limit. The log
// must stay small, and nothing may get lost on the way to the file.
func TestAutomaticCheckpoint(t *testing.T) {
	const limit = 20
	db := openDB(t, filepath.Join(t.TempDir(), "cp.db"))
	db.view.limit = limit
	rng := rand.New(rand.NewSource(10))
	want := map[string]string{}
	checkpoints := 0
	for n := range 1500 {
		key := fmt.Sprintf("key%03d", rng.Intn(200))
		if _, ok := want[key]; ok && rng.Intn(10) < 1+n/200 {
			if err := db.tree.Delete([]byte(key)); err != nil {
				t.Fatal(err)
			}
			delete(want, key)
		} else {
			want[key] = fmt.Sprintf("%0*d", 1+rng.Intn(900), n)
			put(t, db.tree, key, want[key])
		}
		db.commit(t)
		if err := db.view.CheckpointErr(); err != nil {
			t.Fatal(err)
		}
		if db.view.logged >= limit {
			t.Fatalf("after %d changes the log holds %d page copies", n+1, db.view.logged)
		}
		if db.view.logged == 0 {
			checkpoints++
			if size := len(read(t, db.path+"-wal")); size != headerSize {
				t.Fatalf("the emptied log has %d bytes", size)
			}
			if checkpoints%10 == 0 {
				checkRecords(t, "file alone", db.fileAlone(t), want)
			}
		}
		if n%100 == 99 {
			checkRecords(t, "running", records(t, db.tree), want)
			db = db.reopen(t)
			db.view.limit = limit
			checkRecords(t, "after a restart", records(t, db.tree), want)
		}
	}
	if checkpoints < 50 {
		t.Fatalf("only %d checkpoints", checkpoints)
	}

	if err := db.view.Close(); err != nil {
		t.Fatal(err)
	}
	checkRecords(t, "file alone after Close", db.fileAlone(t), want)
}

// TestCheckpointOrder checks that the database file is synced after its last
// write and before the log is touched.
func TestCheckpointOrder(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "cp.db"))
	put(t, db.tree, "dave", "cairo")
	db.commit(t)
	db.disk.calls = nil
	var calls []string
	db.breakFile().onCall = func(what string) {
		if len(db.disk.calls) > 0 {
			t.Fatalf("the log was touched before the file's %s", what)
		}
		calls = append(calls, what)
	}
	if err := db.view.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	if n := slices.Index(calls, "sync"); n < 1 || n != len(calls)-1 {
		t.Fatalf("database file saw %v, want writes and then one sync", calls)
	}
	if want := []string{"truncate", "sync", "truncate", "write", "sync"}; !slices.Equal(db.disk.calls, want) {
		t.Fatalf("log saw %v, want %v", db.disk.calls, want)
	}
}

// TestCheckpointOnlyNewest changes one key many times: one page is copied.
func TestCheckpointOnlyNewest(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "cp.db"))
	if err := db.view.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	for n := range 50 {
		put(t, db.tree, "dave", fmt.Sprint(n))
		db.commit(t)
	}
	writes := 0
	db.breakFile().onCall = func(what string) {
		if what == "write" {
			writes++
		}
	}
	if logged := db.view.logged; logged != 50 {
		t.Fatalf("%d page copies in the log, want 50", logged)
	}
	if err := db.view.Checkpoint(); err != nil || writes != 1 {
		t.Fatalf("%d pages copied, want 1 (%v)", writes, err)
	}
	checkRecords(t, "file alone", db.fileAlone(t), map[string]string{"dave": "49"})
}

// TestStoppedCheckpoint stops a checkpoint before each of its calls in turn,
// with a torn page where it stopped. Nothing may be lost: not for the running
// program, not after a restart, and not once a checkpoint gets through.
func TestStoppedCheckpoint(t *testing.T) {
	for stopAt := 0; ; stopAt++ {
		db := openDB(t, filepath.Join(t.TempDir(), "cp.db"))
		want := map[string]string{}
		set := func(n int) {
			key := fmt.Sprintf("key%02d", n%20)
			want[key] = fmt.Sprintf("%0900d", n)
			put(t, db.tree, key, want[key])
			db.commit(t)
		}
		for n := range 12 {
			set(n)
		}
		if err := db.view.Checkpoint(); err != nil {
			t.Fatal(err)
		}
		for n := range 20 {
			set(n + 5)
		}

		f := db.breakFile()
		f.callsLeft = stopAt
		err := db.view.Checkpoint()
		if err == nil {
			if stopAt < 10 {
				t.Fatalf("a checkpoint with only %d calls", stopAt)
			}
			return // it got through: every call has had its turn
		}
		if !errors.Is(err, errStop) {
			t.Fatal(err)
		}
		checkRecords(t, "running", records(t, db.tree), want)
		db = db.reopen(t)
		checkRecords(t, "after a restart", records(t, db.tree), want)
		set(99)
		if err := db.view.Checkpoint(); err != nil {
			t.Fatal(err)
		}
		checkRecords(t, "file alone", db.fileAlone(t), want)
	}
}

// TestCheckpointSyncFails keeps the log when the file could not be synced, and
// writes every page again at the next try. The change itself is no error.
func TestCheckpointSyncFails(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "cp.db"))
	db.view.limit = db.view.logged + 1
	f := db.breakFile()
	f.syncErr = errors.New("I/O error")
	writes := 0
	f.onCall = func(what string) {
		if what == "write" {
			writes++
		}
	}
	put(t, db.tree, "dave", "cairo")
	db.commit(t)
	if !errors.Is(db.view.CheckpointErr(), f.syncErr) {
		t.Fatalf("CheckpointErr = %v, want the I/O error", db.view.CheckpointErr())
	}
	if again, _ := openLog(t, db.path+"-wal"); len(again.Changes()) != 2 {
		t.Fatalf("the log has %d changes, want 2", len(again.Changes()))
	}

	f.syncErr, writes = nil, 0
	if err := db.view.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	if writes != 2 { // page 1 and page 0
		t.Fatalf("second try wrote %d pages, want 2", writes)
	}
}

// TestResetFails lets emptying the log fail. The data is in the file by then,
// but the log must not take changes until it was opened again.
func TestResetFails(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "cp.db"))
	want := map[string]string{"dave": "cairo"}
	put(t, db.tree, "dave", "cairo")
	db.commit(t)
	db.disk.writesLeft = 0
	if err := db.view.Checkpoint(); !errors.Is(err, errFull) {
		t.Fatalf("error = %v, want errFull", err)
	}
	checkRecords(t, "running", records(t, db.tree), want)
	put(t, db.tree, "erin", "paris")
	if err := db.view.Commit(db.b); !errors.Is(err, ErrLogFailed) {
		t.Fatalf("next change: error = %v, want ErrLogFailed", err)
	}
	db = db.reopen(t)
	checkRecords(t, "after a restart", records(t, db.tree), want)
	put(t, db.tree, "erin", "paris")
	db.commit(t)
}
