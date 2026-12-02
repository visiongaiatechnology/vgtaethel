// STATUS: DIAMANT VGT SUPREME
// SHADOW OSINT data orchestration and rendering.
//
// Data honesty rules encoded here:
//   - intercepts are unassessed collector output, dossiers are model inference;
//     the backend authority label of every surface is rendered verbatim,
//   - every list states its filter, window, authority and evidence resolution,
//   - an empty result names the reason from meta.data_gaps instead of faking data,
//   - the conflict globe receives only the filtered, evidence-bound rows through the
//     existing ShadowCommandGlobe API. The map panel hosts CESIUM // 3D GEOINT; when
//     Cesium/WebGL2 cannot initialise, ShadowCommandGlobe mounts the shared 2D
//     fallback in the same #shadow-conflict-globe host and this module does not
//     interfere with it.
//   - the LATEST INTERCEPTS stream is fed by the bounded /query/items endpoint, never
//     by dumping the complete retained buffer.
//
// Operator-visible labels built by shadow_panels.js are pinned by the repository
// static test through this entry module: the header classification is
// "V5.0 // LOCAL SOVEREIGN" and the destructive action is "ALLES LÖSCHEN".

import { ShadowCommandGlobe } from './shadow_globe.js';
import { shadowState, controls, SHADOW_API, SHADOW_PAGE_SIZE, el, button, record, request, jsonRequest, downloadResponse, flash } from './shadow_store.js';
import { buildShadowUI, activateTab, readTacticalFilters, readArchiveFilters, readStreamFilters } from './shadow_panels.js';
import {
    shadowRegionQuery, shadowLinkQuery, shadowItemQuery, shadowReportQuery, shadowArchiveSummary,
    shadowAuthorityLabel, shadowEvidenceLabel, shadowEmptyState, shadowPagerLabel, shadowFilterSummary
} from './shadow_filters.js';

let initialized = false;
let commandGlobe = null;

const actions = {
    refresh: () => void refreshShadowOSINT(),
    collect: () => void collectShadow(),
    analyze: daily => void analyzeShadow(daily),
    selectModel: modelID => void persistShadowModel(modelID),
    toggleAutonomy: () => void toggleShadowAutonomy(),
    clearData: () => void clearShadowData(),
    saveDoctrine: () => void saveDoctrine(),
    saveNewSource: fields => void saveNewSource(fields),
    exportLinks: format => void exportLinks(format),
    exportCurrent: (format, reportID) => void exportCurrent(format, reportID),
    inspectRow: (kind, row) => void inspectRow(kind, row),
    openReport: reportID => void openReport(reportID)
};

export function initShadowOSINT() {
    if (initialized || !document.getElementById('view-shadow')) return; initialized = true; buildShadowUI(actions);
    const refreshWhenVisible = () => { const view = document.getElementById('view-shadow'); if (view && !view.classList.contains('hidden')) void refreshShadowOSINT(); window.setTimeout(refreshWhenVisible, document.hidden ? 30000 : 8000); };
    window.setTimeout(refreshWhenVisible, 5000);
    window.addEventListener('aethel:shadow-open-report', event => void openReport(String(event.detail?.reportID || '')));
    const mapWrap = document.querySelector('#shadow-map-panel .shadow-map-wrap');
    if (mapWrap && mapWrap.querySelector('#shadow-conflict-globe')) {
        try { commandGlobe = new ShadowCommandGlobe(mapWrap, renderGlobeSelection); commandGlobe.start(); }
        catch (error) { flash(`GLOBE UNAVAILABLE: ${error.message}`, 'error'); }
    }
}

