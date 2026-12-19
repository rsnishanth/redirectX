# RedirectX

A scalable URL shortener with click analytics. Built in Go with Gin.

## Goals

- Create short links and redirect them with a 302 to the original URL.
- Serve 1,000 redirects/sec at p99 latency under 100 ms.
- Keep Redis cache hit rate at 90% or higher to reduce database reads.
- Limit each client to 100 requests/min with a token-bucket rate limiter.
- Record click analytics asynchronously, so redirects never wait on writes.

These are targets. Report a number only after a benchmark measures it.

## Stack

| Layer          | Choice                         |
|----------------|--------------------------------|
| Language       | Go (1.22+)                     |
| HTTP framework | Gin                            |
| Database       | PostgreSQL                     |
| Cache          | Redis                          |
| Analytics      | Goroutines and channels        |
| Deployment     | AWS (later)                    |
| Benchmarking   | hey or k6                      |

## Architecture

```
Client -> Rate limiter -> Redirect handler -> Redis cache
                                |                |
                                |          (miss) PostgreSQL
                                v
                        Click event channel -> Analytics worker -> PostgreSQL
```

The redirect path does reads only. Click events go into a buffered channel, and a background worker writes them to the database in batches.

## Folder layout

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

## API

| Method | Path          | Description                              |
|--------|---------------|------------------------------------------|
| GET    | /health       | Liveness check, returns `{"status":"ok"}` |
| POST   | /api/links    | Create a short link, body: `{"url": "..."}` |
| GET    | /:code        | Redirect (302) to the original URL       |

## Configuration

Set through environment variables.

| Variable   | Default                 | Description                                        |
|------------|-------------------------|----------------------------------------------------|
| `PORT`     | `8080`                  | HTTP listen port                                   |
| `BASE_URL` | `http://localhost:8080` | Public URL used to build short links. Targets on its host are rejected. |
| `DATABASE_URL` | empty | PostgreSQL connection URL. If empty, the in-memory store is used. |
| `REDIS_URL` | empty | Redis connection URL, e.g. `redis://localhost:6379/0`. If empty, no cache is used. |
| `RATE_LIMIT_PER_MIN` | `100` | Requests per minute per client, also the burst size. Invalid or non-positive values fall back to the default. |
| `TRUSTED_PROXIES` | empty | Comma-separated proxy IPs or CIDRs whose `X-Forwarded-For` is trusted. If empty, the client IP is the direct connection. |
| `IP_HASH_SALT` | empty | Salt for hashing client IPs. Required to enable click analytics; empty means analytics is off. Analytics also needs `DATABASE_URL`. |
| `PPROF_ADDR` | empty | Address for a debug listener with `/debug/pprof` and `/debug/vars` (cache stats, dropped clicks). Off if empty. Use `127.0.0.1:6060`. For benchmarking only. |
| `ANALYTICS_BUFFER` | `10000` | Capacity of the in-memory click channel. Invalid or non-positive values fall back to the default. |

## Running locally

```
docker compose up -d                  # Postgres on 5432 and Redis on 6379 by default
$env:DATABASE_URL = "postgres://redirectx:redirectx@localhost:5432/redirectx"   # PowerShell
$env:REDIS_URL = "redis://localhost:6379/0"
go run .
```

To start only Redis: `docker compose up -d redis`.

Host ports come from `POSTGRES_PORT` (default 5432) and `REDIS_PORT` (default 6379), so the stack can run beside other containers. Example: `$env:POSTGRES_PORT = "5433"; docker compose up -d`, then use port 5433 in `DATABASE_URL`.

To enable click analytics, also set `$env:IP_HASH_SALT = "any-secret-string"`.

The migration runs on startup. Integration tests run with `TEST_DATABASE_URL` and `TEST_REDIS_URL` set to the same URLs.

## Data model

