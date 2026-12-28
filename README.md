# RedirectX

RedirectX: a production-hardened URL shortener and click analytics backend built in Go with Gin, PostgreSQL, and Redis.

## Features

- **Link lifecycle API**: create short links with optional custom aliases (`custom_code`) and expiration (`ttl_seconds`), inspect metadata (`GET /api/links/:code`), query aggregated click analytics (`GET /api/links/:code/stats`), and delete links (`DELETE /api/links/:code`) with immediate cache invalidation.
- **Fast 302 redirects** (`410 Gone` for expired links, `404 Not Found` for unknown codes) with raw-byte hot-path responses and zero JSON encoding on success.
- **Resilient Redis read-through cache**: `singleflight` miss coalescing to prevent cache stampedes, 60-second negative caching (immediately overwritten on create) to block cache penetration, compact zero-JSON expiration-aware encoding, and fast Redis failover timeouts (`200 ms` dial / `100 ms` read/write).
- **Distributed Redis rate limiting with safe failover**: atomic Redis Lua token-bucket script sharing server `TIME` across replicas, dual-tier limits (separate API write vs redirect buckets), standard `X-RateLimit-*` + `Retry-After` headers, and automatic failover to a 64-shard, memory-bounded in-memory limiter.
- **Resilient asynchronous click analytics**: non-blocking bounded channel, batched PostgreSQL `COPY` writes, bounded exponential-backoff retries, and shutdown-safe in-flight write completion + channel drain.
- **Versioned, advisory-locked PostgreSQL migrations** (`schema_migrations` + `pg_advisory_lock`) with configurable connection pool sizing.
- **Production observability & hardening**: Prometheus `/metrics`, liveness (`/health`) and dependency-aware readiness (`/ready` with graceful drain state), `X-Request-ID` tracing, smart structured access logging, optional `API_KEY` protection on `/api/*`, hardened HTTP timeouts, and 16 KiB JSON request body caps (`413 Payload Too Large`).

## Architecture

```
Client -> RequestID / Metrics / AccessLogger
             |
             +--> /health, /ready, /metrics (unthrottled probes & Prometheus)
             +--> /api/*   -> Write Rate Limiter (Redis Lua + local failover) -> API Key Auth -> Link API -> Postgres / Cache
             +--> /:code   -> Redirect Rate Limiter (Redis Lua + local failover) -> Redirect Handler -> Redis Cache (singleflight + negative cache)
                                                                                          |                   |
                                                                                          |             (miss) PostgreSQL
                                                                                          v
                                                                                  Click event channel -> Retry-aware batch worker -> PostgreSQL COPY
```

The redirect path does reads only: it checks Redis (coalescing concurrent misses with `singleflight`), falls back to PostgreSQL on a miss, and writes the result back with an expiration-aware TTL. After a successful lookup the handler puts a click event (code, time, user agent, salted SHA-256 IP hash) on a buffered channel without blocking. One background worker batches events and writes them to PostgreSQL via `COPY` with bounded backoff retries.

## Quick start

Prerequisites: Go 1.27.5 or newer (the version in `go.mod`) and Docker.

Start PostgreSQL and Redis:

```
docker compose up -d
```

To run the full containerized stack (PostgreSQL, Redis, and the Go server):

```
docker compose --profile full up -d --build
```

If ports 5432 or 6379 are taken, set `POSTGRES_PORT` and `REDIS_PORT` first (and use the same ports in the URLs below).

Set the environment and run the server locally. Versioned migrations run automatically on startup under a PostgreSQL advisory lock.

PowerShell:

```powershell
$env:DATABASE_URL = "postgres://redirectx:redirectx@localhost:5432/redirectx"
$env:REDIS_URL    = "redis://localhost:6379/0"
$env:IP_HASH_SALT = "change-me"
$env:BASE_URL     = "http://localhost:8080"
go run .
```

Linux or macOS:

