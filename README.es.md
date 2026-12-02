<div align="center">

<img width="110" alt="VGT AETHEL Logo" src="aethel.webp" />

<p>
  <strong>🌐 Idioma:</strong>
  <a href="README.md">🇬🇧 English</a> ·
  <a href="README.de.md">🇩🇪 Deutsch</a> ·
  <a href="README.es.md">🇪🇸 Español</a> ·
  <a href="README.fr.md">🇫🇷 Français</a> ·
  <a href="README.ru.md">🇷🇺 Русский</a>
</p>

# VGT AETHEL — V5

### Estación de Inteligencia Estratégica Soberana
**Local-First · Zero-CDN · Agéntico · Endurecido**

[![License](https://img.shields.io/badge/License-AGPLv3-blue?style=for-the-badge)](https://www.gnu.org/licenses/agpl-3.0)
[![Generation](https://img.shields.io/badge/Generation-V5.0-D4AF37?style=for-the-badge)](#-novedades-en-v5-500-beta1)
[![Version](https://img.shields.io/badge/Version-5.0.0--beta.1-00f0ff?style=for-the-badge)](#versionado)
[![Status](https://img.shields.io/badge/Estado-BETA_(I%2BD_Experimental)-b8860b?style=for-the-badge)](#️-software-beta--id-experimental)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge&logo=go)](https://go.dev)
[![Framework](https://img.shields.io/badge/Wails-2.15.0-DF0000?style=for-the-badge)](https://wails.io)
[![Platform](https://img.shields.io/badge/Plataforma-Windows_10%2F11_x64_%7C_Linux_Server-0078D4?style=for-the-badge)](#compilación-e-inicio-rápido)
[![Languages](https://img.shields.io/badge/Idiomas-DE_%7C_EN_%7C_ES_%7C_FR_%7C_RU-6f42c1?style=for-the-badge)](README.es.md)

**SO DE IA SOBERANA LOCAL · VGT CODE IDE · ESCRITORIO SPHERE 2.0 · GLOBAL WATCH & GEOINT · SHADOW OSINT · CLIMA ESPACIAL · SHERPA-ONNX OFFLINE**

<br />

<img width="85%" alt="VGT AETHEL Neural Interface" src="https://github.com/user-attachments/assets/509b3a60-ea7f-44a8-8c11-bc61bbbcc188" />

</div>

---

> [!WARNING]
> **SOFTWARE BETA — I+D EXPERIMENTAL (`5.0.0-beta.1`)**
>
> VGT AETHEL V5 es software Beta en desarrollo activo por VisionGaiaTechnology (VGT). **No** es un producto certificado para entornos críticos de producción.
>
> - Los binarios compilados localmente en Windows **no están firmados** salvo que el operador aplique un certificado Authenticode propio; la distribución pública requiere firma de código y verificación en máquina virtual limpia.
> - Los skills de control local (`sys_exec_cmd`, `fs_write_file`, `gui_control`) se ejecutan con los privilegios de la cuenta del sistema tras la aprobación del Policy Engine; la política de aplicación **no** sustituye un sandbox del kernel del SO.
> - Úsalo bajo tu propia responsabilidad en sistemas de confianza; consulta [`SECURITY.md`](SECURITY.md) y [`README_DEPLOY.md`](README_DEPLOY.md).

---

## Índice

1. [¿Qué es VGT AETHEL V5?](#-qué-es-vgt-aethel-v5)
2. [Novedades en V5 (`5.0.0-beta.1`)](#-novedades-en-v5-500-beta1)
3. [Proveedores de IA e IA Local](#-proveedores-de-ia-e-ia-local)
4. [Arquitectura del Sistema](#-arquitectura-del-sistema)
5. [Global Watch, GEOINT y SHADOW OSINT](#-global-watch-geoint-y-shadow-osint)
6. [VGT Code, Plan-Mode y Sphere 2.0](#-vgt-code-plan-mode-y-sphere-20)
7. [Kernel de Seguridad y Gobernanza](#-kernel-de-seguridad-y-gobernanza)
8. [Clima Espacial y Voz Offline](#-clima-espacial-y-voz-offline)
9. [Versionado](#versionado)
10. [Compilación e Inicio Rápido](#compilación-e-inicio-rápido)
11. [Limitaciones Conocidas de la Beta](#-limitaciones-conocidas-de-la-beta)
12. [Historial de Versiones (V4.2 – V0.5)](#-historial-de-versiones-v42--v05)
13. [Licencia, Ecosistema y Apoyo](#-licencia-ecosistema-y-apoyo)

---

## 🔍 ¿Qué es VGT AETHEL V5?

AETHEL es una **estación de trabajo de IA soberana y local** escrita en Go (1.26) con shell de escritorio nativo en Windows (`Wails 2.15.0`) y servidor HTTP(S) headless para Linux (`--server`). Integra chat multi-modelo, agente de programación (`VGT Code`), escritorio virtual (`Sphere 2.0`), mapa 3D en tiempo real (`Global Watch` + `GEOINT`), inteligencia táctica (`SHADOW OSINT`), clima espacial, memoria cifrada (`Nexus Memory`), voz neuronal sin conexión (`Sherpa-ONNX`) y un motor de políticas de seguridad.

**Principios Fundamentales**

- **Local First:** Espacios de trabajo, almacenes cifrados, claves, recursos de Cesium y voces offline permanecen bajo control local.
- **Zero CDN:** Todos los scripts, estilos, mapas `TopoJSON`, fuentes y Cesium 1.122 están incrustados mediante `go:embed`.
- **Fallo Visible (Fail Closed):** Evaluaciones de riesgo ausentes o fuentes fuera de línea muestran estados explícitos en lugar de datos inventados.
- **Autoridad Humana:** Toda ejecución de herramientas pasa por el Guard Kernel (`guard.go`) y aprobaciones `INTERAKTIV` / `VOLLZUGRIFF`.

<img width="1920" height="1009" alt="VGT AETHEL" src="https://github.com/user-attachments/assets/a06c1a29-b807-44a4-a044-a6272958cf8c" />

---

## ✨ Novedades en V5 (`5.0.0-beta.1`)

| Área | Mejoras en V5 (`5.0.0-beta.1`) |
|---|---|
| **Corrección Cesium 3D & WebView2** | Sustitución de task-workers inline `blob:` por `vendor/cesium/Workers/*.js` same-origin (`local_worker_transport.js`, 0 bloqueos CSP en lugar de 13); limpieza automática de caché GPU en WebView2, watchdog de pantalla blanca (`gl.readPixels`), recuperación `webglcontextlost` y **fallback 2D** automático. |
| **Centrado Exacto de Cámara 3D** | Corregido el desplazamiento al norte al enfocar con inclinación: `GeoCameraController` utiliza `Cesium.BoundingSphere` + `HeadingPitchRange` para centrar países y ciudades (`Alemania`, `Oslo`) con precisión en la pantalla. |
| **Estabilización GEOINT (ADS-B / AIS / Sat)** | Respaldo regional en vivo vía `adsb.lol` `/v2/mil` y `/v2/point/{lat}/{lon}/250` durante límites 429 de OpenSky; ingesta AIS pública en vivo desde **Digitraffic Marine AIS** (`meri.digitraffic.fi`); cuotas balanceadas en `/v1/geoint/entities`; visibilidad orbital desde `400 km` y contadores en vivo. |
| **Global Watch y Riesgo Regional** | Separación de **Noticias** y **Peligros Naturales** (ventana de 5 h para sismos y volcanes) en paneles colapsables independientes; fallback multi-proveedor en riesgos regionales (`DeepSeek`, `OpenAI`, `Gemini`, `Claude`, `Groq`, `Ollama`) sin bloqueo de 15 min cuando el contexto está vacío y botón manual `↻ KI-BEWERTUNG JETZT PRÜFEN`. |
| **Selector de Modelo en SHADOW OSINT** | Selector persistente `#shadow-model-select` (`PUT/GET /v1/shadow/model`) dentro de `INTELLIGENCE REACTOR` y conmutación automática ante errores HTTP `401` cuando no hay modelo fijado. |
| **Localización en 5 Idiomas & Genesis** | Cobertura completa (**DE / EN / ES / FR / RU**), asistente interactivo `VGT GENESIS` con perfiles de uso y visibilidad configurable de vistas. |
| **Ergonomía UI & Marcas de Tiempo** | Barra lateral plegable en todas las vistas (`#vgt-sidebar-collapse-btn`), cabecera centrada, emblema `aethel.webp` en VGT Code y marcas de tiempo debajo de los mensajes del chat (`.msg-timestamp`). |
| **Catálogo Dic 2026 + IA Local + MCP** | Modelos y matrices actualizadas para OpenAI (`gpt-6.2-*`), Claude (`claude-fable-5-2`, `haiku-5-5`), Gemini 4, DeepSeek (`deepseek-v4-pro`), Groq (`llama-3.3-70b-versatile`, `llama-3.1-8b-instant`), además de **Ollama**, **`local-openai/`** (LM Studio/vLLM/`llama.cpp`) y cliente **MCP stdio JSON-RPC 2.0** (`CapMCPExec`). |
| **VGT-025 & Modularidad `<500` líneas** | Expiración y anti-rollback en manifiestos Ed25519; módulos Go/JS/CSS divididos por debajo de 500 líneas y arranque ~43 % más rápido. |

---

## 🤖 Proveedores de IA e IA Local

- **OpenAI:** `openai-native/gpt-6.2-astra`, `openai-native/gpt-6.2-sol`, `openai-native/gpt-6.1-terra`, `gpt-6-astra`, `gpt-6.1-sol`, `gpt-6-luna`.
- **Anthropic Claude:** `claude/claude-fable-5-2`, `claude/claude-fable-5-1`, `claude/claude-opus-5-5`, `claude/claude-sonnet-5-5`, `claude/claude-haiku-5-5`, `claude-haiku-4-5-20251001`.
- **Google Gemini:** `gemini/gemini-4-argon`, `gemini/gemini-4-carbon`, `gemini/gemini-4-neon`, `gemini/gemini-4-hydrogen`, `gemini/gemini-3.8-flash`.
- **DeepSeek:** `deepseek/deepseek-v4-pro`, `deepseek/deepseek-flash`.
- **Groq:** `llama-3.3-70b-versatile`, `llama-3.1-8b-instant`, `openai/gpt-oss-120b`, `openai/gpt-oss-20b`, `qwen/qwen3.8-27b`.
- **Local / MCP:** **Ollama** (`/api/show`), **`local-openai/`** (LM Studio, vLLM, `llama.cpp`) y servidores **MCP** locales protegidos por política (`CapMCPExec`).

---

## 🏛️ Arquitectura del Sistema

Consulta [`ARCHITECTURE.md`](ARCHITECTURE.md) y [`go-aethel/docs/STRUCTURE.md`](go-aethel/docs/STRUCTURE.md). Toda la lógica reside en paquetes Go modulares (`agent`, `coder`, `geoint`, `osint`, `security`, `provider`, `mcp`, `sphere`, `voice`, etc.) y el frontend se incrusta en el binario mediante `go:embed`.

<img width="1920" height="1009" alt="Arquitectura y Módulos" src="https://github.com/user-attachments/assets/89b8377b-7336-4ceb-9cd7-47ac44ba979f" />

---

## 🌍 Global Watch, GEOINT y SHADOW OSINT

<img width="2560" height="1351" alt="Global Watch y SHADOW" src="https://github.com/user-attachments/assets/8a217a5f-6792-499a-b37c-3c8727b52116" />

- Globo Cesium 1.122 local con fallback 2D, capas GEOINT (vuelos ADS-B/militares, satélites TLE, buques AIS Digitraffic, sismos USGS, incendios NASA FIRMS, volcanes, CCTV), aislamiento estricto de desastres naturales y modo estratégico **SHADOW OSINT** en negro/dorado con lotes de 40–60 elementos y exportación JSON/Markdown.

---

## 💻 VGT Code, Plan-Mode y Sphere 2.0

<img width="2560" height="1351" alt="VGT Code y Sphere 2.0" src="https://github.com/user-attachments/assets/454c0eb7-2878-4fab-ba0b-160b0671ca40" />

- **VGT Code** separa modelos de generación y orquestación con diffs AST/unificados y verificación obligatoria; **Plan-Mode** pausa cambios estructurales hasta la aprobación del operador; **Sphere 2.0** ofrece 6 escritorios virtuales con `Writer`, `Browser`, `Research Desk`, `Planner`, `Travel` y `Mail`.

---

## 🛡️ Kernel de Seguridad y Gobernanza

- Guard Kernel con puntuación de riesgo (`Safe` a `Forbidden`), almacenes sellados `AES-256-GCM`, Windows DPAPI (`config.key.dpapi`), registro de auditoría encadenado por SHA-256, validación SSRF unificada y acceso servidor protegido con `Argon2id` + `HttpOnly`/`X-Aethel-CSRF`.

---

## 🛰️ Clima Espacial y Voz Offline

- Integración en vivo con **NOAA SWPC**, **GFZ Potsdam**, **Kyoto Dst**, **IKI RAS (RU)** y **NCSW/CMA (CN)**; síntesis vocal local **Sherpa-ONNX** con verificación SHA-256 y respaldo **Windows SAPI5**.

---

## Versionado

- Generación: **VGT AETHEL V5** · Versión técnica: **`5.0.0-beta.1`** (`go-aethel/wails.json`) · Go `1.26` · Wails `2.15.0`.

---

## Compilación e Inicio Rápido

```powershell
cd go-aethel
.\scripts\test_all.ps1
.\scripts\build_preserve.ps1 -OutputName "AETHEL.exe"
.\build\bin\AETHEL.exe
```

Servidor Linux headless (`--server`):

```bash
chmod +x install-server.sh
./install-server.sh
```

Detalles adicionales en [`README_DEPLOY.md`](README_DEPLOY.md).

---

## ⚠️ Limitaciones Conocidas de la Beta

- Binarios Windows locales sin firma digital sin certificado Authenticode propio.
- Los comandos aprobados se ejecutan con permisos del usuario del sistema (sin sandbox de kernel del SO).
- La cobertura AIS pública por defecto procede de Digitraffic (norte de Europa / Báltico) salvo ingesta adicional vía `/v1/geoint`.

---

## 📜 Historial de Versiones (V4.2 – V0.5)

Consulta [`README.md`](README.md#-archived-release-history-v42--v05) para el archivo detallado desde `v0.5.0-alpha` hasta `1.0.0-beta.4.2`.

---

## 🔗 Licencia, Ecosistema y Apoyo

- **Licencia:** **AGPLv3** ([`LICENSE`](LICENSE)) · © 2026 VisionGaiaTechnology (Colonia, Alemania) · [visiongaiatechnology.de](https://visiongaiatechnology.de)
- **Seguridad:** Consulta [`SECURITY.md`](SECURITY.md).
- **Apoyo:** [PayPal](https://paypal.me/dergoldenelotus) · BTC `bc1q3ue5gq822tddmkdrek79adlkm36fatat3lz0dm` · ETH/USDT `0xD37DEfb09e07bD775EaaE9ccDaFE3a5b2348Fe85`
