# Project Report: Search Typeahead System

A backend-focused, real-time search typeahead service written in Go. As a user types, the system returns ranked suggestions with sub-millisecond-class lookups, backed by a distributed Redis cluster as the **primary store** (not a cache in front of a database), consistent hashing for key distribution, recency-aware ranking, and batched writes to absorb fan-out.

---

## 1. Architecture

### 1.1 Overview

Redis is the primary store. A raw dataset (a Wikipedia pageview dump) is consumed **once**, by an offline loader, to seed Redis. After seeding, the two live endpoints `GET /suggest` and `POST /search` touch Redis only. Durability is provided by Redis AOF persistence rather than a second system of record.

### 1.2 Component Diagram

```
Browser (vanilla JS, setTimeout 250ms debounce)
      │
      │  GET /suggest?q=<prefix>     POST /search
      ▼
┌─────────────────────────────────────────────────┐
│                Go HTTP Server                   │
│                                                 │
│  ┌─────────────┐        ┌─────────────────┐     │
│  │  Suggest    │        │  Search Submit  │     │
│  │  Handler    │        │    Handler      │     │
│  └──────┬──────┘        └────────┬────────┘     │
│         │                        │ Add(query)   │
│         │                 ┌──────▼────────┐     │
│         │                 │ Batch Buffer  │     │
│         │                 │ (sync.Mutex)  │     │
│         │                 └──────┬────────┘     │
│         │                        │ dual-trigger │
│         │                 ┌──────▼────────┐     │
│         │                 │  Flush Loop   │     │
│         │                 │ (ticker+size) │     │
│         │                 └──────┬────────┘     │
│         ▼                        ▼              │
│  ┌───────────────────────────────────────────┐  │
│  │     Consistent Hash Ring (FNV-1a)         │  │
│  │     sorted []uint32, RWMutex, 150 vnodes  │  │
│  └──────────────────┬────────────────────────┘  │
└─────────────────────┼───────────────────────────┘
                      │ route key -> node
        ┌─────────────┼─────────────┐
        ▼             ▼             ▼
   ┌─────────┐   ┌─────────┐   ┌─────────┐
   │ Redis 1 │   │ Redis 2 │   │ Redis 3 │
   │  :6379  │   │  :6380  │   │  :6381  │
   │  (AOF)  │   │  (AOF)  │   │  (AOF)  │
   └─────────┘   └─────────┘   └─────────┘

         (offline, once)
   Wikipedia dump ──► preprocess.py ──► queries.csv ──► loader ──► Redis
```

There is no second tier beneath Redis. A genuine miss returns an empty result, not a database lookup.

### 1.3 Request Flows

**Suggestion retrieval (`GET /suggest?q=<prefix>`):**
1. Frontend debounces keystrokes (250ms) to suppress in-flight calls.
2. Empty prefix → read `trending:all`, otherwise hash the key with FNV-1a, locate the owning node on the ring, and `ZREVRANGEBYSCORE prefix:<prefix> +inf -inf LIMIT 0 10`.
3. Hit → return up to 10 ranked suggestions. Miss → return `[]` (no fallback store).

**Search submission (`POST /search`):**
1. The query is added to an in-memory buffer (`map[string]int`, O(1)) and the call returns `{"message":"Searched"}` immediately.
2. A background flush loop fires on a **dual trigger**, 500 distinct queries OR 10 seconds, whichever first.
3. On flush, for each query: read `meta:<query>` (count + last-searched), add the delta, recompute the score using the **old** timestamp, persist the new count + `now`, then fan the score out to every prefix ZSET and `trending:all`.

### 1.4 Redis Data Model

| Key pattern    | Type | Purpose                                                                                                              |
|----------------|------|----------------------------------------------------------------------------------------------------------------------|
| `prefix:<p>`   | ZSET | Suggestions for prefix `<p>`, scored for `ZREVRANGEBYSCORE`                                                          |
| `trending:all` | ZSET | Global trending list, serves the empty-prefix case                                                                   |
| `meta:<query>` | Hash | `count` + `last_searched` (Unix secs); decay needs both as separate inputs, but a ZSET member carries only one float |

A brand-new query's first `meta` read returns `(0, now)` not the zero timestamp, which would otherwise make the elapsed-hours term enormous and crush the decay score to ~0 for a query being searched right now.

### 1.5 Consistent Hashing Ring

