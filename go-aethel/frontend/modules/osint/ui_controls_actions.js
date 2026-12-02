// VGT AETHEL - Global Watch UI controls: source/connector actions and their dialogs.
// Extracted verbatim from the pre-split ui_controls.js; the public entry is ./ui_controls.js.

import { state } from '../state.js';
import { activeFeedEvents, cameraData } from './state.js';
import { safeExternalURL, appendTextElement } from './projection.js';
import { showAethelModal, showAethelToast } from './ui_controls_toast.js';
import { refreshOSINTFeed } from './feed_and_risks.js';
import { showSelectionDetails } from './selection_and_chat.js';
import { openGwReportReader } from './briefing_and_reader.js';

export function injectOSINTControls() {
    const controls = document.getElementById("osint-controls");
    if (!controls || controls._gwBound) return;
    controls._gwBound = true;

    document.getElementById("btn-add-source").onclick = () => {
        const addSrcHtml = `
            <div class="vgt-inline-8be747c9">
                <div>
                    <label class="vgt-inline-ffce2e26">SOURCE TYPE</label>
                    <select id="modal-src-type" class="vgt-inline-74ffe575">
                        <option value="rss">RSS / ATOM NEWS</option>
						<option value="telegram">TELEGRAM PUBLIC CHANNEL</option>
                        <option value="earthquake-geojson">EARTHQUAKE GEOJSON (USGS SCHEMA)</option>
                        <option value="volcano-eonet">VOLCANO JSON (NASA EONET SCHEMA)</option>
                    </select>
                </div>
                <div>
                    <label class="vgt-inline-ffce2e26">SOURCE NAME</label>
                    <input id="modal-src-name" placeholder="Name (e.g. Spiegel Top News)" class="vgt-inline-74ffe575">
                </div>
                <div>
                    <label class="vgt-inline-ffce2e26">SOURCE URL (HTTPS)</label>
                    <input id="modal-src-url" placeholder="RSS: https://domain/rss.xml · Telegram: https://t.me/s/channel" class="vgt-inline-74ffe575">
                </div>
                <div>
                    <label class="vgt-inline-ffce2e26">CLASSIFICATION DOMAIN</label>
                    <select id="modal-src-domain" class="vgt-inline-74ffe575">
                        <option value="general">general</option>
                        <option value="geo">geo</option>
                        <option value="cyber">cyber</option>
                        <option value="economic">economic</option>
                        <option value="humanitarian">humanitarian</option>
                    </select>
                </div>
            </div>
        `;

        showAethelModal({
            title: "ADD NEW INTEL SOURCE (RSS)",
            contentHtml: addSrcHtml,
            onSave: async (closeModal) => {
                const name = document.getElementById("modal-src-name").value.trim();
                const type = document.getElementById("modal-src-type").value;
                const url = document.getElementById("modal-src-url").value.trim();
				const domain = (type === 'rss' || type === 'telegram') ? document.getElementById("modal-src-domain").value : 'geo';

                if (!name || !url) throw new Error("Both Name and URL are required.");

                const res = await fetch(`${state.API_BASE}/v1/osint/collectors`, {
                    method: "POST",
                    headers: {"Content-Type": "application/json"},
                    body: JSON.stringify({ name, type, url, domain })
                });
                if (!res.ok) throw new Error(await res.text());

                showAethelToast("Eigene Quelle erfolgreich hinzugefügt! Refresh wird initiiert.", "success");
                closeModal();
                if (window.loadAndRenderCollectors) window.loadAndRenderCollectors();
                
                const active = document.querySelector(".gw-domain-filter.active");
                refreshOSINTFeed(active ? active.getAttribute("data-domain") : "all", true, showSelectionDetails, openGwReportReader);
            }
        });
    };

    document.getElementById("btn-edit-prompt").onclick = () => {
        const currentDefault = "Du bist VGT AETHEL, ein hochmodernes, datenschutzkonformes OSINT-Analysesystem. Analysiere das Lagebild objektiv, strukturiert und mit Fokus auf Quellen und Beweisbarkeit. Gib konkrete Handlungsempfehlungen und schlage Cases vor.";
        const existing = window.__osintCustomPrompt || currentDefault;
        
        const editPromptHtml = `
            <div class="vgt-inline-2e78b2c2">
                <label class="vgt-inline-88cd8715">SYSTEM INSTRUCTIONS FOR BRIEFING GENERATION</label>
                <textarea id="modal-prompt-text" class="vgt-inline-5d72e1ea">${existing}</textarea>
                <span class="vgt-inline-fce7093c">These instructions govern how Aethel synthesizes global observations into briefings. Stored locally.</span>
            </div>
        `;

        showAethelModal({
            title: "CUSTOMIZE OSINT BRIEFING PROMPT",
            contentHtml: editPromptHtml,
            onSave: async (closeModal) => {
                const custom = document.getElementById("modal-prompt-text").value.trim();
                window.__osintCustomPrompt = custom;
                try {
                    localStorage.setItem('aethel_osint_briefing_prompt', custom);
                } catch (_) {}
                showAethelToast("Custom OSINT Prompt persistent gespeichert!", "success");
                closeModal();
            }
        });
    };

    const bridgeBtn = document.createElement("button");
    bridgeBtn.className = "cyber-button";
    bridgeBtn.style.cssText = "font-size:8px; padding:3px 7px; margin-left:4px;";
    bridgeBtn.textContent = "HIGH-VALUE → INTELLIGENCE";
    bridgeBtn.onclick = async () => {
        // activeFeedEvents carries one unit now (percent, normalized at fetch time), and
        // a missing value is unassessed — not a 0.75 default that would put it here.
        const high = activeFeedEvents.filter(ev => Number(ev.confidence) >= 70);
        if (high.length === 0) {
            showAethelToast("Keine high-confidence Events im aktuellen Filter.", "error");
            return;
        }
        let count = 0;
        for (const ev of high.slice(0, 5)) {
            try {
                await fetch(`${state.API_BASE}/v1/intelligence/events`, {
                    method: 'POST',
                    headers: {'Content-Type': 'application/json'},
                    body: JSON.stringify({
                        title: ev.title,
                        summary: ev.summary,
                        source: ev.source,
                        source_url: ev.url || ev.source_url || '',
                        latitude: ev.lat || 0,
                        longitude: ev.lon || 0,
                        confidence: Number(ev.confidence) > 0 ? Number(ev.confidence) : 0
                    })
                });
                count++;
            } catch (_) {}
        }
        showAethelToast(`${count} hochwertige Beobachtungen als Proposed Events übernommen.`, "success");
        const intelBtn = document.getElementById('nav-btn-case');
        if (intelBtn) intelBtn.click();
    };
    controls.appendChild(bridgeBtn);

    const listDiv = document.getElementById('collector-list');
    if (!listDiv) return;

    async function loadAndRenderCollectors() {
        listDiv.replaceChildren();
        appendTextElement(listDiv, 'div', 'Quellen werden geladen…', 'gw-source-empty');
        try {
            const res = await fetch(`${state.API_BASE}/v1/osint/collectors`);
            if (!res.ok) throw new Error('fetch failed');
            const configs = await res.json();
            listDiv.replaceChildren();
            if (!configs || !configs.length) {
                appendTextElement(listDiv, 'div', 'Keine RSS-Quellen konfiguriert.', 'gw-source-empty');
                return;
            }
            configs.forEach(cfg => {
                const name = cfg.name || cfg.Name || 'unnamed';
                const dom = cfg.domain || cfg.Domain || '';
                const sourceType = cfg.type || cfg.Type || 'rss';
                const row = document.createElement('article');
                row.className = 'gw-source-row';
                const label = document.createElement('span');
                label.className = 'gw-source-name';
                label.textContent = String(name);
                const domainLabel = document.createElement('small');
                domainLabel.textContent = `${String(sourceType).toUpperCase()} · ${String(dom || 'general').toUpperCase()}`;
                label.appendChild(domainLabel);
                row.appendChild(label);
                const del = document.createElement('button');
                del.type = 'button';
                del.textContent = 'ENTFERNEN';
                del.className = 'gw-source-delete';
                del.onclick = () => {
                    const confirmNode = document.createElement('div');
                    const p1 = document.createElement('span');
                    p1.textContent = 'Möchtest du die RSS-Quelle ';
                    const strong = document.createElement('strong');
                    strong.textContent = String(name);
                    const p2 = document.createElement('span');
                    p2.textContent = ' wirklich entfernen?';
                    confirmNode.append(p1, strong, p2);
                    showAethelModal({
                        title: 'CONFIRM SOURCE DELETION',
                        contentNode: confirmNode,
                        onSave: async (closeModal) => {
                            const delRes = await fetch(`${state.API_BASE}/v1/osint/collectors?name=${encodeURIComponent(name)}`, { method: 'DELETE' });
                            if (!delRes.ok) throw new Error(await delRes.text());
                            showAethelToast('Quelle "' + String(name) + '" wurde entfernt.', 'success');
                            closeModal();
                            loadAndRenderCollectors();
                            const active = document.querySelector('.gw-domain-filter.active');
                            refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false, showSelectionDetails, openGwReportReader);
                        }
                    });
                };
                row.appendChild(del);
                listDiv.appendChild(row);
            });
        } catch (e) {
            listDiv.replaceChildren();
            appendTextElement(listDiv, 'div', 'Quellen konnten nicht geladen werden.', 'gw-source-empty gw-source-error');
        }
    }
    loadAndRenderCollectors();
    window.loadAndRenderCollectors = loadAndRenderCollectors;
    const sourceRefresh = document.getElementById('gw-source-refresh');
    if (sourceRefresh && !sourceRefresh._gwBound) {
        sourceRefresh._gwBound = true;
        sourceRefresh.addEventListener('click', () => void loadAndRenderCollectors());
    }
}

