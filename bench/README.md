# Benchmarks

Load tests for `GET /:code` using k6, driven by PowerShell scripts. Run everything from the repo root.

## Machine used for the published results

| Item | Value |
|---|---|
| OS | Windows 11 Home Single Language 10.0.26300 |
| CPU | AMD Ryzen 7 7435HS, 8 cores / 16 threads |
| RAM | 15.8 GB |
| Go | go1.27.5 windows/amd64 |
| k6 | v2.4.0 |
| Postgres / Redis | postgres:16 and redis:7 in Docker, host ports 5433 and 6380 |
| Load generator | **Same machine as the server** (k6, server, Postgres and Redis all share the 16 threads) |

Numbers from this setup are indicative, not production figures.

## Setup

```powershell
# Ports 5432 and 6379 were taken by other containers, so use others.
$env:POSTGRES_PORT = "5433"; $env:REDIS_PORT = "6380"
docker compose up -d

# k6 (installed outside the repo; this machine had no winget or choco)
# Download k6-vX-windows-amd64.zip from https://github.com/grafana/k6/releases, unzip to C:\tools\k6
$env:K6 = "C:\tools\k6\k6-v2.4.0-windows-amd64\k6.exe"

# Create 1,000 links and write bench\codes.json (git-ignored)
.\bench\run.ps1 -Scenario seed       # starts the server, runs bench\seed.ps1, stops it
```

`run.ps1` builds `bench\out\server.exe`, starts it with `GIN_MODE=release`, `DATABASE_URL`, `REDIS_URL`,
`IP_HASH_SALT=bench-salt`, `BASE_URL=http://localhost:8080` and `PPROF_ADDR=127.0.0.1:6060`,
runs k6, and stops the server. The rate limit is set very high (`RATE_LIMIT_PER_MIN=100000000`) for every scenario except `ratelimit`,
because all load comes from one IP.
Delete `bench\out\server.exe` to force a rebuild.

## Scenarios

Each measured run is 10 s warm-up + 60 s measured. Only the measured phase is reported.

```powershell
.\bench\run.ps1 -Scenario cold                  # Redis flushed at the end of warm-up; 50 VUs, closed loop
.\bench\run.ps1 -Scenario warm                  # same, cache already filled
.\bench\run.ps1 -Scenario warm -Profile -Name warm-profile   # also saves a 30 s CPU profile
.\bench\run.ps1 -Scenario target                # constant arrival rate, 1000 req/s, analytics on
.\bench\run.ps1 -Scenario stress                # 20 s steps (5 s warm-up): 2000 3000 4000 6000 8000 10000 req/s
.\bench\run.ps1 -Scenario ratelimit             # 127.0.0.1 at 10 req/s for 30 s; ::1 sends 20 requests
.\bench\summarize.ps1 bench\out\warm\summary.json            # latency, status counts
go tool pprof -top bench\out\server.exe bench\out\warm-profile\cpu.pprof
go test -run xxx -bench Redirect -benchtime 2s -count 3 ./handler
```

Results go to `bench\out\<name>\` (git-ignored): `summary.json` (k6), `result.json` (cache hit rate, dropped clicks, clicks stored), `server.log`.
Do not run anything else (including `go test`) during a run.

## Files

- `k6-redirect.js`: the k6 script. Modes: `closed` (VUS), `rate` (RATE), `hammer` (RATE, accepts 302 and 429). Redirects are not followed.
- `seed.ps1`: creates the links through `POST /api/links`.
- `run.ps1`: starts the server, runs one scenario, collects cache and dropped-click counters from the debug listener.
- `summarize.ps1`: prints the measured-phase numbers from a k6 summary.

## Notes on method

- Cache hit rate and dropped clicks come from `/debug/vars` (`PPROF_ADDR`), read as a delta between the end of warm-up and the end of the run.
  The window is a second or two off the k6 measured window, so hit and request counts differ slightly.
- Cold scenario: the cache is flushed once warm-up ends, so the measured phase starts with an empty cache.
- Stress steps run against one server process, one after another, so a step starts with whatever state the previous one left.
