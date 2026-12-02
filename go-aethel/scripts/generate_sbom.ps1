# STATUS: DIAMANT VGT SUPREME
# Generate a deterministic CycloneDX-style SBOM for the VGT AETHEL Go build.
#
# The SBOM is generated from the module graph of the release build (`go list -m -json all`),
# not from a hand-maintained list. It contains the Go toolchain identity, every module with
# version/sum, and the release commit so a consumer can map the SBOM to the artifact.
#
# Output: build/release/sbom.cdx.json (generated artefact, not versioned).

param(
    [string]$OutputDir = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
if ([string]::IsNullOrWhiteSpace($OutputDir)) {
    $OutputDir = Join-Path $root "build\release"
}
New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null

$goVersion = (& go version) -join " "
$goEnv = (& go env GOOS GOARCH CGO_ENABLED) -join "/"

Push-Location $root
try {
    $commit = (& git rev-parse HEAD 2>$null)
    if ($LASTEXITCODE -ne 0) { $commit = "" }
    $branch = (& git rev-parse --abbrev-ref HEAD 2>$null)
    $commitDate = (& git show -s --format=%cI HEAD 2>$null)
} finally {
    Pop-Location
}

# `go list -m -json all` streams a sequence of JSON objects; parse each one.
$modules = New-Object System.Collections.Generic.List[object]
$json = (& go list -m -json all 2>&1) -join "`n"
$matches = [regex]::Matches($json, '(?ms)\{.*?\n\}\s*')
foreach ($match in $matches) {
    try {
        $module = $match.Value | ConvertFrom-Json
    } catch {
        continue
    }
    if (-not $module.Path) { continue }
    $modules.Add([ordered]@{
        type       = "library"
        name       = [string]$module.Path
        version    = [string]$module.Version
        purl       = "pkg:golang/" + [string]$module.Path + "@" + [string]$module.Version
        scope      = "required"
        properties = @(
            [ordered]@{ name = "go:module.sum"; value = [string]$module.Sum },
            [ordered]@{ name = "go:module.main"; value = [bool]$module.Main }
        )
    }) | Out-Null
}

$componentName = "github.com/visiongaiatechnology/vgt-aethel"
# Deterministic serial/timestamp: derived from the commit, not from wall-clock/randomness,
# so two SBOM runs for the same source produce the same bytes.
$seed = [System.Text.Encoding]::UTF8.GetBytes(([string]$commit) + "|" + $goVersion + "|1.0.0-beta.4.2")
$seedHash = ([System.Security.Cryptography.SHA256]::Create().ComputeHash($seed) | ForEach-Object { $_.ToString("x2") }) -join ""
$serial = "urn:uuid:" + $seedHash.Substring(0,8) + "-" + $seedHash.Substring(8,4) + "-" + $seedHash.Substring(12,4) + "-" + $seedHash.Substring(16,4) + "-" + $seedHash.Substring(20,12)
$bom = [ordered]@{
    bomFormat    = "CycloneDX"
    specVersion  = "1.5"
    serialNumber = $serial
    version      = 1
    metadata     = [ordered]@{
        timestamp = [string]$commitDate
        tools     = @([ordered]@{ vendor = "VGT"; name = "generate_sbom.ps1"; version = "1" })
        component = [ordered]@{
            type    = "application"
            name    = "VGT AETHEL"
            version = "1.0.0-beta.4.2"
            purl    = $componentName + "@1.0.0-beta.4.2"
        }
        properties = @(
            [ordered]@{ name = "vgt:git.commit"; value = [string]$commit },
            [ordered]@{ name = "vgt:git.branch"; value = [string]$branch },
            [ordered]@{ name = "vgt:go.version"; value = $goVersion },
            [ordered]@{ name = "vgt:go.env"; value = $goEnv }
        )
    }
    components   = @($modules | Sort-Object { $_.name })
}

$path = Join-Path $OutputDir "sbom.cdx.json"
$jsonOut = $bom | ConvertTo-Json -Depth 12
[System.IO.File]::WriteAllText($path, $jsonOut, (New-Object System.Text.UTF8Encoding($false)))
$sha = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
Write-Host ("SBOM written: " + $path)
Write-Host ("  components: " + $modules.Count)
Write-Host ("  sha256:     " + $sha)
Write-Host ("  commit:     " + $commit)