export async function refreshShadowOSINT() {
    if (!initialized) initShadowOSINT();
    const filters = readTacticalFilters(); const archive = readArchiveFilters(); const stream = readStreamFilters();
    const latest = shadowState.reports[0]?.id || '';
    const requests = {
        status: request('/status'), cache: request('/query/cache'), sources: request('/sources'), prompt: request('/prompt'),
        models: fetch('/v1/models').then(res => res.ok ? res.json() : []).then(d => Array.isArray(d) ? d : (Array.isArray(d?.models) ? d.models : [])).catch(() => []),
        regions: request('/query/regions' + shadowRegionQuery(filters)), links: request('/query/links' + shadowLinkQuery(filters)),
        reports: request('/query/reports' + shadowReportQuery(archive, SHADOW_PAGE_SIZE, shadowState.archiveOffset)),
        items: request('/query/items' + shadowItemQuery(stream, SHADOW_PAGE_SIZE, shadowState.streamOffset))
    };
    const values = {}; const errors = [];
    await Promise.all(Object.entries(requests).map(async ([key, promise]) => {
        try { values[key] = await promise; } catch (error) { errors.push(`${key}: ${error.message}`); values[key] = null; }
    }));
    if (values.status) shadowState.status = values.status;
    if (values.cache) shadowState.cache = values.cache;
    if (values.sources) shadowState.sources = values.sources.sources || [];
    if (values.regions) { shadowState.regions = values.regions.regions || []; shadowState.regionMeta = values.regions.meta || null; }
    if (values.links) { shadowState.conflictLinks = values.links.links || values.links.conflict_links || []; shadowState.linkMeta = values.links.meta || null; }
    if (values.reports) { shadowState.reports = values.reports.reports || []; shadowState.reportMeta = values.reports.meta || null; }
    if (values.items) { shadowState.items = values.items.items || []; shadowState.itemMeta = values.items.meta || null; }
    if (latest && (!shadowState.latestReport || shadowState.latestReport.id !== latest)) {
        try { shadowState.latestReport = (await request('/report?id=' + encodeURIComponent(latest))).report || null; } catch (error) { errors.push('latest dossier: ' + error.message); }
    }
    renderModelPicker(values.models);
    renderStatus(); renderCache(); renderRegions(); renderConflictLinks(); renderStream(); renderReports(); renderForecastMatrix(); renderLatestDossiers(); renderSources(); renderGlobeSelection(shadowState.selection);
    const prompt = document.getElementById('shadow-system-prompt');
    if (prompt && values.prompt && document.activeElement !== prompt) prompt.value = values.prompt.system_prompt || '';
    if (commandGlobe) commandGlobe.setData(shadowState.regions, shadowState.conflictLinks);
    if (errors.length) flash(`PARTIAL SHADOW SYNC // ${errors.join(' // ')}`, 'error');
    else if (shadowState.status.last_analysis_error) flash(`LAST ANALYSIS FAILED: ${shadowState.status.last_analysis_error}`, 'error');
    else if (shadowState.status.analysis_running) flash(`SHADOW analysis running with ${shadowState.status.analysis_model_id || 'selected core'}…`);
    else flash('SHADOW command fabric synchronized.', 'success');
}

function selectedShadowModelID() {
    const picker = document.getElementById('shadow-model-select');
    if (picker && picker.value) return picker.value;
    if (shadowState.status?.preferred_model_id) return shadowState.status.preferred_model_id;
    if (shadowState.status?.autonomy_model_id) return shadowState.status.autonomy_model_id;
    try { const saved = localStorage.getItem('aethel.shadow.model'); if (saved) return saved; } catch (_) {}
    return document.getElementById('model-dropdown')?.value || '';
}

function renderModelPicker(models) {
    const picker = document.getElementById('shadow-model-select');
    if (!picker) return;
    const raw = Array.isArray(models) ? models : (Array.isArray(models?.models) ? models.models : []);
    const list = raw.filter(m => m && typeof m.id === 'string' && m.id.trim());
    if (!list.length) return;
    const preferred = shadowState.status?.preferred_model_id || shadowState.status?.autonomy_model_id || localStorage.getItem('aethel.shadow.model') || document.getElementById('model-dropdown')?.value || '';
    const prevValue = picker.value;
    picker.replaceChildren();
    const groups = new Map();
    list.forEach(m => {
        const key = String(m.provider || 'Andere').toUpperCase();
        if (!groups.has(key)) groups.set(key, []);
        groups.get(key).push(m);
    });
    for (const [providerName, items] of groups.entries()) {
        const group = document.createElement('optgroup');
        group.label = providerName;
        items.forEach(m => {
            const option = document.createElement('option');
            option.value = m.id;
            option.textContent = `${m.name || m.id} (${m.provider || 'KI'})`;
            group.append(option);
        });
        picker.append(group);
    }
    const target = [preferred, prevValue, list[0].id].find(id => id && list.some(m => m.id === id)) || list[0].id;
    picker.value = target;
}

async function persistShadowModel(modelID) {
    const clean = String(modelID || '').trim();
    try { localStorage.setItem('aethel.shadow.model', clean); } catch (_) {}
    try {
        const status = await jsonRequest('/model', 'PUT', { model_id: clean });
        shadowState.status = { ...shadowState.status, ...status };
        flash(`SHADOW Analyse-Modell gesetzt: ${clean || 'AUTO'}`, 'success');
    } catch (error) { flash(`SHADOW-Modell konnte nicht gespeichert werden: ${error.message}`, 'error'); }
}

