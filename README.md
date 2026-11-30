# Search Typeahead

[![CI](https://github.com/NeuralSynth/Search-Typeahead/actions/workflows/ci.yml/badge.svg)](https://github.com/NeuralSynth/Search-Typeahead/actions/workflows/ci.yml)

Search typeahead in Go: consistent-hashed 3-node Redis store, recency-aware ranking, batched writes.

Redis is the primary store (no SQL at runtime). A one-off loader seeds it from a Wikipedia pageview dump; `/suggest` and `/search` only touch Redis.

## Architecture

```mermaid
flowchart LR
    C[Browser<br/>debounced JS] -->|GET /suggest?q=| S
    C -->|POST /search| S

    subgraph S[Go server]
        direction TB
        SH[Suggest handler<br/>+ ranker]
        WH[Search handler]
        B[(Batch buffer<br/>aggregates counts)]
        F[Flusher<br/>every 10s or 500 keys]
        WH --> B --> F
    end

    SH -->|read path:<br/>1 ring lookup + ZREVRANGEBYSCORE| R{{Consistent-hash ring<br/>FNV-1a, 150 vnodes/node}}
    F -->|write path:<br/>meta HSET + prefix ZADD fan-out| R

    R --> N1[(Redis :6379)]
    R --> N2[(Redis :6380)]
    R --> N3[(Redis :6381)]
```

- **Read path:** hash the prefix, pick the owning node on the ring, one `ZREVRANGEBYSCORE`.
- **Write path:** `/search` only increments an in-memory counter and returns. The flusher drains the buffer on a size or time trigger and fans each query out to its prefix ZSETs.

Details: [ARCHITECTURE.md](ARCHITECTURE.md) · Full measurements and analysis: [REPORT.md](REPORT.md)

## Quick start

Needs Docker, Python 3.9+ and `make`. Download the dump from [Wikimedia](https://dumps.wikimedia.org/other/pageview_complete/monthly/2026/2026-05/pageviews-202605-user.bz2), decompress it to `database/pageviews-202605-user`, then:

```bash
make demo        # preprocess (top 100K queries) -> docker compose up -> seed
make smoke       # optional: check the running stack
make down        # stop and wipe volumes
```

Open <http://localhost:8080>. Without `make`, the equivalent steps are:

```bash
python3 scripts/preprocess.py database/pageviews-202605-user data/queries.csv --top 100000
docker compose up -d --build --wait
docker compose --profile seed run --rm loader
```

Dev loop: `make test` (`go test ./...`) and `make vet`. No dump handy? Seed the 7-row sample with `SEED_DIR=./testdata docker compose --profile seed run --rm loader -csv /data/sample.csv`.

## API

| Endpoint | Behaviour |
|---|---|
| `GET /suggest?q=<prefix>` | Up to 10 ranked suggestions; empty prefix returns global trending; a miss returns `[]` |
| `POST /search` (form `q=`) | Buffers a count increment, returns immediately; applied on next flush |
| `GET /debug?q=<key>` | Which Redis node owns the key, plus the trending list |

Configuration is by environment variable (`REDIS_NODES`, `VIRTUAL_NODES`, `BATCH_FLUSH_INTERVAL`, `BATCH_FLUSH_SIZE`, `RANKING_MODE=basic|decay`, `DECAY_LAMBDA`, ...). See [.env.example](.env.example) and [REPORT.md](REPORT.md#configuration-environment-variables).

## Performance

Dataset: top **100K** Wikipedia queries (~1.08M Redis keys after prefix fan-out) on 3 Dockerized Redis nodes, Windows host, single server instance. Reads: 20,000 `GET /suggest` at concurrency 50 over 5,000 distinct prefixes.

| Metric | Result |
|---|---|
| `/suggest` latency | **p50 1.74 ms**, p95 18.7 ms, **p99 22.8 ms** (mean 5.76 ms) |
| Throughput | **8,672 req/s**, 0 errors |
| Ring variance across nodes | 7.1% at 100K keys (target < 10%) |
| Ring lookup | 36 ns/op, 0 allocs |

**Effect of batched writes** (20,000 `POST /search` over 100 unique queries, Redis commands counted via `INFO commandstats`):

| | Redis write commands | Flushes |
|---|---|---|
| Before: write-through on every search | 300,000 | n/a |
| After: aggregate in memory, flush on size/interval | **3,000** (2,800 ZADD + 200 HSET) | 2 |
| Reduction | **99.0%** | |

The reduction scales with query repetition; a workload with no repeats would see none. Tail latency is dominated by Docker-bridge networking on Windows and should be lower on Linux. Reproduce the ring numbers with `go test ./internal/ring -bench . -run TestDistributionVarianceByVnodes -v`.

## Trade-offs

- **Redis as the primary store.** Durability is AOF `everysec` (about 1s worst-case loss); no dual-write consistency problem.
- **Batched writes can lose data.** A crash drops up to one flush interval of counts, which is acceptable for typeahead.
- **A node outage makes about a third of keys unavailable.** There is no replication; AOF replay restores them on restart.
- **Decay ranking** (`score = count * exp(-lambda * hours_since_last_search)`) is tuned by guess (`lambda = 0.01`), not against real traffic.

More in [ARCHITECTURE.md](ARCHITECTURE.md).

## Layout

```
cmd/server, cmd/loader     entrypoints (HTTP server, CSV -> Redis seeder)
internal/ring              consistent-hash ring
internal/ranking           basic and decay rankers
internal/buffer            write-batching buffer + flusher
internal/cache, suggest    Redis access and suggestion retrieval
internal/handlers          /suggest, /search, /debug
scripts/                   preprocess.py (dump -> CSV), smoke.sh
static/                    vanilla JS frontend
```
