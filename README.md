# Search Typeahead System

A backend-focused search typeahead system built in Go, featuring distributed caching with consistent hashing, recency-aware ranking, and batch write optimization.

---

## Stack

| Layer         | Technology               |
|---------------|--------------------------|
| Backend       | Go                       |
| Primary Store | PostgreSQL               |
| Cache         | Redis (3 instances)      |
| Frontend      | HTMX + plain HTML        |
| Dataset       | Wikipedia Pageview Dumps |

---

## Quick Start

### Prerequisites

- Go 1.21+
- PostgreSQL 15+
- Redis 7+ (3 instances)
- Python 3.9+ (for dataset preprocessing)

### 1. Start Redis Instances

```bash
redis-server --port 6379 --daemonize yes
redis-server --port 6380 --daemonize yes
redis-server --port 6381 --daemonize yes
```

### 2. Setup PostgreSQL

```bash
psql -U postgres -f scripts/schema.sql
```

### 3. Preprocess and Load Dataset

```bash
# Download a daily Wikipedia pageview dump from:
# https://dumps.wikimedia.org/other/pageview_complete

# Preprocess
python3 scripts/preprocess.py --input pageviews.bz2 --output queries.csv --lang en --max-length 40 --limit 100000

# Load into PostgreSQL
go run cmd/loader/main.go --input queries.csv
```

### 4. Run the Server

```bash
go run cmd/server/main.go
```

Server starts at `http://localhost:8080`

---

## API Reference

### GET /suggest?q=\<prefix\>

Returns top 10 suggestions matching the prefix, sorted by recency-aware score.

**Request**
```
GET /suggest?q=iph
```

**Response**
```json
[
  { "query": "iphone", "score": 94823.4 },
  { "query": "iphone 15", "score": 81200.1 },
  { "query": "iphone charger", "score": 56100.7 }
]
```

---

### POST /search

Submits a search query. Updates the in-memory batch buffer. Returns a dummy response.

**Request**
```json
{ "query": "iphone" }
```

**Response**
```json
{ "message": "Searched" }
```

---

### GET /cache/debug?prefix=\<prefix\>

Debug endpoint. Shows which Redis node owns the prefix and whether the last lookup was a cache hit or miss.

**Response**
```json
{
  "prefix": "iph",
  "node": "localhost:6380",
  "hit": true
}
```

---

## Configuration

All configuration is via environment variables or a `config.yaml` file.

| Key                    | Default                                        | Description                               |
|------------------------|------------------------------------------------|-------------------------------------------|
| `REDIS_NODES`          | `localhost:6379,localhost:6380,localhost:6381` | Comma-separated Redis addresses           |
| `VIRTUAL_NODES`        | `150`                                          | Virtual nodes per physical Redis instance |
| `BATCH_FLUSH_INTERVAL` | `10s`                                          | Max time before buffer flush              |
| `BATCH_FLUSH_SIZE`     | `500`                                          | Max items before buffer flush             |
| `CACHE_TTL`            | `86400`                                        | Redis key TTL in seconds (24 hours)       |
| `DECAY_LAMBDA`         | `0.01`                                         | Exponential decay rate per hour           |
| `DEBOUNCE_MS`          | `250`                                          | Frontend debounce delay in milliseconds   |
| `DB_URL`               | `postgres://localhost/typeahead`               | PostgreSQL connection string              |

---

## Project Structure

```
.
├── cmd/
│   ├── server/         # Main server entrypoint
│   └── loader/         # Dataset loading utility
├── internal/
│   ├── ring/           # Consistent hashing ring
│   ├── cache/          # Redis cache layer
│   ├── store/          # PostgreSQL primary store
│   ├── buffer/         # Batch write buffer
│   ├── suggest/        # Suggestion retrieval logic
│   └── ranking/        # Recency scoring logic
├── scripts/
│   ├── schema.sql      # PostgreSQL schema
│   └── preprocess.py   # Dataset preprocessing
├── static/             # HTMX frontend
├── ARCHITECTURE.md     # Detailed architecture document
├── config.yaml         # Configuration file
└── README.md
```

---

## Performance

| Metric                         | Target | Measured |
|--------------------------------|--------|----------|
| p95 suggestion latency         | < 20ms | TBD      |
| Cache hit rate                 | > 85%  | TBD      |
| DB writes reduced via batching | > 90%  | TBD      |
| Ring key distribution variance | < 10%  | TBD      |

*Measured column to be filled after benchmarking.*

---

## Design Decisions and Trade-offs

Full justification of every design choice is in `architecture.md`.

Key trade-offs:

- **Batch buffer is in-memory** — unflushed writes are lost on crash. Acceptable because stale counts are not catastrophic for a typeahead system. Maximum data loss is bounded by flush interval.
- **LFU with decay for cache eviction** — pure LRU ignores frequency, pure LFU ignores recency. Redis `allkeys-lfu` with `lfu-decay-time` approximates recency-weighted frequency.
- **ZSET fan-out on write** — every query generates O(L) prefix key writes where L is query length. Mitigated by batch aggregation before flush.
- **Single PostgreSQL primary** — sufficient locally. At scale: read replicas for suggestion queries, sharding by prefix range or migration to Cassandra.

---

## Failure Trade-offs

| Failure Scenario                | Impact                                                          | Mitigation                                        |
|---------------------------------|-----------------------------------------------------------------|---------------------------------------------------|
| Server crash before batch flush | Loss of at most `BATCH_FLUSH_INTERVAL` seconds of count updates | Dual-trigger flush (time + size) minimizes window |
| Redis node goes down            | ~33% of cache keys miss, fall back to PostgreSQL                | Cache repopulates on next miss via cache-aside    |
| PostgreSQL goes down            | Suggestions still served from cache until TTL expires           | Cache TTL of 24 hours provides buffer             |

---

## Dataset

Source: [Wikimedia Pageview Complete Dumps](https://dumps.wikimedia.org/other/pageview_complete)

- English Wikipedia page titles as queries
- Daily view counts as frequency scores
- Filtered to English, capped at 40 characters per title
- Minimum 100,000 unique queries loaded
- Open licensed, no legal ambiguity
