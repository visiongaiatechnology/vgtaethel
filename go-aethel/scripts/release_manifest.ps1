# STATUS: DIAMANT VGT SUPREME
# Release-Manifest fuer VGT AETHEL.
#
# Erzeugt reproduzierbare Integritaets- und Herkunftsdaten fuer ein gebautes Artefakt:
#   * SHA-256, Groesse, mtime der Binaerdatei und der drei Runtime-DLLs
#   * Go-Version, GOOS/GOARCH, Modul-Provenienz (go version -m)
#   * vollstaendige Modulliste (SBOM-Basis, go list -m all)
#   * Quellversion und (falls vorhanden) lokaler Git-Commit
#
# Signierung ist NICHT Teil dieses Skripts: ohne Code-Signing-Zertifikat bleibt das Artefakt
# unsigniert, und das Manifest behauptet keine Signatur.

param(
    [string]$OutputDir = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$exe = Join-Path $root "build\bin\AETHEL.exe"

if (-not (Test-Path -LiteralPath $exe)) {
    throw "AETHEL.exe not found at $exe; build it first."
}
if ([string]::IsNullOrWhiteSpace($OutputDir)) {
    $OutputDir = Join-Path $root "build\release"
}
New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null

function Get-FileRecord([string]$path) {
    $item = Get-Item -LiteralPath $path
    $hash = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
    return [ordered]@{
        name      = $item.Name
        size      = $item.Length
        mtime     = $item.LastWriteTime.ToString("o")
        sha256    = $hash
    }
}

$binDir = Split-Path -Parent $exe
$binaries = @($exe)
foreach ($dll in @("onnxruntime.dll", "sherpa-onnx-c-api.dll", "sherpa-onnx-cxx-capi.dll", "sherpa-onnx-cxx-api.dll")) {
    $candidate = Join-Path $binDir $dll
    if (Test-Path -LiteralPath $candidate) { $binaries += $candidate }
}

$goVersion = (& go version 2>&1) -join " "
$goEnv = (& go env GOOS GOARCH GOVERSION 2>&1) -join " "
$moduleProvenance = (& go version -m $exe 2>&1) -join "`n"
$moduleList = (& go list -m all 2>&1) -join "`n"

$gitCommit = ""
$gitStatus = ""
Push-Location $root
try {
    $gitCommit = (& git rev-parse HEAD 2>&1)
    if ($LASTEXITCODE -ne 0) { $gitCommit = "" }
    $gitStatus = (& git status --porcelain 2>&1) -join "`n"
} finally {
    Pop-Location
}

$versionMarker = "unbekannt"
$bytes = [System.IO.File]::ReadAllBytes($exe)
$text = [System.Text.Encoding]::UTF8.GetString($bytes)
if ($text -match '\?v=(\d+)') { $versionMarker = $Matches[1] }

# Signature is measured, never assumed: the manifest must not claim a signature the artefact
# does not have, and must pick up a real signature when scripts/sign_release.ps1 was run.
$signature = Get-AuthenticodeSignature -LiteralPath $exe
$isSigned = $signature.Status -eq "Valid"
$signingNote = if ($isSigned) {
    "Authenticode-signiert (" + $signature.SignerCertificate.Subject + ", Status Valid)."
} else {
    "Kein gueltiges Code-Signing-Zertifikat; Artefakt ist unsigniert (Status: " + $signature.Status + ")."
}

# CycloneDX SBOM from the real module graph; hash/size are bound into the manifest so a
# consumer can verify the SBOM belongs to this release build.
& powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot "generate_sbom.ps1") -OutputDir $OutputDir | Out-Host
if ($LASTEXITCODE -ne 0) {
    throw ("SBOM generation failed with exit code " + $LASTEXITCODE)
}
$sbomPath = Join-Path $OutputDir "sbom.cdx.json"
$sbomRecord = Get-FileRecord $sbomPath
$sbomComponents = 0
try { $sbomComponents = @((Get-Content -LiteralPath $sbomPath -Raw | ConvertFrom-Json).components).Count } catch { $sbomComponents = 0 }
$manifest = [ordered]@{
    schema_version = 1
    product        = "VGT AETHEL"
    source_version = "1.0.0-beta.4.2"
    cache_buster   = $versionMarker
    generated_at   = (Get-Date).ToUniversalTime().ToString("o")
    signed         = $isSigned
    signing_note   = $signingNote
    go             = $goVersion
    go_env         = $goEnv
    git_commit     = $gitCommit
    git_dirty      = -not [string]::IsNullOrWhiteSpace($gitStatus)
    binaries       = @($binaries | ForEach-Object { Get-FileRecord $_ })
    sbom_file      = "sbom.cdx.json"
    sbom_sha256    = $sbomRecord.sha256
    sbom_size      = $sbomRecord.size
    sbom_components = $sbomComponents
    module_provenance = $moduleProvenance
}

$jsonPath = Join-Path $OutputDir "release_manifest.json"
$json = $manifest | ConvertTo-Json -Depth 8
[System.IO.File]::WriteAllText($jsonPath, $json, (New-Object System.Text.UTF8Encoding($false)))

$sumLines = foreach ($record in $manifest.binaries) {
    "{0}  {1}" -f $record.sha256, $record.name
}
$sumPath = Join-Path $OutputDir "SHA256SUMS.txt"
[System.IO.File]::WriteAllText($sumPath, (($sumLines -join "`n") + "`n"), (New-Object System.Text.UTF8Encoding($false)))

$modulePath = Join-Path $OutputDir "go_modules.txt"
[System.IO.File]::WriteAllText($modulePath, $moduleList, (New-Object System.Text.UTF8Encoding($false)))

Write-Host "Release manifest written:"
Write-Host "  $jsonPath"
Write-Host "  $sumPath"
Write-Host "  $modulePath"
Write-Host ""
$sumLines | ForEach-Object { Write-Host $_ }