function renderStatus() {
    const status = shadowState.status;
    const values = { sources: status.sources || 0, enabled: status.enabled_sources || 0, pending: status.pending_items || 0, processed: status.processed_items || 0, reports: shadowState.reportMeta?.total ?? (status.reports || 0), regions: shadowState.regions.length };
    Object.entries(values).forEach(([id, value]) => { const node = document.getElementById(`shadow-metric-${id}`); if (node) node.textContent = String(value); });
    const bar = document.getElementById('shadow-progress-bar');
    if (bar) bar.style.width = `${Math.min(100, ((status.pending_items || 0) / (status.batch_min || 40)) * 100)}%`;
    const label = document.getElementById('shadow-progress-label');
    const windowLabel = `${status.intake_window_hours || 24}H WINDOW // ${status.context_dossiers || 0} CONTEXT DOSSIERS`;
    if (label) label.textContent = status.analysis_running ? `AI ANALYSIS RUNNING // ${status.analysis_model_id || 'SELECTED CORE'} // ${windowLabel}` : `${status.pending_items || 0} / ${status.batch_min || 40} ITEMS // ACCUMULATING // ${windowLabel}`;
    const analyze = document.getElementById('shadow-analyze');
    if (analyze) { analyze.disabled = (status.pending_items || 0) < (status.batch_min || 40) || Boolean(status.analysis_running); analyze.title = analyze.disabled ? `At least ${status.batch_min || 40} pending items from the last ${status.intake_window_hours || 24} hours are required.` : 'Start one evidence-bound batch.'; }
    const autonomy = document.getElementById('shadow-autonomy');
    if (autonomy) { autonomy.textContent = `AUTONOMY: ${status.autonomy_enabled ? 'ON' : 'OFF'}`; autonomy.classList.toggle('active', Boolean(status.autonomy_enabled)); autonomy.setAttribute('aria-pressed', String(Boolean(status.autonomy_enabled))); }
    const clear = document.getElementById('shadow-clear-data');
    if (clear) clear.disabled = Boolean(status.analysis_running || status.collection_running);
}

function renderCache() {
    const body = document.getElementById('shadow-cache-body'); if (!body) return;
    const cache = shadowState.cache || {}; const reports = cache.reports || {}; const buffer = cache.buffer || {}; const sources = cache.sources || {};
    const kinds = Object.entries(reports.by_kind || {}).map(([kind, count]) => `${kind}=${count}`).join(' ') || '—';
    const lines = [
        `AUTHORITY ${shadowAuthorityLabel(cache.authority)} // GENERATED ${cache.generated_at ? new Date(cache.generated_at).toLocaleString() : '—'} // ${cache.from_cache ? 'CACHE HIT' : 'FRESH COMPUTE'} // TTL ${cache.ttl_seconds || 0}s`,
        `SOURCES ${sources.healthy || 0}/${sources.total || 0} HEALTHY // ${sources.erroring || 0} ERRORING // ${sources.never_fetched || 0} NEVER FETCHED`,
        `BUFFER ${buffer.total || 0} RETAINED // ${buffer.pending || 0} PENDING // ${buffer.processed || 0} PROCESSED // ${buffer.stale || 0} STALE // ${buffer.intake_window_hours || 24}H WINDOW // LIMIT ${buffer.retention_limit || 0}`,
        `DOSSIERS ${reports.total || 0} (${kinds}) // EVIDENCE ${reports.evidence_resolved || 0}/${reports.evidence_records || 0} RESOLVED // ${reports.evidence_unresolved || 0} UNRESOLVED IN ${reports.reports_with_unresolved_evidence || 0} DOSSIER(S)`,
        `STATE FINGERPRINT ${cache.state_fingerprint ? cache.state_fingerprint.slice(0, 16) : '—'}`,
        `SCOPE: ${cache.scope || 'NOT STATED'}`
    ];
    const gaps = Array.isArray(cache.data_gaps) ? cache.data_gaps : [];
    body.replaceChildren(...lines.map(line => el('div', '', line)), ...(gaps.length ? [el('div', 'shadow-empty', 'DATA GAPS // ' + gaps.join(' // '))] : []));
}

function regionColor(region) {
    if (region.conflict_level === 'WAR') return '#ff244d';
    if (region.conflict_level === 'ESCALATION') return '#ff7a2f';
    if (region.conflict_level === 'TENSION') return '#e6c84c';
    return '#38c878';
}

function renderRegions() {
    const list = document.getElementById('shadow-region-list'); if (!list) return;
    list.replaceChildren();
    if (controls.summary) controls.summary.textContent = `${shadowFilterSummary(readTacticalFilters())} // ${shadowState.regionMeta ? shadowPagerLabel(shadowState.regionMeta) : 'NO RESULT'}`;
    list.append(el('div', 'shadow-record-meta', shadowState.regionMeta ? shadowAuthorityLabel(shadowState.regionMeta.authority) : 'AUTHORITY NOT STATED'));
    if (!shadowState.regions.length) { list.append(el('div', 'shadow-empty', shadowEmptyState('regions', shadowState.regionMeta, readTacticalFilters()))); return; }
    shadowState.regions.forEach(region => {
        const row = record(region.region_name, [`SECURITY ${region.security_score}/100`, region.conflict_level, `CONF ${region.confidence}%`, region.trend, shadowEvidenceLabel(region.evidence), `DOSSIER ${new Date(region.report_created_at).toLocaleString()}`], region.assessment);
        row.style.borderLeftColor = regionColor(region); row.tabIndex = 0;
        row.querySelector('.shadow-record-meta')?.append(button('INSPECT', () => actions.inspectRow('region', region)));
        const select = () => renderGlobeSelection({ type: 'region', value: region });
        row.addEventListener('click', select); row.addEventListener('keydown', event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); select(); } });
        list.append(row);
    });
}

