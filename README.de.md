<div align="center">

<img width="110" alt="VGT AETHEL Logo" src="aethel.webp" />

<p>
  <strong>🌐 Sprache:</strong>
  <a href="README.md">🇬🇧 English</a> ·
  <a href="README.de.md">🇩🇪 Deutsch</a> ·
  <a href="README.es.md">🇪🇸 Español</a> ·
  <a href="README.fr.md">🇫🇷 Français</a> ·
  <a href="README.ru.md">🇷🇺 Русский</a>
</p>

# VGT AETHEL — V5

### Souveräne Strategische Intelligence-Workstation
**Local-First · Zero-CDN · Agentisch · Gehärtet**

[![License](https://img.shields.io/badge/License-AGPLv3-blue?style=for-the-badge)](https://www.gnu.org/licenses/agpl-3.0)
[![Generation](https://img.shields.io/badge/Generation-V5.0-D4AF37?style=for-the-badge)](#-neu-in-v5-500-beta1)
[![Version](https://img.shields.io/badge/Version-5.0.0--beta.1-00f0ff?style=for-the-badge)](#versionierung)
[![Status](https://img.shields.io/badge/Status-BETA_(Experimentelle_R%26D)-b8860b?style=for-the-badge)](#️-beta-software--experimentelle-forschung)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge&logo=go)](https://go.dev)
[![Framework](https://img.shields.io/badge/Wails-2.15.0-DF0000?style=for-the-badge)](https://wails.io)
[![Platform](https://img.shields.io/badge/Plattform-Windows_10%2F11_x64_%7C_Linux_Server-0078D4?style=for-the-badge)](#build--schnellstart)
[![Languages](https://img.shields.io/badge/UI--Sprachen-DE_%7C_EN_%7C_ES_%7C_FR_%7C_RU-6f42c1?style=for-the-badge)](README.de.md)

**LOKALES SOUVERÄNES KI-OS · VGT CODE IDE · SPHERE 2.0 DESKTOP · GLOBAL WATCH & GEOINT · SHADOW OSINT · WELTRAUMWETTER · OFFLINE SHERPA-ONNX**

<br />

<img width="85%" alt="VGT AETHEL Neural Interface" src="https://github.com/user-attachments/assets/509b3a60-ea7f-44a8-8c11-bc61bbbcc188" />

</div>

---

> [!WARNING]
> **BETA-SOFTWARE — EXPERIMENTELLE FORSCHUNG & ENTWICKLUNG (`5.0.0-beta.1`)**
>
> VGT AETHEL V5 ist aktive Beta-Software von VisionGaiaTechnology (VGT) und **kein** zertifiziertes oder produktionsfreigegebenes Endprodukt.
>
> - Lokal gebaute Windows-Binaries sind **unsigniert**, sofern kein eigenes Authenticode-Zertifikat verwendet wird; eine öffentliche Binary-Distribution erfordert Signatur und Clean-VM-Prüfung.
> - Host-Control-Skills (`sys_exec_cmd`, `fs_write_file`, `gui_control`) laufen nach Freigabe durch die Policy-Engine unter dem Windows-Konto des Operators – Anwendungspolicy ersetzt **keine** Betriebssystem-Sandbox.
> - Einsatz nur auf vertrauenswürdigen Systemen auf eigenes Risiko; Details siehe [`SECURITY.md`](SECURITY.md) und [`README_DEPLOY.md`](README_DEPLOY.md).

---

## Inhaltsverzeichnis

1. [Was ist VGT AETHEL V5?](#-was-ist-vgt-aethel-v5)
2. [Neu in V5 (`5.0.0-beta.1`)](#-neu-in-v5-500-beta1)
3. [Unterstützte KI-Anbieter & Lokale KI](#-unterstützte-ki-anbieter--lokale-ki)
4. [Systemarchitektur](#-systemarchitektur)
5. [Global Watch, GEOINT & SHADOW OSINT](#-global-watch-geoint--shadow-osint)
6. [VGT Code, Plan-Mode & Sphere 2.0](#-vgt-code-plan-mode--sphere-20)
7. [Sicherheitskernel & Governance](#-sicherheitskernel--governance)
8. [Weltraumwetter & Offline-Sprache](#-weltraumwetter--offline-sprache)
9. [Versionierung](#versionierung)
10. [Build & Schnellstart](#build--schnellstart)
11. [Bekannte Beta-Grenzen](#-bekannte-beta-grenzen)
12. [Historisches Changelog (V4.2 – V0.5)](#-historisches-changelog-v42--v05)
13. [Lizenz, Ökosystem & Support](#-lizenz-ökosystem--support)

---

## 🔍 Was ist VGT AETHEL V5?

AETHEL ist eine **lokale, souveräne KI-Workstation** in Go (1.26) mit nativer Windows-Desktop-Shell (`Wails 2.15.0`) sowie einem gehärteten Headless-HTTP(S)-Server-Modus für Linux (`--server`). Das System bündelt Multi-Model-Chat, einen autonomen Coding-Agenten (`VGT Code`), den Multi-Desktop-Workspace (`Sphere 2.0`), 3D-Lagebilder (`Global Watch` + `GEOINT`), strategische OSINT-Analyse (`SHADOW OSINT`), Weltraumwetter, verschlüsselten Speicher (`Nexus Memory`), lokale neuronale Sprachausgabe (`Sherpa-ONNX`) und einen Policy-Kernel in einer lokalen Umgebung.

**Grundprinzipien**

- **Local First:** Arbeitsbereiche, verschlüsselte Stores, API-Keys, Cesium-Assets und Offline-Sprachmodelle verbleiben lokal beim Operator.
- **Zero CDN:** Sämtliche Skripte, Stylesheets, Icons, Ländergrenzen (`TopoJSON`), Schriften und Cesium-1.122-Dateien sind per `go:embed` eingebettet.
- **Fail Closed, Never Silent:** Fehlende KI-Risikobewertungen, inaktive Feeds oder Audit-Fehler werden sichtbar gemeldet statt durch erfundene Ersatzwerte kaschiert.
- **Menschliche Hoheit:** Jeder Tool-Aufruf wird durch den Guard Kernel (`guard.go`) risikobewertet und über `INTERAKTIV` / `VOLLZUGRIFF` sowie Plan-Mode abgesichert.

<img width="1920" height="1009" alt="VGT AETHEL Übersicht" src="https://github.com/user-attachments/assets/a06c1a29-b807-44a4-a044-a6272958cf8c" />

---

## ✨ Neu in V5 (`5.0.0-beta.1`)

Gegenüber der V4-Generation (`1.0.0-beta.4.x`) bringt **Aethel V5** tiefgreifende Verbesserungen bei 3D-Rendering, GEOINT-Datenquellen, Multi-Provider-KI-Steuerung, UI/UX und Code-Sicherheit:

| Bereich | Neuerungen in V5 (`5.0.0-beta.1`) |
|---|---|
| **Cesium 3D & WebView2-Fix** | Inline-`blob:`-Task-Worker durch Same-Origin `vendor/cesium/Workers/*.js` ersetzt (`local_worker_transport.js`, 0 CSP-Verstöße statt 13). WebView2-GPU-Shader-Cache-Hygiene (`pruneStaleWebView2GPUCache`), `alpha: true` / `antialias: false` gegen DXGI-Whiteout, 3-Frame-`gl.readPixels`-Watchdog, `webglcontextlost`-Recovery und automatischer **2D-Karten-Fallback**. |
| **Präzise Globus-Kamerazentrierung** | Nordversatz bei geneigtem `flyTo` behoben: `GeoCameraController` zentriert Länder, Städte und Konfliktpunkte über `Cesium.BoundingSphere` + `HeadingPitchRange` pixelgenau in der Viewport-Mitte (z. B. `Deutschland` und `Oslo`). |
| **GEOINT-Feeds stabilisiert** | Live-Fallback über `adsb.lol` `/v2/mil` + dynamisches `/v2/point/{lat}/{lon}/250` um das Kamerazentrum bei OpenSky-429-Cooldown; öffentlicher Live-AIS-Feed (`meri.digitraffic.fi` in `GeoIntService.Start()`); proportionale Typ-Quoten unter `/v1/geoint/entities` (kein Verdrängen von Satelliten/Schiffen durch Flugzeuge); Satelliten ab `400 km` Höhe sichtbar und Live-Zähler links. |
| **Global Watch UI & Risiko-Resilienz** | **Nachrichtenfeed** und **Naturereignisse** (5h-Live-Fenster für Erdbeben/Vulkane) in zwei einklappbare Glass-Boxen getrennt; angedocktes Lokale-Kontakte-HUD; Multi-Provider-Fallback (`DeepSeek`, `OpenAI`, `Gemini`, `Claude`, `Groq`, `Ollama`) ohne 15-Min-Sperre bei leerem Kontext sowie Button `↻ KI-BEWERTUNG JETZT PRÜFEN`. |
| **SHADOW OSINT Modellwahl & Auth-Fallback** | Eigene persistierte KI-Modellauswahl (`#shadow-model-select`, `PUT/GET /v1/shadow/model`) im `INTELLIGENCE REACTOR`; automatischer Anbieterwechsel bei HTTP-`401`/ungültigem API-Key, solange kein festes Modell angepinnt ist. |
| **5-Sprachen-Vollabdeckung & Genesis Onboarding** | Komplette UI-Lokalisierung (**DE / EN / ES / FR / RU**), interaktiver `VGT GENESIS` V5-Einrichtungsassistent mit Einsatzprofilen (`Allround`, `Coding`, `OSINT`, `Personal`, `Minimal`, `Custom`) und ein-/ausblendbaren Navigationspunkten. |
| **Workspace-Ergonomie & Chat-Timecodes** | Global einklappbare linke Menüleiste (`#vgt-sidebar-collapse-btn`, persistiert in `localStorage`), zentrierter Header, `aethel.webp`-Logo im VGT-Code-Kopf und Zeitstempel unter User-/Assistant-Sprechblasen (`.msg-timestamp`). |
| **Dezember-2026-Modellkatalog & MCP** | Aktuelle Modelle & Reasoning-/Cache-Matrizen für OpenAI, Claude, Gemini, Groq und DeepSeek; Ollama `/api/show`-Probing & OpenAI-kompatibler lokaler Provider (`local-openai/` für LM Studio/vLLM/`llama.cpp`); Policy-gegateter **MCP-Stdio-Client** (`CapMCPExec`). |
| **VGT-025 & `<500`-Zeilen-Modularisierung** | Ed25519-Manifeste mit Ablaufzeit (`ExpiresAt`) und Anti-Rollback; alle aktiven Go-, JS- und CSS-Dateien `< 500` Zeilen; ~43 % schnellerer Start im Headless-Benchmark. |

<img width="1920" height="1009" alt="VGT AETHEL Workspace" src="https://github.com/user-attachments/assets/e0ca45ac-7157-4317-bb4c-f28b490bbc59" />

---

## 🤖 Unterstützte KI-Anbieter & Lokale KI

Die zentrale Registry (`go-aethel/provider/`) prüft Kontextlimits, Reasoning-Dialekte und Cache-Preise je Modell und zeigt nur konfigurierte Anbieter sowie erreichbare lokale Modelle an:

| Anbieter | Hinterlegte Modelle (`5.0.0-beta.1`) | Besonderheiten |
|---|---|---|
| **OpenAI** | `openai-native/gpt-6.2-astra`, `openai-native/gpt-6.2-sol`, `openai-native/gpt-6.1-terra`, `gpt-6-astra`, `gpt-6.1-sol`, `gpt-6-luna` | Tools, Vision, Reasoning-Effort & Prompt-Caching |
| **Anthropic Claude** | `claude/claude-fable-5-2`, `claude/claude-fable-5-1`, `claude/claude-opus-5-5`, `claude/claude-sonnet-5-5`, `claude/claude-haiku-5-5`, `claude-haiku-4-5-20251001` | Adaptive/Between-Tools/Budget-Thinking & Cache-Breakpoints |
| **Google Gemini** | `gemini/gemini-4-argon`, `gemini/gemini-4-carbon`, `gemini/gemini-4-neon`, `gemini/gemini-4-hydrogen`, `gemini/gemini-3.8-flash` | Thinking-Level & automatisches/explizites Context-Caching |
| **DeepSeek** | `deepseek/deepseek-v4-pro`, `deepseek/deepseek-flash` | DeepSeek-Effort-Mapping & Prefix-Caching |
| **Groq** | `llama-3.3-70b-versatile`, `llama-3.1-8b-instant`, `openai/gpt-oss-120b`, `openai/gpt-oss-20b`, `qwen/qwen3.8-27b` | Schnelle Inferenz (mit sauberer `DialectNone`-Normalisierung) |
| **Lokal / Souverän** | **Ollama** (`/api/show`) & **`local-openai/`** (LM Studio, vLLM, `llama.cpp`) | Frei konfigurierbare lokale URL, optionaler Schlüssel, kein Cloud-Zwang |
| **MCP-Server** | Policy-gegateter Stdio-JSON-RPC-2.0-Client (`go-aethel/mcp/`) | Erfordert `security.CapMCPExec` (`RiskHigh`), Schema-Prüfung & Freigabe |

---

## 🏛️ Systemarchitektur

```text
┌────────────────────────────────────────────────────────────────────────────────────────┐
│                    OPERATOR-UI (WAILS-DESKTOP / HEADLESS-SERVER)                       │
│            Modulares ES6-Frontend (Zero-CDN, go:embed, DE / EN / ES / FR / RU)         │
│   Chat · VGT Code IDE · Sphere 2.0 · Global Watch · SHADOW OSINT · Space · Run Center  │
├────────────────────────────────────────────────────────────────────────────────────────┤
│                      HTTP / REST API v1 (Auth, CSRF & CSP-geschützt)                   │
├────────────────────────────────────────────────────────────────────────────────────────┤
│                              GO CORTEX (26+ Module)                                    │
│  agent/       coder/       provider/      security/      skills/      mcp/             │
│  geoint/      osint/       intelligence/  handlers/      sphere/      voice/           │
│  memory/      personal/    mailbox/       system/        webfetch/                     │
├────────────────────────────────────────────────────────────────────────────────────────┤
│             VERSCHLÜSSELTER LOKALER WORKSPACE (./vgt_workspace — lokal only)           │
│         AES-256-GCM Sealed Stores · Windows DPAPI Keystore · Hash-Audit-Kette          │
└────────────────────────────────────────────────────────────────────────────────────────┘
```

Details zu den Subsystemen finden sich in [`ARCHITECTURE.md`](ARCHITECTURE.md) *(historische V4/V5-Systemkartografie)* sowie [`go-aethel/docs/STRUCTURE.md`](go-aethel/docs/STRUCTURE.md).

<img width="1920" height="1009" alt="Architektur & Module" src="https://github.com/user-attachments/assets/89b8377b-7336-4ceb-9cd7-47ac44ba979f" />

---

## 🌍 Global Watch, GEOINT & SHADOW OSINT

<img width="2560" height="1351" alt="Global Watch & SHADOW OSINT" src="https://github.com/user-attachments/assets/8a217a5f-6792-499a-b37c-3c8727b52116" />

- **Lokaler Cesium-3D-Globus + 2D-Fallback:** Same-Origin Cesium 1.122 ohne CDN/CesiumION mit automatischer Umschaltung auf eine 2D-Projektion bei WebGL2-/GPU-Problemen.
- **Multi-Sensor-GEOINT (`go-aethel/geoint/`):** Flugzeuge (`OpenSky` + `adsb.lol` `/v2/mil` & `/v2/point`), Satelliten (`CelesTrak`-TLE + Kepler-Propagation), Schiffe (`Digitraffic` AIS + Live-Ingest), Erdbeben (`USGS`), Brände (`NASA FIRMS`), Vulkane und CCTV.
- **Evidenzpflicht statt Fake-Werte:** Naturereignisse bleiben vom KI-Risikokontext isoliert; fehlende KI-Bewertungen liefern `KEINE DATEN` statt algorithmischer Ersatzfarben.
- **SHADOW OSINT Command Mode:** Abgeschotteter Schwarz/Gold-Kommandomodus mit 40–60-Objekt-Batches, gerichteten Konfliktvektoren, Modell-Selektor (`#shadow-model-select`), Tagesdossiers und JSON/Markdown-Export.

<img width="1920" height="1009" alt="SHADOW Command View" src="https://github.com/user-attachments/assets/3b8d0cfe-7309-460c-a8f9-3c6dbace73c6" />

---

## 💻 VGT Code, Plan-Mode & Sphere 2.0

<img width="2560" height="1351" alt="VGT Code & Sphere" src="https://github.com/user-attachments/assets/454c0eb7-2878-4fab-ba0b-160b0671ca40" />

- **VGT Code (`go-aethel/coder/`):** Autonomer Coding-Workspace mit getrenntem Worker- und Orchestrator-Modell, begrenztem Projektkontext (inkl. Secret-Redaktion), Unified/Split-Diff, gehärtetem Git-Preamble und Verifikationsgate vor Abschluss.
- **Plan-Mode:** Strukturelle Änderungen durchlaufen `plan_propose` → `waiting_plan` (Pause ohne stille Schreibzugriffe) → automatische Fortsetzung nach expliziter Freigabe.
- **Sphere 2.0 Desktop OS:** 6 virtuelle Desktops, `Writer` (mit Word-Seitenlayout & AI Track Changes), `Browser`, `Research Desk`, `Trip Planner`, `Master Planner`, `Mail`, Attachment-GC und Relations-Graph.

---

## 🛡️ Sicherheitskernel & Governance

<img width="1920" height="1009" alt="Security Kernel" src="https://github.com/user-attachments/assets/205df63b-2f8a-4ceb-9cd7-47ac44ba979f" />

- **Guard Kernel:** Risikobewertung jedes Tool-Aufrufs (`Safe` bis `Forbidden`), einmalige argumentgebundene Freigaben und umschaltbare Berechtigungsmodi (`INTERAKTIV` / `VOLLZUGRIFF`).
- **Kryptografie & Audit:** AES-256-GCM (`AETHEL-SEAL-v1:`), Windows DPAPI Keystore (`config.key.dpapi`), SHA-256-Hash-Audit-Kette (`ValidateChain()`).
- **SSRF-Grenze & Server-Auth:** Einheitliche `ValidatePublicHTTPSURL`-Prüfung; im `--server`-Modus schützen `Argon2id`, `HttpOnly`/`SameSite=Strict`-Cookies und `X-Aethel-CSRF` alle API-Endpunkte.

---

## 🛰️ Weltraumwetter & Offline-Sprache

- **Weltraumwetter:** Live-Adapter für **NOAA SWPC**, **GFZ Potsdam**, **Kyoto Dst**, **IKI RAS (RU)** und **NCSW/CMA (CN)** mit ehrlicher Quellen-Statusanzeige.
- **Offline-Sprache:** CGo **Sherpa-ONNX** (inkl. SHA-256-Modellprüfung) und lokaler **Windows-SAPI5**-Fallback plus **Groq Whisper** / SAPI-STT.

<img width="1920" height="1009" alt="Space & Telemetry" src="https://github.com/user-attachments/assets/205df63b-2f8a-428f-bcb3-56fae9316e22" />

---

## Versionierung

| Feld | Wert |
|---|---|
| Produktgeneration | **VGT AETHEL V5** |
| Technische Version | **`5.0.0-beta.1`** (`go-aethel/wails.json`) |
| Desktop-Plattform | Windows 10/11 x64 (`Wails 2.15.0` + Edge WebView2) |
| Server-Plattform | Linux (`x86_64` / `arm64`, `CGO_ENABLED=0`) & Windows `--server` |
| Go-Toolchain | Go `1.26` |
| Native DLLs | `onnxruntime.dll`, `sherpa-onnx-c-api.dll`, `sherpa-onnx-cxx-api.dll` |
| Release-Status | **Experimentelle Beta** (Source-Builds verifiziert; öffentliche Binaries erst mit Authenticode-Signatur) |

---

## Build & Schnellstart

### Option A: Windows 10/11 Desktop (Wails)

```powershell
# 1. In das Go-Modul wechseln
cd go-aethel

# 2. Test-Gate ausführen (setzt DLL-PATH und Caches sauber)
.\scripts\test_all.ps1

# 3. Release-Binary bauen (schützt bestehendes ./vgt_workspace)
.\scripts\build_preserve.ps1 -OutputName "AETHEL.exe"

# 4. Starten
.\build\bin\AETHEL.exe
```

### Option B: Linux Headless Server (`--server`)

```bash
chmod +x install-server.sh
./install-server.sh
```

Weitere Details zu Release-Manifest, Checksums und Signierung stehen in [`README_DEPLOY.md`](README_DEPLOY.md).

---

## ⚠️ Bekannte Beta-Grenzen

- **Unsigniertes Binary:** Ohne hinterlegtes OV/EV-Code-Signing-Zertifikat bricht der Signier-Schritt ab; lokale Builds sind unsigniert.
- **Keine OS-Sandbox:** Freigegebene Shell-/Dateisystem-Aktionen laufen mit den Rechten des angemeldeten Windows-Benutzers.
- **Externe Feeds:** Öffentliche Live-AIS-Daten über Digitraffic decken vorrangig den nordeuropäischen / Ostsee-Raum ab; globale Schiffsabdeckung erfordert einen zusätzlichen AIS-Feed.
- **Einzelbenutzer-System:** Kein Multi-Tenant-Betrieb und kein automatisches Self-Update.

---

## 📜 Historisches Changelog (V4.2 – V0.5)

- **`1.0.0-beta.4.2`:** Automatische Desktop-/Linux-Server-Erkennung, Argon2id-Login-Gate, CSRF-Schutz, `install-server.sh`.
- **`1.0.0-beta.4.1`:** Rahmenloses Wails-Fenster mit eigener Glas-Titelleiste und Drag-Regionen.
- **`1.0.0-beta.4`:** `VGT Coder` (Worker + Orchestrator, AST-Diffs, `VOLLZUGRIFF`/`INTERAKTIV`), `Sphere 2.0`, Offline-Sherpa-ONNX, `ARCHITECTURE.md`.
- **`1.0.0-beta.3`:** `SHADOW OSINT`, Konfliktvektoren mit Evidenz-IDs, 40–60-Item-Batches.
- **`1.0.0-beta.2`:** AI Orchestrator, Intent Router, Personal Core, Nexus Memory v2, Global Watch, Sphere Workspace, Code Cartography.
- **`v1.0.0-beta.1` / `v0.6.0-alpha` / `v0.5.0-alpha`:** Go-Cortex-Basis, DPAPI-Keystore, `AETHEL-SEAL-v1:`, Guard Kernel, SHA-256-Audit-Kette.

---

## 🔗 Lizenz, Ökosystem & Support

- **Lizenz:** **AGPLv3** — siehe [`LICENSE`](LICENSE). © 2026 VisionGaiaTechnology (Köln, Deutschland).
- **Sicherheitshinweise:** Vertrauliche Meldung gemäß [`SECURITY.md`](SECURITY.md) (keine Secrets oder Logs in öffentlichen Issues posten).
- **VGT-Ökosystem:** [VGT Website](https://visiongaiatechnology.de) · [VGT WP-Desk](https://github.com/visiongaiatechnology/vgtdesk) · [VGT Sentinel](https://github.com/visiongaiatechnology/sentinelcom) · [GaiaCom](https://github.com/visiongaiatechnology/GaiaCom)
- **Unterstützung:** [PayPal](https://paypal.me/dergoldenelotus) · BTC `bc1q3ue5gq822tddmkdrek79adlkm36fatat3lz0dm` · ETH/USDT `0xD37DEfb09e07bD775EaaE9ccDaFE3a5b2348Fe85`
