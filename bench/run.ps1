# Benchmark driver. Run from the repo root. Needs Docker (Postgres + Redis), k6, and a seeded bench\codes.json.
# Usage: .\bench\run.ps1 -Scenario cold|warm|target|stress|ratelimit [-Profile] [-Name label]
# Environment overrides: K6 (path to k6.exe), PG_PORT (default 5433), REDIS_PORT (default 6380).
param(
    [Parameter(Mandatory)][ValidateSet("cold", "warm", "target", "stress", "ratelimit", "seed")][string]$Scenario,
    [switch]$Profile,
    [string]$Name = $Scenario,
    [int]$Vus = 50,
    [int]$Rate = 1000,
    [int]$Duration = 60,
    [int]$Warmup = 10
)
$ErrorActionPreference = "Stop"
$k6 = if ($env:K6) { $env:K6 } else { "k6" }
$pg = if ($env:PG_PORT) { $env:PG_PORT } else { "5433" }
$rd = if ($env:REDIS_PORT) { $env:REDIS_PORT } else { "6380" }
$out = "bench\out\$Name"
New-Item -ItemType Directory -Force $out | Out-Null
$exe = "bench\out\server.exe"
if (-not (Test-Path $exe)) { go build -o $exe . }
$env:POSTGRES_PORT = $pg; $env:REDIS_PORT = $rd

function Start-Server([int]$limit) {
    $env:DATABASE_URL = "postgres://redirectx:redirectx@localhost:$pg/redirectx"
    $env:REDIS_URL = "redis://localhost:$rd/0"
    $env:IP_HASH_SALT = "bench-salt"
    $env:BASE_URL = "http://localhost:8080"
    $env:GIN_MODE = "release"
    $env:RATE_LIMIT_PER_MIN = "$limit"
    $env:PPROF_ADDR = "127.0.0.1:6060"
    $p = Start-Process $exe -PassThru -WindowStyle Hidden -RedirectStandardOutput "$out\server.log" -RedirectStandardError "$out\server.err"
    for ($i = 0; $i -lt 50; $i++) {
        try { Invoke-RestMethod http://127.0.0.1:8080/health | Out-Null; return $p } catch { Start-Sleep -Milliseconds 200 }
    }
    throw "server did not start"
}
function Snap { Invoke-RestMethod http://127.0.0.1:6060/debug/vars | ForEach-Object { [pscustomobject]@{ dropped = $_.analytics_dropped; hits = $_.cache.hits; misses = $_.cache.misses } } }
function Clicks { docker compose exec -T postgres psql -U redirectx -d redirectx -tAc "select count(*) from clicks" }

if ($Scenario -eq "seed") {
    $srv = Start-Server 100000000
    try { .\bench\seed.ps1 } finally { Stop-Process $srv -Force }
    return
}

docker compose exec -T postgres psql -U redirectx -d redirectx -c "truncate clicks" | Out-Null
if ($Scenario -eq "cold") { docker compose exec -T redis redis-cli flushall | Out-Null }
$limit = if ($Scenario -eq "ratelimit") { 100 } else { 100000000 }
$srv = Start-Server $limit
$result = [ordered]@{ scenario = $Name }
function RunK6([string]$mode, [hashtable]$vars, [string]$summary) {
    foreach ($k in $vars.Keys) { Set-Item "env:$k" $vars[$k] }
    $env:MODE = $mode; $env:OUT = $summary; $env:CODES = "codes.json" # relative to the script directory
    $argsList = @("run", "--quiet", "bench\k6-redirect.js")
    return Start-Process $k6 -ArgumentList $argsList -PassThru -WindowStyle Hidden -RedirectStandardOutput "$out\k6.txt" -RedirectStandardError "$out\k6.err.txt"
}
try {
    if ($Scenario -in "cold", "warm", "target") {
        $mode = if ($Scenario -eq "target") { "rate" } else { "closed" }
        $k = RunK6 $mode @{ VUS = $Vus; RATE = $Rate; DURATION = $Duration; WARMUP = $Warmup } "$((Resolve-Path $out).Path)\summary.json"
        Start-Sleep -Seconds $Warmup
        if ($Scenario -eq "cold") { docker compose exec -T redis redis-cli flushall | Out-Null }
        $s0 = Snap
        if ($Profile) {
            Start-Sleep 5
            Invoke-WebRequest "http://127.0.0.1:6060/debug/pprof/profile?seconds=30" -OutFile "$out\cpu.pprof" | Out-Null
        }
        $k.WaitForExit()
        $s1 = Snap
        $result.dropped = $s1.dropped - $s0.dropped
        $h = $s1.hits - $s0.hits; $m = $s1.misses - $s0.misses
        $result.cache_hits = $h; $result.cache_misses = $m
        $result.hit_rate = if ($h + $m -gt 0) { [math]::Round($h / ($h + $m), 4) } else { $null }
        Start-Sleep 3
        $result.clicks_in_db = [int](Clicks)
    }
    elseif ($Scenario -eq "stress") {
        $steps = 2000, 3000, 4000, 6000, 8000, 10000, 12000, 15000
        $result.steps = @()
        foreach ($r in $steps) {
            $d = (Resolve-Path $out).Path + "\step-$r.json"
            $s0 = Snap
            $k = RunK6 "rate" @{ RATE = $r; DURATION = 20; WARMUP = 5 } $d
            $k.WaitForExit()
            $s1 = Snap
            $j = Get-Content $d -Raw | ConvertFrom-Json
            $dur = $j.metrics.'http_req_duration{phase:measure}'
            $p99 = if ($dur.values) { $dur.values.'p(99)' } else { $dur.'p(99)' }
            $result.steps += [ordered]@{ target_rate = $r; p99_ms = $p99; dropped_clicks = $s1.dropped - $s0.dropped }
            Write-Host "step $r p99=$p99"
            if ($p99 -gt 100) { break }
        }
    }
    else {
        # One client (127.0.0.1) goes over 100/min; a second client (::1) must still be served.
        $k = RunK6 "hammer" @{ RATE = 10; DURATION = 30; WARMUP = 0 } "$((Resolve-Path $out).Path)\summary.json"
        $codes = Get-Content bench\codes.json | ConvertFrom-Json
        $other = @{}
        for ($i = 0; $i -lt 20; $i++) {
            $c = curl.exe -s -o NUL -w "%{http_code}" "http://[::1]:8080/$($codes[$i])"
            $other[$c] = 1 + [int]$other[$c]
            Start-Sleep -Milliseconds 1400
        }
        $k.WaitForExit()
        $result.other_client_status = $other
    }
}
finally {
    Stop-Process $srv -Force -ErrorAction SilentlyContinue
}
$result | ConvertTo-Json -Depth 5 | Set-Content "$out\result.json"
$result | ConvertTo-Json -Depth 5
