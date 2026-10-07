package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSetGet(t *testing.T) {
	s := New()
	s.Set("name", "ocky")

	got, err := s.Get("name")
	if err != nil {
		t.Fatalf("Get: unexpected error %v", err)
	}
	if got != "ocky" {
		t.Fatalf("Get = %q, want %q", got, "ocky")
	}
}

func TestOverwrite(t *testing.T) {
	s := New()
	s.Set("k", "v1")
	s.Set("k", "v2")

	got, _ := s.Get("k")
	if got != "v2" {
		t.Fatalf("Get = %q, want %q", got, "v2")
	}
	if s.Len() != 1 {
		t.Fatalf("Len = %d, want 1", s.Len())
	}
}

func TestGetMissing(t *testing.T) {
	s := New()
	if _, err := s.Get("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing: err = %v, want ErrNotFound", err)
	}
}

func TestDelete(t *testing.T) {
	s := New()
	s.Set("k", "v")

	if err := s.Delete("k"); err != nil {
		t.Fatalf("Delete: unexpected error %v", err)
	}
	if _, err := s.Get("k"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete: err = %v, want ErrNotFound", err)
	}
	if err := s.Delete("k"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete twice: err = %v, want ErrNotFound", err)
	}
}

// TestConcurrent hammers the store from many goroutines.
// Run with `go test -race` to let Go detect unsafe memory access.
func TestConcurrent(t *testing.T) {
	s := New()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("key-%d", i)
			s.Set(key, "v")
			s.Get(key)
		}(i)
	}
	wg.Wait()
	if s.Len() != 50 {
		t.Fatalf("Len = %d, want 50", s.Len())
	}
}

// TestPersistence writes through one Store, closes it, and checks that a
// second Store opened on the same file sees the same data.
func TestPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ocky.db")

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Set("name", "alice")
	s.Set("city", "paris")
	s.Set("name", "bob")
	s.Delete("city")
	s.Close()

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	if got, _ := s2.Get("name"); got != "bob" {
		t.Fatalf("after reopen: name = %q, want %q", got, "bob")
	}
	if _, err := s2.Get("city"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after reopen: city err = %v, want ErrNotFound", err)
	}
	if s2.Len() != 1 {
		t.Fatalf("after reopen: Len = %d, want 1", s2.Len())
	}
}

// TestSetTooLargeLeavesMapUntouched checks the log-first rule: if the log
// refuses a write, the map must not change either.
func TestSetTooLargeLeavesMapUntouched(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ocky.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	big := strings.Repeat("v", maxValueSize+1)
	if err := s.Set("k", big); !errors.Is(err, ErrValueTooLarge) {
		t.Fatalf("Set: err = %v, want ErrValueTooLarge", err)
	}
	if _, err := s.Get("k"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after failed Set: err = %v, want ErrNotFound", err)
	}
}

func TestKeys(t *testing.T) {
	s := New()
	s.Set("b", "2")
	s.Set("a", "1")
	s.Set("c", "3")
	s.Delete("b")

	got := s.Keys()
	if len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Fatalf("Keys = %v, want [a c]", got)
	}
}

// setupDB writes name=alice then city=paris through a Store and returns
// the file path. Each record is 22 bytes after the 8-byte file header:
// name=alice occupies bytes 8-29, city=paris bytes 30-51.
func setupDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ocky.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Set("name", "alice")
	s.Set("city", "paris")
	s.Close()
	return path
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// TestOpenRecoversTornTail simulates a crash in the middle of writing the
// last record: Open must cut it off, keep the rest, and stay writable.
func TestOpenRecoversTornTail(t *testing.T) {
	path := setupDB(t)
	os.Truncate(path, fileSize(t, path)-5) // lose the last 5 bytes of city=paris

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	r := s.Recovery()
	if r == nil || r.TruncatedAt != 30 || r.DroppedBytes != 17 || !errors.Is(r.Reason, errTornRecord) {
		t.Fatalf("Recovery = %+v, want truncated at 30, 17 bytes dropped, torn", r)
	}
	if got := fileSize(t, path); got != 30 {
		t.Fatalf("file size after recovery = %d, want 30", got)
	}
	if v, _ := s.Get("name"); v != "alice" || s.Len() != 1 {
		t.Fatalf("after recovery: name=%q len=%d, want alice and 1 key", v, s.Len())
	}

	// New writes go right after the last good record, and the next
	// open is clean.
	s.Set("city", "rome")
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Recovery() != nil {
		t.Fatalf("second Open reported recovery %+v, want nil", s.Recovery())
	}
	if v, _ := s.Get("city"); v != "rome" {
		t.Fatalf("city = %q, want rome", v)
	}
}

// TestOpenRecoversBadLastRecord damages the last record without
// shortening the file: same treatment as a torn write.
func TestOpenRecoversBadLastRecord(t *testing.T) {
	path := setupDB(t)
	data, _ := os.ReadFile(path)
	data[len(data)-1] = 'X' // paris -> pariX
	os.WriteFile(path, data, 0o644)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	if r := s.Recovery(); r == nil || !errors.Is(r.Reason, errChecksum) || r.TruncatedAt != 30 {
		t.Fatalf("Recovery = %+v, want checksum mismatch truncated at 30", r)
	}
}

// TestOpenRefusesMidFileCorruption damages the first record while a good
// record follows it: Open must refuse and leave the file untouched.
func TestOpenRefusesMidFileCorruption(t *testing.T) {
	path := setupDB(t)
	data, _ := os.ReadFile(path)
	data[25] = 'A' // alice -> Alice, inside the first record
	os.WriteFile(path, data, 0o644)

	_, err := Open(path)
	if !errors.Is(err, errChecksum) {
		t.Fatalf("Open: err = %v, want errChecksum", err)
	}
	if got := fileSize(t, path); got != int64(len(data)) {
		t.Fatalf("file size = %d, want unchanged %d", got, len(data))
	}
}

// TestOpenRecoversTornFileHeader: a crash while creating the database
// leaves part of the header. Nothing was stored yet, so start fresh.
func TestOpenRecoversTornFileHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ocky.db")
	os.WriteFile(path, []byte("OCK"), 0o644)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	if r := s.Recovery(); r == nil || r.TruncatedAt != 0 || r.DroppedBytes != 3 {
		t.Fatalf("Recovery = %+v, want truncated at 0, 3 bytes dropped", r)
	}
	if got := fileSize(t, path); got != fileHeaderSize {
		t.Fatalf("file size = %d, want a fresh %d-byte header", got, fileHeaderSize)
	}
}
