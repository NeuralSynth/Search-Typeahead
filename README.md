# Search Typeahead System

A backend-focused search typeahead system built in Go, featuring a distributed Redis cluster as the primary store, consistent hashing for key distribution, recency-aware ranking, and batch write optimization.

---

## Stack

| Layer         | Technology                          |
|---------------|-------------------------------------|
| Backend       | Go                                  |
| Primary Store | Redis (3 instances, AOF-persisted)  |
| Frontend      | Vanilla JS (setTimeout debounce)    |
| Dataset Seed  | Wikipedia Pageview Dumps (CSV)      |

There is no PostgreSQL at runtime. Redis is the primary store. A relational dataset or a Wikipedia pageview dump is used only once, by the loader, to seed Redis; `/suggest` and `/search` touch Redis only.

---

## Quick Start

### Prerequisites

- Go 1.21+
- Redis 7+ (3 instances)
- Python 3.9+ (for dataset preprocessing)

### Run with Docker Compose (recommended)

`docker-compose.yml` brings up the 3 AOF-persisted Redis instances and the server in one command. The `loader` service is gated behind the `seed` profile so it does not run on a normal `up`.

```bash
# 1. Produce the seed CSV (host-side; mounted into the loader)
python3 scripts/preprocess.py database/pageviews-202605-user data/queries.csv --top 100000

# 2. Start Redis + server
docker compose up -d --build

# 3. Seed Redis from data/queries.csv (one-off; runs and exits)
docker compose --profile seed run --rm loader

# Tear down (add -v to also wipe the Redis volumes)
docker compose down
```

The server is then at `http://localhost:8080`. The `loader` service reads `data/queries.csv` via a read-only mount, so regenerate that file on the host before seeding.

For a manual (non-Docker) setup, follow the steps below.

### 1. Start Redis Instances

Three instances, each AOF-persisted with LFU eviction:

```bash
redis-server --port 6379 --appendonly yes --appendfsync everysec --maxmemory-policy allkeys-lfu
redis-server --port 6380 --appendonly yes --appendfsync everysec --maxmemory-policy allkeys-lfu
redis-server --port 6381 --appendonly yes --appendfsync everysec --maxmemory-policy allkeys-lfu
```

Or via Docker:

```bash
for p in 6379 6380 6381; do
  docker run -d --name ta-redis-$p -p $p:6379 redis:7 \
    redis-server --appendonly yes --appendfsync everysec --maxmemory-policy allkeys-lfu
done
```

### 2. Preprocess and Load the Dataset

```bash
# Download a daily Wikipedia pageview dump from:
# https://dumps.wikimedia.org/other/pageview_complete

python3 scripts/preprocess.py database/pageviews-202605-user data/queries.csv --top 100000

go run ./cmd/loader -csv data/queries.csv
```

The loader reads a `query,count` CSV and writes directly into Redis: a `meta:<query>` hash plus score fan-out across every prefix ZSET and `trending:all`. It batches writes and retries failed batches with exponential backoff.

### 3. Run the Server

```bash
go run ./cmd/server
```

Server starts at `http://localhost:8080` (override with `SERVER_ADDR`).

---

## API Reference

### GET /suggest?q=\<prefix\>

Returns up to 10 suggestions for the prefix, ranked by score. An empty prefix returns the global trending list. A genuine miss returns an empty array.

```
GET /suggest?q=iph
```

```json
[
  { "Query": "iphone", "Score": 5000, "LastSearchedAt": "..." },
  { "Query": "iphone 15", "Score": 4200, "LastSearchedAt": "..." },
  { "Query": "iphone charger", "Score": 1800, "LastSearchedAt": "..." }
]
```

### POST /search

Records a search. The query is added to the in-memory batch buffer and the call returns immediately; the score is applied to Redis on the next flush.

```
POST /search        (form field: q=iphone)
```

```json
{ "message": "Searched" }
```

### GET /debug?q=\<key\>

Returns which Redis node owns the key and the current trending list.

```json
{
  "key": "iphone",
  "node": "localhost:6380",
  "trending": [ ... ]
}
```

---

## Configuration

Configuration is via environment variables (see `.env.example`).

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
| `DEBOUNCE_MS`          | `250`                                          | Frontend debounce delay in milliseconds   |

`DECAY_LAMBDA = 0.01/hour` is the chosen starting value: a query loses ~63% of its score after 100 hours of inactivity and under 5% remains after ~300 hours. It has not been load-tuned against a production traffic distribution.

For Redis eviction, `allkeys-lfu` is paired with `lfu-decay-time 1` (minutes) so frequency counters decay and old viral keys lose eviction resistance over time.

---

## Project Structure

```
.
├── cmd/
│   ├── server/         # HTTP server entrypoint
│   └── loader/         # CSV -> Redis seed utility
├── internal/
│   ├── ring/           # Consistent hashing ring (FNV-1a, RWMutex)
│   ├── cache/          # Redis primary-store layer
│   ├── buffer/         # Batch write buffer + flusher
│   ├── suggest/        # Suggestion retrieval logic
│   ├── ranking/        # Basic and decay rankers (strategy pattern)
│   ├── bootstrap/      # Shared ring/cache/ranker initialization
│   ├── config/         # Env-driven configuration
│   ├── handlers/       # /suggest, /search, /debug
│   └── middleware/     # Request timeout
├── scripts/
│   └── preprocess.py   # Wikipedia dump -> query,count CSV
├── static/             # Vanilla JS frontend
├── database/           # Raw upstream dataset dumps (git-ignored)
├── data/               # Generated query,count CSV (git-ignored)
├── Dockerfile          # Multi-stage build for server + loader
├── docker-compose.yml  # 3 Redis + app, plus a seed-profile loader
├── ARCHITECTURE.md
└── README.md
```

