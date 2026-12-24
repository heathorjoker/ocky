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
