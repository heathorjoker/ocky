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

// badDisk fails on purpose: once writesLeft writes are done, or at Sync. Like
// a real full disk it still saves the first half of the write that fails.
type badDisk struct {
	file
	writesLeft int // -1: no limit
	syncErr    error
	calls      []string
	reads      int
}

var errFull = errors.New("disk full")

func (d *badDisk) WriteAt(p []byte, off int64) (int, error) {
	if d.writesLeft == 0 {
		n, _ := d.file.WriteAt(p[:len(p)/2], off)
		return n, errFull
	}
	d.writesLeft--
	d.calls = append(d.calls, "write")
	return d.file.WriteAt(p, off)
}

func (d *badDisk) ReadAt(p []byte, off int64) (int, error) {
	d.reads++
	return d.file.ReadAt(p, off)
}

func (d *badDisk) Truncate(size int64) error {
	d.calls = append(d.calls, "truncate")
	return d.file.Truncate(size)
}

func (d *badDisk) Sync() error {
	d.calls = append(d.calls, "sync")
	if d.syncErr != nil {
		return d.syncErr
	}
	return d.file.Sync()
}

func openLog(t *testing.T, path string) (*Log, *badDisk) {
	t.Helper()
	l, err := Open(path, pager.UsableSize)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	d := &badDisk{file: l.f, writesLeft: -1}
	l.f = d
	return l, d
}

func commit(t *testing.T, l *Log, b *Basket) []PageCopy {
	t.Helper()
	copies, err := l.Commit(b)
	if err != nil {
		t.Fatal(err)
	}
	return copies
}

// rebuild copies every change of the log, in order, over raw, which is an
// older state of a database file. It returns the tree that gives.
func rebuild(t *testing.T, raw []byte, l *Log) *btree.Tree {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rebuilt.db")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	pg, err := pager.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pg.Close() })
	for _, change := range l.Changes() {
		for pg.NumPages() < change.NumPages {
			if _, err := pg.Allocate(); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range change.Pages {
			data, err := l.ReadPage(c)
			if err != nil {
				t.Fatal(err)
			}
			if c.ID == pager.HeaderPage {
				var root pager.PageID
				if root, err = pager.HeaderRoot(data); err == nil {
					err = pg.SetRoot(root)
				}
			} else {
				err = pg.WritePage(c.ID, data)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	tree, err := btree.Open(pg)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// TestCommitOrder checks one split: all its pages, page 0, the mark, and only
// then one wait for the disk. The database file does not change.
func TestCommitOrder(t *testing.T) {
	path, pg, b, tree := newDB(t)
	value := string(make([]byte, 1000))
	for n := range 4 {
		put(t, tree, fmt.Sprint("key", n), value)
	}
	handOver(t, b, pg)
	l, disk := openLog(t, path+"-wal")
	before := read(t, path)

	put(t, tree, "key4", value)
	var ids []pager.PageID
	for _, c := range commit(t, l, b) {
		ids = append(ids, c.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []pager.PageID{0, 1, 2, 3}) {
		t.Fatalf("logged pages %v, want [0 1 2 3]", ids)
	}
	if want := []string{"write", "write", "write", "write", "write", "sync"}; !slices.Equal(disk.calls, want) {
		t.Fatalf("disk saw %v, want %v", disk.calls, want)
	}
	if !bytes.Equal(read(t, path), before) {
		t.Fatal("the database file changed")
	}
}

func TestCommitNothing(t *testing.T) {
	path, pg, b, tree := newDB(t)
	handOver(t, b, pg)
	l, disk := openLog(t, path+"-wal")
	if err := tree.Delete([]byte("missing")); !errors.Is(err, btree.ErrNotFound) {
		t.Fatal(err)
	}
	commit(t, l, b)
	if len(disk.calls) != 0 {
		t.Fatalf("an empty basket made the disk do %v", disk.calls)
	}
}

// TestLogHoldsEverything commits many random changes. An old copy of the
// database file plus the log must give exactly the newest state.
func TestLogHoldsEverything(t *testing.T) {
	path, pg, b, tree := newDB(t)
	handOver(t, b, pg)
	old := read(t, path)
	l, _ := openLog(t, path+"-wal")
	rng := rand.New(rand.NewSource(8))
	want := map[string]string{}
	for n := range 1500 {
		key := fmt.Sprintf("key%03d", rng.Intn(200))
		if _, ok := want[key]; ok && rng.Intn(10) < 1+n/200 {
			if err := tree.Delete([]byte(key)); err != nil {
				t.Fatal(err)
			}
			delete(want, key)
		} else {
			want[key] = fmt.Sprintf("%0*d", 1+rng.Intn(900), n)
			put(t, tree, key, want[key])
		}
		commit(t, l, b)
		handOver(t, b, pg)
	}
	again, _ := openLog(t, path+"-wal")
	if len(again.Changes()) != 1500 || again.DroppedBytes() != 0 {
		t.Fatalf("log has %d changes and dropped %d bytes", len(again.Changes()), again.DroppedBytes())
	}
	if got := records(t, rebuild(t, old, again)); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rebuilt %d records, want %d", len(got), len(want))
	}
}

// TestCommitDiskFull lets the disk fill up before each write of a split in
// turn. The change must not count, and the log must work once there is room.
func TestCommitDiskFull(t *testing.T) {
	value := string(make([]byte, 1000))
	for room := range 5 { // 3 pages, page 0 and the mark
		path, pg, b, tree := newDB(t)
		handOver(t, b, pg)
		old := read(t, path)
		l, disk := openLog(t, path+"-wal")
		for n := range 4 {
			put(t, tree, fmt.Sprint("key", n), value)
		}
		commit(t, l, b)
		handOver(t, b, pg)

		disk.writesLeft = room
		put(t, tree, "key4", value)
		if _, err := l.Commit(b); !errors.Is(err, errFull) {
			t.Fatalf("room for %d writes: error = %v, want errFull", room, err)
		}
		b.Discard()
		if _, err := tree.Get([]byte("key4")); !errors.Is(err, btree.ErrNotFound) {
			t.Fatalf("room for %d writes: key4 is there after Discard (%v)", room, err)
		}

		disk.writesLeft = -1
		put(t, tree, "after", "works")
		commit(t, l, b)
		again, _ := openLog(t, path+"-wal")
		got := records(t, rebuild(t, old, again))
		if _, ok := got["key4"]; ok || len(got) != 5 || got["after"] != "works" {
			t.Fatalf("room for %d writes: log gives %d records, key4 there: %v", room, len(got), ok)
		}
	}
}

func TestCommitSyncFails(t *testing.T) {
	path, pg, b, tree := newDB(t)
	handOver(t, b, pg)
	l, disk := openLog(t, path+"-wal")
	disk.syncErr = errors.New("I/O error")
	put(t, tree, "a", "1")
	if _, err := l.Commit(b); !errors.Is(err, disk.syncErr) {
		t.Fatalf("error = %v, want the I/O error", err)
	}
	disk.syncErr = nil // a second try that "works" proves nothing
	if _, err := l.Commit(b); !errors.Is(err, ErrLogFailed) {
		t.Fatalf("second try: error = %v, want ErrLogFailed", err)
	}
}
