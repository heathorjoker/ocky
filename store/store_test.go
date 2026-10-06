package store

import (
	"errors"
	"fmt"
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