```bash
export DATABASE_URL="postgres://redirectx:redirectx@localhost:5432/redirectx"
export REDIS_URL="redis://localhost:6379/0"
export IP_HASH_SALT="change-me"
export BASE_URL="http://localhost:8080"
go run .
```

Without `DATABASE_URL` the server uses an in-memory store, and without `REDIS_URL` it runs with no cache and local sharded rate limiting.

In a second terminal, create a link (use `curl.exe` in PowerShell, because `curl` is an alias for another command):

PowerShell:

```powershell
curl.exe -X POST http://localhost:8080/api/links -H "Content-Type: application/json" -d '{\"url\":\"https://example.com/docs\",\"custom_code\":\"docs\",\"ttl_seconds\":86400}'
```

Linux or macOS:

```bash
curl -X POST http://localhost:8080/api/links -H "Content-Type: application/json" -d '{"url":"https://example.com/docs","custom_code":"docs","ttl_seconds":86400}'
```

Follow the short URL without following the redirect:

```bash
curl -i http://localhost:8080/docs
```

Inspect metadata, click analytics, or delete the link:

```bash
curl http://localhost:8080/api/links/docs
curl "http://localhost:8080/api/links/docs/stats?window=7d"
curl -X DELETE http://localhost:8080/api/links/docs
```

## API reference

Full machine-readable contract: [docs/openapi.yaml](docs/openapi.yaml).

| Method | Path | Request | Response | Status codes |
|---|---|---|---|---|
| GET | `/health` | none | `{"status":"ok"}` | 200 |
| GET | `/ready` | none | `{"status":"ok\|degraded\|unavailable\|draining","checks":{...}}` | 200 ready/degraded; 503 draining or DB down |
| GET | `/metrics` | none | Prometheus text exposition format | 200 |
| POST | `/api/links` | `{"url":"https://...","custom_code":"...","ttl_seconds":3600}` (`custom_code`, `ttl_seconds` optional) | `{"code","short_url","target_url","created_at","expires_at?"}` | 201 created; 400 invalid input; 401 unauthorized; 409 duplicate custom code; 413 body > 16 KiB; 429 rate limited; 500 |
| GET | `/api/links/:code` | none | `{"code","short_url","target_url","created_at","expires_at?","expired"}` | 200; 401; 404; 429; 500 |
| GET | `/api/links/:code/stats` | optional `?window=24h\|7d\|30d\|all` (default `7d`) | `{"code","short_url","target_url","created_at","window","total_clicks","unique_visitors","daily_clicks","top_user_agents"}` | 200; 400; 401; 404; 429; 503 analytics off; 500 |
| DELETE | `/api/links/:code` | none | empty body | 204 deleted; 401; 404; 429; 500 |
| GET | `/:code` | none | Redirect (`Location` header) | 302 redirect; 404 unknown; 410 expired; 429 rate limited; 500 |

- URLs must use `http` or `https`, contain no whitespace or control characters, have a host, and must not point at the service's own `BASE_URL` host (with default ports `:80`/`:443` normalized).
- Custom codes must be 3–16 characters from `[0-9a-zA-Z_-]` and cannot match reserved routes (`health`, `ready`, `metrics`, `api`, `debug`).
- Every response includes `X-Request-ID`. Rate-limited routes include `X-RateLimit-Limit`, `X-RateLimit-Remaining`, and `X-RateLimit-Reset`, plus `Retry-After` on 429.
- `/health`, `/ready`, and `/metrics` are never rate limited and never require an API key.
- When `API_KEY` is set, `/api/*` endpoints require either `X-API-Key: <key>` or `Authorization: Bearer <key>`.

## Configuration