function renderConflictLinks() {
    const list = document.getElementById('shadow-conflict-list'); if (!list) return;
    list.replaceChildren();
    const meta = shadowState.linkMeta;
    list.append(el('div', 'shadow-record-meta', meta ? `${shadowAuthorityLabel(meta.authority)} // ${shadowPagerLabel(meta)}` : 'AUTHORITY NOT STATED'));
    if (!shadowState.conflictLinks.length) { list.append(el('div', 'shadow-empty', shadowEmptyState('links', meta, readTacticalFilters()))); return; }
    shadowState.conflictLinks.forEach(link => {
        const row = record(`${link.attacker_name}  →  ${link.target_name}`, [link.action, `CONF ${link.confidence}%`, shadowEvidenceLabel(link.evidence), `DOSSIER ${new Date(link.report_created_at).toLocaleString()}`], link.assessment);
        row.classList.add(link.action === 'MILITARY_SUPPORT' ? 'shadow-vector-support' : 'shadow-vector-hostile'); row.tabIndex = 0;
        row.querySelector('.shadow-record-meta')?.append(button('INSPECT', () => actions.inspectRow('link', link)));
        const select = () => renderGlobeSelection({ type: 'link', value: link });
        row.addEventListener('click', select); row.addEventListener('keydown', event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); select(); } });
        list.append(row);
    });
}

function renderGlobeSelection(selection) {
    shadowState.selection = selection || null;
    const node = document.getElementById('shadow-globe-selection'); if (!node) return;
    if (!selection?.value) { node.textContent = 'SELECT A REGION OR CONFLICT VECTOR'; return; }
    const value = selection.value;
    const lines = selection.type === 'link'
        ? [`${value.action} // MODEL INFERENCE`, `${value.attacker_name} → ${value.target_name}`, value.assessment || 'No assessment supplied.', `ATTACKER ${value.attacker_latitude}/${value.attacker_longitude} → TARGET ${value.target_latitude}/${value.target_longitude}`, `CONFIDENCE ${value.confidence}% // ${shadowEvidenceLabel(value.evidence)} // DOSSIER ${value.report_id || '—'} (${value.report_kind || '—'})`]
        : [`${value.conflict_level} // MODEL INFERENCE`, value.region_name, value.assessment || 'No assessment supplied.', `SECURITY ${value.security_score}/100 // CONFIDENCE ${value.confidence}% // TREND ${value.trend}`, `${value.latitude}/${value.longitude} // ${shadowEvidenceLabel(value.evidence)} // DOSSIER ${value.report_id || '—'} (${value.report_kind || '—'})`];
    node.replaceChildren(...lines.map((line, index) => el(index === 1 ? 'strong' : 'p', index === 0 ? 'shadow-selection-kicker' : '', line)));
    node.append(button('OPEN DOSSIER', () => actions.openReport(value.report_id || '')));
}

function renderStream() {
    const list = document.getElementById('shadow-stream-list'); if (!list) return;
    list.replaceChildren();
    if (controls.streamPager) controls.streamPager.textContent = shadowState.itemMeta ? `${shadowPagerLabel(shadowState.itemMeta)} // ${shadowAuthorityLabel(shadowState.itemMeta.authority)}` : 'NO RESULT';
    if (!shadowState.items.length) { list.append(el('div', 'shadow-empty', shadowEmptyState('items', shadowState.itemMeta, readStreamFilters()))); return; }
    shadowState.items.forEach(item => {
        const sourceState = item.source_in_registry ? (item.source_state || 'NEVER FETCHED') : 'SOURCE NOT IN REGISTRY';
        const row = record(item.title, [item.source_name, item.domain, String(item.status).toUpperCase(), item.fresh ? 'FRESH' : 'STALE', sourceState, new Date(item.published_at || item.collected_at).toLocaleString()], item.summary || 'No summary supplied by the collector.');
        if (item.source_note) row.append(el('div', 'shadow-record-meta', item.source_note));
        if (item.url) { const link = el('a', 'shadow-record-meta', item.url); link.href = item.url; link.target = '_blank'; link.rel = 'noopener noreferrer'; row.append(link); }
        list.append(row);
    });
}

