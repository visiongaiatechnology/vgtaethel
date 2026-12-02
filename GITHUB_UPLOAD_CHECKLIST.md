# Aethel V5 — GitHub Release Checklist

This checklist tracks the source-tree hygiene and release readiness gates for **VGT AETHEL V5 (`5.0.0-beta.1`)**.

## 1. Repository & Release Folder Hygiene

- [x] Export folder contains source, assets, workflows, public docs and QA harness only — no binaries (`*.exe`, `*.dll`), no `vgt_workspace` data, no `.env` or keys.
- [x] Internal developer handoff/audit files excluded (`Next.md`, `AGENTS.md`, `Info.txt`, `docs/evidence/`, `docs/VGT100_*`, `docs/SPHERE_PRODUCTIZATION*`, `docs/AGENT_HARDENING.md`, `docs/GOSEC_TRIAGE.md`, `docs/RELEASE_*`, `docs/project/task.md`).
- [x] Secret & user-profile path scan clean across the staged V5 export (`go-aethel/agent/chat_agent_logic_test.go` test path anonymized).
- [x] Python bytecode (`__pycache__/`, `*.pyc`) excluded.
- [ ] Configure `git remote` / push target repository URL and branch protection rules on GitHub.

## 2. Version & Tag Consistency

- [x] Version `5.0.0-beta.1` (`V5.0`) aligned in `go-aethel/wails.json`, `README.md`, `README.{de,es,fr,ru}.md`, `README_DEPLOY.md`, `SECURITY.md`, `.github/workflows/windows-release.yml`.
- [ ] Tag verified commit as `aethel-v5.0.0-beta.1` before running a signed release build.

## 3. Automated CI & Public Binary Distribution

- [x] `.github/workflows/ci.yml` covers `gofmt`, `go test`, `-race`, `go vet`, `node --check`, Wails build, `govulncheck`, and `gosec`.
- [ ] First CI run on GitHub Actions passes after push.
- [ ] Code signing secrets (`WINDOWS_CERTIFICATE_BASE64`, `WINDOWS_CERTIFICATE_PASSWORD`) configured for tagged binary releases.
- [ ] Live provider / IMAP E2E verification executed with operator test credentials before shipping public pre-built binaries.
