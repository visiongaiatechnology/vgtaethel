# STATUS: DIAMANT VGT SUPREME
# Verify a built VGT AETHEL release against its generated release manifest.
#
# This checks integrity and provenance, not trust: an unsigned artefact stays unsigned and the
# script says so. Pass -RequireSigned when a signing certificate is available and the release
# must be blocked otherwise.

param(
    [string]$ReleaseDir = "",
    [switch]$RequireSigned
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
if ([string]::IsNullOrWhiteSpace($ReleaseDir)) {
    $ReleaseDir = Join-Path $root "build\release"
}
$manifestPath = Join-Path $ReleaseDir "release_manifest.json"
$sumsPath = Join-Path $ReleaseDir "SHA256SUMS.txt"
$failures = New-Object System.Collections.Generic.List[string]

function Fail([string]$message) {
    $script:failures.Add($message) | Out-Null
    Write-Host ("FAIL  " + $message) -ForegroundColor Red
}

function Pass([string]$message) {
    Write-Host ("PASS  " + $message) -ForegroundColor Green
}

if (-not (Test-Path -LiteralPath $manifestPath)) {
    throw "release manifest missing: $manifestPath"
}
$manifest = Get-Content -LiteralPath $manifestPath -Raw | ConvertFrom-Json

# 1. Binary hashes/sizes must match the manifest.
foreach ($record in $manifest.binaries) {
    $path = Join-Path $root ("build\bin\" + $record.name)
    if (-not (Test-Path -LiteralPath $path)) {
        Fail ("manifest binary missing: " + $record.name)
        continue
    }
    $item = Get-Item -LiteralPath $path
    $actualHash = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($item.Length -ne $record.size) {
        Fail ("size mismatch for " + $record.name + ": " + $item.Length + " != " + $record.size)
    } elseif ($actualHash -ne $record.sha256) {
        Fail ("sha256 mismatch for " + $record.name)
    } else {
        Pass ("integrity " + $record.name + " (" + $record.size + " bytes, sha256 " + $actualHash.Substring(0, 16) + "…)")
    }
}

# 2. SHA256SUMS must agree with the manifest.
if (-not (Test-Path -LiteralPath $sumsPath)) {
    Fail "SHA256SUMS.txt missing"
} else {
    $lines = Get-Content -LiteralPath $sumsPath | Where-Object { $_.Trim() -ne "" }
    if ($lines.Count -ne @($manifest.binaries).Count) {
        Fail ("SHA256SUMS has " + $lines.Count + " entries, manifest lists " + @($manifest.binaries).Count)
    }
    foreach ($line in $lines) {
        $parts = ($line -split '\s+', 2)
        if ($parts.Count -ne 2) { Fail ("malformed SHA256SUMS line: " + $line); continue }
        $entry = @($manifest.binaries | Where-Object { $_.name -eq $parts[1] })
        if ($entry.Count -ne 1) { Fail ("SHA256SUMS names unknown file: " + $parts[1]); continue }
        if ($entry[0].sha256 -ne $parts[0]) { Fail ("SHA256SUMS hash disagrees with manifest for " + $parts[1]) }
        else { Pass ("SHA256SUMS " + $parts[1]) }
    }
}

# 2b. SBOM must exist and match the manifest binding.
if ($manifest.sbom_file) {
    $sbomPath = Join-Path $ReleaseDir ([string]$manifest.sbom_file)
    if (-not (Test-Path -LiteralPath $sbomPath)) {
        Fail ("SBOM missing: " + $manifest.sbom_file)
    } else {
        $sbomItem = Get-Item -LiteralPath $sbomPath
        $sbomHash = (Get-FileHash -LiteralPath $sbomPath -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($sbomItem.Length -ne [int64]$manifest.sbom_size) {
            Fail ("SBOM size mismatch: " + $sbomItem.Length + " != " + $manifest.sbom_size)
        } elseif ($sbomHash -ne [string]$manifest.sbom_sha256) {
            Fail "SBOM sha256 mismatch"
        } else {
            Pass ("SBOM " + $manifest.sbom_file + " (" + $manifest.sbom_components + " components, sha256 " + $sbomHash.Substring(0,16) + "…)")
        }
    }
} else {
    Fail "manifest has no SBOM binding (sbom_file missing)"
}
# 3. Provenance: manifest commit must be HEAD and the tree must have been clean.
Push-Location $root
try {
    $head = (& git rev-parse HEAD 2>$null)
    if ($LASTEXITCODE -ne 0 -or [string]::IsNullOrWhiteSpace($head)) {
        Fail "git HEAD unavailable; cannot verify manifest provenance"
    } elseif ([string]$manifest.git_commit -ne [string]$head) {
        Fail ("manifest commit does not match HEAD: " + $manifest.git_commit + " != " + $head)
    } else {
        Pass ("provenance commit " + $head.Substring(0, 12))
    }
    $dirty = (& git status --porcelain 2>$null)
    if ([string]::IsNullOrWhiteSpace(($dirty -join ""))) {
        Pass "working tree clean"
    } else {
        Fail "working tree is dirty; manifest does not describe this source state"
    }
} finally {
    Pop-Location
}

# 4. Signature and cache-buster markers.
$exe = Join-Path $root "build\bin\AETHEL.exe"
if (Test-Path -LiteralPath $exe) {
    $signature = Get-AuthenticodeSignature -LiteralPath $exe
    if ($signature.Status -eq "Valid") {
        Pass "Authenticode signature valid"
    } elseif ($RequireSigned) {
        Fail ("artefact is not signed (status: " + $signature.Status + ")")
    } else {
        Write-Host ("WARN  artefact is not signed (status: " + $signature.Status + "); release cannot claim a signature") -ForegroundColor Yellow
    }
    if ($manifest.signed -eq $true) {
        if ($signature.Status -ne "Valid") { Fail "manifest claims signed=true but the artefact is not validly signed" }
    } elseif ($RequireSigned) {
        Fail "manifest signed=false while -RequireSigned was requested"
    }
    $bytes = [System.IO.File]::ReadAllBytes($exe)
    $text = [System.Text.Encoding]::UTF8.GetString($bytes)
    if ($text.Contains("?v=" + $manifest.cache_buster)) {
        Pass ("cache-buster marker ?v=" + $manifest.cache_buster)
    } else {
        Fail ("cache-buster marker ?v=" + $manifest.cache_buster + " not found in the artefact")
    }
}

Write-Host ""
if ($failures.Count -gt 0) {
    Write-Host ("RELEASE VERIFICATION FAILED (" + $failures.Count + " failure(s))") -ForegroundColor Red
    exit 1
}
Write-Host "RELEASE VERIFICATION PASSED (integrity + provenance; signature status as warned)"
exit 0
