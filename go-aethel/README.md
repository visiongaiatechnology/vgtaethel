# go-aethel — Aethel V5 Runtime

Dies ist das **autoritative Produkt-Runtime** von VGT Aethel (Go + Wails v2 + lokalem Cesium).
Die vollständige Produktdokumentation, der große V5-Changelog, Architektur, Sicherheit und
Bekannte Grenzen stehen im Root-Dokument: **[../README.md](../README.md)**.

## Quick Start (Windows)

```powershell
cd go-aethel

# Reproduzierbares Gate (setzt GOCACHE/GOTMPDIR und DLL-PATH)
.\scripts\test_all.ps1

# Release-Binary bauen
.\scripts\build_preserve.ps1 -OutputName "AETHEL.exe"

# Starten (Root-Binary ist byte-identisch zum Build)
..\AETHEL.exe
```

## Version & Status

| Feld | Wert |
|---|---|
| Generation | Aethel V5 |
| Technische Version | 1.0.0-beta.4.2 |
| Status | Beta, Release **NO-GO/BLOCKED** (Signatur, OS-Egress/Sandbox, Live-Provider) |
| Go | 1.26.11 |
| Wails | 2.15.0 |
| Cache-Buster | `?v=455` |

## Wichtige Hinweise

- `AETHEL.exe` im Root ist der aktuell ausgelieferte Startpfad; eine alte Root-Binary kann alte
  Symptome zeigen. Nach jedem Build `scripts\build_preserve.ps1` verwenden.
- Drei DLLs müssen neben der EXE liegen: `onnxruntime.dll`, `sherpa-onnx-c-api.dll`,
  `sherpa-onnx-cxx-api.dll`.
- `go test ./...` ohne DLL-PATH scheitert für `voice` (`0xc0000135`); `scripts/test_all.ps1`
  setzt den korrekten Pfad.
- Kein CDN: Cesium, Assets, Fonts und Worker werden lokal ausgeliefert.

## Layout

Details: **[docs/STRUCTURE.md](docs/STRUCTURE.md)**.
Pakete: `agent`, `coder`, `handlers`, `intelligence`, `osint`, `geoint`, `security`, `skills`,
`sphere`, `mailbox`, `memory`, `personal`, `provider`, `system`, `voice` — verdrahtet über
`app.go`/`InitState`.
