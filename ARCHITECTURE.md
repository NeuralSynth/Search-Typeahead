# Architecture: Search Typeahead System

---

## 1. System Overview

This system provides real-time search suggestions as a user types. The running system is backed entirely by a distributed Redis cluster — Redis is the **primary store**, not a cache in front of a database. There is no PostgreSQL at runtime. The core design priorities are low-latency reads, write reduction via batching, and even key distribution via consistent hashing.

PostgreSQL is not part of the running system. A relational dataset, a CSV export, or a Wikipedia pageview dump may be used **once**, by the loader, to seed Redis. After that initial seed, `/suggest` and `/search` touch Redis only.

---

## 2. Component Diagram

```
Browser (vanilla JS, setTimeout debounce)
      │
      │  GET /suggest?q=<prefix>   POST /search
      ▼
┌─────────────────────────────────────────┐
│              Go HTTP Server              │
│                                          │
│  ┌─────────────┐   ┌─────────────────┐   │
│  │  Suggestion │   │  Search Submit  │   │
│  │   Handler   │   │    Handler      │   │
│  └──────┬──────┘   └────────┬────────┘   │
│         │                   │            │
│         │            ┌──────▼────────┐   │
│         │            │ Batch Buffer  │   │
│         │            │ (sync.Mutex)  │   │
│         │            └──────┬────────┘   │
│         │                   │            │
│         │            ┌──────▼────────┐   │
│         │            │   Flush Loop  │   │
│         │            │ (ticker+size) │   │
│         │            └──────┬────────┘   │
└─────────┼───────────────────┼────────────┘
          │                   │
          ▼                   ▼
┌──────────────────┐   read-modify-write
│  Consistent Hash │   meta:<query> hash
│      Ring        │   + ZADD fan-out to
│  (FNV-1a, array) │   prefix ZSETs + trending
└────────┬─────────┘          │
         │                    │
    ┌────▼────────────────────▼────┐
    │          Redis Cluster        │
    │   (primary store, AOF)        │
    │   :6379   :6380   :6381        │
    └───────────────────────────────┘
```

There is no second tier below Redis. A genuine miss returns an empty result, not a database lookup.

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
Empty prefix? ── yes ──► ZREVRANGEBYSCORE trending:all LIMIT 0 10
      │ no
      ▼
Hash prefix using FNV-1a → consistent hash ring → responsible Redis node
      │
      ▼
ZREVRANGEBYSCORE prefix:<prefix> LIMIT 0 10
      │
   ┌──┴──┐
  HIT   MISS
   │      │
   │      ▼
   │   Return empty list (no second store to fall back to)
   │
   ▼
Return top suggestions to browser
```

### 3.2 Search Submission Flow

```
User submits search query
      │
      ▼
POST /search  (form field q)
      │
      ▼
Write to in-memory batch buffer
buffer.current[query]++   ← O(1), non-blocking
      │
      ▼
Return { "message": "Searched" } immediately
      │
      (async, flush loop)
      │
      ▼
Flush fires when:
  - distinct queries >= BATCH_FLUSH_SIZE (500), OR
  - BATCH_FLUSH_INTERVAL (10s) elapsed
whichever comes first
      │
      ▼
Atomic buffer swap: lock → take map → install empty map → unlock
      │
      ▼
For each unique query in the swapped buffer:
      │
      ├── existingCount, lastSearched = GetMeta(meta:<query>)
      ├── newCount = existingCount + delta
      ├── score = ranker.Score(query, newCount, lastSearched)   ← old timestamp
      ├── SetMeta(meta:<query>, newCount, time.Now())            ← new timestamp
      ├── for each prefix of query: ZADD prefix:<prefix> score query
      └── ZADD trending:all score query
```

The score is computed using the **old** `last_searched` timestamp (so decay reflects the gap since the previous search), and only then is the new timestamp persisted.

---

## 4. Consistent Hashing Ring

### 4.1 Design

- 3 physical Redis nodes: `localhost:6379`, `localhost:6380`, `localhost:6381`
- 150 virtual nodes per physical node = 450 total ring positions
- Hash function: FNV-1a 32-bit (`hash/fnv` from the standard library)
- Ring stored as a sorted `[]uint32` array
- Lookup: binary search O(log N) via `sort.Search()`

### 4.2 Concurrency

The ring is guarded by a `sync.RWMutex`. `GetNode` is a read and is called thousands of times per second — it takes a read lock so concurrent lookups proceed without blocking each other. `AddNode` is a write and is called only a handful of times at startup — it takes the write lock. This read-heavy, write-once-at-startup access pattern is exactly what `RWMutex` is for.

### 4.3 Key Lookup with Wraparound

```go
func (r *HashRing) GetNode(key string) (string, error) {
    r.mu.RLock()
    defer r.mu.RUnlock()

    if len(r.nodes) == 0 {
        return "", errors.New("hash ring is empty")
    }

    h := fnv.New32a()
    h.Write([]byte(key))
    hash := h.Sum32()

    idx := sort.Search(len(r.nodes), func(i int) bool {
        return r.nodes[i] >= hash
    })

    if idx == len(r.nodes) {
        idx = 0 // wraparound: no position >= hash, so the first node owns it
    }

    return r.lookup[r.nodes[idx]], nil
}
```

### 4.4 Why Consistent Hashing

Standard modulo hashing `node = hash(key) % N` remaps nearly all keys when N changes. Consistent hashing remaps only `keys / N` on node addition or removal. With 3 nodes, adding a 4th remaps ~25% of keys instead of ~75%.

### 4.5 Node Failure Behavior

When a Redis node goes down, the keys it owned are unavailable. Because Redis is the primary store, those keys are lost rather than re-fetched from a database — this is why each node runs with AOF persistence (see Section 8). On restart the node replays its append-only log. Approximately 33% of keys are affected per node failure with 3 nodes.

---

## 5. Redis Data Structures

### 5.1 Prefix ZSETs

Each prefix maps to a sorted set keyed `prefix:<p>`:

```
Key:    prefix:iph
Members: iphone        → score: 94823.4
         iphone 15     → score: 81200.1
         iphone charger → score: 56100.7
