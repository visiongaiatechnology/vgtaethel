// Split from frontend/modules/osint/feed_and_risks.js (mechanical move; behaviour unchanged).
// Explain drawer, personal impact, alert HUD and AI command stream subscriptions.
import { state } from '../state.js';
import { REGION_GEO, globalWatchCommandStream, setGlobalWatchCommandStream } from './state.js';
import { percentFromInteger, formatPercent } from './confidence.js';
import { appendTextElement } from './projection.js';
import { focusGlobeOnLonLat, requestGlobeRender } from './globe_render.js';
import { refreshOSINTFeed, focusRegionByKey, setGwTimeWindowHours } from './feed_and_risks.js';

export async function openExplainDrawer(regionId) {
    const drawer = document.getElementById('gw-explain-drawer');
    const body = document.getElementById('gw-explain-body');
    const closeBtn = document.getElementById('gw-explain-close');
    if (!drawer || !body) {
        if (window.showAethelToast) window.showAethelToast('Explain drawer unavailable', 'error');
        return;
    }
    body.textContent = 'Explain-Score für ' + regionId + ' wird geladen…';
    drawer.classList.remove('hidden');
    if (closeBtn && !closeBtn._gwBound) {
        closeBtn._gwBound = true;
        closeBtn.addEventListener('click', () => drawer.classList.add('hidden'));
    }
    try {
        const er = await fetch(`${state.API_BASE}/v1/intelligence/explain/${encodeURIComponent(regionId)}`);
        if (!er.ok) throw new Error(`HTTP ${er.status}`);
        const data = await er.json();
        body.textContent = data.explanation || ('ROHDATEN DER API:\n' + JSON.stringify(data, null, 2));
    } catch (e) {
        body.textContent = 'NICHT VERFÜGBAR · Explain-API nicht erreichbar (' + (e.message || 'unbekannter Fehler') + ').';
    }
}

