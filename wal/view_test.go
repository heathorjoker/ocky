package wal

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"path/filepath"
	"testing"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/pager"
	"github.com/heathorjoker/ocky/pool"
)

var _ Source = (*View)(nil)

// walDB is a database file, its log, and a tree on top of both.
type walDB struct {
	path string
	pg   *pager.Pager
	log  *Log
	disk *badDisk // the log's
	view *View
	b    *Basket
	tree *btree.Tree
}

// openDB opens or creates the database at path. A new one's empty tree is the
// first change in the log.
func openDB(t *testing.T, path string) *walDB {
	t.Helper()
	db := &walDB{path: path}
	var err error
	if db.pg, err = pager.Open(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.pg.Close() })
	db.log, db.disk = openLog(t, path+"-wal")
	if db.view, err = NewView(db.pg, db.log); err != nil {
		t.Fatal(err)
	}
	db.view.limit = math.MaxInt // tests ask for checkpoints themselves
	db.b = NewBasket(db.view)
	if db.tree, err = btree.Open(db.b); err != nil {
		t.Fatal(err)
	}
	db.commit(t)
	return db
}

func (db *walDB) commit(t *testing.T) {
	t.Helper()
	if err := db.view.Commit(db.b); err != nil {
		t.Fatal(err)
	}
}

// reopen starts again from what is in the two files.
func (db *walDB) reopen(t *testing.T) *walDB {
	t.Helper()
	db.pg.Close()
	db.log.Close()
	return openDB(t, db.path)
}

// TestReadsFindTheLog makes random changes that only ever go to the log. Reads
// must see all of them, also after a restart, though the database file stays
// as empty as it was. Before some restarts an unfinished change is left over.
func TestReadsFindTheLog(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "view.db"))
	before := read(t, db.path)
	rng := rand.New(rand.NewSource(9))
	want := map[string]string{}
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

		if n%100 == 99 {
			if got := records(t, db.tree); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("after %d changes: %d records, want %d", n+1, len(got), len(want))
			}
			unfinished := n%200 == 199
			if unfinished {
				junk := bytes.Repeat([]byte{0xFF}, pager.UsableSize)
				for _, id := range []pager.PageID{db.view.Root(), pager.HeaderPage} {
					if _, err := db.log.AppendPage(id, junk); err != nil {
						t.Fatal(err)
					}
				}
			}
			db = db.reopen(t)
			if got := db.log.DroppedBytes() > 0; got != unfinished {
				t.Fatalf("after %d changes: dropped %d bytes", n+1, db.log.DroppedBytes())
			}
			if got := records(t, db.tree); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("restart after %d changes: %d records, want %d", n+1, len(got), len(want))
			}
		}
	}
	if !bytes.Equal(read(t, db.path), before) {
		t.Fatal("the database file changed")
	}
	if db.view.NumPages() < 10 || len(db.view.newest) > int(db.view.NumPages()) {
		t.Fatalf("%d pages, %d of them in the list", db.view.NumPages(), len(db.view.newest))
	}
}

// TestNewestCommittedCopyWins has page 1 in the log three times, the last time
// without a commit mark, and page 2 only in the database file.
func TestNewestCommittedCopyWins(t *testing.T) {
	path, pg, b, _ := newDB(t)
	if _, err := b.Allocate(); err != nil {
		t.Fatal(err)
	}
	fill := func(c byte) []byte { return bytes.Repeat([]byte{c}, pager.UsableSize) }
	for id, c := range map[pager.PageID]byte{1: 'f', 2: 'F'} {
		if err := b.WritePage(id, fill(c)); err != nil {
			t.Fatal(err)
		}
	}
	handOver(t, b, pg)

	l, _ := openLog(t, path+"-wal")
	for _, c := range []byte("abc") {
		if _, err := l.AppendPage(1, fill(c)); err != nil {
			t.Fatal(err)
		}
		if c == 'c' {
			break // the power goes out here
		}
		if err := l.AppendCommit(3); err != nil {
			t.Fatal(err)
		}
	}
	again, _ := openLog(t, path+"-wal")
	v, err := NewView(pg, again)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[pager.PageID]byte{1: 'b', 2: 'F'} {
		if got, err := v.ReadPage(id); err != nil || !bytes.Equal(got, fill(want)) {
			t.Errorf("page %d is full of %q, want %q (%v)", id, got[0], want, err)
		}
	}
}

// TestFailedCommitIsInvisible covers both ways a commit can fail.
func TestFailedCommitIsInvisible(t *testing.T) {
	for _, c := range []struct {
		name string
		fail func(*badDisk)
		next error // what the change after it gets
	}{
		{"disk full", func(d *badDisk) { d.writesLeft = 1 }, nil},
		{"fsync fails", func(d *badDisk) { d.syncErr = errors.New("I/O error") }, ErrLogFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := openDB(t, filepath.Join(t.TempDir(), "view.db"))
			put(t, db.tree, "dave", "cairo")
			db.commit(t)

			c.fail(db.disk)
			put(t, db.tree, "dave", "rome")
			if err := db.view.Commit(db.b); err == nil {
				t.Fatal("no error")
			}
			db.disk.writesLeft, db.disk.syncErr = -1, nil
			if got, err := db.tree.Get([]byte("dave")); err != nil || string(got) != "cairo" {
				t.Fatalf("dave = %q, %v; want the old value", got, err)
			}

			put(t, db.tree, "erin", "paris")
			if err := db.view.Commit(db.b); !errors.Is(err, c.next) {
				t.Fatalf("next change: error = %v, want %v", err, c.next)
			}
		})
	}
}

// TestDamagedCopyIsAnError damages a page copy while the log is open. Falling
// back to the database file would quietly give an old answer.
func TestDamagedCopyIsAnError(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "view.db"))
	put(t, db.tree, "dave", "cairo")
	db.commit(t)
	db.view.pool = pool.New(PoolPages) // empty, so the read has to go to the log
	at := db.view.newest[db.view.Root()].offset + 100
	if _, err := db.disk.file.WriteAt([]byte{0xAB}, at); err != nil {
		t.Fatal(err)
	}
	if _, err := db.tree.Get([]byte("dave")); !errors.Is(err, ErrDamaged) {
		t.Fatalf("error = %v, want ErrDamaged", err)
	}
}

// TestPoolKeepsCommittedPages reads right after a commit. The changed pages
// are in the buffer pool, so the log is not read at all.
func TestPoolKeepsCommittedPages(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "pool.db"))
	for n := range 40 {
		put(t, db.tree, fmt.Sprint("key", n), fmt.Sprintf("%0300d", n))
		db.commit(t)
	}
	db.disk.reads = 0
	put(t, db.tree, "key7", "changed")
	db.commit(t)
	if got, err := db.tree.Get([]byte("key7")); err != nil || string(got) != "changed" {
		t.Fatalf("key7 = %q, %v", got, err)
	}
	if db.disk.reads != 0 {
		t.Fatalf("%d reads of the log; the pool should have had every page", db.disk.reads)
	}
}
