package ring_test

import (
	"fmt"
	"testing"
	"typeahead/internal/ring"
)

func TestDistribution(t *testing.T) {

	r := ring.NewHashRing()
	nodes := []string{
		"localhost:6379",
		"localhost:6380",
		"localhost:6381",
	}

	for _, node := range nodes {
		r.AddNode(node, 150)
	}

	counts := make(map[string]int)

	for i := 0; i < 10000; i++ {
		key := fmt.Sprintf("key:%d", i)
		node, err := r.GetNode(key)

		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
		counts[node]++
	}

	for node, count := range counts {
		t.Logf("Node %s owns %d keys", node, count)
		if count < 2500 || count > 4500 {
			t.Errorf("Node %s has uneven distribution: %d keys", node, count)
		}

	}
}

func TestWrapAround(t *testing.T) {
	r := ring.NewHashRing()
	r.AddNode("localhost:6379", 150)

	// any key should return the single node
	// including keys that trigger wraparound
	for i := 0; i < 1000; i++ {
		key := fmt.Sprintf("key:%d", i)
		node, err := r.GetNode(key)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if node != "localhost:6379" {
			t.Errorf("expected localhost:6379, got %s", key)
		}
	}
}
