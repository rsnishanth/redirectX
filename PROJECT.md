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
├── cache/             # Redis access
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

## Running locally

```
docker compose up -d
$env:DATABASE_URL = "postgres://redirectx:redirectx@localhost:5432/redirectx"   # PowerShell
go run .
```

The migration runs on startup. Integration tests run with `TEST_DATABASE_URL` set to the same URL.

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
5. PostgreSQL store with migrations (done)
6. Redis cache with read-through on miss
7. Token-bucket rate limiter
8. Async click analytics with batch writes
9. Benchmark and tune
10. Deploy to AWS

## Decisions

- **Gin** for routing and middleware, for its speed and simplicity.
- **Channels for analytics** in place of an external queue, to keep the system simple. Revisit if volume exceeds one process.
- **302 instead of 301**, so browsers keep requesting the server and clicks are counted.
- **`GET /:code` alongside static routes**: Gin's router prefers static paths (`/health`) over the `:code` wildcard, so no prefix is needed. Codes `health` and `api` can never be redirected, which is fine because generated codes are 7 characters.
- **Redirect handler writes raw bytes** for its error bodies instead of `c.JSON`, keeping the hot path free of JSON encoding.
- **Hashed IPs** in analytics, for privacy.