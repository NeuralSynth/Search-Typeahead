# Architecture: Search Typeahead System

---

## 1. System Overview

This system provides real-time search suggestions as a user types, backed by a distributed cache layer and a PostgreSQL primary store. The core design priorities are low-latency reads, write reduction via batching, and cache distribution via consistent hashing.

---

## 2. Component Diagram

```
Browser (HTMX)
      │
      │  GET /suggest?q=<prefix>   POST /search
      ▼
┌─────────────────────────────────────────┐
│              Go HTTP Server              │
│                                         │
│  ┌─────────────┐   ┌─────────────────┐  │
│  │  Suggestion  │   │  Search Submit  │  │
│  │   Handler   │   │    Handler      │  │
│  └──────┬──────┘   └────────┬────────┘  │
│         │                   │           │
│         │            ┌──────▼────────┐  │
│         │            │ Batch Buffer  │  │
│         │            │ (sync.Mutex)  │  │
│         │            └──────┬────────┘  │
│         │                   │           │
│         │            ┌──────▼────────┐  │
│         │            │   Goroutine   │  │
│         │            │    Ticker     │  │
│         │            └──────┬────────┘  │
└─────────┼───────────────────┼───────────┘
          │                   │
          ▼                   │
┌──────────────────┐          │
│  Consistent Hash │          │
│      Ring        │          │
│  (FNV-1a, array) │          │
└────────┬─────────┘          │
         │                    │
    ┌────▼─────┐              │
    │  Redis   │◄─────────────┘
    │ Cluster  │   ZADD (fan-out)
    │          │
    │ :6379    │
    │ :6380    │
    │ :6381    │
    └────┬─────┘
         │ cache miss
         ▼
┌─────────────────┐
│   PostgreSQL    │
│  (single node)  │
└─────────────────┘
```

---

## 3. Data Flow

### 3.1 Suggestion Retrieval Flow

```
User types character
      │
      ▼
Debounce (250ms) — frontend suppresses calls until user pauses
      │
      ▼
GET /suggest?q=<prefix>
      │
      ▼
Hash prefix using FNV-1a
      │
      ▼
Consistent hash ring → identify responsible Redis node
      │
      ▼
ZREVRANGEBYSCORE prefix:<prefix> LIMIT 0 10
      │
   ┌──┴──┐
  HIT   MISS
   │      │
   │      ▼
   │   Query PostgreSQL:
   │   SELECT query, score FROM queries
   │   WHERE query LIKE '<prefix>%'
   │   ORDER BY score DESC LIMIT 10
   │      │
   │      ▼
   │   Write result back to Redis (cache-aside)
   │   SET TTL = 24 hours
   │      │
   └──────┘
      │
      ▼
Return top 10 suggestions to browser
```

### 3.2 Search Submission Flow

```
User submits search query
      │
      ▼
POST /search
      │
      ▼
Write to in-memory batch buffer
buffer.counts[query]++   ← O(1), non-blocking
      │
      ▼
Return { "message": "Searched" } immediately
      │
      (async, separate goroutine)
      │
      ▼
Goroutine ticker fires when:
  - buffer size >= BATCH_FLUSH_SIZE (500 items), OR
  - BATCH_FLUSH_INTERVAL (10s) elapsed
whichever comes first
      │
      ▼
Atomic buffer swap:
  lock → copy buffer → clear buffer → unlock
  (lock held for microseconds only)
      │
      ▼
For each unique query in copied buffer:
      │
      ├── Fan-out ZADDs to Redis:
      │   For each prefix of query:
      │     hash prefix → find Redis node
      │     ZADD prefix:<prefix> <new_score> <query>
      │
      └── Upsert to PostgreSQL:
          INSERT INTO queries (query, count)
          VALUES ($1, $2)
          ON CONFLICT (query)
          DO UPDATE SET count = queries.count + EXCLUDED.count
          (wrapped in single transaction)
```

---

## 4. Consistent Hashing Ring

### 4.1 Design

- 3 physical Redis nodes: `localhost:6379`, `localhost:6380`, `localhost:6381`
- 150 virtual nodes per physical node = 450 total ring positions
- Hash function: FNV-1a 32-bit (`hash/fnv` from Go standard library)
- Ring stored as sorted `[]uint32` array in Go
- Lookup: binary search O(log N) via `sort.Search()`

### 4.2 Virtual Node Generation

```go
for i := 0; i < 150; i++ {
    key := fmt.Sprintf("localhost:6379:replica%d", i)
    h := fnv.New32a()
    h.Write([]byte(key))
    position := h.Sum32()
    ring.nodes = append(ring.nodes, position)
    ring.lookup[position] = "localhost:6379"
}
```

### 4.3 Key Lookup with Wraparound

```go
func (r *HashRing) GetNode(key string) string {
    h := fnv.New32a()
    h.Write([]byte(key))
    hash := h.Sum32()

    idx := sort.Search(len(r.nodes), func(i int) bool {
        return r.nodes[i] >= hash
    })

    if idx == len(r.nodes) {
        idx = 0  // wraparound to first node
    }

    return r.lookup[r.nodes[idx]]
}
```

### 4.4 Why Consistent Hashing

Standard modulo hashing `node = hash(key) % N` remaps nearly all keys when N changes. Consistent hashing remaps only `keys / N` on node addition or removal. With 3 nodes, adding a 4th remaps ~25% of keys instead of ~75%.

### 4.5 Node Failure Behavior

When a Redis node goes down, keys owned by that node miss and fall back to PostgreSQL. Cache repopulates on next miss via cache-aside pattern. Approximately 33% of cache is affected per node failure with 3 nodes.

