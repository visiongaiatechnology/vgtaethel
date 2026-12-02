# AETHEL V5 — Windows Release Protocol

The Wails application in `go-aethel/` is the authoritative product runtime. Docker and legacy
crate trees are development components and do not replace the Windows release gate.

Product documentation + V5 changelog: **[README.md](README.md)**.

## Build prerequisites

- Windows 10/11 and WebView2
- Go 1.26.11 (pinned)
- Wails CLI 2.15.0
- Native compiler/toolchain required by the voice bindings
- Runtime DLLs beside the EXE: `onnxruntime.dll`, `sherpa-onnx-c-api.dll`, `sherpa-onnx-cxx-api.dll`
- Inno Setup for the installer stage
- Authenticode certificate for public artifacts

## Verified source build

```powershell
cd go-aethel
.\scripts\test_all.ps1
.\scripts\build_preserve.ps1 -OutputName "AETHEL.exe"
```

`scripts/test_all.ps1` sets `GOCACHE`/`GOTMPDIR` and puts `build/bin` on `PATH`, because the
Windows cgo voice tests need the ONNX/Sherpa DLLs. Use `-Race` for the additional race gate
(run it alone; parallel heavy jobs can create false failures).

The build script intentionally preserves an existing `build/bin/vgt_workspace` directory.
Never publish that directory. Release packages must be assembled from a clean staging root.

## Release artifact + verification

```powershell
# create manifest/checksums on a clean commit
.\scripts\release_manifest.ps1

# integrity + provenance + signature status (fails on mismatched artifact/commit)
.\scripts\verify_release.ps1

# optional signing (requires an OV/EV certificate with private key)
.\scripts\sign_release.ps1 -CertificateThumbprint <THUMBPRINT>
```

Generated release metadata (`build/release/*`) is not versioned. `release_manifest.json`
reports `signed` by measurement, never by assumption. Without a certificate the artifact is
`NotSigned` and is **not** a public release candidate.

## Public release gate

1. Run the live provider/orchestrator E2E matrix (IMAP/SMTP/STARTTLS, model/provider).
2. Close the OS-Egress and process-sandbox blockers or record an explicit operator risk
   acceptance (internal use only).
3. Build from the reviewed release-candidate commit in CI.
4. Sign and timestamp the executable and installer.
5. Verify signatures and SHA-256 checksums.
6. Test install, startup, offline behavior, update and uninstall on a clean Windows VM.
7. Publish the signed update manifest only after those checks pass.

**Important:** Aethel is Beta. The current line is **NO-GO for public distribution**
(signature, OS egress/sandbox, live providers untested). Internal use requires the operator's
written risk acceptance.

No `.env`, key, certificate, workspace, chat, memory, audit, screenshot or diagnostic payload
may enter the source archive or release artifact.
## Tagging & GitHub update

The intended tag for this V5 generation is **`aethel-v5.0.0-beta.1`** (pattern `aethel-v*`
is consumed by `.github/workflows/windows-release.yml`). Do not create/push the tag until:

1. `.github/workflows/ci.yml` is green on the remote (tests, race, vet, Wails build,
   govulncheck, gosec gate).
2. The operator has decided source-only vs signed binary release.
3. `WINDOWS_CERTIFICATE_BASE64` and `WINDOWS_CERTIFICATE_PASSWORD` are configured as repository
   secrets for a signed release (the workflow fails tagged releases without them).

The repository currently has **no configured git remote**; configure the GitHub remote and push
credentials before the first update. See `GITHUB_UPLOAD_CHECKLIST.md`.