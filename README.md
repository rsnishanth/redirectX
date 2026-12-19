# RedirectX

RedirectX: a URL shortener with click analytics, built in Go with Gin.

## Features

- Short link creation through a JSON API, with URL validation.
- 302 redirects to the original URL.
- Redis read-through cache in front of PostgreSQL.
- Token-bucket rate limiting per client IP.
- Asynchronous click analytics: clicks are queued in memory and written to PostgreSQL in batches, so a redirect never waits on a write.
- Graceful shutdown: HTTP stops first, queued clicks are flushed, then the database pool and Redis close.

## Architecture

```
Client -> Rate limiter -> Redirect handler -> Redis cache
                                |                |
                                |          (miss) PostgreSQL
                                v
                        Click event channel -> Analytics worker -> PostgreSQL
```

The redirect path does reads only: it checks Redis, falls back to PostgreSQL on a miss, and writes the result back to the cache.
After a successful lookup the handler puts a click event (code, time, user agent, hashed client IP) on a buffered channel without blocking.
One background worker collects events and inserts them into PostgreSQL in batches.

## Quick start

Prerequisites: Go 1.27.5 or newer (the version in `go.mod`) and Docker.

Start PostgreSQL and Redis:

```
docker compose up -d
```

If ports 5432 or 6379 are taken, set `POSTGRES_PORT` and `REDIS_PORT` first (and use the same ports in the URLs below).

Set the environment and run the server. The database migrations run on startup.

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

Without `DATABASE_URL` the server uses an in-memory store, and without `REDIS_URL` it runs with no cache.

In a second terminal, create a link (use `curl.exe` in PowerShell, because `curl` is an alias for another command):

PowerShell:

```powershell
curl.exe -X POST http://localhost:8080/api/links -H "Content-Type: application/json" -d '{\"url\":\"https://example.com/docs\"}'
```

Linux or macOS:

```bash
curl -X POST http://localhost:8080/api/links -H "Content-Type: application/json" -d '{"url":"https://example.com/docs"}'
```

The response has the form `{"code":"<code>","short_url":"http://localhost:8080/<code>"}`. Follow the short URL without following the redirect:

```
curl -i http://localhost:8080/<code>
```

The response is `HTTP/1.1 302 Found` with a `Location:` header holding the original URL.

## API reference

| Method | Path | Request | Response | Status codes |
|---|---|---|---|---|
| GET | `/health` | none | `{"status":"ok"}` | 200 |
| POST | `/api/links` | JSON body `{"url": "https://..."}` | `{"code": "...", "short_url": "..."}` | 201 created; 400 invalid JSON or invalid URL (`{"error": "..."}`); 429 rate limited; 500 |
| GET | `/:code` | none | Redirect to the original URL (`Location` header) | 302 redirect; 404 unknown code (`{"error":"not found"}`); 429 rate limited; 500 |

URLs must use http or https, have a host, and must not point at the service's own `BASE_URL` host.
A 429 response carries a `Retry-After` header. `/health` is not rate limited.

## Configuration

All settings are environment variables. All are optional.

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `8080` | HTTP listen port. |
| `BASE_URL` | `http://localhost:8080` | Public URL used to build short links. Target URLs on its host are rejected. |
| `DATABASE_URL` | empty | PostgreSQL URL. Turns on PostgreSQL storage; if empty, the in-memory store is used. |
| `REDIS_URL` | empty | Redis URL, e.g. `redis://localhost:6379/0`. Turns on the cache; if empty, no cache is used. |
| `RATE_LIMIT_PER_MIN` | `100` | Requests per minute per client, also the burst size. Invalid or non-positive values fall back to the default. |
| `TRUSTED_PROXIES` | empty | Comma-separated proxy IPs or CIDRs whose `X-Forwarded-For` is trusted. If empty, the client IP is the direct connection. |
| `IP_HASH_SALT` | empty | Salt for hashing client IPs. Turns on click analytics, which also needs `DATABASE_URL`. If empty, analytics is off. |
| `ANALYTICS_BUFFER` | `10000` | Capacity of the in-memory click channel. Invalid or non-positive values fall back to the default. |
| `PPROF_ADDR` | empty | Address for a debug listener with `/debug/pprof` and `/debug/vars`. Off if empty. For benchmarking only; use `127.0.0.1:6060`. |

`docker-compose.yml` also reads `POSTGRES_PORT` (default 5432) and `REDIS_PORT` (default 6379).

