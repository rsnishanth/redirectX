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
9. Benchmark and tune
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