```sql
CREATE TABLE links (
    code       VARCHAR(16) PRIMARY KEY,
    target_url TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE clicks (
    id         BIGSERIAL PRIMARY KEY,
    code       VARCHAR(16) NOT NULL,
    clicked_at TIMESTAMPTZ NOT NULL,
    user_agent TEXT,
    ip_hash    TEXT
);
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

- Scenarios 1 and 2 are closed-loop (50 virtual users sending as fast as responses return), so they show peak throughput, and their latency includes queueing at that load. Scenario 3 is the 1,000 req/s target.
- **Highest stress rate that held:** 4,000 req/s with no errors and p99 11.4 ms. At 6,000 req/s p99 was still under 100 ms but 124 requests failed. At 8,000 req/s p99 was 83.6 ms with failures. At 10,000 req/s p99 was 168 ms (over 100 ms).
- The stress failures are all `connectex: ... actively refused` seen by k6 on 127.0.0.1:8080 (k6 opening new connections as it adds virtual users). They were seen in the k6 log of the last step; I did not confirm the cause. Client and server share one machine.
- Rate limiter: client 127.0.0.1 got 149 successes and 152 429s (limit 100/min, burst 100). A second client (`::1`) sent 20 requests during the same run and got 20 302s.
- Dropped clicks: 0 up to 8,000 req/s. A 30 s CPU-profiling run at about 9,900 req/s dropped 780, and the 10,000 req/s step dropped 1,826. The click buffer (10,000) overflows once load passes about 8,000 req/s on this machine.
- Clicks stored in Postgres in the 1,000 req/s run: 70,002 rows. k6 sent 60,001 measured requests plus a 10 s warm-up (about 10,000); I did not account for the one extra row. I did not check the other runs row-for-row.

### Targets

| Target | Result |
|---|---|
| 1,000 redirects/sec | Met. 1,000 req/s held with p99 3.26 ms and 0 errors. |
| p99 under 100 ms | Met up to 8,000 req/s (83.6 ms), but with 0.42% connection errors from 6,000 req/s upward. Clean up to 4,000 req/s. |
| Cache hit rate 90% or higher | Met. 99.88% cold (after flush), 100% warm. |
| 100 requests/min per client limit | Met. The limited client gets 429s and another client is still served. |
| Redirects never wait on analytics | No redirect failed or slowed from analytics in these runs. Clicks are dropped, not queued, when the buffer is full (see above). |

### CPU profile (warm cache, about 9,900 req/s, 30 s, 108.8 s of samples)

Top entries by flat time: `runtime.cgocall` 30.8%, `runtime.osyield` 28.8%, `runtime.semasleep` 7.5%, `runtime.netpoll` 1.2%, `runtime.mallocgc` 0.25% (2.8% cumulative), `gin.(*Context).ClientIP` 0.13% (1.1% cumulative). By cumulative time: `WSASend` 24.0%, `go-redis (*baseClient)._process` 17.8%, `gin.(*Context).Next` 26.1%. Time is spent in network syscalls and scheduler idling. No function in this project is a hotspot.

### Handler benchmark (`handler/redirect_bench_test.go`, `go test -bench Redirect -count 3`, httptest, in-memory store)

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| RedirectNoAnalytics | 1,075 / 1,072 / 973 | 192 | 3 |
| RedirectWithAnalytics (no-op recorder) | 2,114 / 2,107 / 2,580 | 352 | 7 |

Analytics adds 4 allocations and 160 bytes per redirect (the IP hash string, the `c.ClientIP()` work, and the click). About 1.1 µs.

### Tuning

None. The profile shows no project code above 3% and the allocation cost is about 1 µs per request, so no change was justified. Pool sizes (pgx and Redis, both defaults) were not changed because nothing measured pointed to them. Gin already runs without a logger middleware. Possible next steps if more than 8,000 req/s on one instance is needed: a larger `ANALYTICS_BUFFER`, a run on separate machines for the load generator, and a look at the connection-refused errors.

## Performance rules

- The redirect handler does no JSON encoding, no `fmt` calls, and no synchronous database writes.
- Cache lookups come before the database. On a miss, write the result back to the cache.
- Analytics writes happen in the background and in batches.
- Use `sync.Pool` only when a benchmark shows allocations are a bottleneck.

## Coding rules

- Keep code simple and idiomatic. Don't add abstractions before they're needed.
- One feature per change. Keep files small and focused.
- Write a test for each step and run `go test ./...` before moving on.
- Run `gofmt` and `go vet` before finishing a step.
- Report only failing tests and errors, not full logs.
- Explain performance tradeoffs before choosing them.

## Roadmap

1. Health endpoint (done)
2. Core domain: shortcode, in-memory store, link service (done)
3. Create-link endpoint with code generation and URL validation (done)
4. Redirect endpoint (302) (done)
5. PostgreSQL store with migrations (done; integration tests verified against Postgres 16 in Docker: 3 of 3 passed)
6. Redis cache with read-through on miss (done; integration tests verified against Redis 7 in Docker: 2 of 2 passed)
7. Token-bucket rate limiter (done)
8. Async click analytics with batch writes (done; store integration tests verified against Postgres 16 in Docker: 4 of 4 passed)
9. Benchmark and tune (done; see Benchmark results)
10. Deploy to AWS

## Decisions

- **Gin** for routing and middleware, for its speed and simplicity.
- **Channels for analytics** in place of an external queue, to keep the system simple. Revisit if volume exceeds one process.
- **302 instead of 301**, so browsers keep requesting the server and clicks are counted.
- **`GET /:code` alongside static routes**: Gin's router prefers static paths (`/health`) over the `:code` wildcard, so no prefix is needed. Codes `health` and `api` can never be redirected, which is fine because generated codes are 7 characters.
- **Redirect handler writes raw bytes** for its error bodies instead of `c.JSON`, keeping the hot path free of JSON encoding.
- **24-hour cache TTL** for links. Links are never updated or deleted, so entries can't go stale. The TTL only bounds memory use.
- **Not-found results are not cached.** A code that doesn't exist yet may be created later, and a cached miss would hide it. The tradeoff is that repeated lookups of unknown codes reach the database.
- **Cache failures never fail a request.** Redis errors are logged and the request falls back to the database. Errors count as misses in the hit rate.
- **In-memory, per-instance rate limiter.** Buckets live in process memory, so each instance enforces its own limit. A shared limit across instances would need Redis, which is out of scope for now. `GET /health` is not limited.
- **Client IP comes from the direct connection** unless `TRUSTED_PROXIES` is set. Otherwise anyone could spoof `X-Forwarded-For` to dodge the limit.
- **Hashed IPs** in analytics, for privacy.
- **In-process channel for analytics, no external queue.** The `Recorder` owns a buffered Go channel and one worker goroutine. No Kafka, NATS, or other broker. Clicks still queued if the process is killed (not a graceful shutdown) are lost.
- **Drop on full.** `Record` uses `select` with a `default` branch, so a redirect never waits on analytics. If the channel is full, the click is dropped and counted. `Dropped()` is logged at shutdown. Losing a click is better than slowing a redirect.
- **Batch size 500, interval 1 second.** A batch flushes at 500 clicks, or 1 second after the first queued click, whichever comes first. Writes use one transaction and `COPY`.
- **Graceful flush.** On shutdown, HTTP stops first, then the analytics context is cancelled (a separate context from the signal context, so in-flight requests can still queue clicks). `Run` drains the channel and flushes with a fresh 5 second context, then the pool and Redis close.
- **Analytics is off unless `IP_HASH_SALT` and `DATABASE_URL` are set.**
- **Allocations on the redirect path with analytics on:** the hex IP hash string (64 bytes, unavoidable for a string field) and whatever `c.ClientIP()` allocates inside Gin (parsing the remote address). The user agent is truncated by slicing, and the code comes from `c.Param`, so neither allocates. The `Click` struct is copied into the channel, not heap-allocated. With the recorder nil, nothing is added. Not yet measured with a benchmark.