export function hazardSourceEnabled(source) {
    return localStorage.getItem(`aethel_gw_source_${source}_enabled`) !== 'false';
}

export function wireHazardSourcePreferences() {
    const bindings = [
        ['gw-source-usgs-enabled', 'usgs'],
        ['gw-source-volcano-enabled', 'volcano'],
    ];
    bindings.forEach(([id, source]) => {
        const checkbox = document.getElementById(id);
        if (!checkbox) return;
        checkbox.checked = hazardSourceEnabled(source);
        if (checkbox._gwBound) return;
        checkbox._gwBound = true;
        checkbox.addEventListener('change', () => {
            localStorage.setItem(`aethel_gw_source_${source}_enabled`, String(checkbox.checked));
            showAethelToast(`${source.toUpperCase()}-Quelle ${checkbox.checked ? 'aktiviert' : 'deaktiviert'}.`, 'success');
        });
    });
}

export function wireConnectorsPanel() {
    const refresh = document.getElementById('gw-connectors-refresh');
    if (refresh && !refresh._gwBound) {
        refresh._gwBound = true;
        refresh.addEventListener('click', () => { void loadAndRenderConnectors(); });
    }
    const fetchAll = document.getElementById('gw-connector-fetch-all');
    if (fetchAll && !fetchAll._gwBound) {
        fetchAll._gwBound = true;
        fetchAll.addEventListener('click', async () => {
            fetchAll.disabled = true;
            try {
                await fetchConnector('builtin-rss');
                await fetchConnector('builtin-usgs');
                await fetchConnector('builtin-eonet');
                await fetchConnector('builtin-volcano');
                await fetchConnector('builtin-cyber');
                await fetchConnector('builtin-humanitarian');
                await fetchConnector('builtin-economic');
                showAethelToast('Connector fetch complete → Shared model', 'success');
                const active = document.querySelector('.gw-domain-filter.active');
                void refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false, showSelectionDetails, openGwReportReader);
                void loadAndRenderConnectors();
            } catch (e) {
                showAethelToast('Connector fetch: ' + (e.message || 'error'), 'error');
            } finally {
                fetchAll.disabled = false;
            }
        });
    }
}

