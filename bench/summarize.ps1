# Prints the measure-phase numbers from a k6 summary.json.
# Usage: .\bench\summarize.ps1 bench\out\warm\summary.json
param([Parameter(Mandatory)][string]$Path, [int]$Duration = 60)
$j = Get-Content $Path -Raw | ConvertFrom-Json
function V($m) { if ($m.values) { $m.values } else { $m } }
function C($m) { if ($m) { (V $m).count } else { 0 } }
$d = V $j.metrics.'http_req_duration{phase:measure}'
$n = (V $j.metrics.'http_reqs{phase:measure}').count
$f = V $j.metrics.'http_req_failed{phase:measure}'
[pscustomobject]@{
    requests = $n; rps = [math]::Round($n / $Duration, 1)
    p50_ms = [math]::Round($d.med, 3); p95_ms = [math]::Round($d.'p(95)', 3); p99_ms = [math]::Round($d.'p(99)', 3); max_ms = [math]::Round($d.max, 2)
    failed_rate = $(if ($null -ne $f.rate) { $f.rate } else { $f.value })
    s302 = (C $j.metrics.status_302); s404 = (C $j.metrics.status_404); s429 = (C $j.metrics.status_429)
    s500 = (C $j.metrics.status_500); s0 = (C $j.metrics.status_0)
} | Format-List
