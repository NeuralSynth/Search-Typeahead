package buffer

import (
	"sync"
	"testing"
	"time"
)

type fakeFlusher struct {
	mu       sync.Mutex
	batches  []map[string]int
	received chan struct{}
}

func newFakeFlusher() *fakeFlusher {
	return &fakeFlusher{received: make(chan struct{}, 16)}
}

func (f *fakeFlusher) Flush(counts map[string]int) error {
	f.mu.Lock()
	f.batches = append(f.batches, counts)
	f.mu.Unlock()
	f.received <- struct{}{}
	return nil
}

func (f *fakeFlusher) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	sum := 0
	for _, b := range f.batches {
		for _, c := range b {
			sum += c
		}
	}
	return sum
}

func TestAddAggregatesAndSwapClears(t *testing.T) {
	b := NewBatchBuffer(newFakeFlusher(), 1000, time.Hour)

	b.Add("iphone")
	b.Add("iphone")
	b.Add("ipad")

	counts := b.Swap()
	if counts["iphone"] != 2 {
		t.Errorf("expected iphone count 2, got %d", counts["iphone"])
	}
	if counts["ipad"] != 1 {
		t.Errorf("expected ipad count 1, got %d", counts["ipad"])
	}

	// After Swap the buffer must be empty.
	if again := b.Swap(); len(again) != 0 {
		t.Errorf("expected empty buffer after swap, got %d entries", len(again))
	}
}

func TestFlushOnSize(t *testing.T) {
	f := newFakeFlusher()
	b := NewBatchBuffer(f, 3, time.Hour)
	b.Start()
	defer b.Stop()

	b.Add("a")
	b.Add("b")
	b.Add("c")

	select {
	case <-f.received:
	case <-time.After(2 * time.Second):
		t.Fatal("expected a size-triggered flush, none happened")
	}
}

func TestFlushOnInterval(t *testing.T) {
	f := newFakeFlusher()
	b := NewBatchBuffer(f, 100000, 50*time.Millisecond)
	b.Start()
	defer b.Stop()

	b.Add("solo")

	select {
	case <-f.received:
	case <-time.After(2 * time.Second):
		t.Fatal("expected an interval-triggered flush, none happened")
	}
}

func TestStopDrains(t *testing.T) {
	f := newFakeFlusher()
	b := NewBatchBuffer(f, 100000, time.Hour)
	b.Start()

	b.Add("pending")
	b.Stop()

	if f.total() != 1 {
		t.Errorf("expected final drain to flush 1 search, got total %d", f.total())
	}
}

func TestConcurrentAdd(t *testing.T) {
	f := newFakeFlusher()
	b := NewBatchBuffer(f, 1<<30, time.Hour)
	b.Start()

	const goroutines = 50
	const perGoroutine = 200
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				b.Add("hot")
			}
		}()
	}
	wg.Wait()
	b.Stop()

	want := goroutines * perGoroutine
	if f.total() != want {
		t.Errorf("expected total %d after concurrent adds, got %d", want, f.total())
	}
}
