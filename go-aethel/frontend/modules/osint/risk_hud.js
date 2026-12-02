// Split from frontend/modules/osint/feed_and_risks.js (mechanical move; behaviour unchanged).
// Regional risk HUD: detail popup, risk list and bilateral tension tab.
import { state } from '../state.js';
import { t } from '../i18n.js';
import { REGION_GEO, countryRiskPolygons, setCachedRiskMarkers, setCachedRiskDetails } from './state.js';
import { percentFromInteger, formatPercent } from './confidence.js';
import { safeExternalURL, appendTextElement } from './projection.js';
import { focusGlobeOnLonLat, requestGlobeRender } from './globe_render.js';
import { sharedGeoManager } from '../geo_renderer/geo_manager.js';
import { openExplainDrawer, loadAndRenderAlerts } from './risk_signals.js';
import { REGION_FOCUS_LON, mergeRiskReferences, referencesFromFeedForRegion } from './risk_references.js';

/**
 * Single-click detail popup for Regionales Risiko: narrative, drivers, references.
 * Uses showAethelModal when available; falls back to explain drawer body content.
 */
export function openRegionalRiskDetailPopup(risk) {
    const rid = String(risk?.region_id || risk?.region_name || '').toUpperCase();
    const name = risk?.region_name || rid || 'Region';
    const overall = Number(risk?.overall_risk) || 0;
    const src = String(risk?.evaluation_source || '').toLowerCase();
    const srcLabel = src === 'ai' ? 'KI' : src === 'hybrid' ? 'KI+Det' : src === 'deterministic' ? 'Deterministisch' : (src || 'NICHT VERFÜGBAR');
    const narrative = String(risk?.ai_narrative || risk?.AINarrative || '').trim();
    const drivers = Array.isArray(risk?.primary_drivers) ? risk.primary_drivers : (risk?.PrimaryDrivers || []);
    const apiRefs = Array.isArray(risk?.references) ? risk.references.slice() : [];
    // URL-upgrade merge: feed HTTPS links win over same-title API title-only refs.
    const feedRefs = referencesFromFeedForRegion(rid);
    let refs = mergeRiskReferences(50, apiRefs, feedRefs);

    const root = document.createElement('div');
    root.className = 'gw-risk-detail-popup';
    root.setAttribute('data-region-id', rid);

    const meta = document.createElement('div');
    meta.className = 'gw-risk-detail-meta';
    meta.style.cssText = 'display:flex;flex-wrap:wrap;gap:8px;margin-bottom:12px;font-size:11px;';
    const scoreEl = document.createElement('span');
    scoreEl.style.cssText = 'color:var(--vgt-cyan,#0ff);font-weight:700;';
    scoreEl.textContent = `Risiko ${overall.toFixed(1)} / 100`;
    const srcEl = document.createElement('span');
    srcEl.textContent = `Quelle: ${srcLabel}`;
    const modelEl = document.createElement('span');
    modelEl.style.opacity = '0.75';
    modelEl.textContent = risk?.ai_model_id ? `Modell: ${risk.ai_model_id}` : 'Modell: NICHT VERFÜGBAR';
    const cacheH = Number(risk?.cache_age_hours);
    const ageEl = document.createElement('span');
    ageEl.style.opacity = '0.75';
    ageEl.textContent = Number.isFinite(cacheH) ? `Bewertet vor ${cacheH.toFixed(1)}h` : 'Alter: NICHT VERFÜGBAR';
    meta.append(scoreEl, srcEl, modelEl, ageEl);
    root.appendChild(meta);

    // Every dimension the API sends is rendered; a missing dimension stays explicit.
    const dimensions = [
        ['GEOPOLITISCH', risk?.geopolitical_risk],
        ['KONFLIKT', risk?.conflict_risk],
        ['CYBER', risk?.cyber_risk],
        ['INFRASTRUKTUR', risk?.infrastructure_risk],
        ['WIRTSCHAFT', risk?.economic_risk],
        ['TREND', risk?.trend],
    ];
    const dimBox = document.createElement('div');
    dimBox.className = 'gw-risk-detail-dimensions';
    dimensions.forEach(([label, value]) => {
        const hasValue = value !== null && value !== undefined && value !== '';
        const row = document.createElement('span');
        row.textContent = `${label}: ${hasValue ? (typeof value === 'number' ? value.toFixed(1) : String(value)) : 'NICHT VERFÜGBAR'}`;
        dimBox.appendChild(row);
    });
    root.appendChild(dimBox);

    const narrHead = document.createElement('div');
    narrHead.style.cssText = 'font-size:10px;letter-spacing:0.08em;color:rgba(0,240,255,0.85);margin:8px 0 4px;font-weight:700;';
    narrHead.textContent = 'KI-NARRATIV / BEWERTUNG';
    root.appendChild(narrHead);
    const narrBody = document.createElement('p');
    narrBody.className = 'gw-risk-detail-narrative';
    narrBody.style.cssText = 'margin:0 0 12px;white-space:pre-wrap;color:rgba(255,255,255,0.92);line-height:1.5;';
    narrBody.textContent = narrative || 'KEINE DATEN · Kein KI-Text für diese Region (deterministische Baseline oder leere Antwort).';
    root.appendChild(narrBody);

    const drvHead = document.createElement('div');
    drvHead.style.cssText = narrHead.style.cssText;
    const driversLabel = t('gw.drivers');
    drvHead.textContent = (driversLabel && driversLabel !== 'gw.drivers') ? driversLabel : 'PRIMARY DRIVERS';
    root.appendChild(drvHead);
    if (drivers.length) {
        const ul = document.createElement('ul');
        ul.className = 'gw-risk-detail-drivers';
        ul.style.cssText = 'margin:0 0 12px;padding-left:16px;';
        drivers.forEach((d) => {
            const li = document.createElement('li');
            li.textContent = String(d);
            ul.appendChild(li);
        });
        root.appendChild(ul);
    } else {
        const emptyD = document.createElement('p');
        emptyD.style.cssText = 'opacity:0.7;margin:0 0 12px;font-size:10px;';
        emptyD.textContent = t('gw.noDrivers');
        root.appendChild(emptyD);
    }

    const refHead = document.createElement('div');
    refHead.style.cssText = narrHead.style.cssText;
    refHead.textContent = `REFERENZEN (${refs.length})`;
    root.appendChild(refHead);
    if (refs.length) {
        const list = document.createElement('div');
        list.className = 'gw-risk-detail-references';
        list.style.cssText = 'display:flex;flex-direction:column;gap:6px;';
        refs.forEach((ref) => {
            const row = document.createElement('div');
            row.style.cssText = 'padding:6px 8px;background:rgba(0,240,255,0.06);border:1px solid rgba(0,240,255,0.15);border-radius:4px;';
            const t = document.createElement('div');
            t.textContent = String(ref.title || ref.Title || 'TITEL NICHT VERFÜGBAR');
            t.style.fontWeight = '600';
            row.appendChild(t);
            const srcLine = String(ref.source || ref.Source || '').trim();
            if (srcLine) {
                const s = document.createElement('div');
                s.style.cssText = 'font-size:9px;opacity:0.7;margin-top:2px;';
                s.textContent = srcLine;
                row.appendChild(s);
            }
            const rawUrl = ref.url || ref.URL || '';
            const safe = safeExternalURL(rawUrl);
            if (safe) {
                const a = document.createElement('a');
                a.href = safe.toString();
                a.target = '_blank';
                a.rel = 'noopener noreferrer';
                a.textContent = safe.hostname + safe.pathname;
                a.title = safe.toString();
                a.style.cssText = 'display:inline-block;margin-top:3px;font-size:9px;color:#0ff;word-break:break-all;';
                row.appendChild(a);
            }
            list.appendChild(row);
        });
        root.appendChild(list);
    } else {
        const emptyR = document.createElement('p');
        emptyR.className = 'gw-risk-detail-refs-empty';
        emptyR.style.cssText = 'opacity:0.7;margin:0;font-size:10px;';
        emptyR.textContent = 'KEINE DATEN · Keine Referenzen für diese Region (keine geo-matchenden Events/Observations).';
        root.appendChild(emptyR);
    }

    if (typeof window.showAethelModal === 'function') {
        window.showAethelModal({
            title: `Regionales Risiko · ${name}`,
            contentNode: root,
            onSave: async (close) => { close(); }
        });
        // Widen modal body for narrative readability
        const card = document.querySelector('#aethel-custom-modal .glass-card');
        if (card) {
            card.style.maxWidth = '560px';
            card.style.width = '92%';
        }
        const submit = document.getElementById('aethel-modal-submit');
        if (submit) submit.textContent = 'SCHLIESSEN';
        const cancel = document.getElementById('aethel-modal-cancel');
        if (cancel) cancel.style.display = 'none';
    } else {
        // Fallback: explain drawer
        void openExplainDrawer(rid || 'GERMANY');
        const body = document.getElementById('gw-explain-body');
        if (body) {
            body.replaceChildren();
            body.appendChild(root);
        }
    }
}

