package wal

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/heathorjoker/ocky/btree"
	"github.com/heathorjoker/ocky/pager"
)

// A pretend disk. Like a real one, it only promises what was synced. Writes
// since the last fsync may be lost, saved in any order, or torn: saved only
// up to some 512-byte sector.
//
// The program runs on real files. Every few disk operations, the pretend disk
// works out what a power cut at that moment could have left behind, and keeps
// it as a "crash image". Later, each image is opened like after a restart.

type diskOp struct {
	truncate bool
	off      int64
	data     []byte
}

type simFile struct {
	file              // the real file
	sim     *powerCut //
	name    string
	durable []byte   // what the disk is sure to have
	pending []diskOp // since the last fsync
}

func (f *simFile) WriteAt(p []byte, off int64) (int, error) {
	n, err := f.file.WriteAt(p, off)
	f.pending = append(f.pending, diskOp{off: off, data: bytes.Clone(p)})
	f.sim.tick()
	return n, err
}

func (f *simFile) Truncate(size int64) error {
	err := f.file.Truncate(size)
	f.pending = append(f.pending, diskOp{truncate: true, off: size})
	f.sim.tick()
	return err
}

func (f *simFile) Sync() error {
	err := f.file.Sync()
	for _, op := range f.pending {
		f.durable = apply(f.durable, op)
	}
	f.pending = nil
	f.sim.tick()
	return err
}

func apply(data []byte, op diskOp) []byte {
	if op.truncate {
		if int64(len(data)) > op.off {
			return data[:op.off]
		}
		return append(data, make([]byte, op.off-int64(len(data)))...)
	}
	if end := op.off + int64(len(op.data)); end > int64(len(data)) {
		data = append(data, make([]byte, end-int64(len(data)))...)
	}
	copy(data[op.off:], op.data)
	return data
}

// crashed is what a power cut right now could leave in the file.
func (f *simFile) crashed(rng *rand.Rand) []byte {
	data := bytes.Clone(f.durable)
	for _, i := range rng.Perm(len(f.pending)) {
		op := f.pending[i]
		switch rng.Intn(4) {
		case 0: // lost
		case 1: // torn
			if !op.truncate && len(op.data) > 512 {
				op.data = op.data[:512*rng.Intn(len(op.data)/512)]
			}
			data = apply(data, op)
		default:
			data = apply(data, op)
		}
	}
	return data
}

type crashImage struct {
	files map[string][]byte
	acked int // changes that had got their OK
}

type powerCut struct {
	rng    *rand.Rand
	files  []*simFile
	every  int
	ops    int
	acked  int
	images []crashImage
}

func (s *powerCut) wrap(name string, f file) *simFile {
	sf := &simFile{file: f, sim: s, name: name}
	info, err := f.Stat()
	if err != nil {
		panic(err)
	}
	sf.durable = make([]byte, info.Size())
	if _, err := f.ReadAt(sf.durable, 0); err != nil && info.Size() > 0 {
		panic(err)
	}
	s.files = append(s.files, sf)
	return sf
}

func (s *powerCut) tick() {
	s.ops++
	if s.ops%s.every != 0 {
		return
	}
	img := crashImage{files: map[string][]byte{}, acked: s.acked}
	for _, f := range s.files {
		img.files[f.name] = f.crashed(s.rng)
	}
	s.images = append(s.images, img)
}

// TestPowerCut runs random changes with frequent checkpoints on the pretend
// disk, and restarts from hundreds of crash images. Every change that got its
// OK must be there. The change that was running may be there or not, but
// never half of it.
func TestPowerCut(t *testing.T) {
	for seed := int64(1); seed <= 4; seed++ {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { powerCutRun(t, seed, 1) })
	}
}

// TestPowerCutTransactions does the same with transactions of up to 12
// changes each. A transaction must come back completely or not at all.
func TestPowerCutTransactions(t *testing.T) {
	for seed := int64(1); seed <= 3; seed++ {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) { powerCutRun(t, seed, 12) })
	}
}

// powerCutRun commits random changes in transactions of 1 to maxTx changes.
func powerCutRun(t *testing.T, seed int64, maxTx int) {
	path := filepath.Join(t.TempDir(), "cut.db")
	start := openDB(t, path)
	start.pg.Close()
	start.log.Close()

	sim := &powerCut{rng: rand.New(rand.NewSource(seed)), every: 3}
	raw, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	pg, err := pager.OpenFile(sim.wrap("", raw))
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	log, err := Open(path+"-wal", pager.UsableSize)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	log.f = sim.wrap("-wal", log.f)
	view, err := NewView(pg, log)
	if err != nil {
		t.Fatal(err)
	}
	view.limit = 15
	b := NewBasket(view)
	tree, err := btree.Open(b)
	if err != nil {
		t.Fatal(err)
	}

	states := []map[string]string{{}} // states[n]: after n acknowledged commits
	want := map[string]string{}
	txLeft := 0
	for n := range 250 {
		if txLeft == 0 {
			txLeft = 1 + sim.rng.Intn(maxTx)
		}
		key := fmt.Sprintf("key%02d", sim.rng.Intn(60))
		if _, ok := want[key]; ok && sim.rng.Intn(4) == 0 {
			if err := tree.Delete([]byte(key)); err != nil {
				t.Fatal(err)
			}
			delete(want, key)
		} else {
			want[key] = fmt.Sprintf("%0*d", 1+sim.rng.Intn(900), n)
			put(t, tree, key, want[key])
		}
		if txLeft--; txLeft > 0 {
			continue // the transaction goes on
		}
		if err := view.Commit(b); err != nil {
			t.Fatal(err)
		}
		if err := view.CheckpointErr(); err != nil {
			t.Fatal(err)
		}
		next := map[string]string{}
		for k, v := range want {
			next[k] = v
		}
		states = append(states, next)
		sim.acked++
	}

	var withRunning, repairedHeaders, dropped int
	for i, img := range sim.images {
		crashed := filepath.Join(t.TempDir(), "crashed.db")
		for ext, data := range img.files {
			if err := os.WriteFile(crashed+ext, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		db, err := OpenDB(crashed)
		if err != nil {
			t.Fatalf("image %d (after %d changes): %v", i, img.acked, err)
		}
		tree, err := btree.Open(NewBasket(db.View))
		if err != nil {
			t.Fatal(err)
		}
		got := fmt.Sprint(records(t, tree))
		switch {
		case got == fmt.Sprint(states[img.acked]):
		case img.acked+1 < len(states) && got == fmt.Sprint(states[img.acked+1]):
			withRunning++
		default:
			t.Fatalf("image %d: after %d acknowledged changes the database has %d records, want %d",
				i, img.acked, len(records(t, tree)), len(states[img.acked]))
		}
		if db.Repair.HeaderRepaired {
			repairedHeaders++
		}
		if db.Repair.DroppedBytes > 0 {
			dropped++
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d power cuts, %d kept the running change, %d dropped an unfinished one, %d repaired page 0",
		len(sim.images), withRunning, dropped, repairedHeaders)
	if len(sim.images) < 300/maxTx || withRunning == 0 || dropped == 0 {
		t.Fatal("the power cuts did not cover enough cases")
	}
}
