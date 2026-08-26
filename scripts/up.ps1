# up.ps1 — bring HISAB (Go + Postgres) stack up without `make`
# Usage:  powershell -ExecutionPolicy Bypass -File scripts/up.ps1
#         powershell -ExecutionPolicy Bypass -File scripts/up.ps1 -Detach
param(
  [switch]$Detach,
  [switch]$NoBuild
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $MyInvocation.MyCommand.Definition
$root = Split-Path -Parent $root
Set-Location $root

$composeArgs = @("compose", "up")
if (-not $NoBuild) { $composeArgs += "--build" }
if ($Detach) { $composeArgs += "-d" }

Write-Host ">> docker $($composeArgs -join ' ')" -ForegroundColor Cyan
docker @composeArgs

if ($Detach) {
  Write-Host ">> waiting for health endpoint..." -ForegroundColor Cyan
  for ($i = 0; $i -lt 30; $i++) {
    try {
      $r = Invoke-RestMethod -Uri "http://localhost:8080/health" -TimeoutSec 2
      Write-Host ">> health: $($r.status)" -ForegroundColor Green
      break
    } catch {
      Start-Sleep -Seconds 2
    }
  }
  Write-Host ">> stack up. UI: http://localhost:8080  •  logs: docker compose logs -f" -ForegroundColor Green
}