```

**Write amplification:** a query of length L generates L prefix keys. `iphone` generates `i`, `ip`, `iph`, `ipho`, `iphon`, `iphone` — 6 ZADD operations. This fan-out is absorbed by batch aggregation before flush.

**Lookup:** `ZREVRANGEBYSCORE prefix:<p> +inf -inf LIMIT 0 10` — O(log N) per prefix key.

### 5.2 Trending ZSET

A single `trending:all` sorted set receives every query's score on flush, serving the empty-prefix case.

### 5.3 Per-Query Metadata Hash

Per-query metadata lives in a Redis Hash keyed `meta:<query>` with two fields, `count` and `last_searched` (Unix seconds). A ZSET member can only carry one float score, but the decay formula needs both a cumulative count and a timestamp as separate inputs, so they live in a hash alongside the ZSET data rather than inside it.

A brand-new query's first `GetMeta` returns `(0, time.Now())`, not the zero `time.Time`. The zero value would make the elapsed-hours term astronomically large and crush the decay multiplier to ~0 for a query being searched right now.

---

## 6. Recency-Aware Ranking

Ranking uses the strategy pattern: a `Ranker` interface with two implementations, selected at startup by `RANKING_MODE`.

### 6.1 Basic

`BasicRanker` sorts by raw `count`. Historically popular queries rank first.

### 6.2 Decay

`DecayRanker` applies exponential decay:

```
score = count * e^(-λ * hours_since_last_searched)
```

`λ` defaults to `0.01` per hour. The `now` clock is injected so the ranker is unit-testable, and a negative elapsed time (clock skew) is clamped to zero.

**Why exponential over linear:** linear decay hits zero and goes negative, requiring clamping. Exponential decay asymptotically approaches zero, matching how relevance fades in reality.

At `λ = 0.01`, a query loses ~63% of its score after 100 hours of inactivity and retains under 5% after ~300 hours (~12 days).

---

## 7. Batch Write System

### 7.1 Buffer Structure

```go
type BatchBuffer struct {
    mu      sync.Mutex
    current map[string]int
    ...
}
```

A plain `sync.Mutex` is used (not `RWMutex`): both `Add` and `Swap` write to the map, so there is no concurrent-read benefit to gain.

### 7.2 Dual-Trigger Flush

Flush fires when either condition is met:
- distinct queries reach `BATCH_FLUSH_SIZE` (500), signalled via a coalescing channel
- `BATCH_FLUSH_INTERVAL` (10s) elapses, driven by a ticker

This bounds both data loss (max ~10s of writes on crash) and memory growth.

### 7.3 Atomic Buffer Swap

The lock is held only long enough to swap the live map for a fresh empty one. The swapped-out map is processed entirely outside the lock, so new submissions never block on the flush.

### 7.4 Failure Trade-offs

| Scenario                        | Data Loss                          | Mitigation                              |
|---------------------------------|------------------------------------|-----------------------------------------|
| Crash before flush              | Up to ~10s of count updates        | Dual-trigger minimizes the window       |
| A flush errors                  | That one batch of deltas dropped   | Logged; next flush proceeds normally    |
| Redis fan-out partially fails   | meta hash and a prefix ZSET disagree briefly | TTL-based self-heal; next flush corrects |

Losing a small window of count updates is acceptable for typeahead — suggestions remain functional, just slightly stale.

---

## 8. Persistence and Eviction

Because Redis is the primary store, durability is provided by Redis itself rather than a second system of record.

**Persistence:** AOF with `appendfsync everysec`. On crash, at most ~1 second of writes is lost; on restart the node replays its append-only log. This bounded-loss-for-simplicity tradeoff mirrors the one already accepted for the in-memory batch buffer.

**Eviction:** `allkeys-lfu` with `lfu-decay-time` configured. Pure LRU would evict short, high-blast-radius prefix keys after a burst of unrelated queries. Pure LFU would let old viral queries resist eviction forever. LFU with decay lets old high-frequency keys gradually lose their eviction resistance, aligning with the application-layer recency ranking. Eviction matters more here than in a pure cache — evicting a key loses data, not just a cache entry — so short prefix keys are candidates for pre-warming and extended TTL.

---

## 9. Local vs Production Differences

Locally the full stack runs via `docker-compose.yml`: three Redis services (`redis1/2/3`) plus the app, with the loader gated behind a `seed` profile so it runs once and exits rather than on every `up`. The app reaches Redis by container DNS name (`redis1:6379,...`) rather than `localhost`.

| Aspect             | Local                    | Production                       |
|--------------------|--------------------------|----------------------------------|
| Redis nodes        | 3 instances on localhost | 3+ instances across machines     |
| Persistence        | AOF everysec             | AOF + replicas / managed Redis   |
| Node failure       | Manual restart + AOF replay | Automatic failover            |
| Consistent hashing | Simulated ring           | Same ring logic, real network    |
| Batch flush        | In-memory buffer         | Could use a Redis stream or Kafka|
| Scale              | 100k queries             | Billions; sharded Redis          |

---

## 10. Non-Functional Targets

| Metric                            | Target             |
|-----------------------------------|--------------------|
| p95 suggestion latency            | < 20ms             |
| Cache hit rate                    | > 85%              |
| Write reduction via batching      | > 90%              |
| Ring key distribution variance    | < 10% across nodes |
