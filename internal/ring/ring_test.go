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

// Adding a node must only move keys *to* the new node (never reshuffle
// between existing nodes), and should move roughly 1/N of the keyspace.
func TestRebalanceOnAddNode(t *testing.T) {
	const keys = 20000
	r := ring.NewHashRing()
	for _, n := range []string{"a:1", "b:1", "c:1"} {
		r.AddNode(n, 150)
	}

	before := make([]string, keys)
	for i := range before {
		before[i], _ = r.GetNode(fmt.Sprintf("key:%d", i))
	}

	r.AddNode("d:1", 150)

	moved := 0
	for i := range before {
		after, _ := r.GetNode(fmt.Sprintf("key:%d", i))
		if after == before[i] {
			continue
		}
		moved++
		if after != "d:1" {
			t.Fatalf("key:%d moved %s -> %s; only moves to the new node are allowed", i, before[i], after)
		}
	}

	frac := float64(moved) / keys
	t.Logf("%.1f%% of keys moved after adding a 4th node", frac*100)
	if frac < 0.15 || frac > 0.35 {
		t.Errorf("expected ~25%% of keys to move, got %.1f%%", frac*100)
	}
}

func TestLookupDeterministic(t *testing.T) {
	r := ring.NewHashRing()
	for _, n := range []string{"a:1", "b:1", "c:1"} {
		r.AddNode(n, 150)
	}
	for i := 0; i < 500; i++ {
		k := fmt.Sprintf("q:%d", i)
		first, _ := r.GetNode(k)
		for j := 0; j < 3; j++ {
			if again, _ := r.GetNode(k); again != first {
				t.Fatalf("key %s mapped to %s then %s", k, first, again)
			}
		}
	}
}

func TestEmptyRingErrors(t *testing.T) {
	if _, err := ring.NewHashRing().GetNode("x"); err == nil {
		t.Fatal("expected error from empty ring")
	}
}
