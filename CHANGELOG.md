# Changelog

All notable changes to **VGT AETHEL** are documented in this file.
Full multilingual overview and release notes are also linked from [`README.md`](README.md).

## [5.0.0-beta.1] — V5.0 Sovereign Strategic Intelligence Workstation

### Added
- **5-Language Localization & Genesis Onboarding:** Complete UI translation (`de`, `en`, `es`, `fr`, `ru`) with runtime switching, interactive `VGT GENESIS` onboarding wizard with operator presets, and persistent navigation visibility toggles.
- **Local AI & Model Probing:** Automatic capability detection for Ollama (`/api/show`) plus configurable OpenAI-compatible local endpoints (`local-openai/` for LM Studio, vLLM, and `llama.cpp`).
- **Policy-Gated MCP Client (`go-aethel/mcp/`):** Stdio JSON-RPC 2.0 client requiring `security.CapMCPExec` (`RiskHigh`), schema validation, and operator approval.
- **SHADOW OSINT Model Picker (`#shadow-model-select`):** Persistent model selection inside `INTELLIGENCE REACTOR` (`PUT/GET /v1/shadow/model`) with unpinned cross-provider `401` auth fallback.
- **UI Workspace Ergonomics & Timecodes:** Global collapsible desktop left navigation (`#vgt-sidebar-collapse-btn`), centered header branding, `aethel.webp` emblem in VGT Code, and persisted local timestamps under chat bubbles (`.msg-timestamp`).
- **GEOINT Public AIS & Fallback Airspace:** Public live AIS ingestion via Digitraffic (`meri.digitraffic.fi`) activated in `GeoIntService.Start()` and regional `adsb.lol` `/v2/point` civil fallback during OpenSky HTTP 429 cooldowns.
- **Updated Provider Catalog (Dec 2026):** Model specs, reasoning dialects (`DialectNone`, effort, adaptive, budget), and prompt-caching matrices updated across OpenAI (`gpt-6.2-*`), Anthropic Claude (`claude-fable-5-2`, `claude-haiku-5-5`), Google Gemini 4 (`argon`, `carbon`, `neon`, `hydrogen`), DeepSeek (`deepseek-v4-pro`), and Groq (`llama-3.3-70b-versatile`, `llama-3.1-8b-instant`).

### Fixed
- **Cesium 3D & WebView2 Rendering:** Replaced inline `blob:` Cesium task workers with same-origin `vendor/cesium/Workers/*.js`, added stale WebView2 GPU shader cache pruning, `alpha: true`/`antialias: false` whiteout guard, `gl.readPixels` watchdog, and automatic visible 2D fallback.
- **Globe Camera Target Centering:** Replaced camera-origin pitched `flyTo` calls with `Cesium.BoundingSphere` + `HeadingPitchRange` in `GeoCameraController` so countries and cities (`Germany`, `Oslo`) center accurately in the viewport.
- **Global Watch Hazards & Regional Risks:** Separated **News Feed** and **Natural Hazards** (5h live window) into independent collapsible panels; added balanced `/v1/geoint/entities` quota stratification, `400 km` satellite LOD floor, live entity counters, cross-provider risk fallback, and manual risk trigger (`#gw-risk-refresh-btn`).
- **Startup & Modularity:** Eliminated startup viewport freezes, improved headless app-ready performance (~43% faster), and split legacy files so active Go, JS, and CSS modules stay `< 500` lines.

### Security
- **VGT-025 Manifest TTL & Anti-Rollback:** Enforced expiration (`ExpiresAt`) and version/sequence anti-rollback checks on Ed25519 release manifests (`go-aethel/system/release_service.go`).
- **Sanitized Tests:** Removed machine-specific user path examples from unit tests (`go-aethel/agent/chat_agent_logic_test.go`).

## [1.0.0-beta.4.2] — Dual Runtime Detection & Server Login Gate
- Automatic Windows Wails desktop vs Linux headless `--server` detection.
- Argon2id + AES-256-GCM server authentication gate (`server_auth.seal`), `HttpOnly`/`SameSite=Strict` cookies, `X-Aethel-CSRF` token checks, CGO-free Linux server build support, and `install-server.sh`.

## [1.0.0-beta.4.1] — Custom Frameless Window & Cybernetic Titlebar
- Native Wails frameless glass window, drag regions (`--wails-draggable`), double-click toggle, and Go runtime window bindings.

## [1.0.0-beta.4] — VGT Coder, Sphere 2.0 & Offline Sherpa-ONNX
- Experimental `VGT Coder` (Coding Worker + Tool Orchestrator), AST diff review, `VOLLZUGRIFF`/`INTERAKTIV` permission modes, `Sphere 2.0` 6-desktop workspace, AI Track Changes, Research/Trip/Master Planners, Sherpa-ONNX offline TTS, and `ARCHITECTURE.md`.

## [1.0.0-beta.3] — SHADOW OSINT Command Mode
- Compartmented strategic mode, local 3D conflict globe, directed attacker-to-target conflict vectors with strict evidence IDs, 40–60 item intelligence batches, and natural-hazard isolation.

## [1.0.0-beta.2] — AI Orchestrator, Global Watch & Personal Core
- Orchestrator + Intent Router separation, token-budget optimization, Personal Core, Nexus Memory v2, Global Watch 3D globe, Sphere Workspace, Code Cartography.

## [1.0.0-beta.1] / [0.6.0-alpha] / [0.5.0-alpha]
- Go Cortex architecture, Wails migration, Windows DPAPI keystore, `AETHEL-SEAL-v1:` AES-256-GCM stores, Guard Kernel risk scoring, and SHA-256 hash-chained audit logs.