All settings are environment variables. All are optional.

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `8080` | HTTP listen port. |
| `BASE_URL` | `http://localhost:8080` | Public URL used to build short links. Target URLs on its host are rejected. |
| `DATABASE_URL` | empty | PostgreSQL URL. Turns on PostgreSQL storage and migrations; if empty, uses in-memory storage. |
| `DB_MAX_CONNS` | `25` | PostgreSQL connection pool maximum connections. |
| `DB_MIN_CONNS` | `2` | PostgreSQL connection pool minimum idle connections. |
| `REDIS_URL` | empty | Redis URL, e.g. `redis://localhost:6379/0`. Enables read-through cache and distributed Lua rate limiting. |
| `RATE_LIMIT_PER_MIN` | `100` | Redirect requests per minute per client IP (and burst size). |
| `WRITE_RATE_LIMIT_PER_MIN` | `30` | `/api/*` requests per minute per client IP (and burst size). |
| `RATE_LIMIT_MAX_CLIENTS` | `100000` | Upper bound on tracked IPs in the in-memory fallback rate limiter (OOM protection). |
| `TRUSTED_PROXIES` | empty | Comma-separated proxy IPs or CIDRs whose `X-Forwarded-For` is trusted. Empty uses the direct peer IP. |
| `API_KEY` | empty | Optional shared secret protecting `/api/*` via `X-API-Key` or `Authorization: Bearer`. |
| `IP_HASH_SALT` | empty | Salt for hashing client IPs. Turns on click analytics (also requires `DATABASE_URL`). |
| `ANALYTICS_BUFFER` | `10000` | Capacity of the in-memory click channel. |
| `METRICS_ENABLED` | `true` | Enables Prometheus `GET /metrics` (`false` or `0` disables it). |
| `PPROF_ADDR` | empty | Isolated localhost debug listener (`/debug/pprof` and `/debug/vars`). Off if empty; use `127.0.0.1:6060`. |

`docker-compose.yml` also reads `POSTGRES_PORT` (default 5432) and `REDIS_PORT` (default 6379).

## Running tests

```
go test -race ./...
```

PostgreSQL and Redis integration tests skip unless `TEST_DATABASE_URL` and `TEST_REDIS_URL` are set. Skipped tests are not passes. With the compose stack running:

PowerShell:

```powershell
$env:TEST_DATABASE_URL = "postgres://redirectx:redirectx@localhost:5432/redirectx"
$env:TEST_REDIS_URL    = "redis://localhost:6379/0"
go test -race ./...
```

Linux or macOS:

```bash
export TEST_DATABASE_URL="postgres://redirectx:redirectx@localhost:5432/redirectx"
export TEST_REDIS_URL="redis://localhost:6379/0"
go test -race ./...
```

CI (`.github/workflows/ci.yml`) automatically runs `gofmt`, `go vet`, `go test -race` against live PostgreSQL 16 and Redis 7 service containers, and verifies the multi-stage Docker build on every push and pull request.

## Benchmarks

Load-test results measured on 2026-12-18 with k6 against a local server, 1,000 seeded links, analytics on, 10 s warm-up then 60 s measured.
Machine: Windows 11 Home, AMD Ryzen 7 7435HS (8 cores, 16 threads), 15.8 GB RAM, Go 1.27.5.

| Scenario | Load | Req/s achieved | p50 | p95 | p99 | Errors | Cache hit rate | Dropped clicks |
|---|---|---|---|---|---|---|---|---|
| Cold cache | 50 VUs, closed loop | 9,790 | 4.56 ms | 7.83 ms | 11.66 ms | 0 | 99.88% | 0 |
| Warm cache | 50 VUs, closed loop | 10,071 | 4.45 ms | 7.45 ms | 10.74 ms | 0 | 100% | 0 |
| Target load | 1,000 req/s constant arrival | 1,000 | 1.06 ms | 1.17 ms | 3.26 ms | 0 | 100% | 0 |

Stress test (20 s steps): the highest rate with no errors was 4,000 req/s with p99 11.40 ms.
At 6,000 req/s p99 was 38.55 ms with 0.10% errors, at 8,000 req/s 83.62 ms with 0.42% errors, and at 10,000 req/s 168.29 ms with 0.59% errors.

