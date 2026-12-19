# Creates N short links through POST /api/links and writes the codes to a JSON file.
# Usage: .\bench\seed.ps1 [-Base http://127.0.0.1:8080] [-Count 1000] [-Out bench\codes.json]
param(
    [string]$Base = "http://127.0.0.1:8080",
    [int]$Count = 1000,
    [string]$Out = "bench\codes.json"
)
$codes = New-Object System.Collections.Generic.List[string]
for ($i = 1; $i -le $Count; $i++) {
    $body = @{ url = "https://example.com/bench/$i" } | ConvertTo-Json -Compress
    $r = Invoke-RestMethod -Method Post -Uri "$Base/api/links" -ContentType "application/json" -Body $body
    $codes.Add($r.code)
}
ConvertTo-Json -InputObject @($codes) -Compress | Set-Content -Path $Out -Encoding ASCII
Write-Host "seeded $($codes.Count) links -> $Out"
