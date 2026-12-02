<div align="center">

<img width="110" alt="VGT AETHEL Logo" src="aethel.webp" />

<p>
  <strong>🌐 Язык:</strong>
  <a href="README.md">🇬🇧 English</a> ·
  <a href="README.de.md">🇩🇪 Deutsch</a> ·
  <a href="README.es.md">🇪🇸 Español</a> ·
  <a href="README.fr.md">🇫🇷 Français</a> ·
  <a href="README.ru.md">🇷🇺 Русский</a>
</p>

# VGT AETHEL — V5

### Суверенная стратегическая рабочая станция анализа и ИИ
**Local-First · Zero-CDN · Агентная архитектура · Усиленная безопасность**

[![License](https://img.shields.io/badge/License-AGPLv3-blue?style=for-the-badge)](https://www.gnu.org/licenses/agpl-3.0)
[![Generation](https://img.shields.io/badge/Generation-V5.0-D4AF37?style=for-the-badge)](#-что-нового-в-v5-500-beta1)
[![Version](https://img.shields.io/badge/Version-5.0.0--beta.1-00f0ff?style=for-the-badge)](#версионирование)
[![Status](https://img.shields.io/badge/Статус-BETA_(Экспериментальный_R%26D)-b8860b?style=for-the-badge)](#️-бета-версия--экспериментальный-rd)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge&logo=go)](https://go.dev)
[![Framework](https://img.shields.io/badge/Wails-2.15.0-DF0000?style=for-the-badge)](https://wails.io)
[![Platform](https://img.shields.io/badge/Платформа-Windows_10%2F11_x64_%7C_Linux_Server-0078D4?style=for-the-badge)](#сборка-и-быстрый-старт)
[![Languages](https://img.shields.io/badge/Языки_UI-DE_%7C_EN_%7C_ES_%7C_FR_%7C_RU-6f42c1?style=for-the-badge)](README.ru.md)

**ЛОКАЛЬНАЯ СУВЕРЕННАЯ ИИ-ОС · VGT CODE IDE · РАБОЧИЙ СТОЛ SPHERE 2.0 · GLOBAL WATCH И GEOINT · SHADOW OSINT · КОСМИЧЕСКАЯ ПОГОДА · ОФФЛАЙН SHERPA-ONNX**

<br />

<img width="85%" alt="VGT AETHEL Neural Interface" src="https://github.com/user-attachments/assets/509b3a60-ea7f-44a8-8c11-bc61bbbcc188" />

</div>

---

> [!WARNING]
> **БЕТА-ВЕРСИЯ — ЭКСПЕРИМЕНТАЛЬНЫЕ ИССЛЕДОВАНИЯ И РАЗРАБОТКА (`5.0.0-beta.1`)**
>
> VGT AETHEL V5 находится в активной стадии Beta-разработки VisionGaiaTechnology (VGT) и **не** является сертифицированным продуктом для критических промышленных сред.
>
> - Локально собранные исполняемые файлы Windows **не подписаны** при отсутствии сертификата Authenticode у оператора; публичное распространение бинарных сборок требует подписи кода и проверки на чистой ВМ.
> - Системные навыки (`sys_exec_cmd`, `fs_write_file`, `gui_control`) выполняются от имени учётной записи ОС после подтверждения политикой — программная политика **не** заменяет изоляцию ядра ОС.
> - Используйте на свой риск только на доверенных узлах; подробности см. в [`SECURITY.md`](SECURITY.md) и [`README_DEPLOY.md`](README_DEPLOY.md).

---

## Содержание

1. [Что такое VGT AETHEL V5?](#-что-такое-vgt-aethel-v5)
2. [Что нового в V5 (`5.0.0-beta.1`)](#-что-нового-в-v5-500-beta1)
3. [Поддерживаемые провайдеры и локальный ИИ](#-поддерживаемые-провайдеры-и-локальный-ии)
4. [Архитектура системы](#-архитектура-системы)
5. [Global Watch, GEOINT и SHADOW OSINT](#-global-watch-geoint-и-shadow-osint)
6. [VGT Code, Plan-Mode и Sphere 2.0](#-vgt-code-plan-mode-и-sphere-20)
7. [Ядро безопасности и контроль](#-ядро-безопасности-и-контроль)
8. [Космическая погода и оффлайн-голос](#-космическая-погода-и-оффлайн-голос)
9. [Версионирование](#версионирование)
10. [Сборка и быстрый старт](#сборка-и-быстрый-старт)
11. [Известные ограничения Beta](#-известные-ограничения-beta)
12. [История версий (V4.2 – V0.5)](#-история-версий-v42--v05)
13. [Лицензия, экосистема и поддержка](#-лицензия-экосистема-и-поддержка)

---

## 🔍 Что такое VGT AETHEL V5?

AETHEL — это **локальная суверенная рабочая станция ИИ** на Go (1.26) с нативным Windows-интерфейсом (`Wails 2.15.0`) и headless-сервером HTTP(S) для Linux (`--server`). Система объединяет мультимодельный чат, автономного агента разработки (`VGT Code`), мультиоконную среду (`Sphere 2.0`), 3D-мониторинг обстановки (`Global Watch` + `GEOINT`), изолированный стратегический модуль (`SHADOW OSINT`), мониторинг космической погоды, шифрованную память (`Nexus Memory`), локальный нейронный голос (`Sherpa-ONNX`) и ядро политик безопасности.

**Ключевые принципы**

- **Local First:** Рабочие каталоги, шифрованные хранилища, ключи, ресурсы Cesium и голосовые модели остаются под локальным контролем оператора.
- **Zero CDN:** Все скрипты, стили, границы `TopoJSON`, шрифты и Cesium 1.122 встроены через `go:embed`.
- **Fail Closed:** Отсутствие оценок ИИ, сбои источников или ошибки аудита отображаются явно без генерации фиктивных данных.
- **Контроль оператора:** Вызовы инструментов оцениваются Guard Kernel (`guard.go`) и управляются режимами `INTERAKTIV` / `VOLLZUGRIFF`.

<img width="1920" height="1009" alt="VGT AETHEL" src="https://github.com/user-attachments/assets/a06c1a29-b807-44a4-a044-a6272958cf8c" />

---

## ✨ Что нового в V5 (`5.0.0-beta.1`)

| Раздел | Обновления в V5 (`5.0.0-beta.1`) |
|---|---|
| **Исправление Cesium 3D и WebView2** | Замена встроенных `blob:`-воркеров на same-origin `vendor/cesium/Workers/*.js` (`local_worker_transport.js`, 0 нарушений CSP вместо 13); очистка устаревшего GPU-кэша WebView2 (`pruneStaleWebView2GPUCache`), защита от белого экрана DXGI (`alpha: true` / `antialias: false`), watchdog `gl.readPixels`, восстановление `webglcontextlost` и **видимый 2D-режим**. |
| **Точное наведение камеры 3D** | Устранён северный сдвиг при наклонном `flyTo`: `GeoCameraController` использует `Cesium.BoundingSphere` + `HeadingPitchRange`, центрируя страны и города (`Германия`, `Осло`) точно в центре экрана. |
| **Стабилизация GEOINT (ADS-B / AIS / Sat)** | Живой резерв `adsb.lol` `/v2/mil` и региональный `/v2/point/{lat}/{lon}/250` при ограничении OpenSky 429; открытый поток судов **Digitraffic Marine AIS** (`meri.digitraffic.fi`) при запуске `GeoIntService.Start()`; сбалансированные квоты в `/v1/geoint/entities`; видимость спутников от `400 км` и живые счётчики. |
| **Global Watch и региональные риски** | Разделение **Новостей** и **Природных явлений** (5-часовое окно землетрясений/вулканов) на отдельные сворачиваемые блоки; перекрёстный fallback по провайдерам (`DeepSeek`, `OpenAI`, `Gemini`, `Claude`, `Groq`, `Ollama`), отказ от 15-минутной блокировки на пустом контексте и кнопка `↻ KI-BEWERTUNG JETZT PRÜFEN`. |
| **Выбор модели в SHADOW OSINT** | Выделенный селектор `#shadow-model-select` (`PUT/GET /v1/shadow/model`) в `INTELLIGENCE REACTOR` с автоматическим резервным выбором при ошибке HTTP `401`, если модель не закреплена жёстко. |
| **5 языков интерфейса и Genesis** | Полный перевод UI (**DE / EN / ES / FR / RU**), пошаговый мастер `VGT GENESIS` с профилями и настройкой видимости вкладок. |
| **Эргономика и таймкоды чата** | Сворачиваемая левая панель на всех экранах (`#vgt-sidebar-collapse-btn`), центрированная шапка, логотип `aethel.webp` в VGT Code и отметки времени под сообщениями чата (`.msg-timestamp`). |
| **Каталог моделей Дек 2026 + Local AI + MCP** | Обновлённые спецификации и матрицы для OpenAI (`gpt-6.2-*`), Claude (`claude-fable-5-2`, `haiku-5-5`), Gemini 4, DeepSeek (`deepseek-v4-pro`), Groq (`llama-3.3-70b-versatile`, `llama-3.1-8b-instant`), а также **Ollama**, **`local-openai/`** (LM Studio/vLLM/`llama.cpp`) и **MCP stdio JSON-RPC 2.0** (`CapMCPExec`). |
| **VGT-025 и модульность `<500` строк** | Срок действия и защита от отката манифестов Ed25519; все активные модули Go/JS/CSS меньше 500 строк, ускорение старта на ~43 %. |

---

## 🤖 Поддерживаемые провайдеры и локальный ИИ

- **OpenAI:** `openai-native/gpt-6.2-astra`, `openai-native/gpt-6.2-sol`, `openai-native/gpt-6.1-terra`, `gpt-6-astra`, `gpt-6.1-sol`, `gpt-6-luna`.
- **Anthropic Claude:** `claude/claude-fable-5-2`, `claude/claude-fable-5-1`, `claude/claude-opus-5-5`, `claude/claude-sonnet-5-5`, `claude/claude-haiku-5-5`, `claude-haiku-4-5-20251001`.
- **Google Gemini:** `gemini/gemini-4-argon`, `gemini/gemini-4-carbon`, `gemini/gemini-4-neon`, `gemini/gemini-4-hydrogen`, `gemini/gemini-3.8-flash`.
- **DeepSeek:** `deepseek/deepseek-v4-pro`, `deepseek/deepseek-flash`.
- **Groq:** `llama-3.3-70b-versatile`, `llama-3.1-8b-instant`, `openai/gpt-oss-120b`, `openai/gpt-oss-20b`, `qwen/qwen3.8-27b`.
- **Локальный / MCP:** **Ollama** (`/api/show`), **`local-openai/`** (LM Studio, vLLM, `llama.cpp`) и локальные **MCP**-серверы с проверкой политик (`CapMCPExec`).

---

## 🏛️ Архитектура системы

См. [`ARCHITECTURE.md`](ARCHITECTURE.md) и [`go-aethel/docs/STRUCTURE.md`](go-aethel/docs/STRUCTURE.md). Модульный Go-бэкенд встраивает ES6-фронтенд через `go:embed`.

<img width="1920" height="1009" alt="Архитектура" src="https://github.com/user-attachments/assets/89b8377b-7336-4ceb-9cd7-47ac44ba979f" />

---

## 🌍 Global Watch, GEOINT и SHADOW OSINT

<img width="2560" height="1351" alt="Global Watch и SHADOW" src="https://github.com/user-attachments/assets/8a217a5f-6792-499a-b37c-3c8727b52116" />

- Локальный 3D-глобус Cesium 1.122 с 2D-резервом, слои GEOINT (самолётный трафик ADS-B/MIL, спутники TLE, суда AIS Digitraffic, землетрясения USGS, пожары NASA FIRMS, вулканы, CCTV) и стратегический режим **SHADOW OSINT** (партии по 40–60 записей, направленные векторы с привязкой к ID фактов, экспорт JSON/Markdown).

---

## 💻 VGT Code, Plan-Mode и Sphere 2.0

<img width="2560" height="1351" alt="VGT Code и Sphere 2.0" src="https://github.com/user-attachments/assets/454c0eb7-2878-4fab-ba0b-160b0671ca40" />

- **VGT Code** разделяет модели кодогенерации и оркестрации, поддерживает AST-diff и обязательную проверку перед завершением; **Plan-Mode** приостанавливает структурные правки до подтверждения оператором; **Sphere 2.0** объединяет 6 виртуальных рабочих столов (`Writer`, `Browser`, `Research`, `Planner`, `Travel`, `Mail`).

---

## 🛡️ Ядро безопасности и контроль

- Скоринг рисков (`Safe` → `Forbidden`), шифрование `AES-256-GCM`, Windows DPAPI (`config.key.dpapi`), хэш-цепочка аудита SHA-256 (`ValidateChain()`), единая проверка SSRF и защита серверного режима `Argon2id` + `HttpOnly`/`X-Aethel-CSRF`.

---

## 🛰️ Космическая погода и оффлайн-голос

- Источники **NOAA SWPC**, **GFZ Potsdam**, **Kyoto Dst**, **ИКИ РАН (RU)** и **NCSW/CMA (CN)**; оффлайн-синтез речи **Sherpa-ONNX** с проверкой SHA-256 и локальным резервом **Windows SAPI5**.

---

## Версионирование

- Поколение: **VGT AETHEL V5** · Техническая версия: **`5.0.0-beta.1`** (`go-aethel/wails.json`) · Go `1.26` · Wails `2.15.0`.

---

## Сборка и быстрый старт

```powershell
cd go-aethel
.\scripts\test_all.ps1
.\scripts\build_preserve.ps1 -OutputName "AETHEL.exe"
.\build\bin\AETHEL.exe
```

Headless-сервер Linux (`--server`):

```bash
chmod +x install-server.sh
./install-server.sh
```

Подробности релиза описаны в [`README_DEPLOY.md`](README_DEPLOY.md).

---

## ⚠️ Известные ограничения Beta

- Локальные Windows-сборки не имеют цифровой подписи без собственного сертификата Authenticode.
- Одобренные системные команды запускаются с правами текущего пользователя Windows без изоляции на уровне ядра ОС.
- Публичный поток AIS по умолчанию (Digitraffic) охватывает Северную Европу и Балтику при отсутствии дополнительного внешнего потока AIS.

---

## 📜 История версий (V4.2 – V0.5)

Полный архив изменений от `v0.5.0-alpha` до `1.0.0-beta.4.2` приведён в [`README.md`](README.md#-archived-release-history-v42--v05).

---

## 🔗 Лицензия, экосистема и поддержка

- **Лицензия:** **AGPLv3** ([`LICENSE`](LICENSE)) · © 2026 VisionGaiaTechnology (Кёльн, Германия) · [visiongaiatechnology.de](https://visiongaiatechnology.de)
- **Безопасность:** См. [`SECURITY.md`](SECURITY.md).
- **Поддержать проект:** [PayPal](https://paypal.me/dergoldenelotus) · BTC `bc1q3ue5gq822tddmkdrek79adlkm36fatat3lz0dm` · ETH/USDT `0xD37DEfb09e07bD775EaaE9ccDaFE3a5b2348Fe85`
