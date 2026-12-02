# STATUS: DIAMANT VGT SUPREME
# Reproducible independent SAST gate for VGT AETHEL.
#
# gosec is not vendored into the module (no extra runtime dependency). This script installs it
# into a temp tool dir on demand, scans the real module with a bounded confidence/severity level,
# writes machine-readable JSON (and optionally SARIF) and fails the gate when a HIGH finding is
# present. Medium findings are reported but do not fail by default; the triage lives in
# docs/GOSEC_TRIAGE.md.

param(
    [switch]$FailOnMedium,
    [switch]$InstallIfMissing
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$toolDir = Join-Path $env:TEMP "aethel-tools"
$gosec = Join-Path $toolDir "gosec.exe"
$outDir = Join-Path $root "build\release"
New-Item -ItemType Directory -Force -Path $outDir | Out-Null

if (-not (Test-Path -LiteralPath $gosec)) {
    if (-not $InstallIfMissing) {
        throw "gosec not found at $gosec; re-run with -InstallIfMissing or install it with: go install github.com/securego/gosec/v2/cmd/gosec@latest"
    }
    New-Item -ItemType Directory -Force -Path $toolDir | Out-Null
    $env:GOBIN = $toolDir
    & go install github.com/securego/gosec/v2/cmd/gosec@latest
    if ($LASTEXITCODE -ne 0) { throw "gosec installation failed" }
}

$env:GOCACHE = Join-Path $env:TEMP "aethel-gocache"
$env:GOTMPDIR = Join-Path $env:TEMP "aethel-gotmp"
Push-Location $root
try {
    $jsonPath = Join-Path $outDir "gosec.json"
    & $gosec -fmt=json -out $jsonPath -confidence=medium -severity=medium ./... | Out-Null
    $scanExit = $LASTEXITCODE
    if (-not (Test-Path -LiteralPath $jsonPath)) {
        throw "gosec produced no JSON report (exit $scanExit)"
    }
    $report = Get-Content -LiteralPath $jsonPath -Raw | ConvertFrom-Json
    $issues = @($report.Issues)
    $high = @($issues | Where-Object { $_.severity -eq 'HIGH' })
    $medium = @($issues | Where-Object { $_.severity -eq 'MEDIUM' })

    Write-Host ("gosec report: " + $jsonPath)
    Write-Host ("  HIGH:   " + $high.Count)
    Write-Host ("  MEDIUM: " + $medium.Count)
    if ($high.Count -gt 0) {
        $high | ForEach-Object {
            Write-Host ("  HIGH " + $_.rule_id + " " + $_.file + ":" + $_.line + " - " + $_.details) -ForegroundColor Red
        }
    }
    $high | Group-Object rule_id | Sort-Object Count -Descending | ForEach-Object { Write-Host ("  HIGH " + $_.Name + " x" + $_.Count) }
    $medium | Group-Object rule_id | Sort-Object Count -Descending | ForEach-Object { Write-Host ("  MEDIUM " + $_.Name + " x" + $_.Count) }

    if ($high.Count -gt 0) {
        Write-Host "GOSEC GATE FAILED: HIGH findings present" -ForegroundColor Red
        exit 1
    }
    if ($FailOnMedium -and $medium.Count -gt 0) {
        Write-Host "GOSEC GATE FAILED: MEDIUM findings present (-FailOnMedium)" -ForegroundColor Red
        exit 1
    }
    Write-Host "GOSEC GATE PASSED: no HIGH findings" -ForegroundColor Green
    exit 0
} finally {
    Pop-Location
}