- The load generator ran on the same machine as the server (and PostgreSQL and Redis), so the numbers are indicative, not production figures.
- Handler microbenchmark (`go test -run xxx -bench Redirect -count 3 ./handler`, re-verified 2026-12-28 after lifecycle/expiration upgrades): `192 B/op, 3 allocs/op` (~0.9–1.1 µs) without analytics and `352 B/op, 7 allocs/op` (~1.9–2.4 µs) with analytics — zero additional hot-path allocations introduced.

For the exact commands, scripts, and method, see [bench/README.md](bench/README.md).

## Design decisions

- **Cache stampede & penetration protection**: `CachedLinkStore.Get` uses `singleflight.Group` with a detached 3 s lookup context so concurrent misses on a hot key coalesce into one DB query. Unknown codes are negatively cached for 60 s and overwritten immediately on `Create` or evicted on `Delete`.
- **Fast cache failover**: Redis uses tight `200 ms` dial and `100 ms` read/write timeouts. Cache errors never fail a redirect and are counted separately in `redirectx_cache_operations_total{result="error"}`.
- **Distributed rate limiting with bounded local fallback**: When `REDIS_URL` is set, an atomic Redis Lua token-bucket script enforces shared limits across instances using Redis `TIME`. On Redis errors or timeouts (`50 ms`), traffic fails over cleanly to a 64-shard in-memory limiter capped at `RATE_LIMIT_MAX_CLIENTS` to prevent OOM under IP floods.
- **Shutdown-safe async analytics**: Clicks queue onto a non-blocking buffered channel (`Drop on full`). Normal flushes use an independent 5 s write context with 3-attempt exponential backoff so graceful shutdown never aborts an in-flight `COPY` transaction before draining remaining clicks.
- **Advisory-locked versioned migrations**: `db.Migrate` acquires a PostgreSQL session advisory lock and applies each unapplied SQL file inside its own transaction recorded in `schema_migrations`, making concurrent replica startups safe.
- **Readiness vs liveness**: `/health` always returns 200 while alive; `/ready` flips to `503 draining` immediately on shutdown signal, returns `503` if PostgreSQL is unreachable, and reports `200 degraded` when Redis is down because redirects fall back cleanly to PostgreSQL.
- **Zero hot-path observability bloat**: Prometheus subsystem collectors read existing lock-free atomics and `pgxpool.Stat()` on scrape, HTTP metrics label by `c.FullPath()` to prevent cardinality explosion, and `AccessLogger` skips fast 302 redirects.

More in [PROJECT.md](PROJECT.md).

## Project structure

```
redirectX/
├── main.go                 # process entrypoint and signal handling
├── server.go               # testable app assembly, hardened http.Server, graceful shutdown
├── server_test.go          # end-to-end server unit & live Postgres/Redis integration tests
├── debug.go                # isolated pprof and /debug/vars server when PPROF_ADDR is set
├── handler/                # HTTP handlers (links, stats, redirect, health/ready, middleware)
├── store/                  # LinkStore & ClickReader interfaces, in-memory and PostgreSQL stores
├── db/                     # pgx pool config and advisory-locked transactional migrator
├── migrations/             # embedded versioned SQL migrations (001..003)
├── service/                # link business logic (random/custom codes, expiration, stats)
├── shortcode/              # unbiased random base62 code generation
├── validation/             # URL normalization/validation and custom code validation
├── cache/                  # Cache interface, fast Redis cache, singleflight & negative caching
├── ratelimit/              # Redis Lua limiter, sharded memory-bounded fallback, failover middleware
├── analytics/              # bounded click channel, retry-aware batch worker, shutdown drain
├── metrics/                # Prometheus registry, HTTP middleware, and subsystem collectors
├── config/                 # env-based configuration
├── docs/openapi.yaml       # OpenAPI 3.1.0 API contract
├── Dockerfile              # multi-stage non-root distroless container image
├── docker-compose.yml      # PostgreSQL 16, Redis 7 (with healthchecks), optional full app stack
├── .github/workflows/ci.yml# GitHub Actions CI (gofmt, go vet, -race + live DB/Redis, docker)
├── bench/                  # k6 script, run scripts, benchmark notes
└── PROJECT.md
```