function renderReports() {
    const list = document.getElementById('shadow-report-list'); if (!list) return;
    list.replaceChildren();
    const meta = shadowState.reportMeta;
    if (controls.archivePager) controls.archivePager.textContent = `${shadowPagerLabel(meta || {})} // ${shadowArchiveSummary(readArchiveFilters())}`;
    if (controls.archivePrev) controls.archivePrev.disabled = !meta || meta.offset <= 0;
    if (controls.archiveNext) controls.archiveNext.disabled = !meta || !meta.has_more;
    list.append(el('div', 'shadow-record-meta', meta ? shadowAuthorityLabel(meta.authority) : 'AUTHORITY NOT STATED'));
    if (!shadowState.reports.length) { list.append(el('div', 'shadow-empty', shadowEmptyState('reports', meta, readArchiveFilters()))); return; }
    shadowState.reports.forEach(summary => {
        const row = record(`${summary.kind === 'daily' ? 'MASTER // ' : ''}${summary.threat_level} // ${new Date(summary.created_at).toLocaleString()}`, [`${summary.items_analyzed} ITEMS`, `${summary.regions} REGIONS`, `${summary.conflict_links} VECTORS`, `${summary.forecast_matrix} FORECASTS`, shadowEvidenceLabel(summary.evidence), ...(summary.source_names || []).slice(0, 3)], `${summary.summary}${summary.summary_truncated ? ' …' : ''}`);
        const rowActions = el('div', 'shadow-actions');
        rowActions.append(button('READ', () => actions.openReport(summary.id)), button('JSON', () => actions.exportCurrent('json', summary.id)), button('MD', () => actions.exportCurrent('markdown', summary.id)));
        row.append(rowActions); list.append(row);
    });
}

function renderLatestDossiers() {
    const list = document.getElementById('shadow-latest-dossier-list'); if (!list) return;
    list.replaceChildren();
    const reports = shadowState.reports.slice(0, 6);
    if (!reports.length) { list.append(el('div', 'shadow-empty', shadowEmptyState('reports', shadowState.reportMeta, readArchiveFilters()))); return; }
    reports.forEach((summary, index) => {
        const details = el('details', 'shadow-dossier-disclosure'); details.open = index === 0;
        const head = el('summary'); head.append(el('strong', '', `${summary.kind === 'daily' ? 'MASTER // ' : ''}${summary.threat_level}`), el('span', '', `${new Date(summary.created_at).toLocaleString()} // ${summary.items_analyzed} ITEMS // ${shadowEvidenceLabel(summary.evidence)}`));
        const rowActions = el('div', 'shadow-actions'); rowActions.append(button('OPEN ARCHIVE', () => actions.openReport(summary.id)), button('JSON', () => actions.exportCurrent('json', summary.id)), button('MD', () => actions.exportCurrent('markdown', summary.id)));
        details.append(head, el('div', 'shadow-dossier-preview', `${summary.summary}${summary.summary_truncated ? ' …' : ''}`), rowActions); list.append(details);
    });
}

function formatMarketPrice(point) {
    if (!Number.isFinite(Number(point.price))) return '—';
    return new Intl.NumberFormat(undefined, { maximumFractionDigits: Number(point.price) < 10 ? 4 : 2 }).format(Number(point.price));
}

