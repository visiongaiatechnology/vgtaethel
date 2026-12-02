<div align="center">

<img width="110" alt="VGT AETHEL Logo" src="aethel.webp" />

<p>
  <strong>🌐 Langue :</strong>
  <a href="README.md">🇬🇧 English</a> ·
  <a href="README.de.md">🇩🇪 Deutsch</a> ·
  <a href="README.es.md">🇪🇸 Español</a> ·
  <a href="README.fr.md">🇫🇷 Français</a> ·
  <a href="README.ru.md">🇷🇺 Русский</a>
</p>

# VGT AETHEL — V5

### Station de Travail d'Intelligence Stratégique Souveraine
**Local-First · Zéro CDN · Agentique · Durcie**

[![License](https://img.shields.io/badge/License-AGPLv3-blue?style=for-the-badge)](https://www.gnu.org/licenses/agpl-3.0)
[![Generation](https://img.shields.io/badge/Generation-V5.0-D4AF37?style=for-the-badge)](#-nouveautés-de-la-v5-500-beta1)
[![Version](https://img.shields.io/badge/Version-5.0.0--beta.1-00f0ff?style=for-the-badge)](#versionnement)
[![Status](https://img.shields.io/badge/Statut-BETA_(R%26D_Exp%C3%A9rimentale)-b8860b?style=for-the-badge)](#️-logiciel-bêta--rd-expérimentale)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=for-the-badge&logo=go)](https://go.dev)
[![Framework](https://img.shields.io/badge/Wails-2.15.0-DF0000?style=for-the-badge)](https://wails.io)
[![Platform](https://img.shields.io/badge/Plateforme-Windows_10%2F11_x64_%7C_Serveur_Linux-0078D4?style=for-the-badge)](#compilation-et-démarrage-rapide)
[![Languages](https://img.shields.io/badge/Langues_UI-DE_%7C_EN_%7C_ES_%7C_FR_%7C_RU-6f42c1?style=for-the-badge)](README.fr.md)

**OS D'IA SOUVERAIN LOCAL · IDE VGT CODE · BUREAU SPHERE 2.0 · GLOBAL WATCH & GEOINT · SHADOW OSINT · MÉTÉO SPATIALE · SHERPA-ONNX HORS LIGNE**

<br />

<img width="85%" alt="VGT AETHEL Neural Interface" src="https://github.com/user-attachments/assets/509b3a60-ea7f-44a8-8c11-bc61bbbcc188" />

</div>

---

> [!WARNING]
> **LOGICIEL BÊTA — R&D EXPÉRIMENTALE (`5.0.0-beta.1`)**
>
> VGT AETHEL V5 est une version Bêta active développée par VisionGaiaTechnology (VGT). Ce n'est **pas** un produit certifié pour des environnements de production critiques.
>
> - Les exécutables Windows compilés localement sont **non signés** sauf utilisation d'un certificat Authenticode propre ; toute distribution publique requiert une signature et une validation sur VM propre.
> - Les compétences de contrôle hôte (`sys_exec_cmd`, `fs_write_file`, `gui_control`) s'exécutent sous le compte utilisateur du système après approbation par le moteur de politiques — la politique applicative ne remplace **pas** un bac à sable noyau OS.
> - Utilisation à vos propres risques sur des hôtes de confiance ; voir [`SECURITY.md`](SECURITY.md) et [`README_DEPLOY.md`](README_DEPLOY.md).

---

## Sommaire

1. [Qu'est-ce que VGT AETHEL V5 ?](#-qu-est-ce-que-vgt-aethel-v5-)
2. [Nouveautés de la V5 (`5.0.0-beta.1`)](#-nouveautés-de-la-v5-500-beta1)
3. [Fournisseurs d'IA et IA Locale](#-fournisseurs-dia-et-ia-locale)
4. [Architecture Système](#-architecture-système)
5. [Global Watch, GEOINT & SHADOW OSINT](#-global-watch-geoint--shadow-osint)
6. [VGT Code, Plan-Mode & Sphere 2.0](#-vgt-code-plan-mode--sphere-20)
7. [Noyau de Sécurité & Gouvernance](#-noyau-de-sécurité--gouvernance)
8. [Météo Spatiale & Voix Hors Ligne](#-météo-spatiale--voix-hors-ligne)
9. [Versionnement](#versionnement)
10. [Compilation et Démarrage Rapide](#compilation-et-démarrage-rapide)
11. [Limites Connues de la Bêta](#-limites-connues-de-la-bêta)
12. [Historique des Versions (V4.2 – V0.5)](#-historique-des-versions-v42--v05)
13. [Licence, Écosystème & Soutien](#-licence-écosystème--soutien)

---

## 🔍 Qu'est-ce que VGT AETHEL V5 ?

AETHEL est un **poste de travail d'IA souveraine local-first** développé en Go (1.26) avec une interface Windows native (`Wails 2.15.0`) et un serveur HTTP(S) headless sous Linux (`--server`). Il réunit discussion multi-modèles, agent de développement autonome (`VGT Code`), bureau virtuel (`Sphere 2.0`), cartographie 3D temps réel (`Global Watch` + `GEOINT`), analyse stratégique compartimentée (`SHADOW OSINT`), suivi solaire/spatial, mémoire chiffrée (`Nexus Memory`), synthèse vocale hors ligne (`Sherpa-ONNX`) et noyau de gouvernance.

**Principes Clés**

- **Local First :** Espaces de travail, stockages scellés, clés API, ressources Cesium et modèles vocaux restent sous contrôle local.
- **Zéro CDN :** Tous les modules UI, styles, frontières `TopoJSON`, polices et Cesium 1.122 sont embarqués via `go:embed`.
- **Fail Closed :** Les erreurs de sécurité, flux hors ligne ou scores IA absents sont affichés honnêtement sans fabrication de données.
- **Contrôle Humain :** Chaque appel d'outil passe par le Guard Kernel (`guard.go`) et les modes `INTERAKTIV` / `VOLLZUGRIFF`.

<img width="1920" height="1009" alt="VGT AETHEL" src="https://github.com/user-attachments/assets/a06c1a29-b807-44a4-a044-a6272958cf8c" />

---

## ✨ Nouveautés de la V5 (`5.0.0-beta.1`)

| Domaine | Évolutions en V5 (`5.0.0-beta.1`) |
|---|---|
| **Correction Cesium 3D & WebView2** | Remplacement des workers `blob:` par `vendor/cesium/Workers/*.js` same-origin (`local_worker_transport.js`, 0 violation CSP au lieu de 13) ; hygiène du cache GPU WebView2, prévention du voile blanc DXGI (`alpha: true` / `antialias: false`), watchdog 3 frames `gl.readPixels`, reprise `webglcontextlost` et **repli 2D** automatique. |
| **Ciblage Caméra Exact sur le Globe** | Correction de la dérive nord lors des vols inclinés : `GeoCameraController` utilise `Cesium.BoundingSphere` + `HeadingPitchRange` afin de centrer exactement les pays et villes (`Allemagne`, `Oslo`). |
| **Stabilisation GEOINT (ADS-B / AIS / Sat)** | Bascule régionale en direct via `adsb.lol` `/v2/mil` et `/v2/point/{lat}/{lon}/250` en cas de limitation 429 OpenSky ; flux AIS public temps réel **Digitraffic** (`meri.digitraffic.fi`) activé dans `GeoIntService.Start()` ; quotas équilibrés dans `/v1/geoint/entities` ; visibilité satellite dès `400 km` et compteurs dynamiques. |
| **Global Watch & Résilience Risques** | Séparation du **Fil d'Actualités** et des **Aléas Naturels** (fenêtre 5 h séismes/volcans) en panneaux repliables distincts ; bascule multi-fournisseurs pour les risques (`DeepSeek`, `OpenAI`, `Gemini`, `Claude`, `Groq`, `Ollama`), suppression du blocage 15 min sur contexte vide et bouton manuel `↻ KI-BEWERTUNG JETZT PRÜFEN`. |
| **Sélecteur de Modèle SHADOW OSINT** | Liste `#shadow-model-select` persistante (`PUT/GET /v1/shadow/model`) dans `INTELLIGENCE REACTOR` et bascule automatique en cas d'erreur HTTP `401` lorsqu'aucun modèle fixe n'est épinglé. |
| **Interface en 5 Langues & Genesis** | Traduction intégrale (**DE / EN / ES / FR / RU**), assistant de démarrage `VGT GENESIS` avec profils et personnalisation des vues latérales. |
| **Ergonomie & Horodatage Chat** | Barre latérale repliable sur toutes les vues (`#vgt-sidebar-collapse-btn`), en-tête centré, logo `aethel.webp` dans VGT Code et horodatage sous les bulles de discussion (`.msg-timestamp`). |
| **Catalogue Déc 2026 + IA Locale + MCP** | Modèles et matrices actualisés pour OpenAI (`gpt-6.2-*`), Claude (`claude-fable-5-2`, `haiku-5-5`), Gemini 4, DeepSeek (`deepseek-v4-pro`), Groq (`llama-3.3-70b-versatile`, `llama-3.1-8b-instant`), ainsi qu'**Ollama**, **`local-openai/`** (LM Studio/vLLM/`llama.cpp`) et client **MCP stdio JSON-RPC 2.0** (`CapMCPExec`). |
| **VGT-025 & Modularité `<500` lignes** | Expiration et anti-rollback des manifestes Ed25519 ; découpage des fichiers Go/JS/CSS sous 500 lignes et démarrage ~43 % plus rapide. |

---

## 🤖 Fournisseurs d'IA et IA Locale

- **OpenAI :** `openai-native/gpt-6.2-astra`, `openai-native/gpt-6.2-sol`, `openai-native/gpt-6.1-terra`, `gpt-6-astra`, `gpt-6.1-sol`, `gpt-6-luna`.
- **Anthropic Claude :** `claude/claude-fable-5-2`, `claude/claude-fable-5-1`, `claude/claude-opus-5-5`, `claude/claude-sonnet-5-5`, `claude/claude-haiku-5-5`, `claude-haiku-4-5-20251001`.
- **Google Gemini :** `gemini/gemini-4-argon`, `gemini/gemini-4-carbon`, `gemini/gemini-4-neon`, `gemini/gemini-4-hydrogen`, `gemini/gemini-3.8-flash`.
- **DeepSeek :** `deepseek/deepseek-v4-pro`, `deepseek/deepseek-flash`.
- **Groq :** `llama-3.3-70b-versatile`, `llama-3.1-8b-instant`, `openai/gpt-oss-120b`, `openai/gpt-oss-20b`, `qwen/qwen3.8-27b`.
- **Local / MCP :** **Ollama** (`/api/show`), **`local-openai/`** (LM Studio, vLLM, `llama.cpp`) et serveurs **MCP** locaux contrôlés par politique (`CapMCPExec`).

---

## 🏛️ Architecture Système

Voir [`ARCHITECTURE.md`](ARCHITECTURE.md) et [`go-aethel/docs/STRUCTURE.md`](go-aethel/docs/STRUCTURE.md). Le backend Go modulaire alimente l'interface ES6 embarquée par `go:embed`.

<img width="1920" height="1009" alt="Architecture" src="https://github.com/user-attachments/assets/89b8377b-7336-4ceb-9cd7-47ac44ba979f" />

---

## 🌍 Global Watch, GEOINT & SHADOW OSINT

<img width="2560" height="1351" alt="Global Watch et SHADOW" src="https://github.com/user-attachments/assets/8a217a5f-6792-499a-b37c-3c8727b52116" />

- Globe 3D Cesium 1.122 local avec repli 2D, couches GEOINT (aéronefs ADS-B/militaires, satellites TLE, navires AIS Digitraffic, séismes USGS, incendies FIRMS, volcans, caméras CCTV) et environnement stratégique **SHADOW OSINT** noir/or avec lots de 40–60 éléments et exports JSON/Markdown.

---

## 💻 VGT Code, Plan-Mode & Sphere 2.0

<img width="2560" height="1351" alt="VGT Code et Sphere 2.0" src="https://github.com/user-attachments/assets/454c0eb7-2878-4fab-ba0b-160b0671ca40" />

- **VGT Code** sépare modèle de code et orchestrateur avec revue de diff et vérification obligatoire ; **Plan-Mode** met en pause l'exécution jusqu'à validation explicite ; **Sphere 2.0** fournit 6 bureaux virtuels (`Writer`, `Browser`, `Research`, `Planner`, `Travel`, `Mail`).

---

## 🛡️ Noyau de Sécurité & Gouvernance

- Scoring de risque (`Safe` à `Forbidden`), chiffrement `AES-256-GCM`, Windows DPAPI (`config.key.dpapi`), journal d'audit chaîné SHA-256 (`ValidateChain()`), contrôle SSRF centralisé et protection serveur `Argon2id` + `HttpOnly`/`X-Aethel-CSRF`.

---

## 🛰️ Météo Spatiale & Voix Hors Ligne

- Adaptateurs temps réel **NOAA SWPC**, **GFZ Potsdam**, **Kyoto Dst**, **IKI RAS (RU)** et **NCSW/CMA (CN)** ; synthèse vocale **Sherpa-ONNX** vérifiée par SHA-256 et repli **Windows SAPI5**.

---

## Versionnement

- Génération : **VGT AETHEL V5** · Version technique : **`5.0.0-beta.1`** (`go-aethel/wails.json`) · Go `1.26` · Wails `2.15.0`.

---

## Compilation et Démarrage Rapide

```powershell
cd go-aethel
.\scripts\test_all.ps1
.\scripts\build_preserve.ps1 -OutputName "AETHEL.exe"
.\build\bin\AETHEL.exe
```

Serveur Linux headless (`--server`) :

```bash
chmod +x install-server.sh
./install-server.sh
```

Plus de détails dans [`README_DEPLOY.md`](README_DEPLOY.md).

---

## ⚠️ Limites Connues de la Bêta

- Binaires Windows locaux non signés sans certificat Authenticode fourni par l'opérateur.
- Les actions approuvées s'exécutent avec les droits de l'utilisateur système (pas de confinement OS kernel).
- La couverture AIS publique par défaut concerne l'Europe du Nord / Baltique via Digitraffic sans ingestion AIS externe complémentaire.

---

## 📜 Historique des Versions (V4.2 – V0.5)

Voir [`README.md`](README.md#-archived-release-history-v42--v05) pour l'historique complet depuis `v0.5.0-alpha` jusqu'à `1.0.0-beta.4.2`.

---

## 🔗 Licence, Écosystème & Soutien

- **Licence :** **AGPLv3** ([`LICENSE`](LICENSE)) · © 2026 VisionGaiaTechnology (Cologne, Allemagne) · [visiongaiatechnology.de](https://visiongaiatechnology.de)
- **Sécurité :** Voir [`SECURITY.md`](SECURITY.md).
- **Soutien :** [PayPal](https://paypal.me/dergoldenelotus) · BTC `bc1q3ue5gq822tddmkdrek79adlkm36fatat3lz0dm` · ETH/USDT `0xD37DEfb09e07bD775EaaE9ccDaFE3a5b2348Fe85`
