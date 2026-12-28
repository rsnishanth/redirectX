# RedirectX

A production-hardened URL shortener with asynchronous click analytics. Built in Go with Gin, PostgreSQL, and Redis.

## Goals

- Create short links (random or custom alias, optional TTL expiration) and redirect them with a 302 (`410 Gone` when expired).
- Serve 1,000 redirects/sec at p99 latency under 100 ms.
- Keep Redis cache hit rate at 90% or higher while protecting PostgreSQL against stampedes and cache penetration.
- Enforce per-client token-bucket rate limits across replicas with separate API write and redirect tiers.
- Record click analytics asynchronously with bounded retries and zero in-flight batch loss on graceful shutdown, and expose aggregated analytics queries.

These are targets. Report a number only after a benchmark measures it.

## Stack

| Layer          | Choice                                      |
|----------------|---------------------------------------------|
| Language       | Go (1.27+)                                  |
| HTTP framework | Gin                                         |
| Database       | PostgreSQL 16 (pgx/v5 pool + COPY)          |
| Cache & RL     | Redis 7 (read-through cache + Lua limiter)  |
| Analytics      | Goroutines, bounded channels, batch COPY    |
| Observability  | Prometheus `/metrics`, `slog`, `X-Request-ID` |
| Packaging / CI | Multi-stage distroless Docker, GitHub Actions |
| Benchmarking   | k6 + Go microbenchmarks                     |

## Architecture

```
Client -> RequestID / Prometheus Metrics / AccessLogger
             |
             +--> /health, /ready, /metrics
             +--> /api/*  -> Write Rate Limiter (Redis Lua + sharded failover) -> API Key Auth -> Link/Stats Handlers
             +--> /:code  -> Redirect Rate Limiter (Redis Lua + sharded failover) -> Redirect Handler -> Redis Cache (singleflight + negative cache)
                                                                                           |                   |
                                                                                           |             (miss) PostgreSQL
                                                                                           v
                                                                                   Click event channel -> Retry-aware batch worker -> PostgreSQL COPY
```

## API

Full OpenAPI 3.1 specification: [docs/openapi.yaml](docs/openapi.yaml).

| Method | Path                     | Description                                                       |
|--------|--------------------------|-------------------------------------------------------------------|
| GET    | /health                  | Liveness probe, returns `{"status":"ok"}`                         |
| GET    | /ready                   | Readiness probe checking drain state, PostgreSQL, and Redis       |
| GET    | /metrics                 | Prometheus metrics endpoint                                       |
| POST   | /api/links               | Create link (`url`, optional `custom_code`, `ttl_seconds`)        |
| GET    | /api/links/:code         | Get link metadata including `created_at`, `expires_at`, `expired` |
| GET    | /api/links/:code/stats   | Aggregated click analytics (`?window=24h\|7d\|30d\|all`)          |
| DELETE | /api/links/:code         | Delete link and invalidate Redis cache                            |
| GET    | /:code                   | Redirect (302), 404 unknown, or 410 expired                       |

## Data model

```sql
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    TEXT        PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS links (
    code       VARCHAR(16) PRIMARY KEY,
    target_url TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS clicks (
    id         BIGSERIAL PRIMARY KEY,
    code       VARCHAR(16) NOT NULL,
    clicked_at TIMESTAMPTZ NOT NULL,
    user_agent TEXT,
    ip_hash    TEXT
);

CREATE INDEX IF NOT EXISTS idx_clicks_code_clicked_at ON clicks (code, clicked_at);
```

## Benchmark results

Measured 2026-12-18 (rate limiter scenario re-run 2026-12-19). Commands and scripts are in `bench/README.md`.

**Machine:** Windows 11 Home, AMD Ryzen 7 7435HS (8 cores, 16 threads), 15.8 GB RAM, Go 1.27.5, k6 v2.4.0, Postgres 16 and Redis 7 in Docker.
**The load generator ran on the same machine as the server, Postgres and Redis. These numbers are indicative, not production figures.**
Setup: 1,000 seeded links, analytics on, rate limit raised to 100,000,000/min (except the rate limiter scenario), each run 10 s warm-up then 60 s measured unless stated.

| Scenario | Load | Req/s achieved | p50 | p95 | p99 | Errors | Status codes | Cache hit rate | Dropped clicks |
|---|---|---|---|---|---|---|---|---|---|
| 1. Cold cache | 50 VUs, closed loop | 9,790 | 4.56 ms | 7.83 ms | 11.66 ms | 0 | 302: 587,430 | 99.88% (711 misses) | 0 |
| 2. Warm cache | 50 VUs, closed loop | 10,071 | 4.45 ms | 7.45 ms | 10.74 ms | 0 | 302: 604,247 | 100% | 0 |
| 3. Target load | 1,000 req/s constant arrival | 1,000 | 1.06 ms | 1.17 ms | 3.26 ms | 0 | 302: 60,001 | 100% | 0 |
| 4. Stress, 2,000 req/s | 20 s step | 2,000 | 1.06 ms | 1.16 ms | 4.63 ms | 0 | 302: 40,001 | n/a | 0 |
| 4. Stress, 3,000 req/s | 20 s step | 3,000 | 1.08 ms | 1.24 ms | 6.90 ms | 0 | 302: 60,000 | n/a | 0 |
| 4. Stress, 4,000 req/s | 20 s step | 4,000 | 1.10 ms | 1.67 ms | 11.40 ms | 0 | 302: 80,001 | n/a | 0 |
| 4. Stress, 6,000 req/s | 20 s step | 6,000 | 1.12 ms | 5.97 ms | 38.55 ms | 0.10% | 302: 119,879, failed: 124 (0.10%) | n/a | 0 |
| 4. Stress, 8,000 req/s | 20 s step | 7,974 | 1.69 ms | 41.22 ms | 83.62 ms | 0.42% | 302: 158,809, failed: 0.42% of requests | n/a | 0 |
| 4. Stress, 10,000 req/s | 20 s step | 9,659 | 10.39 ms | 110.87 ms | 168.29 ms | 0.59% | 302: 192,025, failed: 0.59% of requests | n/a | 1,826 |
| 5. Rate limiter | 127.0.0.1 at 10 req/s for 30 s | 10 | 1.40 ms | 4.62 ms | 9.32 ms | 0 | 302: 149, 429: 152 | n/a | n/a |