export async function loadAndRenderRegionalRisks(forceRefresh = false) {
    const listEl = document.getElementById("gw-risk-hud-list");
    if (!listEl) return;

    try {
        const chosenModel = localStorage.getItem('aethel.gw.riskModel') || localStorage.getItem('aethel.shadow.model') || state.currentModel || '';
        const params = new URLSearchParams();
        if (chosenModel) params.set('model_id', chosenModel);
        if (forceRefresh) params.set('refresh', '1');
        const q = params.toString() ? `?${params.toString()}` : '';
        let res = await fetch(`${state.API_BASE}/v1/intelligence/risks${q}`);
        if (!res.ok) {
            res = await fetch(`${state.API_BASE}/v1/intelligence/risk${q}`);
        }
        if (!res.ok) throw new Error("Failed to fetch risk values");
        let payload = await res.json();
        const backendErr = payload && typeof payload.last_error === 'string' ? payload.last_error.trim() : '';
        let risks = Array.isArray(payload) ? payload : [];
        if (!risks.length && payload && Array.isArray(payload.risks)) {
            risks = payload.risks;
        }
        if (!risks.length && payload && payload.risks && typeof payload.risks === 'object' && !Array.isArray(payload.risks)) {
            risks = Object.entries(payload.risks).map(([id, rs]) => ({
                region_id: id,
                region_name: id,
                overall_risk: rs.overall_risk != null ? rs.overall_risk : rs.OverallRisk,
                primary_drivers: rs.primary_drivers || rs.PrimaryDrivers || [],
                trend: rs.trend || rs.Trend || 'stable',
                evaluation_source: rs.evaluation_source || rs.EvaluationSource || '',
                ai_narrative: rs.ai_narrative || rs.AINarrative || '',
                cache_age_hours: rs.cache_age_hours,
                references: rs.references || rs.References || []
            }));
        }

        // Publish only explicit AI assessments. Unknown, deterministic, and
        // legacy hybrid values must never color the globe.
        const byId = new Map();
        risks.forEach((r) => {
            const id = String(r.region_id || r.region_name || '').toUpperCase();
            const source = String(r.evaluation_source || '').toLowerCase();
            if (!id || source !== 'ai') return;
            byId.set(id, { ...r, region_id: id, region_name: r.region_name || id });
        });
        risks = Array.from(byId.values());
        setCachedRiskDetails(risks);

        listEl.replaceChildren();
        const metricRisk = document.getElementById('gw-metric-risk');
        if (metricRisk) metricRisk.textContent = `RISK ${risks.length}`;

        const markers = risks.map((r) => {
            const id = String(r.region_id || r.region_name || '').toUpperCase();
            const geo = REGION_GEO[id] || { lat: null, lon: null };
            const polyRings = Array.isArray(countryRiskPolygons[id]) && countryRiskPolygons[id].length ? countryRiskPolygons[id] : null;
            return {
                region_id: id,
                overall_risk: Number(r.overall_risk) || 0,
                trend: r.trend || 'stable',
                lat: geo.lat,
                lon: geo.lon,
                rings: polyRings || (geo.ring ? [geo.ring] : null),
                ring: polyRings ? polyRings[0] : (geo.ring || null),
                minLat: geo.minLat, maxLat: geo.maxLat, minLon: geo.minLon, maxLon: geo.maxLon
            };
        }).filter((m) => m.lat != null);
        setCachedRiskMarkers(markers);

        if (!risks.length) {
            setCachedRiskMarkers([]);
            setCachedRiskDetails([]);
            const emptyMsg = backendErr
                ? `KEINE DATEN · Keine KI-bewertete Region verfügbar (${backendErr}).`
                : 'KEINE DATEN · Keine KI-bewertete Region verfügbar. Es werden keine algorithmischen Ersatzwerte angezeigt (fail-closed); Bewertung in den Einstellungen anstoßen.';
            appendTextElement(listEl, 'div', emptyMsg, 'gw-risk-empty');
            const retryBtn = appendTextElement(listEl, 'button', '↻ KI-BEWERTUNG JETZT PRÜFEN', 'gw-tool-btn gw-risk-retry-btn');
            retryBtn.type = 'button';
            retryBtn.id = 'gw-risk-refresh-btn';
            retryBtn.addEventListener('click', () => { void loadAndRenderRegionalRisks(true); });
            requestGlobeRender();
            return;
        }

        risks
            .slice()
            .sort((a, b) => (Number(b.overall_risk) || 0) - (Number(a.overall_risk) || 0))
            .forEach(r => {
                const overall = Number(r.overall_risk) || 0;
                const item = document.createElement('div');
                item.className = 'gw-risk-item';
                item.setAttribute('data-region-id', String(r.region_id || '').toUpperCase());
                item.setAttribute('role', 'button');
                item.setAttribute('tabindex', '0');
                item.setAttribute('aria-label', `Region ${r.region_name || r.region_id || 'unbekannt'}: Risiko ${overall.toFixed(1)} Prozent. Enter öffnet Details, Umschalt+Enter die Erklärung.`);
                const src = String(r.evaluation_source || '').toLowerCase();
                const ageH = Number(r.cache_age_hours);
                const ageLabel = Number.isFinite(ageH) ? (ageH < 0.1 ? 'frisch' : `vor ${ageH.toFixed(1)}h`) : 'NICHT VERFÜGBAR';
                const srcLabel = src === 'ai' ? 'KI' : (src ? src.toUpperCase() : 'QUELLE NICHT VERFÜGBAR');
                item.title = `Klick/Enter: Detail (KI-Text + Referenzen) · Shift+Enter oder Dblclick: Explain-Score · ${srcLabel} · ${ageLabel}`;

                item.addEventListener('click', () => {
                    const rid = String(r.region_id || r.region_name || '').toUpperCase();
                    const geo = REGION_GEO[rid] || { lat: 20, lon: REGION_FOCUS_LON[rid] != null ? REGION_FOCUS_LON[rid] : 0 };
                    focusGlobeOnLonLat(geo.lon, geo.lat);
                    openRegionalRiskDetailPopup(r);
                });
                item.addEventListener('dblclick', async (ev) => {
                    ev.preventDefault();
                    const rid = r.region_id || r.region_name || 'GERMANY';
                    await openExplainDrawer(rid);
                });
                item.addEventListener('keydown', async (event) => {
                    if (event.key === 'Enter' && event.shiftKey) {
                        event.preventDefault();
                        await openExplainDrawer(r.region_id || r.region_name || 'GERMANY');
                    } else if (event.key === 'Enter' || event.key === ' ') {
                        event.preventDefault();
                        item.click();
                    }
                });

                let color = 'var(--vgt-green)';
                if (overall > 60) color = 'var(--vgt-red)';
                else if (overall > 25) color = 'var(--vgt-orange)';

                const trendChar = r.trend === 'up' ? '▲' : r.trend === 'down' ? '▼' : '■';
                const top = document.createElement('div');
                top.className = 'gw-risk-item-top';
                const name = document.createElement('span');
                name.className = 'gw-risk-item-name';
                name.textContent = r.region_name || r.region_id || 'REGION NICHT VERFÜGBAR';
                const score = document.createElement('span');
                score.style.color = color;
                score.textContent = `${overall.toFixed(1)} % ${trendChar} · ${srcLabel}`;
                top.append(name, score);

                const bar = document.createElement('div');
                bar.className = 'gw-risk-bar';
                const fill = document.createElement('div');
                fill.className = 'gw-risk-bar-fill';
                fill.style.width = `${Math.max(0, Math.min(100, overall))}%`;
                fill.style.background = color;
                fill.style.boxShadow = `0 0 5px ${color}`;
                bar.appendChild(fill);

                const metaLine = document.createElement('div');
                metaLine.className = 'gw-risk-driver gw-risk-meta-line';
                metaLine.textContent = `${r.trend ? 'TREND: ' + String(r.trend).toUpperCase() : 'TREND: NICHT VERFÜGBAR'} · BEWERTET: ${ageLabel}`;

                item.append(top, bar, metaLine);

                // Details stay collapsed but never truncated: all drivers, the complete
                // narrative and every risk dimension the API supplied are rendered.
                const drivers = Array.isArray(r.primary_drivers) ? r.primary_drivers : [];
                const detail = document.createElement('details');
                detail.className = 'gw-risk-more';
                const detailSummary = document.createElement('summary');
                detailSummary.textContent = t('gw.detailSummary', { count: drivers.length });
                detail.appendChild(detailSummary);
                if (drivers.length) {
                    const list = document.createElement('ul');
                    list.className = 'gw-risk-driver-list';
                    drivers.forEach((driver) => {
                        const li = document.createElement('li');
                        li.textContent = String(driver);
                        list.appendChild(li);
                    });
                    detail.appendChild(list);
                } else {
                    appendTextElement(detail, 'p', t('gw.noDrivers'), 'gw-risk-detail-empty');
                }
                const dimensionRows = [
                    ['GEOPOLITISCH', r.geopolitical_risk],
                    ['KONFLIKT', r.conflict_risk],
                    ['CYBER', r.cyber_risk],
                    ['INFRASTRUKTUR', r.infrastructure_risk],
                    ['WIRTSCHAFT', r.economic_risk],
                ];
                const dimList = document.createElement('ul');
                dimList.className = 'gw-risk-driver-list gw-risk-dimension-list';
                dimensionRows.forEach(([label, value]) => {
                    const li = document.createElement('li');
                    li.textContent = `${label}: ${value !== null && value !== undefined && value !== '' ? Number(value).toFixed(1) : 'NICHT VERFÜGBAR'}`;
                    dimList.appendChild(li);
                });
                detail.appendChild(dimList);
                appendTextElement(detail, 'p', r.ai_narrative ? String(r.ai_narrative) : 'KEINE DATEN · Kein KI-Narrativ für diese Region.', 'gw-risk-narrative');
                item.appendChild(detail);
                listEl.appendChild(item);
            });
        requestGlobeRender();
        wireTensionTabs();
        renderBilateralTensionsHUD();
        void loadAndRenderAlerts();
    } catch (err) {
        console.error('Failed to render risk list', err);
        listEl.replaceChildren();
        const errEl = appendTextElement(listEl, 'div', `NICHT VERFÜGBAR · Risiko-API nicht erreichbar (${err instanceof Error ? err.message : 'unbekannter Fehler'}).`, 'gw-risk-empty');
        errEl.style.color = 'var(--vgt-red)';
    }
}