export async function loadAndRenderPersonalImpact() {
    const body = document.getElementById('gw-personal-impact-body');
    if (!body) return;
    try {
        const res = await fetch(`${state.API_BASE}/v1/intelligence/personal/impact`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        body.textContent = data.brief || data.disclaimer
            || 'KEINE DATEN · Die API liefert keinen Brief und keinen Disclaimer. Empfehlungen sind keine Fakten.';
    } catch (e) {
        body.textContent = 'NICHT VERFÜGBAR · Personal Impact nicht erreichbar (Personal Core + SYNC erforderlich). ' + (e.message || '');
    }
}

export async function syncPersonalAndRefreshImpact() {
    const body = document.getElementById('gw-personal-impact-body');
    if (body) body.textContent = 'Sync PersonalStore → SharedIntelStore…';
    try {
        const res = await fetch(`${state.API_BASE}/v1/intelligence/personal/sync`, { method: 'POST' });
        if (!res.ok) throw new Error(await res.text());
        if (window.showAethelToast) window.showAethelToast('Personal Context synced (opt-in)', 'success');
        await loadAndRenderPersonalImpact();
    } catch (e) {
        if (window.showAethelToast) window.showAethelToast('Personal sync failed: ' + (e.message || 'error'), 'error');
        if (body) body.textContent = 'NICHT VERFÜGBAR · Sync fehlgeschlagen. Personal-Core-Profil zuerst aktivieren. ' + (e.message || '');
    }
}

export async function loadAndRenderAlerts() {
    const list = document.getElementById('gw-alerts-list');
    const metric = document.getElementById('gw-metric-alert');
    if (!list) return;
    try {
        const res = await fetch(`${state.API_BASE}/v1/intelligence/alerts`);
        if (!res.ok) throw new Error('alerts fetch failed');
        const data = await res.json();
        const alerts = (data.alerts || []).filter(a => !a.acknowledged && !a.Acknowledged);
        if (metric) metric.textContent = 'ALERT ' + alerts.length;
        list.replaceChildren();
        if (!alerts.length) {
            appendTextElement(list, 'div', 'KEINE DATEN · Keine aktiven Alerts im Shared-Intelligence-Model (bestätigte Alerts sind ausgeblendet).', 'gw-risk-empty');
            return;
        }
        alerts.slice(0, 12).forEach((a) => {
            const row = document.createElement('div');
            row.className = 'gw-alert-row';
            const top = document.createElement('div');
            top.className = 'gw-alert-row-top';
            const left = document.createElement('span');
            left.textContent = String(a.region || a.Region || 'REGION NICHT VERFÜGBAR') + ' · ' + String(a.severity || a.Severity || 'NICHT VERFÜGBAR').toUpperCase();
            const ack = document.createElement('button');
            ack.type = 'button';
            ack.className = 'gw-alert-ack';
            ack.textContent = 'ACK';
            ack.addEventListener('click', async (ev) => {
                ev.stopPropagation();
                const id = a.id || a.ID;
                try {
                    await fetch(`${state.API_BASE}/v1/intelligence/alerts/${encodeURIComponent(id)}/ack`, { method: 'POST' });
                    void loadAndRenderAlerts();
                } catch (_) {
                    if (window.showAethelToast) window.showAethelToast('Ack failed', 'error');
                }
            });
            const evaluate = document.createElement('button');
            evaluate.type = 'button';
            evaluate.className = 'gw-alert-evaluate';
            evaluate.textContent = a.ai_assessment ? 'KI NEU BEWERTEN' : 'KI BEWERTEN';
            evaluate.addEventListener('click', async event => {
                event.stopPropagation();
                const id = a.id || a.ID;
                evaluate.disabled = true;
                evaluate.textContent = 'ANALYSE…';
                try {
                    const response = await fetch(`${state.API_BASE}/v1/intelligence/alerts/${encodeURIComponent(id)}/evaluate`, {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({ model_id: state.currentModel, language: localStorage.getItem('aethel_ui_language') || 'de' }),
                    });
                    if (!response.ok) throw new Error((await response.text()).slice(0, 300));
                    if (window.showAethelToast) window.showAethelToast('KI-Assessment gespeichert. Deterministische Baseline bleibt unverändert.', 'success');
                    await loadAndRenderAlerts();
                } catch (error) {
                    if (window.showAethelToast) window.showAethelToast(`KI-Bewertung fehlgeschlagen: ${error.message}`, 'error');
                    evaluate.disabled = false;
                    evaluate.textContent = 'KI BEWERTEN';
                }
            });
            const actionGroup = document.createElement('span');
            actionGroup.className = 'gw-alert-actions';
            actionGroup.append(evaluate, ack);
            top.append(left, actionGroup);
            const reason = document.createElement('div');
            reason.textContent = a.reason || a.Reason || 'KEINE BEGRÜNDUNG GEMELDET';
            reason.style.color = 'var(--vgt-text-dim)';
            row.append(top, reason);
            const assessment = a.ai_assessment || a.AIAssessment;
            if (assessment) {
                const aiPanel = document.createElement('section');
                aiPanel.className = `gw-alert-ai gw-alert-ai-${assessment.severity || 'medium'}`;
                const aiHead = document.createElement('div');
                aiHead.className = 'gw-alert-ai-head';
                const aiLabel = document.createElement('strong');
                aiLabel.textContent = `KI-ASSESSMENT · ${String(assessment.severity || '').toUpperCase()} · ${formatPercent(percentFromInteger(assessment.confidence))}`;
                const aiStatus = document.createElement('span');
                aiStatus.textContent = String(assessment.status || 'unverified').toUpperCase();
                aiHead.append(aiLabel, aiStatus);
                const aiSummary = document.createElement('p');
                aiSummary.textContent = assessment.summary || '';
                const aiRationale = document.createElement('details');
                const rationaleTitle = document.createElement('summary');
                rationaleTitle.textContent = 'Begründung, Unsicherheiten und Maßnahmen';
                const rationaleBody = document.createElement('div');
                rationaleBody.className = 'gw-alert-ai-detail';
                appendTextElement(rationaleBody, 'p', assessment.rationale || '');
                const uncertainties = Array.isArray(assessment.uncertainties) ? assessment.uncertainties : [];
                const actions = Array.isArray(assessment.recommended_actions) ? assessment.recommended_actions : [];
                if (uncertainties.length) appendTextElement(rationaleBody, 'p', `Unsicherheiten: ${uncertainties.join(' · ')}`);
                if (actions.length) appendTextElement(rationaleBody, 'p', `Nächste Schritte: ${actions.join(' · ')}`);
                aiRationale.append(rationaleTitle, rationaleBody);
                aiPanel.append(aiHead, aiSummary, aiRationale);
                row.appendChild(aiPanel);
            }
            row.addEventListener('click', () => {
                const rid = String(a.region || a.Region || '').toUpperCase();
                const geo = REGION_GEO[rid];
                if (geo) focusGlobeOnLonLat(geo.lon, geo.lat);
                void openExplainDrawer(rid || 'GERMANY');
            });
            list.appendChild(row);
        });
    } catch (e) {
        list.replaceChildren();
        appendTextElement(list, 'div', `NICHT VERFÜGBAR · Alert-API nicht erreichbar (${e instanceof Error ? e.message : 'unbekannter Fehler'}).`, 'gw-risk-empty');
        if (metric) metric.textContent = 'ALERT —';
    }
}

export function subscribeGlobalWatchCommands() {
    if (globalWatchCommandStream || typeof EventSource === 'undefined') return;
    const stream = new EventSource(`${state.API_BASE}/v1/intelligence/stream`);
    setGlobalWatchCommandStream(stream);
    stream.addEventListener('intelligence', event => {
        try {
            const payload = JSON.parse(event.data);
            const command = payload.command;
            if (!command || payload.type !== 'global_watch.command') return;
            const status = document.getElementById('gw-refresh-info');
            if (typeof window.AETHEL_GW_COMMAND === 'function') {
                const bridged = window.AETHEL_GW_COMMAND({
                    action: command.action,
                    region: command.region,
                    lat: command.latitude,
                    lon: command.longitude,
                    zoom: command.zoom,
                    hours: command.hours,
                    view: command.view,
                    title: command.label,
                    body: command.body,
                });
                if (bridged) {
                    if (status) status.textContent = `AI CMD: ${command.action}`;
                    requestGlobeRender();
                    return;
                }
            }
            if (command.action === 'focus') {
                focusGlobeOnLonLat(command.longitude, command.latitude, { scale: command.zoom, snap: true });
                if (status) status.textContent = `AI FOCUS: ${command.label || `${Number(command.latitude).toFixed(2)}, ${Number(command.longitude).toFixed(2)}`}`;
            } else if (command.action === 'focus_region' && command.region) {
                focusRegionByKey(command.region);
                if (status) status.textContent = `AI REGION: ${String(command.region).toUpperCase()}`;
            } else if (command.action === 'time_window') {
                setGwTimeWindowHours(command.hours);
                const active = document.querySelector('.gw-domain-filter.active');
                void refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false);
                if (status) status.textContent = `AI TIME: ${command.hours > 0 ? command.hours + 'h' : 'ALL'}`;
            } else if (command.action === 'navigate' && command.view) {
                if (typeof window.AETHEL_NAVIGATE_VIEW === 'function') window.AETHEL_NAVIGATE_VIEW(command.view);
                if (status) status.textContent = `AI NAV: ${String(command.view).toUpperCase()}`;
            }
            requestGlobeRender();
        } catch (_) {}
    });
}
