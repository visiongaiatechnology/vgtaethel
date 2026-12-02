<div align="center">

<img width="110" alt="VGT AETHEL Logo" src="aethel.webp" />

<p>
  <strong>🌐 Language:</strong>
  <a href="README.md">🇬🇧 English</a> ·
  <a href="README.de.md">🇩🇪 Deutsch</a> ·
  <a href="README.es.md">🇪🇸 Español</a> ·
  <a href="README.fr.md">🇫🇷 Français</a> ·
  <a href="README.ru.md">🇷🇺 Русский</a>
</p>

# VGT AETHEL — V5

### Sovereign Strategic Intelligence Workstation
**Local-first · Zero-CDN · Agentic · Security-Hardened**

[![License](https://img.shields.io/badge/License-AGPLv3-blue?style=for-the-badge)](https://www.gnu.org/licenses/agpl-3.0)
[![Generation](https://img.shields.io/badge/Generation-V5.0-D4AF37?style=for-the-badge)](#-whats-new-in-v5-500-beta1)
[![Version](https://img.shields.io/badge/Version-5.0.0--beta.1-00f0ff?style=for-the-badge)](#versioning)
[![Status](https://img.shields.io/badge/Status-BETA_(Experimental_R%26D)-b8860b?style=for-the-badge)](#️-beta-software--experimental-rd)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge&logo=go)](https://go.dev)
[![Framework](https://img.shields.io/badge/Wails-2.15.0-DF0000?style=for-the-badge)](https://wails.io)
[![Platform](https://img.shields.io/badge/Platform-Windows_10%2F11_x64_%7C_Linux_Server-0078D4?style=for-the-badge)](#build--quick-start)
[![Languages](https://img.shields.io/badge/UI_Languages-DE_%7C_EN_%7C_ES_%7C_FR_%7C_RU-6f42c1?style=for-the-badge)](README.md)

**LOCAL SOVEREIGN AI OS · VGT CODE AGENTIC IDE · SPHERE 2.0 DESKTOP · GLOBAL WATCH & GEOINT · SHADOW OSINT · SPACE WEATHER · DUAL PERMISSION MODES · OFFLINE SHERPA-ONNX**

<br />

<img width="85%" alt="VGT AETHEL Neural Interface" src="https://github.com/user-attachments/assets/509b3a60-ea7f-44a8-8c11-bc61bbbcc188" />

</div>

---

> [!WARNING]
> **BETA SOFTWARE — EXPERIMENTAL R&D (`5.0.0-beta.1`)**
>
> VGT AETHEL V5 is active Beta software developed by VisionGaiaTechnology (VGT). It is **not** a certified or production-hardened enterprise appliance.
>
> - Windows binaries built locally are **unsigned** unless signed with an operator Authenticode certificate; public binary distribution requires code signing and clean-VM verification.
> - Desktop host-control skills (`sys_exec_cmd`, `fs_write_file`, `gui_control`) execute under the operator's OS account after Policy Engine approval — application policy is **not** an OS kernel sandbox.
> - Use only on trusted systems, review high-risk approvals carefully, and never deploy directly to untrusted public networks without reviewing [`SECURITY.md`](SECURITY.md) and [`README_DEPLOY.md`](README_DEPLOY.md).

---

## Table of Contents

1. [What is VGT AETHEL V5?](#-what-is-vgt-aethel-v5)
2. [What's New in V5 (`5.0.0-beta.1`)](#-whats-new-in-v5-500-beta1)
3. [Supported AI Providers & Local AI](#-supported-ai-providers--local-ai)
4. [System Architecture](#-system-architecture)
5. [Global Watch, GEOINT & SHADOW OSINT](#-global-watch-geoint--shadow-osint)
6. [VGT Code, Plan-Mode & Sphere 2.0](#-vgt-code-plan-mode--sphere-20)
7. [Security Kernel & Governance](#-security-kernel--governance)
8. [Space Weather & Offline Voice](#-space-weather--offline-voice)
9. [Versioning](#-versioning)
10. [Build & Quick Start](#build--quick-start)
11. [Known Beta Limitations](#-known-beta-limitations)
12. [Archived Release History (V4.2 – V0.5)](#-archived-release-history-v42--v05)
13. [License, Ecosystem & Support](#-license-ecosystem--support)

---

## 🔍 What is VGT AETHEL V5?

AETHEL is a **local-first, sovereign AI workstation** built in Go (1.26) with a Wails v2 (`2.15.0`) native Windows desktop shell and a headless Linux HTTP/HTTPS server runtime (`--server`). It unifies multi-model AI chat, autonomous coding (`VGT Code`), a multi-window productivity desktop (`Sphere 2.0`), real-time 3D situational awareness (`Global Watch` + `GEOINT`), compartmented strategic analysis (`SHADOW OSINT`), space weather monitoring, encrypted memory (`Nexus Memory`), offline neural voice (`Sherpa-ONNX`), and a policy-gated security kernel in one self-contained application.

**Core Principles**

- **Local First:** Workspaces, encrypted stores, keys, Cesium vendor assets, and offline voice models remain under operator control.
- **Zero CDN:** All UI scripts, stylesheets, icons, world borders (`TopoJSON`), fonts, and Cesium 1.122 runtime files are embedded directly via `go:embed`.
- **Fail Closed, Never Silent:** Missing AI evaluations, offline feeds, or audit/persistence errors surface visibly instead of fabricating placeholder scores or fake traffic tracks.
- **Human Authority:** Tool execution is risk-scored by the Guard Kernel (`guard.go`) before reaching execution, gated by permission modes (`INTERAKTIV` / `VOLLZUGRIFF`) and Plan-Mode approvals.

<img width="1920" height="1009" alt="VGT AETHEL Overview" src="https://github.com/user-attachments/assets/a06c1a29-b807-44a4-a044-a6272958cf8c" />

---

## ✨ What's New in V5 (`5.0.0-beta.1`)

Compared to the V4 (`1.0.0-beta.4.x`) series, **Aethel V5** delivers major upgrades across rendering, geospatial reliability, multi-provider AI orchestration, UI ergonomics, and security modularity:

| Area | V5 Upgrades (`5.0.0-beta.1`) |
|---|---|
| **Cesium 3D & WebView2 Fix** | Replaced Cesium inline `blob:` task workers with same-origin `vendor/cesium/Workers/*.js` (`local_worker_transport.js`, 0 CSP worker blocks). Added Windows WebView2 GPU shader cache hygiene (`pruneStaleWebView2GPUCache`), `alpha: true` / `antialias: false` DXGI whiteout prevention, 3-frame `gl.readPixels` white-canvas watchdog, `webglcontextlost` recovery, and automatic visible **2D canvas fallback**. |
| **Exact Globe Camera Targeting** | Fixed the pitched `flyTo` north-drift defect: `GeoCameraController` now orbits target coordinates via `Cesium.BoundingSphere` + `HeadingPitchRange`, centering selected countries and cities (`Germany`, `Oslo`, conflict markers) accurately in the viewport center. |
| **GEOINT Multi-Source Stabilization** | Added live `adsb.lol` `/v2/mil` + dynamic regional `/v2/point` aircraft fallback during OpenSky HTTP 429 cooldowns; added public real-time **Digitraffic Marine AIS** GeoJSON ingestion (`meri.digitraffic.fi`) when enabled by `GeoIntService`; balanced `/v1/geoint/entities` quota stratification so aircraft, vessels, and satellites never starve each other; lowered satellite LOD floor to `400 km` and wired live left-rail entity counters. |
| **Global Watch UI & Hazard Split** | Separated **News Feed** and **Natural Hazards** (Earthquakes/Volcanoes, 5h live window) into independent collapsible glass panels; improved left-rail scrolling, docked Local Contacts HUD, and added manual `↻ KI-BEWERTUNG JETZT PRÜFEN` risk trigger. |
| **SHADOW OSINT Model Selector & Auth Resilience** | Added a dedicated `#shadow-model-select` picker inside Shadow `INTELLIGENCE REACTOR` persisted via `PUT/GET /v1/shadow/model` (`PreferredModelID`). Added cross-provider fallback across configured keys (`DeepSeek`, `OpenAI`, `Gemini`, `Claude`, `Groq`, `Ollama`) for Regional Risk & unpinned Shadow runs on HTTP `401` / auth failures, removing the 15-minute lockout on empty risk contexts. |
| **Full 5-Language UI & Genesis Onboarding** | Complete localization (`de`, `en`, `es`, `fr`, `ru`) with runtime switching, interactive `VGT GENESIS` onboarding wizard with usage presets (`Allround`, `Coding`, `OSINT`, `Personal`, `Minimal`, `Custom`), and persistent sidebar view toggles. |
| **Workspace Ergonomics & Chat Timecodes** | Added global collapsible desktop sidebar toggle (`#vgt-sidebar-collapse-btn`), centered topbar branding, `aethel.webp` emblem in VGT Code, and persistent local date/timecodes under Chat user and assistant bubbles (`.msg-timestamp`). |
| **Latest Model Catalog + Local AI + MCP** | Updated Dec-2026 model specs, reasoning dialects (`DialectNone`, adaptive/effort/budget), and prompt-caching matrices for OpenAI, Claude, Gemini, Groq, and DeepSeek; added Ollama `/api/show` probing, OpenAI-compatible local provider (`local-openai/` for LM Studio, vLLM, llama.cpp), and a policy-gated **MCP stdio JSON-RPC 2.0 client** (`CapMCPExec`). |
| **VGT-025 & `<500`-Line Refactoring** | Added Ed25519 manifest expiration (`ExpiresAt`) and anti-rollback sequence checks; split legacy monoliths so active Go, JS, and CSS modules stay modular (`< 500` lines), eliminated inline style injections for strict CSP, and improved startup time (~43% faster app-ready in headless benchmarks). |

<img width="1920" height="1009" alt="VGT AETHEL Workspace" src="https://github.com/user-attachments/assets/e0ca45ac-7157-4317-bb4c-f28b490bbc59" />

---

## 🤖 Supported AI Providers & Local AI

Aethel's central provider registry (`go-aethel/provider/`) validates context limits, reasoning dialects, and pricing/caching contracts per model, exposing only configured providers and reachable local models:

| Provider | Configured Models (Catalog `5.0.0-beta.1`) | Capabilities |
|---|---|---|
| **OpenAI** | `openai-native/gpt-6.2-astra`, `openai-native/gpt-6.2-sol`, `openai-native/gpt-6.1-terra`, `gpt-6-astra`, `gpt-6.1-sol`, `gpt-6-luna` | Tools, Vision, Reasoning Effort & Prompt Caching |
| **Anthropic Claude** | `claude/claude-fable-5-2`, `claude/claude-fable-5-1`, `claude/claude-opus-5-5`, `claude/claude-sonnet-5-5`, `claude/claude-haiku-5-5`, `claude-haiku-4-5-20251001` | Adaptive/Between-Tools/Budget Thinking & Explicit Cache Breakpoints |
| **Google Gemini** | `gemini/gemini-4-argon`, `gemini/gemini-4-carbon`, `gemini/gemini-4-neon`, `gemini/gemini-4-hydrogen`, `gemini/gemini-3.8-flash` | Thinking Level + Automatic & Explicit Context Caching |
| **DeepSeek** | `deepseek/deepseek-v4-pro`, `deepseek/deepseek-flash` | DeepSeek Effort Compatibility + Prefix Caching |
| **Groq** | `llama-3.3-70b-versatile`, `llama-3.1-8b-instant`, `openai/gpt-oss-120b`, `openai/gpt-oss-20b`, `qwen/qwen3.8-27b` | High-throughput inference (reasoning & non-reasoning handled cleanly via `DialectNone`) |
| **Local / Sovereign** | **Ollama** (`/api/show` auto-probing) & **`local-openai/`** (LM Studio, vLLM, `llama.cpp`) | Configurable local base URLs, optional encrypted key, zero cloud dependency |
| **MCP Servers** | Policy-gated stdio JSON-RPC 2.0 (`go-aethel/mcp/`) | Requires `security.CapMCPExec` (`RiskHigh`), schema validation & operator approval |

---

## 🏛️ System Architecture

```text
┌────────────────────────────────────────────────────────────────────────────────────────┐
│                      OPERATOR UI (WAILS DESKTOP SHELL / WEB SERVER)                    │
│              Modular ES6 Frontend (no CDN, embedded via go:embed, DE/EN/ES/FR/RU)      │
│   Chat · VGT Code IDE · Sphere 2.0 · Global Watch · SHADOW OSINT · Space · Run Center  │
├────────────────────────────────────────────────────────────────────────────────────────┤
│                      HTTP / REST API v1 (Auth, CSRF & CSP Protected)                   │
├────────────────────────────────────────────────────────────────────────────────────────┤
│                            GO CORTEX (26+ Modular Packages)                            │
│  agent/       coder/       provider/      security/      skills/      mcp/             │
│  geoint/      osint/       intelligence/  handlers/      sphere/      voice/           │
│  memory/      personal/    mailbox/       system/        webfetch/                     │
├────────────────────────────────────────────────────────────────────────────────────────┤
│               SEALED LOCAL WORKSPACE (./vgt_workspace — never committed)               │
│          AES-256-GCM Sealed Stores · Windows DPAPI Keystore · Hash-Chained Audit       │
└────────────────────────────────────────────────────────────────────────────────────────┘
```

For deep subsystem documentation see [`ARCHITECTURE.md`](ARCHITECTURE.md) *(note: covers the foundational V4/V5 Go Cortex & subsystem architecture)* and [`go-aethel/docs/STRUCTURE.md`](go-aethel/docs/STRUCTURE.md).

<img width="1920" height="1009" alt="VGT AETHEL Architecture & Views" src="https://github.com/user-attachments/assets/89b8377b-7336-4ceb-9cd7-47ac44ba979f" />

---

## 🌍 Global Watch, GEOINT & SHADOW OSINT

<img width="2560" height="1351" alt="Global Watch & SHADOW OSINT" src="https://github.com/user-attachments/assets/8a217a5f-6792-499a-b37c-3c8727b52116" />

- **Local 3D Cesium Globe + 2D Fallback:** Same-origin Cesium 1.122 WebGL2 renderer with automatic visible 2D canvas fallback when GPU/WebGL2 is disabled or lost.
- **Multi-Sensor GEOINT (`go-aethel/geoint/`):** Aircraft (`OpenSky` + `adsb.lol` `/v2/mil` & `/v2/point` fallback), Satellites (`CelesTrak` TLE + Keplerian propagation), Maritime AIS (`Digitraffic` open AIS feed + live ingest webhook), Earthquakes (`USGS`), Fires (`NASA FIRMS`), Volcanos, CCTV mesh, and cross-modal correlation.
- **Strict Epistemic Honesty:** Natural hazards stay isolated from news & automatic AI risk context; missing AI risk evaluations fail closed (`KEINE DATEN`) instead of inventing algorithmic map colors.
- **SHADOW OSINT Command Mode:** Compartmented black/gold strategic environment enforcing strict 40–60 item evidence batches, directed conflict vectors backed by real batch evidence IDs, dedicated AI model selector (`#shadow-model-select`), daily dossiers, and JSON/Markdown exports.

<img width="1920" height="1009" alt="SHADOW Command View" src="https://github.com/user-attachments/assets/3b8d0cfe-7309-460c-a8f9-3c6dbace73c6" />

---

## 💻 VGT Code, Plan-Mode & Sphere 2.0

<img width="2560" height="1351" alt="VGT Code & Sphere" src="https://github.com/user-attachments/assets/454c0eb7-2878-4fab-ba0b-160b0671ca40" />

- **VGT Code (`go-aethel/coder/`):** Experimental agentic IDE featuring separate **Coding Worker** and **Tool Orchestrator** models, bounded repo context with credential/PEM redaction, AST/unified/split diffs, hardened git command preamble, and mandatory verification before task completion.
- **Plan-Mode:** Structural multi-file tasks propose a plan (`plan_propose`), pause execution cleanly (`waiting_plan`), and auto-resume once explicitly approved or rejected by the operator.
- **Sphere 2.0 Desktop OS:** 6 virtual desktops (`PERSONAL`, `WORK`, `RESEARCH`, `TRAVEL`, `PROJECT`, `INCIDENT`), `Writer` (with AI Track Changes), `Browser`, `Research Desk`, `Trip Planner`, `Master Planner`, `Mail`, universal context bus, attachment storage stats/GC, and entity relation picker.

---

## 🛡️ Security Kernel & Governance

<img width="1920" height="1009" alt="Security & Governance Kernel" src="https://github.com/user-attachments/assets/205df63b-2f8a-4ceb-9cd7-47ac44ba979f" />

- **Guard Kernel (`security/guard.go`):** Risk-scores every tool call (`Safe`, `Low`, `Moderate`, `High`, `Critical`, `Forbidden`) before execution; supports signed argument-bound one-time approvals and toggleable `INTERAKTIV` vs `VOLLZUGRIFF` operator modes.
- **Cryptographic Storage & Audit:** AES-256-GCM sealed stores (`AETHEL-SEAL-v1:`), Windows DPAPI key protection (`key_store_windows.go`), Linux `0600` key vault, and SHA-256 hash-chained audit logs validated on startup (`ValidateChain()`).
- **SSRF & Network Perimeter:** Unified `security.IsPublicNetworkAddress` / `ValidatePublicHTTPSURL` boundary across `webfetch`, `osint`, `geoint`, CCTV proxies, and internal browser fetches.
- **Headless Server Protection:** `Argon2id` password verification, `HttpOnly` `SameSite=Strict` cookies, `X-Aethel-CSRF` tokens, and one-time setup token when binding non-loopback addresses.

---

## 🛰️ Space Weather & Offline Voice

- **Space Weather (`go-aethel/handlers/space_*`):** Live multi-agency monitoring integrating **NOAA SWPC** (Kp, solar wind plasma, IMF, X-ray flares, protons, SSN), **GFZ Potsdam**, **Kyoto Dst**, **IKI RAS (RU)** auroral oval, and **NCSW/CMA (CN)** flare forecast adapters — surfacing per-source health honestly (`ok`, `partial`, `stale`, `timeout`, `unreachable`).
- **Offline Voice (`go-aethel/voice/`):** Native CGo **Sherpa-ONNX** neural TTS (`KittenTTS` / `Kokoro`) with SHA-256 model provenance verification and local **Windows SAPI5** fallback, paired with **Groq Whisper** or native STT and voice approval commands.

<img width="1920" height="1009" alt="Space & Telemetry Surface" src="https://github.com/user-attachments/assets/205df63b-2f8a-428f-bcb3-56fae9316e22" />

---

## Versioning

| Field | Value |
|---|---|
| Product Generation | **VGT AETHEL V5** |
| Technical Version | **`5.0.0-beta.1`** (defined in `go-aethel/wails.json`) |
| Desktop Runtime | Windows 10/11 x64 (`Wails 2.15.0` + Edge WebView2) |
| Server Runtime | Linux (`x86_64` / `arm64`, `CGO_ENABLED=0`) & Windows `--server` |
| Go Toolchain | Go `1.26` |
| Native Runtime DLLs | `onnxruntime.dll`, `sherpa-onnx-c-api.dll`, `sherpa-onnx-cxx-api.dll` (staged cleanly at build time) |
| Release Status | **Experimental Beta** (source builds verified; unsigned local Windows builds require signing for public release) |

---

## Build & Quick Start

### Option A: Windows 10/11 Desktop (Wails Build)

```powershell
# 1. Enter the Go module directory
cd go-aethel

# 2. Run verification suite (sets DLL PATH + Go caches cleanly)
.\scripts\test_all.ps1

# 3. Build production binary non-destructively (preserves local vgt_workspace)
.\scripts\build_preserve.ps1 -OutputName "AETHEL.exe"

# 4. Launch desktop application
.\build\bin\AETHEL.exe
```

> Note: Running `go test ./...` directly on Windows requires `build\bin` (containing `onnxruntime.dll`, `sherpa-onnx-c-api.dll`, `sherpa-onnx-cxx-api.dll`) in `PATH` so CGO voice tests load. Use `.\scripts\test_all.ps1` or add `build\bin` to `PATH`.

### Option B: Linux Headless Server (`--server`)

```bash
chmod +x install-server.sh
./install-server.sh
```

Or run headless server mode directly on Windows/Linux:

```bash
./AETHEL --server --addr 127.0.0.1:8080
```

See [`README_DEPLOY.md`](README_DEPLOY.md) for signing, SBOM (`scripts/generate_sbom.ps1`), manifest verification (`scripts/verify_release.ps1`), and release checklist details.

---

## ⚠️ Known Beta Limitations

- **Code Signing & Public Release Gate:** No Authenticode certificate is included in this repository (`windows-release.yml` requires `WINDOWS_CERTIFICATE_BASE64` and `WINDOWS_CERTIFICATE_PASSWORD` secrets for tagged public releases).
- **OS Sandbox / Egress:** Policy approvals and path jails protect application-level skills, but approved shell/filesystem commands run with the operator's Windows user privileges rather than an OS kernel sandbox (`AppContainer` / WFP enforcement remains open).
- **External API & Provider Coverage:** OpenSky / adsb.lol / Digitraffic AIS / Space Weather live behavior depends on upstream endpoint availability; AIS defaults to the public Northern-European Digitraffic stream unless additional AIS messages are ingested via `/v1/geoint` / webhook.
- **No Auto-Updater & Single-Operator Focus:** Built for single-operator workstations; multi-tenant enterprise auth and signed automatic binary updates are not yet included.

---

## 📜 Archived Release History (V4.2 – V0.5)

- **`1.0.0-beta.4.2`:** Automatic desktop vs headless server runtime detection, Argon2id + AES-256-GCM login gate, `X-Aethel-CSRF` session defense, CGO-free Linux server build tags, `install-server.sh`.
- **`1.0.0-beta.4.1`:** Custom frameless cybernetic window & titlebar with Wails native drag regions and window state bindings.
- **`1.0.0-beta.4`:** Experimental `VGT Coder` (Worker + Orchestrator, AST diff review, `VOLLZUGRIFF` / `INTERAKTIV` modes, write-enabled folder mounts), `Sphere 2.0` (6 virtual desktops, AI Track Changes, Research Desk, Trip & Master Planners), offline Sherpa-ONNX TTS, `ARCHITECTURE.md`.
- **`1.0.0-beta.3`:** Compartmented `SHADOW OSINT` command mode, local 3D globe, directed attacker → target vectors, 40–60 item intelligence batches, hazard isolation.
- **`1.0.0-beta.2`:** AI Orchestrator + Intent Router, token-budget optimization, Personal Core, Nexus Memory v2, Global Watch, Sphere Workspace, Code Cartography.
- **`v1.0.0-beta.1` / `v0.6.0-alpha` / `v0.5.0-alpha`:** Go Cortex foundation, Wails migration, Windows DPAPI keystore, `AETHEL-SEAL-v1:` encryption, Guard Kernel, SHA-256 blockchain audit log.

---

## 🔗 License, Ecosystem & Support

- **License:** **AGPLv3** — see [`LICENSE`](LICENSE). Copyright © 2026 VisionGaiaTechnology (Cologne, Germany).
- **Security Disclosures:** Follow [`SECURITY.md`](SECURITY.md) — never post live keys, logs, or personal workspaces in public issues.
- **VGT Ecosystem:** [VGT Website](https://visiongaiatechnology.de) · [VGT WP-Desk](https://github.com/visiongaiatechnology/vgtdesk) · [VGT Sentinel](https://github.com/visiongaiatechnology/sentinelcom) · [GaiaCom](https://github.com/visiongaiatechnology/GaiaCom)
- **Support the Mission:** [PayPal](https://paypal.me/dergoldenelotus) · BTC `bc1q3ue5gq822tddmkdrek79adlkm36fatat3lz0dm` · ETH/USDT `0xD37DEfb09e07bD775EaaE9ccDaFE3a5b2348Fe85`