export async function fetchConnector(name) {
    const res = await fetch(`${state.API_BASE}/v1/intelligence/connectors/fetch`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name })
    });
    if (!res.ok) throw new Error(await res.text());
    return res.json();
}

export async function loadAndRenderConnectors() {
    const list = document.getElementById('gw-settings-connectors-list') || document.getElementById('gw-connectors-list');
    if (!list) return;
    try {
        const res = await fetch(`${state.API_BASE}/v1/intelligence/connectors`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        const connectors = data.connectors || [];
        list.replaceChildren();
        const heading = document.createElement('div');
        heading.className = 'gw-connectors-summary font-mono';
        heading.textContent = `${Number.isFinite(Number(data.count)) ? data.count : connectors.length} CONNECTOR(S) · STAND ${data.as_of || 'NICHT VERFÜGBAR'}`;
        list.appendChild(heading);
        if (!connectors.length) {
            appendTextElement(list, 'div', 'KEINE DATEN · Keine Connectoren registriert. Integrierte Quellen laden über „Alle Quellen laden“.', 'gw-risk-empty');
            return;
        }
        connectors.forEach(c => {
            const card = document.createElement('article');
            card.className = 'gw-connector-card';
            const top = document.createElement('div');
            top.className = 'gw-connector-card-top';
            const name = document.createElement('span');
            name.className = 'gw-connector-name';
            name.textContent = String(c.name || 'CONNECTOR OHNE NAMEN');
            const health = document.createElement('span');
            health.className = 'gw-connector-health';
            health.textContent = String(c.health == null || c.health === '' ? 'HEALTH NICHT VERFÜGBAR' : c.health);
            top.append(name, health);
            const meta = document.createElement('dl');
            meta.className = 'gw-connector-meta';
            const fields = [
                ['VERSION', c.version],
                ['TRUST TIER', c.trust_tier],
                ['AKTIVIERT', c.activated === undefined ? null : (c.activated ? 'JA' : 'NEIN')],
                ['RATE LIMIT/MIN', c.rate_limit_per_min],
                ['POLLING', c.polling],
                ['POLICY', c.policy === undefined ? null : (typeof c.policy === 'string' ? c.policy : JSON.stringify(c.policy))],
            ];
            fields.forEach(([label, value]) => {
                const dt = document.createElement('dt');
                dt.textContent = label;
                const dd = document.createElement('dd');
                dd.textContent = value === null || value === undefined || value === '' ? 'NICHT VERFÜGBAR' : String(value);
                meta.append(dt, dd);
            });
            const btn = document.createElement('button');
            btn.type = 'button';
            btn.className = 'gw-tool-btn';
            btn.textContent = 'FETCH → SHARED';
            btn.addEventListener('click', async () => {
                btn.disabled = true;
                try {
                    const out = await fetchConnector(c.name);
                    showAethelToast(`${c.name}: fetched ${out.fetched || 0} · ingested ${out.ingested || 0}`, 'success');
                    const active = document.querySelector('.gw-domain-filter.active');
                    void refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false, showSelectionDetails, openGwReportReader);
                } catch (e) {
                    showAethelToast(String(e.message || e).slice(0, 120), 'error');
                } finally {
                    btn.disabled = false;
                    void loadAndRenderConnectors();
                }
            });
            card.append(top, meta, btn);
            list.appendChild(card);
        });
    } catch (e) {
        list.replaceChildren();
        appendTextElement(list, 'div', `NICHT VERFÜGBAR · Connector-API nicht erreichbar (${e instanceof Error ? e.message : 'unbekannter Fehler'}).`, 'gw-risk-empty');
    }
}
