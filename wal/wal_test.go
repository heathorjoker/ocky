package wal

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/heathorjoker/ocky/pager"
)

const size = 32 // tiny pages keep the files small enough to damage every byte

func open(t *testing.T, path string) *Log {
	t.Helper()
	l, err := Open(path, size)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func fill(b byte) []byte { return bytes.Repeat([]byte{b}, size) }

// add logs one change: page IDs and what they are filled with.
func add(t *testing.T, l *Log, numPages uint32, pages ...byte) {
	t.Helper()
	for i := 0; i < len(pages); i += 2 {
		if _, err := l.AppendPage(pager.PageID(pages[i]), fill(pages[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.AppendCommit(numPages); err != nil {
		t.Fatal(err)
	}
	if err := l.Sync(); err != nil {
		t.Fatal(err)
	}
}

// contents reads every change back as text: "1=a 2=b /3".
func contents(t *testing.T, l *Log) []string {
	t.Helper()
	var all []string
	for _, c := range l.Changes() {
		s := ""
		for _, p := range c.Pages {
			data, err := l.ReadPage(p)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, fill(data[0])) {
				t.Fatalf("page %d holds mixed bytes", p.ID)
			}
			s += fmt.Sprintf("%d=%c ", p.ID, data[0])
		}
		all = append(all, fmt.Sprintf("%s/%d", s, c.NumPages))
	}
	return all
}

// sample writes three changes. ends[i] is the file size after i changes.
func sample(t *testing.T) (raw []byte, want []string, ends []int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample-wal")
	l := open(t, path)
	ends = append(ends, int(l.end))
	add(t, l, 2, 1, 'a')
	ends = append(ends, int(l.end))
	add(t, l, 4, 1, 'b', 2, 'c', 3, 'd', 0, 'e') // a split
	ends = append(ends, int(l.end))
	add(t, l, 4, 2, 'f')
	ends = append(ends, int(l.end))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw, []string{"1=a /2", "1=b 2=c 3=d 0=e /4", "2=f /4"}, ends
}

func reopen(t *testing.T, raw []byte) (*Log, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wal")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := Open(path, size)
	if err == nil {
		t.Cleanup(func() { l.Close() })
	}
	return l, err
}

func wantContents(t *testing.T, l *Log, want []string) {
	t.Helper()
	if got := contents(t, l); len(got) != len(want) || (len(want) > 0 && !reflect.DeepEqual(got, want)) {
		t.Fatalf("log holds %q, want %q", got, want)
	}
}

func TestWriteAndReadBack(t *testing.T) {
	raw, want, ends := sample(t)
	if n := headerSize + 6*(startSize+size+crcSize) + 3*(startSize+crcSize); len(raw) != n || ends[3] != n {
		t.Fatalf("log is %d bytes, want %d", len(raw), n)
	}
	l, err := reopen(t, raw)
	if err != nil {
		t.Fatal(err)
	}
	wantContents(t, l, want)
	if l.DroppedBytes() != 0 {
		t.Fatalf("dropped %d bytes of a clean log", l.DroppedBytes())
	}
}

// TestCutAnywhere cuts the log off after every possible number of bytes.
// Exactly the changes whose commit mark is complete must come back, and the
// log must be usable again.
func TestCutAnywhere(t *testing.T) {
	raw, want, ends := sample(t)
	for n := range raw {
		l, err := reopen(t, raw[:n])
		if err != nil {
			t.Fatalf("cut to %d bytes: %v", n, err)
		}
		complete := 0
		for complete < 3 && ends[complete+1] <= n {
			complete++
		}
		wantContents(t, l, want[:complete])

		add(t, l, 9, 7, 'z')
		again := open(t, l.f.Name())
		wantContents(t, again, append(append([]string{}, want[:complete]...), "7=z /9"))
	}
}

// TestDamageAnywhere changes every byte in turn. A damaged change must never
// come back, nor anything after it.
func TestDamageAnywhere(t *testing.T) {
	raw, want, ends := sample(t)
	for i := range raw {
		damaged := bytes.Clone(raw)
		damaged[i] ^= 0xff
		l, err := reopen(t, damaged)
		if i < headerSize {
			if err == nil {
				t.Fatalf("byte %d of the header damaged, but Open worked", i)
			}
			continue
		}
		if err != nil {
			t.Fatalf("byte %d damaged: %v", i, err)
		}
		before := 0
		for ends[before+1] <= i {
			before++
		}
		wantContents(t, l, want[:before])
		if l.DroppedBytes() != int64(len(raw)-ends[before]) {
			t.Fatalf("byte %d damaged: dropped %d bytes", i, l.DroppedBytes())
		}
	}
}

// TestDiskSavedCommitFirst is a disk that saved the commit mark but not a
// page before it. The mark itself is fine and must still not count.
func TestDiskSavedCommitFirst(t *testing.T) {
	raw, want, ends := sample(t)
	page := ends[1] + startSize + size + crcSize // the second page of the split
	copy(raw[page:], make([]byte, startSize+size+crcSize))
	l, err := reopen(t, raw)
	if err != nil {
		t.Fatal(err)
	}
	wantContents(t, l, want[:1])
}

func TestPagesWithoutCommitAreDropped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal")
	l := open(t, path)
	add(t, l, 2, 1, 'a')
	if _, err := l.AppendPage(1, fill('b')); err != nil {
		t.Fatal(err)
	}
	l = open(t, path)
	wantContents(t, l, []string{"1=a /2"})
	if l.DroppedBytes() != startSize+size+crcSize {
		t.Fatalf("dropped %d bytes", l.DroppedBytes())
	}
}

// TestLeftoversOfOlderLog puts a new, shorter log over an old one of the
// same shape. The old entries behind it are intact, but not part of it.
func TestLeftoversOfOlderLog(t *testing.T) {
	old, _, ends := sample(t)
	fresh, want, _ := sample(t)
	copy(old, fresh[:ends[1]])
	l, err := reopen(t, old)
	if err != nil {
		t.Fatal(err)
	}
	wantContents(t, l, want[:1])
}

func TestOpenRefuses(t *testing.T) {
	raw, _, _ := sample(t)
	if _, err := reopen(t, []byte("OCKYPAGE and more than 28 bytes of something else")); !errors.Is(err, ErrNotLog) {
		t.Errorf("page file: error = %v, want ErrNotLog", err)
	}
	path := filepath.Join(t.TempDir(), "wal")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, 64); !errors.Is(err, ErrPageSize) {
		t.Errorf("other page size: error = %v, want ErrPageSize", err)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, raw) {
		t.Errorf("a refused log was changed (%v)", err)
	}
}

func TestAppendWrongSize(t *testing.T) {
	l := open(t, filepath.Join(t.TempDir(), "wal"))
	if _, err := l.AppendPage(1, []byte("short")); !errors.Is(err, ErrPageSize) {
		t.Fatalf("error = %v, want ErrPageSize", err)
	}
}

func TestReadPageDetectsDamage(t *testing.T) {
	l := open(t, filepath.Join(t.TempDir(), "wal"))
	c, err := l.AppendPage(5, fill('a'))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := l.ReadPage(c); err != nil || !bytes.Equal(got, fill('a')) {
		t.Fatalf("ReadPage = %q, %v", got, err)
	}
	if _, err := l.f.WriteAt([]byte{'X'}, c.offset+20); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ReadPage(c); !errors.Is(err, ErrDamaged) {
		t.Fatalf("error = %v, want ErrDamaged", err)
	}
}

// TestRealPageSize reads back pages bigger than the read buffer. The other
// tests use tiny pages and once missed that they were lost.
func TestRealPageSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal")
	l, err := Open(path, pager.UsableSize)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for n := range 5 {
		if _, err := l.AppendPage(pager.PageID(n), bytes.Repeat([]byte{byte(n)}, pager.UsableSize)); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.AppendCommit(5); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path, pager.UsableSize)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if len(again.Changes()) != 1 || len(again.Changes()[0].Pages) != 5 {
		t.Fatalf("found %+v, want one change with 5 pages", again.Changes())
	}
	for n, c := range again.Changes()[0].Pages {
		if data, err := again.ReadPage(c); err != nil || int(data[0]) != n {
			t.Fatalf("page %d: %v", n, err)
		}
	}
}
