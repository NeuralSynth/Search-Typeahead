package ring_test

import (
	"fmt"
	"testing"

	"typeahead/internal/ring"
)

func buildRing(vnodes int) ring.Ring {
	r := ring.NewHashRing()
	for _, node := range []string{"localhost:6379", "localhost:6380", "localhost:6381"} {
		r.AddNode(node, vnodes)
	}
	return r
}

func BenchmarkGetNode(b *testing.B) {
	r := buildRing(150)
	keys := make([]string, 1000)
	for i := range keys {
		keys[i] = fmt.Sprintf("prefix:query-%d", i)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = r.GetNode(keys[i%len(keys)])
	}
}

func TestDistributionVarianceByVnodes(t *testing.T) {
	const keys = 100000
	for _, vnodes := range []int{150, 300, 500} {
		r := buildRing(vnodes)
		counts := map[string]int{}
		for i := 0; i < keys; i++ {
			n, _ := r.GetNode(fmt.Sprintf("prefix:key-%d", i))
			counts[n]++
		}
		mean := float64(keys) / 3.0
		maxDev := 0.0
		for _, c := range counts {
			dev := (float64(c) - mean) / mean * 100.0
			if dev < 0 {
				dev = -dev
			}
			if dev > maxDev {
				maxDev = dev
			}
		}
		t.Logf("vnodes=%d -> %v  (max deviation from mean: %.1f%%)", vnodes, counts, maxDev)
	}
}
