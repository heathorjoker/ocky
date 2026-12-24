package store

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"
)

// BenchmarkGet reads random keys from 20,000 records. Run it with
// go test ./store -bench Get -benchtime 20000x
func BenchmarkGet(b *testing.B) {
	s, err := OpenTree(filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	const n = 20000
	for i := range n {
		if err := s.Set(fmt.Sprintf("key%05d", i), fmt.Sprintf("value of %d", i)); err != nil {
			b.Fatal(err)
		}
	}
	rng := rand.New(rand.NewSource(1))
	before := s.PoolStats()
	b.ResetTimer()
	for range b.N {
		if _, err := s.Get(fmt.Sprintf("key%05d", rng.Intn(n))); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	after := s.PoolStats()
	hits, misses := after.Hits-before.Hits, after.Misses-before.Misses
	b.ReportMetric(100*float64(hits)/float64(hits+misses), "%fromRAM")
}

// BenchmarkHundredSets stores 100 keys: alone, each is a transaction with its
// own fsync; together, they share one.
func BenchmarkHundredSets(b *testing.B) {
	for _, together := range []bool{false, true} {
		name := "one transaction each"
		if together {
			name = "all in one transaction"
		}
		b.Run(name, func(b *testing.B) {
			s, err := OpenTree(filepath.Join(b.TempDir(), "bench.db"))
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			for range b.N {
				if !together {
					for i := range 100 {
						if err := s.Set(fmt.Sprint("key", i), "value"); err != nil {
							b.Fatal(err)
						}
					}
					continue
				}
				tx, err := s.Begin()
				if err != nil {
					b.Fatal(err)
				}
				for i := range 100 {
					if err := tx.Set(fmt.Sprint("key", i), "value"); err != nil {
						b.Fatal(err)
					}
				}
				if err := tx.Commit(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