- 3 physical nodes × 150 virtual nodes = 450 ring positions, FNV-1a 32-bit hashing.
- Ring stored as a sorted `[]uint32`; lookup is binary search (`sort.Search`), O(log N).
- Guarded by `sync.RWMutex`: `GetNode` (read, thousands/sec) takes a read lock; `AddNode` (write, ~3× at startup) takes the write lock. Wraparound: if no position ≥ hash, the first node owns the key.
- **Why:** modulo hashing remaps ~all keys when node count changes; consistent hashing remaps only `keys/N`. Adding a 4th node to 3 remaps ~25% of keys, not ~75%.

---

## 2. Dataset: Source and Loading

### 2.1 Source

[Wikimedia Pageview Complete Dumps](https://dumps.wikimedia.org/other/pageview_complete) - English Wikipedia page titles serve as queries and their view counts as initial frequency scores. The dataset is open-licensed with no legal ambiguity (the AOL query log was rejected: legally retracted, re-identifiable user data, dated vocabulary).

[Exact Dataset](https://dumps.wikimedia.org/other/pageview_complete/monthly/2026/2026-05/pageviews-202605-user.bz2) - The exact dataset which was used for the project

Each dump line is space-delimited with six fields:

```
<domain> <title> <page-id> <access-method> <view-count> <hourly-breakdown>
en.wikipedia Michael_Jackson 7712754 desktop 914 A30B24C17...
```

### 2.2 Scale (full monthly dump processed)

| Metric                   | Value         |
|--------------------------|---------------|
| Dump size (uncompressed) | ~37 GB        |
| Raw lines scanned        | 505,000,000+  |
| Unique queries extracted | 9,600,000+    |

`scripts/preprocess.py` streams the file in a single pass (constant memory for the scan; the aggregation dict grows with unique queries), reading the title from field 1 and the count from field 4. It normalizes titles (`_`→space, lowercase), keeps only `en.wikipedia`, filters to `^[a-z0-9 ]+$` (so `iphone 15` is kept where a pure-alpha filter would drop it), aggregates counts per title, sorts by count, and writes a `query,count` CSV. It emits a progress heartbeat every 5M lines.

### 2.3 Loading Instructions

**Preprocess the dump into a seed CSV** (no `--top` keeps all queries; pass `--top N` to cap):

```bash
python scripts/preprocess.py database/pageviews-202605-user data/queries.csv
```

**Seed Redis from the CSV.** The loader reads `query,count` rows in configurable batches with retry-and-exponential-backoff on failed batches. For each query it writes the `meta:` hash and fans the score out across every prefix ZSET plus `trending:all` — no SQL anywhere.

```bash
go run ./cmd/loader -csv data/queries.csv          # flags: -csv, -batch (1000), -retries (3)
```

**Run the full stack with Docker Compose** (3 AOF Redis instances + the app; the loader is gated behind a `seed` profile so it runs once and exits):

```bash
docker compose up -d --build
docker compose --profile seed run --rm loader      # reads data/queries.csv via read-only mount
```

`database/` (raw dumps) and `data/` (generated CSV) are both git-ignored, so each environment regenerates the CSV locally.

---

## 3. API Documentation

### `GET /suggest?q=<prefix>`

Returns up to 10 suggestions for the prefix, ranked by score (descending). An empty prefix returns the global trending list; a genuine miss returns an empty array (HTTP 200, never an error to the client).

```
GET /suggest?q=iph
```
```json
[
  { "Query": "iphone",         "Score": 5000, "LastSearchedAt": "..." },
  { "Query": "iphone 15",      "Score": 4200, "LastSearchedAt": "..." },
  { "Query": "iphone charger", "Score": 1800, "LastSearchedAt": "..." }
]
```

### `POST /search`

Records a search. The query (form field `q`) is added to the in-memory batch buffer and the call returns immediately; the score is applied to Redis on the next flush. Non-POST → `405`; empty `q` → `400`.

```
POST /search        (form-encoded: q=iphone)
```
```json
{ "message": "Searched" }
```

### `GET /debug?q=<key>`

Introspection endpoint: returns which Redis node owns the key (per the ring) and the current trending list.

```json
{ "key": "iphone", "node": "localhost:6380", "trending": [ /* ... */ ] }
```

### Configuration (environment variables)

| Key                    | Default                                        | Description                               |
|------------------------|------------------------------------------------|-------------------------------------------|
| `REDIS_NODES`          | `localhost:6379,localhost:6380,localhost:6381` | Comma-separated Redis addresses           |
| `REDIS_POOL_SIZE`      | `10`                                           | Connections per Redis client pool         |
| `VIRTUAL_NODES`        | `150`                                          | Virtual nodes per physical Redis instance |
| `SERVER_ADDR`          | `:8080`                                        | HTTP listen address                       |
| `REQUEST_TIMEOUT`      | `2s`                                           | Per-request context timeout               |
| `BATCH_FLUSH_INTERVAL` | `10s`                                          | Max time before buffer flush              |
| `BATCH_FLUSH_SIZE`     | `500`                                          | Max distinct queries before buffer flush  |
| `CACHE_TTL`            | `24h`                                          | TTL applied by SetSuggestions             |
| `RANKING_MODE`         | `basic`                                        | `basic` (raw count) or `decay`            |
| `DECAY_LAMBDA`         | `0.01`                                         | Exponential decay rate per hour           |
| `DEBOUNCE_MS`          | `250`                                          | Frontend debounce delay (ms)              |

---

## 4. Design Choices and Trade-offs

| Decision            | Choice                                               | Rationale / Trade-off                                                                                                                                                                                                                                               |
|---------------------|------------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Primary store       | Redis (no runtime Postgres)                          | Durability via AOF (`appendfsync everysec`, ≤~1s loss window) instead of a second system of record. Avoids dual-write consistency; the read path stays single-tier. Trade-off: losing a key loses data, not just a cache entry, mitigated by AOF replay on restart. |
| Hash function       | FNV-1a (`hash/fnv`)                                  | Fast, non-cryptographic; MD5/SHA overhead is pointless for ring placement.                                                                                                                                                                                          |
| Ring structure      | Sorted `[]uint32` + binary search                    | Ring is write-once at startup, read-heavy after; O(log N) reads beat a BST's overhead for this access pattern.                                                                                                                                                      |
| Ring concurrency    | `sync.RWMutex`                                       | Reads (`GetNode`) vastly outnumber writes (`AddNode`); RWMutex lets concurrent lookups proceed without blocking each other.                                                                                                                                         |
| Buffer concurrency  | plain `sync.Mutex`                                   | Both `Add` and `Swap` write the map, no concurrent-read benefit to gain, so RWMutex would add cost for nothing.                                                                                                                                                     |
| Suggestion storage  | ZSET per prefix                                      | O(log N) sorted retrieval via `ZREVRANGEBYSCORE`; a plain hash can't hold multiple ranked matches per prefix.                                                                                                                                                       |
| Per-query metadata  | Redis Hash (`count` + `last_searched`)               | A ZSET member carries a single float; decay needs count and timestamp as separate inputs, so they live in a hash beside the ZSET.                                                                                                                                   |
| Ranking             | Strategy pattern (`Basic` / `Decay`)                 | Switchable via `RANKING_MODE` with no code change; `now` is injected into `DecayRanker` for testability.                                                                                                                                                            |
| Decay formula       | `count * e^(-λ·hours)`                               | Exponential asymptotically approaches zero (no clamping); linear decay goes negative and needs edge-case handling. λ=0.01/hr ⇒ ~63% lost after 100h, <5% after ~300h.                                                                                               |
| Batch flush trigger | Dual: 500 items OR 10s                               | Size-only never flushes in quiet periods; time-only allows unbounded memory growth under bursts. Dual bounds both.                                                                                                                                                  |
| Write absorption    | In-memory aggregating buffer                         | Repeated searches of one query collapse to a single map entry per flush window, turning N writes into one read-modify-write + fixed fan-out. Trade-off: up to one flush window of counts lost on crash acceptable for typeahead.                                    |
| Eviction            | `allkeys-lfu` + `lfu-decay-time`                     | Pure LRU evicts high-blast-radius short prefix keys after unrelated bursts; pure LFU lets stale viral keys resist eviction forever. LFU-with-decay approximates recency-weighted frequency, aligning with app-layer ranking.                                        |
| Error boundary      | Errors propagate; handlers convert to safe responses | Swallowing errors at the cache layer would conflate "no data" with "Redis down" and corrupt any hit-rate accounting.                                                                                                                                                |
| Frontend            | Vanilla JS + `setTimeout` debounce                   | Backend returns JSON; HTMX expects HTML fragments bridging them was needless complexity.                                                                                                                                                                            |
| Node count          | 3                                                    | Sufficient for the dataset; consistent hashing has no odd-quorum requirement (that reasoning belongs to Raft/ZK-style systems, not pure hashing).                                                                                                                   |

**Patterns used:** dependency injection (one `Config` built in `main`, injected into every constructor — no globals), strategy (ranking), buffer/aggregator (batch writes), and a cache-aside *shape* that is single-tier (checks Redis, but has nothing to fall back to). Repository/Factory/Singleton/Observer were deliberately avoided as over-engineering for a single-store system.

---

## 5. Performance Report

### 5.1 Test Setup

Measured on a 3-node Dockerized Redis cluster (`redis:7`, AOF, `allkeys-lfu`) on a Windows host, seeded with ~1.08M keys (the top Wikipedia queries by view count). Read load: 20,000 `GET /suggest` requests at concurrency 50 over 5,000 distinct prefixes, against a single server instance. Write load: 20,000 `POST /search` over 100 unique queries. Ring numbers are pure Go microbenchmarks (`go test -bench`).

### 5.2 Measured Results

| Metric                              | Target             | Measured                                              | Notes                                                                                                                            |
|-------------------------------------|--------------------|-------------------------------------------------------|----------------------------------------------------------------------------------------------------------------------------------|
| p95 suggestion latency              | < 20 ms            | **18.7 ms** ✓                                          | p50 1.74 ms, p99 22.8 ms, mean 5.76 ms, max 48 ms, 0 errors. One ring lookup + one `ZREVRANGEBYSCORE` per request.               |
| Suggestion throughput               | --                 | **8,672 req/s**                                        | Single instance, concurrency 50.                                                                                                 |
| Write reduction via batching        | > 90%              | **99.0%** ✓                                            | 20,000 searches / 100 unique collapsed to 2 flushes = 3,000 Redis writes (2,800 ZADD + 200 HSET) vs 300,000 unbatched. Measured from `INFO commandstats`. |
| Ring key distribution variance      | < 10% across nodes | **7.1%** at 100k keys ✓ (15.6% at 10k)                | Variance is sample-size sensitive; meets target at realistic key volumes.                                                        |
| Ring lookup (`GetNode`)             | --                 | **36 ns/op**, 0 allocs (~27.6M/s)                      | `BenchmarkGetNode`.                                                                                                              |
| Functional correctness (end-to-end) | --                 | **Verified**                                           | Seed → ranked `/suggest` → `/search` ×600 → flush → score updated (`meta` exactly 2500+600=3100). Miss → `[]` HTTP 200. TTL OK.  |
| Dataset ingest                      | --                 | **505M+ lines → 9.6M+ unique**                         | Full ~37 GB monthly dump, single streaming pass.                                                                                 |

### 5.3 Analysis

- **Latency** meets the < 20 ms p95 target. The p99 tail (22.8 ms) is dominated by Docker-bridge networking on Windows; co-locating Redis or running on Linux would lower it.
- **Write reduction** matched the analytical prediction exactly: `INFO commandstats` showed 2 flushes × 100 unique × (14 ZADD + 1 HSET) = 3,000 writes for 20,000 searches. The ratio scales with query repetition in the workload.
- **Distribution variance** is driven more by key population and physical-node count than by virtual-node count. At 10k keys the heaviest node is 15.6% over the mean (small-sample noise); at 100k it is 7.1%, within target. Raising `VIRTUAL_NODES` to 300/500 did **not** monotonically help with only 3 physical nodes — the real lever is more physical nodes and realistic (large) key volumes.
- **Cache hit rate** (originally > 85%): not applicable unchanged — Redis is primary, so there is no second tier to miss into.

### 5.4 Recommendations

1. **Lower the latency tail** by co-locating Redis with the app or deploying on Linux (removes the Docker-bridge overhead seen in p99).
2. **Tune `DECAY_LAMBDA` and `lfu-decay-time`** against a realistic traffic distribution rather than the current sensible defaults.
3. **Scale out physical nodes** (not just vnodes) if distribution variance must be tightened further under specific key sets.
4. **Run with the race detector** (`CGO_ENABLED=1 go test -race ./...`) on a machine with a C toolchain before submission.

---

## Appendix: Build, Test, Run

```bash
go build ./...          # builds server + loader
go test ./...           # ring + buffer suites pass
go vet ./...            # clean

docker compose up -d --build                    # 3 Redis + app
docker compose --profile seed run --rm loader   # seed
# open http://localhost:8080
```