## Running tests

```
go test -race ./...
```

The PostgreSQL and Redis integration tests skip unless `TEST_DATABASE_URL` and `TEST_REDIS_URL` are set. Skipped tests are not passes. With the compose stack running:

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

## Benchmarks

Measured on 2026-12-18 with k6 against a local server, 1,000 seeded links, analytics on, 10 s warm-up then 60 s measured.
Machine: Windows 11 Home, AMD Ryzen 7 7435HS (8 cores, 16 threads), 15.8 GB RAM, Go 1.27.5.

| Scenario | Load | Req/s achieved | p50 | p95 | p99 | Errors | Cache hit rate | Dropped clicks |
|---|---|---|---|---|---|---|---|---|
| Cold cache | 50 VUs, closed loop | 9,790 | 4.56 ms | 7.83 ms | 11.66 ms | 0 | 99.88% | 0 |
| Warm cache | 50 VUs, closed loop | 10,071 | 4.45 ms | 7.45 ms | 10.74 ms | 0 | 100% | 0 |
| Target load | 1,000 req/s constant arrival | 1,000 | 1.06 ms | 1.17 ms | 3.26 ms | 0 | 100% | 0 |

Stress test (20 s steps): the highest rate with no errors was 4,000 req/s with p99 11.40 ms.
At 6,000 req/s p99 was 38.55 ms with 0.10% errors, at 8,000 req/s 83.62 ms with 0.42% errors, and at 10,000 req/s 168.29 ms with 0.59% errors.

- The load generator ran on the same machine as the server (and PostgreSQL and Redis), so the numbers are indicative, not production figures.
- Errors start at 6,000 req/s (0.10% errors at 6,000 req/s), and the cause is not yet confirmed.

Cold cache and warm cache are closed-loop runs, so they show peak throughput. The cache hit rate was 99.88% cold (after a cache flush) and 100% warm.
For the exact commands, scripts, and method, see [bench/README.md](bench/README.md).

## Design decisions

- **In-process channel for analytics, no external queue.** Clicks go into a buffered Go channel with one worker goroutine. There is no Kafka or NATS. Clicks still queued if the process is killed (not a graceful shutdown) are lost.
- **Drop on full.** `Record` never blocks: if the channel is full, the click is dropped and counted. Losing a click is better than slowing a redirect.
- **Batches of 500 or 1 second.** A batch is written in one transaction with `COPY`, when 500 clicks are queued or 1 second after the first queued click.
- **302, not 301**, so browsers keep requesting the server and clicks are counted.
- **Per-instance, in-memory rate limiter.** Each instance enforces its own limit. A shared limit across instances would need Redis.
- **Client IP comes from the direct connection** unless `TRUSTED_PROXIES` is set, so `X-Forwarded-For` can't be spoofed to dodge the limit.
- **Hashed IPs.** Analytics stores a salted SHA-256 of the client IP, not the IP.
- **Cache failures never fail a request.** Redis errors are logged and the request falls back to the database.
- **Reserved codes.** `GET /:code` shares the router with static routes, so the codes `health` and `api` can never be redirected. Generated codes are 7 characters, so they never collide.

More in [PROJECT.md](PROJECT.md).

## Project structure

```
redirectX/
├── main.go            # wiring and server start
├── handler/           # HTTP handlers (create link, redirect, health)
├── store/             # LinkStore interface, in-memory and PostgreSQL stores
├── db/                # pgx pool setup and migration run
├── migrations/        # SQL migrations (embedded)
├── service/           # link business logic (create with retry, resolve)
├── shortcode/         # random base62 code generation
├── validation/        # input validation (URLs)
├── cache/             # Cache interface, Redis cache, caching store wrapper, hit metrics
├── ratelimit/         # token-bucket middleware
├── analytics/         # click channel and batch worker
├── config/            # env-based configuration
├── debug.go           # serves pprof and internal counters when PPROF_ADDR is set
├── bench/             # k6 script, run scripts, benchmark notes
├── PROJECT.md
└── .gitignore
```

## Roadmap status

1. Health endpoint: done
2. Core domain (shortcode, in-memory store, link service): done
3. Create-link endpoint with URL validation: done
4. Redirect endpoint (302): done
5. PostgreSQL store with migrations: done
6. Redis cache with read-through: done
7. Token-bucket rate limiter: done
8. Async click analytics with batch writes: done
9. Benchmark and tune: done
10. Deploy to AWS: not started
