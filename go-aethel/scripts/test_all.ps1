# STATUS: DIAMANT VGT SUPREME
# Canonical local verification gate for VGT AETHEL on Windows.
#
# Why this exists: the voice package links the native Sherpa/ONNX runtime and the Windows loader
# needs onnxruntime.dll + the two sherpa-onnx DLLs on PATH. Running `go test ./...` from a plain
# shell therefore fails with 0xc0000135 even though the release binary (DLLs beside the .exe) is
# fine. This script uses the same layout as the shipped binary and runs the real gates.
#
# Usage: scripts\test_all.ps1 [-Race] [-Shuffle]
# Build the release binary first (scripts\build_preserve.ps1) so build\bin contains the DLLs.

param(
    [switch]$Race,
    [switch]$Shuffle
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot

$env:GOCACHE = Join-Path $env:TEMP "aethel-gocache"
$env:GOTMPDIR = Join-Path $env:TEMP "aethel-gotmp"
New-Item -ItemType Directory -Force -Path $env:GOCACHE, $env:GOTMPDIR | Out-Null

$binDir = Join-Path $root "build\bin"
if (-not (Test-Path (Join-Path $binDir "onnxruntime.dll"))) {
    throw "runtime DLLs are missing from $binDir; run scripts\build_preserve.ps1 -OutputName AETHEL.exe first."
}
$env:PATH = $binDir + ";" + $env:PATH

Set-Location $root
$failed = 0

function Invoke-Gate([string]$name, [scriptblock]$command) {
    Write-Host ""
    Write-Host ("== " + $name) -ForegroundColor Cyan
    & $command
    if ($LASTEXITCODE -ne 0) {
        Write-Host ("GATE FAILED: " + $name + " (exit " + $LASTEXITCODE + ")") -ForegroundColor Red
        $script:failed++
    }
}

Invoke-Gate "gofmt" {
    $unformatted = & gofmt -l .
    if (-not [string]::IsNullOrWhiteSpace(($unformatted -join ""))) {
        $unformatted | ForEach-Object { Write-Host ("unformatted: " + $_) -ForegroundColor Red }
        $global:LASTEXITCODE = 1
    } else {
        $global:LASTEXITCODE = 0
    }
}
Invoke-Gate "go vet" { & go vet ./... }
Invoke-Gate "go build" { & go build ./... }

$testArgs = @("./...", "-count=1")
if ($Shuffle) { $testArgs += "-shuffle=on" }
Invoke-Gate "go test" { & go test @testArgs }

if ($Race) {
    Invoke-Gate "go test -race (run alone; do not parallelise with other heavy jobs)" { & go test -race ./... -count=1 }
}

Write-Host ""
if ($failed -gt 0) {
    Write-Host ("VERIFICATION FAILED (" + $failed + " gate(s))") -ForegroundColor Red
    exit 1
}
Write-Host "VERIFICATION PASSED" -ForegroundColor Green
exit 0