---

## Performance

Benchmarked on a 3-node Dockerized Redis cluster (Windows host) seeded with ~1.08M keys (the top Wikipedia queries by view count). Read load via 20,000 `GET /suggest` requests at concurrency 50 over 5,000 distinct prefixes.

| Metric                         | Target             | Measured                                            |
|--------------------------------|--------------------|-----------------------------------------------------|
| p95 suggestion latency         | < 20ms             | **18.7 ms** (p50 1.74 ms, p99 22.8 ms, mean 5.76 ms)|
| Suggestion throughput          | —                  | **8,672 req/s** (single instance, 0 errors)         |
| Write reduction via batching   | > 90%              | **99.0%** (20,000 searches over 100 unique → 3,000 Redis writes vs 300,000) |
| Ring key distribution variance | < 10% across nodes | **7.1%** at 100k keys / 150 vnodes (15.6% at 10k — small-sample noise) |
| Ring lookup (`GetNode`)        | —                  | **36 ns/op**, 0 allocations (~27.6M lookups/s)      |

**Latency.** A `/suggest` lookup is one ring binary search (`GetNode`) plus one `ZREVRANGEBYSCORE`. p95 of 18.7 ms meets the < 20 ms target; the tail (p99 22.8 ms) is dominated by Docker-bridge network overhead on the Windows host and would be lower with Redis on the same host or a Linux deployment.

**Write reduction** measured directly from Redis `INFO commandstats`: 20,000 `POST /search` calls over 100 unique queries collapsed (via in-memory aggregation + dual-trigger flush) to 2 flushes totaling 3,000 write commands (2,800 ZADD + 200 HSET), versus 300,000 had each search written through immediately — a 99.0% reduction. The realized percentage scales with query repetition in the workload.

**Distribution variance** depends on the key population size, not just virtual-node count. With 10k keys the heaviest node sits ~15.6% above the mean (small-sample noise); at 100k keys it falls to 7.1%, within the < 10% target. Counterintuitively, raising `VIRTUAL_NODES` to 300/500 did *not* monotonically improve variance with only 3 physical nodes — the dominant lever is the number of physical nodes and the realistic (large) key volume, not more vnodes.

**Cache hit rate** as originally specified assumed a cache-in-front-of-database design. With Redis as the primary store there is no second tier to miss into, so this metric does not apply unchanged; the relevant figure is suggestion-serving success rate, bounded by what has been seeded/searched.

Reproduce with: `go test ./internal/ring/ -bench . -run TestDistributionVarianceByVnodes -v` (ring), and the load against a running server (seed a subset, then drive `/suggest` and `/search`).

---

## Design Decisions and Trade-offs

Full justification is in `ARCHITECTURE.md`. Key trade-offs:

- **Redis as primary store, no PostgreSQL** — durability comes from AOF (`appendfsync everysec`, ~1s worst-case loss) rather than a second system of record. Avoids dual-write consistency and keeps the read path single-tier.
- **In-memory batch buffer** — unflushed writes are lost on crash, bounded by the flush interval. Acceptable because stale counts are not catastrophic for typeahead.
- **LFU with decay for eviction** — pure LRU evicts high-blast-radius short prefix keys; pure LFU protects stale viral keys. LFU-with-decay approximates recency-weighted frequency.
- **ZSET prefix fan-out on write** — a query of length L generates L prefix-key writes; absorbed by batch aggregation before flush.

---

## Failure Trade-offs

| Failure Scenario                | Impact                                          | Mitigation                          |
|---------------------------------|-------------------------------------------------|-------------------------------------|
| Server crash before batch flush | Loss of up to `BATCH_FLUSH_INTERVAL` of updates | Dual-trigger flush minimizes window |
| A flush errors                  | That batch of count deltas dropped              | Logged; next flush proceeds         |
| Redis node down                 | ~33% of keys unavailable (data, not just cache) | AOF persistence + replay on restart |
| Partial fan-out during flush    | meta hash and a prefix ZSET briefly disagree    | TTL self-heal; next flush corrects  |

---

## Dataset

Source: [Wikimedia Pageview Complete Dumps](https://dumps.wikimedia.org/other/pageview_complete)

- English Wikipedia page titles as queries (underscores normalized to spaces, lowercased)
- Titles filtered to `^[a-z0-9 ]+$` so alphanumeric queries like `iphone 15` are kept
- Daily view counts as initial frequency scores
- Open licensed, no legal ambiguity (the retracted AOL query log was rejected)

### Scale

The full monthly dump (`pageviews-202605-user`, ~37 GB uncompressed) is processed in a single streaming pass by `scripts/preprocess.py`:

| Metric                          | Value         |
|---------------------------------|---------------|
| Raw lines scanned               | 505,000,000+  |
| Unique queries extracted        | 9,600,000+    |

These are aggregated (counts summed per title) and filtered down to the `en.wikipedia` queries matching `^[a-z0-9 ]+$` before being written to the seed CSV.
