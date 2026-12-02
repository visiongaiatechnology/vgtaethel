# VGT AETHEL — Release Signing (Status: BLOCKED)

Stand: 2026-11-30. Dieses Dokument beschreibt, was für eine signierte Windows-Auslieferung
fehlt, wie sie geprüft wird und was **nicht** behauptet werden darf.

## Aktueller Status

- `build/bin/AETHEL.exe` ist **unsigniert**: `Get-AuthenticodeSignature` → `NotSigned`.
- `release_manifest.json` setzt `signed: false` und nennt den Grund.
- `scripts/verify_release.ps1` prüft Integrität + Provenienz; ohne `-RequireSigned` endet es
  mit `WARN` für die Signatur, mit `-RequireSigned` mit `FAIL`.
- **Blockiert, weil kein Code-Signing-Zertifikat im Projekt/auf der Maschine vorliegt.** Ein
  selbst erzeugtes Zertifikat wäre keine Release-Signatur und wird bewusst nicht verwendet.

## Was für eine Signatur nötig ist

1. **Zertifikat:** OV/EV Code-Signing-Zertifikat für VisionGaiaTechnology (oder ein
   organisationsgebundenes Zertifikat), im Windows-Zertifikatsspeicher oder als PFX mit
   sicherem Passwort außerhalb des Repos.
2. **Signatur-Tool:** `signtool.exe` (Windows SDK) mit SHA-256 und RFC-3161-Timestamp
   (z. B. eines öffentlichen Timestamp-Servers).
3. **Freigabe:** Der Operator entscheidet, welches Zertifikat/welcher Timestamp verwendet wird;
   kein Zertifikat und kein Passwort werden im Repository abgelegt.

## Signieren (nur wenn Zertifikat vorhanden)

```powershell
# Beispiel — Pfad/Thumbprint/Zeitstempel sind vom Operator zu setzen.
signtool sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 `
  /sha1 <ZERTIFIKAT-THUMBPRINT> `
  go-aethel\build\bin\AETHEL.exe
signtool verify /pa /v go-aethel\build\bin\AETHEL.exe
```

Danach muss das Manifest ehrlich aktualisiert werden: `signed: true` erst setzen, wenn
`signtool verify` erfolgreich war. `scripts/verify_release.ps1 -RequireSigned` ist das Gate.

## Was bereits verifiziert ist (ohne Signatur)

- SHA-256/Größe der Binärdatei + drei Runtime-DLLs (`SHA256SUMS.txt`, `release_manifest.json`).
- Provenienz: Manifest-Commit == `git HEAD`, Working Tree clean (siehe Checkpoint 040).
- SBOM-Basis: `build/release/go_modules.txt` (`go list -m all`), Go 1.26.11.
- Cache-Buster-Marker im Artefakt.
- `govulncheck` = 0 bekannte aufgerufene Schwachstellen (Stand des Builds).

## Was eine Signatur nicht ersetzt

- Keine Aussage über Laufzeitverhalten, Provider-/Netzwerkbedingungen oder Security-Audit-
  Findings (VGT-100 R2 bleibt Release-Gate **BLOCKED** unabhängig von der Signatur).
- Reproduzierbarkeit ist dokumentiert, aber nicht byte-identisch über Builds bewiesen.
