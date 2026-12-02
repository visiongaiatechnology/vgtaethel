# STATUS: DIAMANT VGT SUPREME
# Sign the VGT AETHEL release binary with an existing Windows code-signing certificate,
# verify the signature, then refresh manifest + checksums so the release metadata tells the truth.
#
# This script refuses to fake a signature: without a valid certificate it stops before touching
# the artefact. A self-signed certificate is not a release signature and is intentionally not
# created here.

param(
    [Parameter(Mandatory = $true)]
    [string]$CertificateThumbprint,
    [string]$TimestampUrl = "http://timestamp.digicert.com",
    [switch]$SkipManifest
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$exe = Join-Path $root "build\bin\AETHEL.exe"
$binDir = Join-Path $root "build\bin"

function Invoke-SignTool([string[]]$Arguments) {
    $signtool = Get-Command signtool.exe -ErrorAction SilentlyContinue
    if (-not $signtool) {
        throw "signtool.exe not found; install the Windows SDK code-signing tools."
    }
    & $signtool.Source @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw ("signtool failed with exit code " + $LASTEXITCODE)
    }
}

if (-not (Test-Path -LiteralPath $exe)) {
    throw "release binary missing: $exe"
}

$normalizedThumbprint = ($CertificateThumbprint -replace '\s', '').ToUpperInvariant()
$cert = Get-ChildItem Cert:\CurrentUser\My, Cert:\LocalMachine\My -ErrorAction SilentlyContinue |
    Where-Object { $_.Thumbprint -eq $normalizedThumbprint } |
    Select-Object -First 1
if (-not $cert) {
    throw "certificate $normalizedThumbprint not found in CurrentUser\My or LocalMachine\My; signing aborted."
}
if (-not $cert.HasPrivateKey) {
    throw "certificate $normalizedThumbprint has no private key; signing aborted."
}

Write-Host ("Signing " + $exe)
Write-Host ("  certificate: " + $cert.Subject + " (" + $cert.Thumbprint + ")")
Write-Host ("  timestamp:   " + $TimestampUrl)

Invoke-SignTool @("sign", "/fd", "SHA256", "/tr", $TimestampUrl, "/td", "SHA256", "/sha1", $normalizedThumbprint, $exe)
Invoke-SignTool @("verify", "/pa", "/v", $exe)

$signature = Get-AuthenticodeSignature -LiteralPath $exe
if ($signature.Status -ne "Valid") {
    throw ("signature verification failed after signing: " + $signature.Status)
}
Write-Host ("Signature valid: " + $signature.SignerCertificate.Subject)

# Keep the operator-facing root binary identical to the signed build (it is the documented
# start path and must never be a stale unsigned copy).
$rootExe = Join-Path $root "..\AETHEL.exe"
Copy-Item -LiteralPath $exe -Destination $rootExe -Force
$rootSignature = Get-AuthenticodeSignature -LiteralPath (Resolve-Path $rootExe)
if ($rootSignature.Status -ne "Valid") {
    throw "root AETHEL.exe does not carry the verified signature after the copy."
}
Write-Host "Root AETHEL.exe updated and signature-verified."

if (-not $SkipManifest) {
    # release_manifest.ps1 re-measures the signature and flips signed/signing_note truthfully.
    & powershell -NoProfile -ExecutionPolicy Bypass -File (Join-Path $PSScriptRoot "release_manifest.ps1")
    if ($LASTEXITCODE -ne 0) {
        throw ("release manifest refresh failed with exit code " + $LASTEXITCODE)
    }
    Write-Host "Release manifest refreshed with signed=true."
}

Write-Host ""
Write-Host "SIGNED RELEASE READY - verify with: scripts\verify_release.ps1 -RequireSigned"