export function renderBilateralTensionsHUD() {
    const listEl = document.getElementById("gw-tension-hud-list");
    if (!listEl) return;
    listEl.replaceChildren();

    const relations = Array.isArray(sharedGeoManager?.links) ? sharedGeoManager.links : [];
    if (relations.length === 0) {
        appendTextElement(listEl, 'div', 'KEINE DATEN · Keine evidenzgestützten gerichteten Beziehungen im gewählten Zeitfenster gemeldet.', 'gw-risk-empty');
        return;
    }
    relations.forEach(t => {
        // SHADOW relations carry a 0..100 confidence; a missing one is unassessed, not 0 %.
        const tensionConfidence = percentFromInteger(t.confidence);
        const item = document.createElement('div');
        item.className = 'gw-risk-item';
        item.style.cursor = 'pointer';
        item.setAttribute('role', 'button');
        item.setAttribute('tabindex', '0');
        item.setAttribute('aria-label', `Spannung ${t.origin_name} nach ${t.target_name}: ${formatPercent(tensionConfidence)} · ${t.category}. Enter fokussiert die Region.`);
        let color = 'var(--vgt-green)';
        if (tensionConfidence !== null && tensionConfidence > 80) color = 'var(--vgt-red)';
        else if (tensionConfidence !== null && tensionConfidence > 60) color = 'var(--vgt-orange)';

        const top = document.createElement('div');
        top.className = 'gw-risk-item-top';
        const name = document.createElement('span');
        name.className = 'gw-risk-item-name';
        name.textContent = `${t.origin_name} → ${t.target_name}`;
        const score = document.createElement('span');
        score.style.color = color;
        score.textContent = `${formatPercent(tensionConfidence)} · ${t.category}`;
        top.append(name, score);

        const bar = document.createElement('div');
        bar.className = 'gw-risk-bar';
        const fill = document.createElement('div');
        fill.className = 'gw-risk-bar-fill';
        fill.style.width = `${tensionConfidence ?? 0}%`;
        fill.style.background = color;
        fill.style.boxShadow = `0 0 5px ${color}`;
        bar.appendChild(fill);

        const driver = document.createElement('div');
        driver.className = 'gw-risk-driver';
        driver.textContent = `STATUS: ${t.assessment_status || 'NICHT VERFÜGBAR'} · ${t.attribution_status || 'NICHT VERFÜGBAR'}`;

        const details = document.createElement('div');
        details.className = 'gw-risk-driver';
        details.style.opacity = '0.85';
        details.textContent = `${t.action || 'AKTION NICHT VERFÜGBAR'} · ${t.assessment || 'KEINE ZUSÄTZLICHE BEWERTUNG'} · ${Array.isArray(t.evidence_ids) ? t.evidence_ids.length : 0} Evidenzen`;

        item.append(top, bar, driver, details);

        item.addEventListener('click', () => {
            const midLat = (Number(t.origin?.lat) + Number(t.target?.lat)) / 2;
            const midLon = (Number(t.origin?.lon) + Number(t.target?.lon)) / 2;
            if (sharedGeoManager) {
                sharedGeoManager.flyTo(midLat, midLon, 750000, -45, 0);
            }
        });
        item.addEventListener('keydown', (event) => {
            if (event.key === 'Enter' || event.key === ' ') {
                event.preventDefault();
                item.click();
            }
        });

        listEl.appendChild(item);
    });
}

