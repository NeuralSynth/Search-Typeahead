package buffer

import (
	"log"
	"sync"
	"time"
)

type Adder interface {
	Add(query string)
}

type BatchBuffer struct {
	mu      sync.Mutex
	current map[string]int

	flushSize     int
	flushInterval time.Duration
	flusher       Flusher

	flushSignal chan struct{}
	done        chan struct{}
	wg          sync.WaitGroup
}

func NewBatchBuffer(f Flusher, flushSize int, flushInterval time.Duration) *BatchBuffer {
	return &BatchBuffer{
		current:       make(map[string]int),
		flushSize:     flushSize,
		flushInterval: flushInterval,
		flusher:       f,
		flushSignal:   make(chan struct{}, 1),
		done:          make(chan struct{}),
	}
}

func (b *BatchBuffer) Add(query string) {
	b.mu.Lock()
	b.current[query]++
	size := len(b.current)
	b.mu.Unlock()

	if size >= b.flushSize {
		select {
		case b.flushSignal <- struct{}{}:
		default:
		}
	}
}

func (b *BatchBuffer) Swap() map[string]int {
	b.mu.Lock()
	defer b.mu.Unlock()
	old := b.current
	b.current = make(map[string]int)
	return old
}

func (b *BatchBuffer) Start() {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		ticker := time.NewTicker(b.flushInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				b.flush()
			case <-b.flushSignal:
				b.flush()
			case <-b.done:
				b.flush()
				return
			}
		}
	}()
}

func (b *BatchBuffer) Stop() {
	close(b.done)
	b.wg.Wait()
}

func (b *BatchBuffer) flush() {
	counts := b.Swap()
	if len(counts) == 0 {
		return
	}
	if err := b.flusher.Flush(counts); err != nil {
		log.Printf("batch flush failed, dropping %d queries: %v", len(counts), err)
	}
}