---

## 5. Redis ZSET Structure

Each prefix maps to a sorted set:

```
Key:    prefix:iph
Members: iphone        → score: 94823.4
         iphone 15     → score: 81200.1
         iphone charger → score: 56100.7
```

**Write amplification:** A query of length L generates L prefix keys. "iphone" (6 chars) generates keys for "i", "ip", "iph", "ipho", "iphon", "iphone" — 6 ZADD operations. This fan-out is absorbed by batch aggregation before flush.

**Lookup:** `ZREVRANGEBYSCORE prefix:<p> +inf -inf LIMIT 0 10` — O(log N) per prefix key.

---

## 6. Recency-Aware Ranking

### 6.1 Basic Version (60 marks)

Sort by raw `count` descending. Historically popular queries rank first.

### 6.2 Enhanced Version (20 marks)

Exponential decay score:

```
score = count * e^(-λ * hours_since_last_searched)
```

Where `λ = 0.01` per hour (tuned via benchmarking).

**Why exponential decay over linear decay:**
Linear decay hits zero and goes negative, requiring edge case handling. Exponential decay asymptotically approaches zero — no query ever becomes completely irrelevant, which maps to reality.

**Why exponential decay over raw recency:**
A query searched once yesterday should not outrank a query searched 100,000 times last week. Exponential decay weights both historical volume and recent activity.

### 6.3 Preventing Permanent Over-ranking

Queries popular only briefly (viral searches) accumulate a high count but decay rapidly if not searched again. λ = 0.01 means a query loses ~63% of its score after 100 hours of inactivity. After 300 hours (~12 days) of inactivity it retains less than 5% of its score.

### 6.4 Cache Invalidation on Score Change

Scores are updated on each batch flush. After updating PostgreSQL, the corresponding Redis ZSET keys are updated with new scores. TTL-based expiry (24 hours) handles stale keys that weren't explicitly updated.

---

## 7. Batch Write System

### 7.1 Buffer Structure

```go
type BatchBuffer struct {
    mu      sync.Mutex
    current map[string]int
}
```

### 7.2 Dual-Trigger Flush

Flush fires when either condition is met:
- Buffer reaches `BATCH_FLUSH_SIZE` items (500)
- `BATCH_FLUSH_INTERVAL` elapses (10 seconds)

This bounds both data loss (max 10 seconds of writes on crash) and memory growth (max 500 items in buffer).

### 7.3 Atomic Buffer Swap

```go
func (b *BatchBuffer) Swap() map[string]int {
    b.mu.Lock()
    defer b.mu.Unlock()
    old := b.current
    b.current = make(map[string]int)
    return old
}
```

Lock is held for microseconds. DB writes happen on `old` entirely outside the lock. New submissions immediately go into fresh `current`.

### 7.4 Failure Trade-offs

| Scenario                        | Data Loss                                             | Mitigation                           |
|---------------------------------|-------------------------------------------------------|--------------------------------------|
| Crash before flush              | Up to 10 seconds of count updates                     | Dual-trigger minimizes window        |
| Flush partially fails           | Partial PostgreSQL update rolled back via transaction | Retry on next tick                   |
| Redis update fails during flush | Cache temporarily stale                               | Cache-aside repopulates on next miss |

For a typeahead system, losing a small window of count updates is acceptable — suggestions remain functional, just slightly stale.

---

## 8. Cache Eviction Policy

**Policy:** Redis `allkeys-lfu` with `lfu-decay-time` configured.

**Why not pure LRU:** LRU evicts least recently accessed. A short prefix key like `prefix:i` covering thousands of queries could be evicted after a burst of unrelated queries, causing expensive PostgreSQL fallbacks.

**Why not pure LFU:** LFU evicts least frequently used. High historical frequency protects stale keys. A trending query with low historical count gets evicted precisely when it's needed most.

**Why LFU with decay:** Frequency counts decay over time. Old high-frequency keys gradually lose eviction resistance. Aligns with the recency-aware ranking at the application layer.

**Short prefix pinning:** Prefix keys of length 1-3 are pre-warmed at startup and given extended TTL. Their blast radius on eviction is disproportionately large.

---

## 9. PostgreSQL Schema

```sql
CREATE TABLE queries (
    id      SERIAL PRIMARY KEY,
    query   TEXT UNIQUE NOT NULL,
    count   BIGINT NOT NULL DEFAULT 1,
    last_searched_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_queries_prefix ON queries (query text_pattern_ops);
CREATE INDEX idx_queries_count ON queries (count DESC);
```

`text_pattern_ops` index supports `LIKE 'prefix%'` queries efficiently.

---

## 10. Local vs Production Differences

| Aspect             | Local                    | Production                     |
|--------------------|--------------------------|--------------------------------|
| Redis nodes        | 3 instances on localhost | 3+ instances across machines   |
| PostgreSQL         | Single primary           | Primary + read replicas        |
| Node failure       | Manual restart           | Automatic failover             |
| Consistent hashing | Simulated ring           | Same ring logic, real network  |
| Batch flush        | In-memory buffer         | Could use Redis list or Kafka  |
| Scale              | 100k queries             | Billions of queries, Cassandra |

---

## 11. Non-Functional Targets

| Metric                         | Target             |
|--------------------------------|--------------------|
| p95 suggestion latency         | < 20ms             |
| Cache hit rate                 | > 85%              |
| Write reduction via batching   | > 90%              |
| Ring key distribution variance | < 10% across nodes |