function renderForecastMatrix() {
    const market = document.getElementById('shadow-market-snapshot'); const list = document.getElementById('shadow-forecast-list');
    if (!market || !list) return;
    market.replaceChildren(); list.replaceChildren();
    const report = shadowState.latestReport;
    if (!report) { market.append(el('div', 'shadow-empty', 'NO SEALED DOSSIER // NO MARKET PULSE SNAPSHOT TO SHOW')); list.append(el('div', 'shadow-empty', 'AWAITING FIRST EVIDENCE-BOUND DOSSIER')); return; }
    const priority = ['BTC', 'GOLD', 'BRENT', 'WTI', 'ETH', 'SP500', 'NASDAQ', 'DAX', 'EURUSD', 'USDJPY'];
    const points = (report.market_snapshot || []).slice().sort((a, b) => priority.indexOf(a.symbol) - priority.indexOf(b.symbol));
    if (!points.length) market.append(el('div', 'shadow-empty', 'DOSSIER CONTAINS NO MARKET PULSE SNAPSHOT'));
    points.forEach(point => {
        const card = el('article', 'shadow-market-point'); const change = Number(point.change_24h_percent) || 0;
        card.dataset.direction = change > 0 ? 'up' : change < 0 ? 'down' : 'flat';
        card.append(el('strong', '', point.symbol), el('span', '', `${formatMarketPrice(point)} ${point.currency || ''}`), el('small', '', `${change >= 0 ? '+' : ''}${change.toFixed(2)}% / 24H // CAPTURED ${new Date(point.observed_at).toLocaleString()}`));
        market.append(card);
    });
    const forecasts = report.forecast_matrix || [];
    if (!forecasts.length) { list.append(el('div', 'shadow-empty', 'DOSSIER CONTAINS NO FORECAST MATRIX')); return; }
    forecasts.forEach(forecast => {
        const card = el('article', 'shadow-forecast-card'); card.dataset.direction = String(forecast.direction || '').toLowerCase();
        const head = el('div', 'shadow-forecast-head'); head.append(el('strong', '', forecast.sector || 'SCENARIO'), el('span', '', `${forecast.horizon || '—'} // ${forecast.probability || 0}%`));
        const instruments = (forecast.instruments || []).join(' · ');
        card.append(head, el('div', 'shadow-forecast-direction', `${forecast.direction || 'SCENARIO'}${instruments ? ` // ${instruments}` : ''}`), el('p', '', forecast.prediction || ''), el('small', '', `${forecast.evidence_ids?.length || 0} EVIDENCE IDS // SCENARIO, NOT CERTAINTY`));
        list.append(card);
    });
}

function sourceHealthLine(source) {
    const parts = [source.enabled ? 'ENABLED' : 'DISABLED', source.last_state ? source.last_state.toUpperCase() : 'NEVER FETCHED', source.last_fetch ? new Date(source.last_fetch).toLocaleString() : 'NO FETCH RECORDED'];
    if (source.last_error) parts.push(`ERROR: ${source.last_error}`); else parts.push('NO ERROR RECORDED');
    return parts;
}

function renderSources() {
    const list = document.getElementById('shadow-source-list'); if (!list) return;
    list.replaceChildren();
    if (!shadowState.sources.length) { list.append(el('div', 'shadow-empty', shadowEmptyState('sources', null, null))); return; }
    shadowState.sources.forEach(source => {
        const row = el('div', 'shadow-source-row'); const name = el('input', 'shadow-input'); name.value = source.name;
        const url = el('input', 'shadow-input'); url.type = 'url'; url.value = source.url;
        const kind = el('select', 'shadow-select'); ['rss', 'telegram', 'web'].forEach(value => { const option = el('option', '', value.toUpperCase()); option.value = value; option.selected = source.type === value; kind.append(option); });
        const domainInput = el('input', 'shadow-input shadow-source-domain'); domainInput.value = source.domain;
        const enabled = el('input', 'shadow-toggle'); enabled.type = 'checkbox'; enabled.checked = source.enabled; enabled.title = 'Enabled';
        const health = el('div', 'shadow-record-meta'); sourceHealthLine(source).forEach(line => health.append(el('span', '', line)));
        const rowActions = el('div', 'shadow-actions'); rowActions.append(button('SAVE', () => void updateSource(source, name, url, kind, domainInput, enabled)), button('DELETE', () => void deleteSource(source.id)));
        row.append(name, url, kind, domainInput, enabled, health, rowActions); list.append(row);
    });
}

function reportText(report) {
    const vectors = (report.conflict_links || []).map(link => `${link.attacker_name} → ${link.target_name} // ${link.action} // CONF ${link.confidence}%\n${link.assessment}`).join('\n\n') || '—';
    const forecasts = (report.forecast_matrix || []).map(item => `${item.sector} // ${item.horizon} // ${item.direction || 'SCENARIO'} // ${item.probability}%\n${(item.instruments || []).join(' · ')}\n${item.prediction}`).join('\n\n') || '—';
    const markets = (report.market_snapshot || []).map(item => `${item.symbol} // ${formatMarketPrice(item)} ${item.currency || ''} // ${(Number(item.change_24h_percent) || 0).toFixed(2)}% / 24H`).join('\n') || '—';
    const regions = (report.regions || []).map(region => `${region.region_name} // ${region.conflict_level} // SECURITY ${region.security_score}/100 // CONF ${region.confidence}% // ${region.trend}\n${region.assessment}`).join('\n\n') || '—';
    return `THREAT: ${report.threat_level}\nKIND: ${report.kind || '—'}\nITEMS: ${report.items_analyzed}\nCREATED: ${new Date(report.created_at).toLocaleString()}\nSHA-256: ${report.content_sha256}\n\nEXECUTIVE SUMMARY\n${report.summary}\n\nTACTICAL SITUATION\n${report.situation}\n\nCUI BONO\n${report.cui_bono}\n\nSTRATEGIC REALITY\n${report.strategic_reality}\n\nDIVERGENCES\n${report.divergences || '—'}\n\nCONFIRMED VECTORS\n${report.confirmed_vectors || '—'}\n\nREGIONAL ASSESSMENTS\n${regions}\n\nDIRECTED CONFLICT VECTORS\n${vectors}\n\n72H FORECAST MATRIX\n${forecasts}\n\nSPHERE MARKET PULSE SNAPSHOT\n${markets}`;
}

function provenanceText(provenance) {
    if (!provenance) return 'NO PROVENANCE RETURNED BY THE BACKEND.';
    const evidence = provenance.evidence || { items: [] };
    const lines = [`AUTHORITY: ${shadowAuthorityLabel(provenance.authority)}`, `EVIDENCE: ${evidence.resolved || 0}/${evidence.total || 0} RESOLVED // ${evidence.unresolved || 0} UNRESOLVED`, evidence.note || '', `INTEGRITY: ${provenance.integrity || 'NOT STATED'}`];
    (evidence.items || []).forEach(ref => lines.push(`- ${ref.id} [${ref.status}] ${ref.source_name || ref.source_id || '—'} ${ref.published_at ? new Date(ref.published_at).toLocaleString() : ''} ${ref.title || ref.reason || ''}`));
    (provenance.sources || []).forEach(source => lines.push(`SOURCE ${source.name} (${source.domain || '—'}): ${source.enabled ? 'ENABLED' : 'DISABLED'} // ${String(source.last_state || 'never fetched').toUpperCase()} // REFERENCED ${source.referenced_items}${source.last_error ? ' // ERROR ' + source.last_error : ''}${source.in_registry === false ? ' // NOT IN REGISTRY' : ''}`));
    (provenance.caveats || []).forEach(caveat => lines.push(`CAVEAT: ${caveat}`));
    return lines.filter(Boolean).join('\n');
}

function renderDetail(title, bodyText, provenance) {
    const body = document.getElementById('shadow-report-body'); const provenanceNode = document.getElementById('shadow-report-provenance');
    if (body) body.textContent = title + '\n\n' + bodyText;
    if (provenanceNode) provenanceNode.textContent = provenanceText(provenance);
}

async function openReport(reportID) {
    activateTab('reports');
    if (!reportID) { renderDetail('REPORT READER', 'No dossier selected. Pick a dossier from the archive.', null); return; }
    try {
        const detail = await request('/report?id=' + encodeURIComponent(reportID));
        renderDetail(`SHADOW DOSSIER ${detail.report.id}`, reportText(detail.report), detail.provenance);
        shadowState.currentReportID = detail.report.id;
        sessionStorage.removeItem('aethel.shadow.openReport');
    } catch (error) { flash(`DOSSIER READ FAILED: ${error.message}`, 'error'); }
}

async function inspectRow(kind, row) {
    activateTab('reports'); renderGlobeSelection({ type: kind, value: row });
    const title = kind === 'region' ? `REGION ${row.region_name}` : `${row.attacker_name} → ${row.target_name} (${row.action})`;
    const fields = Object.entries(row).map(([key, value]) => `${key}: ${Array.isArray(value) ? value.join(', ') : String(value)}`).join('\n');
    shadowState.currentReportID = row.report_id || '';
    let provenance = null;
    try { if (row.report_id) provenance = (await request('/report?id=' + encodeURIComponent(row.report_id))).provenance; }
    catch (error) { provenance = { caveats: [`provenance unavailable: ${error.message}`] }; }
    renderDetail(title, fields, provenance);
}

async function exportCurrent(format, reportID) {
    const id = reportID || shadowState.currentReportID;
    if (!id) { flash('EXPORT FAILED: no dossier is open.', 'error'); return; }
    try {
        const response = await fetch(`${SHADOW_API}/export/report?id=${encodeURIComponent(id)}&format=${encodeURIComponent(format)}`);
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        await downloadResponse(response, `shadow-${id}.${format === 'markdown' ? 'md' : 'json'}`);
        flash(`Dossier export (${format}) downloaded with provenance.`, 'success');
    } catch (error) { flash(`EXPORT FAILED: ${error.message}`, 'error'); }
}

async function exportLinks(format) {
    try {
        const query = shadowLinkQuery(readTacticalFilters());
        const response = await fetch(`${SHADOW_API}/export/links${query}${query ? '&' : '?'}format=${encodeURIComponent(format)}`);
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        await downloadResponse(response, `shadow-vectors.${format === 'markdown' ? 'md' : 'json'}`);
        flash(`Vector export (${format}) downloaded with provenance.`, 'success');
    } catch (error) { flash(`VECTOR EXPORT FAILED: ${error.message}`, 'error'); }
}

async function collectShadow() {
    const node = document.getElementById('shadow-collect'); if (node) node.disabled = true;
    flash('Collecting next bounded source rotation…');
    try { const result = await jsonRequest('/collect', 'POST', { source_limit: 8 }); flash(`${result.added} new intercepts collected.`, 'success'); await refreshShadowOSINT(); }
    catch (error) { flash(`Collection failed: ${error.message}`, 'error'); }
    finally { if (node) node.disabled = false; }
}

async function analyzeShadow(daily) {
    const node = document.getElementById(daily ? 'shadow-daily' : 'shadow-analyze'); const state = document.getElementById('shadow-analysis-state');
    if (node) node.disabled = true;
    if (state) { state.dataset.level = 'running'; state.textContent = daily ? 'DAILY MASTER SYNTHESIS RUNNING' : 'MANUAL 40–60 ITEM ANALYSIS RUNNING'; }
    flash(daily ? 'Generating daily master synthesis…' : 'Analyzing evidence-bound 40–60 item batch…');
    try {
        const report = await jsonRequest(daily ? '/daily' : '/analyze', 'POST', { model_id: selectedShadowModelID() });
        if (state) { state.dataset.level = 'ready'; state.textContent = `DOSSIER GENERATED // ${report.items_analyzed} ITEMS`; }
        flash(`SHADOW ${report.kind} dossier generated.`, 'success'); await refreshShadowOSINT(); activateTab('reports'); await openReport(report.id);
    } catch (error) { if (state) { state.dataset.level = 'error'; state.textContent = `ANALYSIS FAILED // ${error.message}`; } flash(`Analysis failed: ${error.message}`, 'error'); }
    finally { if (node) node.disabled = false; }
}

async function toggleShadowAutonomy() {
    const node = document.getElementById('shadow-autonomy'); if (node) node.disabled = true;
    try {
        const status = await jsonRequest('/autonomy', 'PUT', { enabled: !shadowState.status.autonomy_enabled, model_id: selectedShadowModelID() });
        shadowState.status = { ...shadowState.status, ...status }; renderStatus();
        flash(`SHADOW autonomy ${status.autonomy_enabled ? 'armed' : 'disarmed'}.`, 'success');
    } catch (error) { flash(`Autonomy change failed: ${error.message}`, 'error'); }
    finally { if (node) node.disabled = false; }
}

async function saveNewSource(fields) {
    try { await jsonRequest('/sources', 'POST', { name: fields.name.value.trim(), url: fields.url.value.trim(), type: fields.kind.value, domain: fields.domain.value.trim() || 'military', enabled: true, priority: 3 }); fields.name.value = ''; fields.url.value = ''; await refreshShadowOSINT(); flash('Source added.', 'success'); }
    catch (error) { flash(`Source rejected: ${error.message}`, 'error'); }
}

async function updateSource(source, name, url, kind, domain, enabled) {
    try { await jsonRequest('/sources', 'PUT', { ...source, name: name.value.trim(), url: url.value.trim(), type: kind.value, domain: domain.value.trim(), enabled: enabled.checked }); await refreshShadowOSINT(); flash('Source updated.', 'success'); }
    catch (error) { flash(`Source update failed: ${error.message}`, 'error'); }
}

async function deleteSource(id) {
    try { await request(`/sources?id=${encodeURIComponent(id)}`, { method: 'DELETE' }); await refreshShadowOSINT(); flash('Source deleted.', 'success'); }
    catch (error) { flash(`Source deletion failed: ${error.message}`, 'error'); }
}

async function clearShadowData() {
    // The operator-visible button label is "ALLES LÖSCHEN"; this helper only runs after the explicit confirmation below.
    if (!window.confirm('Alle SHADOW-Meldungen, Dossiers, Regionen und Forecasts dauerhaft löschen?\n\nQuellen, Systemprompt und API-Keys bleiben erhalten. Die Autonomie wird deaktiviert.')) return;
    const node = document.getElementById('shadow-clear-data'); if (node) node.disabled = true;
    flash('Clearing SHADOW operational data…');
    try {
        await jsonRequest('/data', 'DELETE', { confirmation: 'DELETE SHADOW DATA' });
        Object.assign(shadowState, { status: {}, cache: {}, reports: [], reportMeta: null, regions: [], regionMeta: null, conflictLinks: [], linkMeta: null, items: [], itemMeta: null, latestReport: null, currentReportID: '', selection: null, archiveOffset: 0, streamOffset: 0 });
        if (commandGlobe) commandGlobe.setData([], []);
        await refreshShadowOSINT(); flash('SHADOW operational data cleared. Sources, doctrine and API keys were preserved.', 'success');
    } catch (error) { flash(`SHADOW data deletion failed: ${error.message}`, 'error'); }
    finally { if (node) node.disabled = false; }
}

async function saveDoctrine() {
    try { await jsonRequest('/prompt', 'PUT', { system_prompt: document.getElementById('shadow-system-prompt').value }); flash('SHADOW doctrine sealed.', 'success'); }
    catch (error) { flash(`Doctrine rejected: ${error.message}`, 'error'); }
}
