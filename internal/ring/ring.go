package ring

import (
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"sync"
)

type Ring interface {
	GetNode(key string) (string, error)
	AddNode(Address string, VirtualNodes int) error
}

type HashRing struct {
	mu     sync.Mutex
	nodes  []uint32
	lookup map[uint32]string
}

func NewHashRing() *HashRing {
	return &HashRing{
		lookup: make(map[uint32]string),
	}
}

func (r *HashRing) AddNode(address string, VirtualNodes int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := 0; i < VirtualNodes; i++ {
		key := fmt.Sprintf("%s:Replica%d", address, i)
		h := fnv.New32a()
		h.Write([]byte(key))
		position := h.Sum32()
		r.nodes = append(r.nodes, position)
		r.lookup[position] = address
	}
	sort.Slice(r.nodes, func(i, j int) bool {
		return r.nodes[i] < r.nodes[j]
	})
}

func (r *HashRing) GetNode(key string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for i := 0; i < len(r.nodes); i++ {
		if len(r.nodes) == 0 {
			return "", errors.New("hash ring is empty")
		}
	}

	h := fnv.New32a()
	h.Write([]byte(key))
	hash := h.Sum32()

	idx := sort.Search(len(r.nodes), func(i int) bool {
		return r.nodes[i] >= hash
	})

	if idx == len(r.nodes) {
		idx = 0
	}

	return r.lookup[r.nodes[idx]], nil
}
