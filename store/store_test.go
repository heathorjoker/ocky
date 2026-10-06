package store

import (
	"errors"
	"fmt"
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