### Handler microbenchmark (`handler/redirect_bench_test.go`, `go test -run xxx -bench Redirect -count 3 ./handler`)

Re-verified 2026-12-28 after link lifecycle and expiration upgrades:

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| RedirectNoAnalytics | 1,098 / 1,125 / 884 | 192 | 3 |
| RedirectWithAnalytics (no-op recorder) | 2,388 / 2,358 / 1,931 | 352 | 7 |

## Performance rules

- The redirect handler does no JSON encoding, no `fmt` calls, no access logging on fast 302s, and no synchronous database writes.
- Cache lookups come before the database, coalesce concurrent misses via `singleflight`, and negatively cache unknown codes for 60 s.
- Analytics writes happen in the background in batches using `COPY`.
- Prometheus subsystem collectors scrape existing lock-free atomics and `pgxpool.Stat()` on demand instead of mutating Prometheus maps per operation.
- Use `sync.Pool` only when a benchmark shows allocations are a bottleneck.

## Coding rules

- Keep code simple and idiomatic. Don't add abstractions before they're needed.
- One feature per change. Keep files small and focused.
- Write a test for each step and run `go test -race ./...` before moving on.
- Run `gofmt` and `go vet` before finishing a step.
- Report only failing tests and errors, not full logs.
- Explain performance tradeoffs before choosing them.

## Roadmap

1. Health endpoint (done)
2. Core domain: shortcode, in-memory store, link service (done)
3. Create-link endpoint with code generation and URL validation (done)
4. Redirect endpoint (302) (done)
5. PostgreSQL store with migrations (done)
6. Redis cache with read-through on miss (done)
7. Token-bucket rate limiter (done)
8. Async click analytics with batch writes (done)
9. Benchmark and tune (done)
10. Backend production hardening (done):
    - Advisory-locked transactional migrations (`schema_migrations`) and configurable `pgxpool` sizing
    - Link lifecycle API (`GET`/`DELETE /api/links/:code`, `GET /api/links/:code/stats`, custom codes, TTL expiration + `410 Gone`, strict 16 KiB JSON decoding)
    - Cache resilience (`singleflight` stampede protection, 60 s negative caching with create overwrite, compact expiration-aware encoding, delete invalidation, fast Redis timeouts)
    - Distributed Redis Lua rate limiter with 64-shard memory-bounded local failover, dual API/redirect tiers, and `X-RateLimit-*` headers
    - Analytics reliability (shutdown-safe independent write context, exponential-backoff retries, written/failed/queue counters)
    - Prometheus `/metrics`, `/ready` readiness probe with drain state, `X-Request-ID`, optional `API_KEY` auth, smart access logging, hardened HTTP timeouts, isolated debug mux, and E2E server tests
    - Multi-stage non-root `Dockerfile`, compose healthchecks + full profile, OpenAPI 3.1 spec, and GitHub Actions CI with live Postgres 16 & Redis 7 integration tests
11. Deploy to AWS

## Key architectural decisions

- **Gin** for routing and middleware, for its speed and simplicity.
- **302 instead of 301**, so browsers keep requesting the server and clicks are counted; **410 Gone** for expired links.
- **`singleflight` + short-TTL negative caching**: prevents both thundering-herd cache stampedes and random-code cache penetration against PostgreSQL. `Create` immediately overwrites any cached negative entry and calls `sf.Forget`.
- **Compact zero-JSON cache encoding**: prefixes `created_at` and `expires_at` nanoseconds before `\x00<targetURL>` to preserve full metadata and enforce expiration on cache hits without JSON parsing overhead, while decoding legacy plain URL entries cleanly.
- **Distributed Redis Lua rate limiter with local failover**: a single-RTT Lua script reads Redis server `TIME` so replicas share one clock; Redis failures or `50 ms` timeouts automatically fall back to a 64-shard, memory-bounded in-memory limiter (`RATE_LIMIT_MAX_CLIENTS`) with throttled warning logs.
- **Separate rate-limit tiers**: write/management endpoints (`/api/*`) have their own lower limit (`WRITE_RATE_LIMIT_PER_MIN`) applied before `API_KEY` authentication to protect against API-key brute-force and DB write abuse.
- **No foreign key from `clicks.code` to `links.code`**: keeps `COPY` ingestion free of FK lock contention on `links` and lets historical click records survive link deletion.
- **Shutdown ordering**: flip `/ready` to draining -> shut down HTTP and debug servers -> complete in-flight click write and drain buffered clicks -> stop background goroutines -> log final cache stats -> close Redis and PostgreSQL pools.