export function wireTensionTabs() {
    const tabCountries = document.getElementById('gw-tab-risk-countries');
    const tabTensions = document.getElementById('gw-tab-risk-tensions');
    const listCountries = document.getElementById('gw-risk-hud-list');
    const listTensions = document.getElementById('gw-tension-hud-list');

    if (!tabCountries || !tabTensions || tabCountries._gwBound) return;
    tabCountries._gwBound = true;

    tabCountries.addEventListener('click', () => {
        tabCountries.classList.add('active');
        tabCountries.style.color = 'var(--vgt-cyan)';
        tabCountries.setAttribute('aria-selected', 'true');
        tabTensions.classList.remove('active');
        tabTensions.style.color = 'var(--vgt-text-dim)';
        tabTensions.setAttribute('aria-selected', 'false');
        if (listCountries) listCountries.classList.remove('hidden');
        if (listTensions) listTensions.classList.add('hidden');
    });

    tabTensions.addEventListener('click', () => {
        tabTensions.classList.add('active');
        tabTensions.style.color = 'var(--vgt-cyan)';
        tabTensions.setAttribute('aria-selected', 'true');
        tabCountries.classList.remove('active');
        tabCountries.style.color = 'var(--vgt-text-dim)';
        tabCountries.setAttribute('aria-selected', 'false');
        if (listTensions) listTensions.classList.remove('hidden');
        if (listCountries) listCountries.classList.add('hidden');
        renderBilateralTensionsHUD();
    });
}
