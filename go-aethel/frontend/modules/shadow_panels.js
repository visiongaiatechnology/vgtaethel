// STATUS: DIAMANT VGT SUPREME
// SHADOW workspace chrome: header, tabs, panels, filter bars and forms.
//
// Data rendering stays in shadow_osint.js. This module only builds the static
// surface and wires the operator controls to the action object it receives, which
// keeps the render path free of DOM construction side effects.

import { shadowState, controls, el, button, input, selectControl, toggleControl, panel, panelToolbar, metric } from './shadow_store.js';
import { t } from './i18n.js';
import {
    createShadowFilterState, SHADOW_ACTIONS, SHADOW_LEVELS, SHADOW_THREATS, SHADOW_REPORT_KINDS, SHADOW_ITEM_STATUSES
} from './shadow_filters.js';

function buildFilterBar(actions) {
    const bar = el('div', 'shadow-actions'); bar.style.flexWrap = 'wrap'; bar.style.alignItems = 'center';
    controls.window = selectControl([['24h', 'WINDOW 24H'], ['7d', 'WINDOW 7D'], ['30d', 'WINDOW 30D'], ['all', 'ALL RETAINED']], () => actions.refresh());
    controls.level = selectControl([['', 'ALL LEVELS'], ...SHADOW_LEVELS.map(level => [level, level])], () => actions.refresh());
    controls.region = input('REGION / ID'); controls.region.style.width = '9rem';
    controls.actor = input('ACTOR'); controls.actor.style.width = '9rem';
    controls.action = selectControl([['', 'ALL ACTIONS'], ...SHADOW_ACTIONS.map(action => [action, action])], () => actions.refresh());
    const evidence = toggleControl('EVIDENCE-BOUND ONLY', () => actions.refresh());
    controls.evidenceOnly = evidence.node;
    const apply = button('APPLY FILTER', () => actions.refresh()); apply.id = 'shadow-filter-apply';
    const reset = button('RESET', () => { applyFilterDefaults(); shadowState.archiveOffset = 0; shadowState.streamOffset = 0; actions.refresh(); }); reset.id = 'shadow-filter-reset';
    controls.summary = el('div', 'shadow-record-meta', 'NO ACTIVE FILTER');
    bar.append(controls.window, controls.level, controls.region, controls.actor, controls.action, evidence.wrap, apply, reset, controls.summary);
    return bar;
}

export function applyFilterDefaults() {
    controls.window.value = '24h'; controls.level.value = ''; controls.region.value = ''; controls.actor.value = '';
    controls.action.value = ''; controls.evidenceOnly.checked = false;
    if (controls.archiveWindow) controls.archiveWindow.value = '30d';
    if (controls.archiveKind) controls.archiveKind.value = '';
    if (controls.archiveThreat) controls.archiveThreat.value = '';
    if (controls.archiveSearch) controls.archiveSearch.value = '';
    if (controls.streamWindow) controls.streamWindow.value = '24h';
    if (controls.streamStatus) controls.streamStatus.value = '';
    if (controls.streamSource) controls.streamSource.value = '';
    if (controls.streamSearch) controls.streamSearch.value = '';
}

export function readTacticalFilters() {
    return createShadowFilterState({
        window: controls.window?.value, level: controls.level?.value, region: controls.region?.value,
        actor: controls.actor?.value, action: controls.action?.value, evidenceOnly: Boolean(controls.evidenceOnly?.checked)
    });
}

export function readArchiveFilters() {
    return createShadowFilterState({
        window: controls.archiveWindow?.value, kind: controls.archiveKind?.value,
        threat: controls.archiveThreat?.value, search: controls.archiveSearch?.value
    });
}

export function readStreamFilters() {
    return createShadowFilterState({
        window: controls.streamWindow?.value, status: controls.streamStatus?.value,
        source: controls.streamSource?.value, search: controls.streamSearch?.value
    });
}

export function buildShadowUI(actions) {
    const view = document.getElementById('view-shadow'); if (!view) return;
    const shell = el('div', 'shadow-shell');
    const header = el('header', 'shadow-header'); const identity = el('div');
    identity.append(el('div', 'shadow-kicker', 'VGT AETHEL // STRATEGIC COMMAND ENVIRONMENT'), el('h1', '', 'SHADOW // GLOBAL COMMAND'), el('p', '', 'Military · Geopolitics · Energy · Economy · Cyber · Space'));
    const headerStatus = el('div', 'shadow-header-status');
    headerStatus.append(el('span', 'shadow-live', t('shadow.live')), el('div', 'shadow-classification', 'V5.0 // LOCAL SOVEREIGN'));
    header.append(identity, headerStatus);
    const metrics = el('div', 'shadow-metrics');
    [['sources', 'Sources'], ['enabled', 'Enabled'], ['pending', 'Pending Intel'], ['processed', 'Processed'], ['reports', 'Dossiers'], ['regions', 'AI Regions']].forEach(([id, label]) => metrics.append(metric(id, label)));

    const tabs = el('nav', 'shadow-tabs');
    [['tactical', t('shadow.tactical'), 'shadow.tactical'], ['intercepts', t('shadow.intercepts'), 'shadow.intercepts'], ['reports', t('shadow.reports'), 'shadow.reports'], ['sources', t('shadow.sources'), 'shadow.sources'], ['doctrine', t('shadow.doctrine'), 'shadow.doctrine']].forEach(([id, label, key], index) => {
        const tab = button(label, () => activateTab(id), 'shadow-tab'); tab.dataset.shadowTab = id; tab.dataset.i18n = key; if (index === 0) tab.classList.add('active'); tabs.append(tab);
    });

    const tactical = el('main', 'shadow-grid'); tactical.dataset.shadowWorkspace = 'tactical';
    const mapPanel = panel('shadow-map-panel', 'ORBITAL CONFLICT COMMAND // AI-EVIDENCE ONLY');
    const mapWrap = el('div', 'shadow-map-wrap'); const globeHost = el('div', 'shadow-map'); globeHost.id = 'shadow-conflict-globe';
    const legend = el('div', 'shadow-map-legend');
    [['#38c878', 'STABLE'], ['#e6c84c', 'TENSION'], ['#ff7a2f', 'ESCALATION'], ['#ff244d', 'WAR'], ['#b84dff', 'CYBER']].forEach(([color, label]) => { const item = el('span'); const dot = el('i'); dot.style.backgroundColor = color; item.append(dot, document.createTextNode(label)); legend.append(item); });
    const telemetry = el('div', 'shadow-globe-telemetry'); telemetry.append(el('span', '', 'CESIUM // 3D GEOINT'), el('span', '', 'DRAG TO ROTATE'), el('span', '', 'WHEEL TO ZOOM'));
    const selection = el('aside', 'shadow-globe-selection', 'SELECT A REGION OR CONFLICT VECTOR'); selection.id = 'shadow-globe-selection';
    mapWrap.replaceChildren(globeHost, telemetry, selection, legend); mapPanel.append(mapWrap);

    const reactor = panel('shadow-batch-control', 'INTELLIGENCE REACTOR');
    const progressLabel = el('div', 'shadow-record-meta', 'WAITING FOR BUFFER'); progressLabel.id = 'shadow-progress-label';
    const progress = el('div', 'shadow-progress'); const bar = el('span'); bar.id = 'shadow-progress-bar'; progress.append(bar);
    const modelBar = el('div', 'shadow-model-bar');
    const modelLabel = el('label', 'shadow-model-label', 'AI ANALYSIS MODEL'); modelLabel.setAttribute('for', 'shadow-model-select');
    const modelSelect = el('select', 'shadow-select shadow-model-select'); modelSelect.id = 'shadow-model-select';
    modelSelect.setAttribute('aria-label', 'KI-Modell für SHADOW OSINT Analyse wählen');
    const defaultOpt = document.createElement('option'); defaultOpt.value = ''; defaultOpt.textContent = 'AUTO (KONFIGURIERTE MODELLE)…'; modelSelect.append(defaultOpt);
    modelSelect.addEventListener('change', () => actions.selectModel?.(modelSelect.value));
    controls.modelSelect = modelSelect;
    modelBar.append(modelLabel, modelSelect);
    const reactorActions = el('div', 'shadow-actions');
    const collect = button(t('shadow.collect'), () => actions.collect()); collect.id = 'shadow-collect'; collect.dataset.i18n = 'shadow.collect';
    const analyze = button(t('shadow.analyze'), () => actions.analyze(false)); analyze.id = 'shadow-analyze'; analyze.dataset.i18n = 'shadow.analyze';
    const autonomy = button('AUTONOMY: OFF', () => actions.toggleAutonomy()); autonomy.id = 'shadow-autonomy'; autonomy.setAttribute('aria-pressed', 'false');
    const daily = button(t('shadow.daily'), () => actions.analyze(true)); daily.id = 'shadow-daily'; daily.dataset.i18n = 'shadow.daily';
    const clear = button(t('shadow.clear'), () => actions.clearData(), 'shadow-button shadow-button-danger'); clear.id = 'shadow-clear-data'; clear.dataset.i18n = 'shadow.clear';
    const analysisState = el('div', 'shadow-analysis-state', 'MANUAL CONTROL READY'); analysisState.id = 'shadow-analysis-state';
    analysisState.setAttribute('role', 'status'); analysisState.setAttribute('aria-live', 'polite');
    reactorActions.append(collect, analyze, autonomy, daily, clear); reactor.append(progressLabel, progress, modelBar, reactorActions, analysisState);

    const regionList = panel('shadow-region-list-panel', 'REGIONAL SECURITY MATRIX // EVIDENCE-BOUND');
    panelToolbar(regionList, buildFilterBar(actions), button('EXPORT VECTORS JSON', () => actions.exportLinks('json')), button('EXPORT VECTORS MD', () => actions.exportLinks('markdown')));
    regionList.append(el('div', 'shadow-list')); regionList.lastChild.id = 'shadow-region-list';
    const conflictList = panel('shadow-conflict-list-panel', 'DIRECTED CONFLICT VECTORS');
    conflictList.append(el('div', 'shadow-list')); conflictList.lastChild.id = 'shadow-conflict-list';

    const cachePanel = panel('shadow-cache-panel', 'STATE CACHE // DERIVED FROM SEALED STATE');
    const cacheBody = el('div', 'shadow-record-meta'); cacheBody.id = 'shadow-cache-body'; cachePanel.append(cacheBody);

    const forecasts = panel('shadow-forecast-panel', '72H FORECAST MATRIX // EVIDENCE + MARKET PULSE', 'shadow-span-2');
    const marketSnapshot = el('div', 'shadow-market-strip'); marketSnapshot.id = 'shadow-market-snapshot';
    const forecastList = el('div', 'shadow-forecast-grid'); forecastList.id = 'shadow-forecast-list'; forecasts.append(marketSnapshot, forecastList);
    const latestDossiers = panel('shadow-latest-dossiers', 'LATEST DOSSIERS // EXPANDABLE', 'shadow-span-2');
    latestDossiers.append(el('div', 'shadow-dossier-stack')); latestDossiers.lastChild.id = 'shadow-latest-dossier-list';
    tactical.append(mapPanel, reactor, regionList, conflictList, cachePanel, forecasts, latestDossiers);

    const intercepts = el('main', 'shadow-grid'); intercepts.dataset.shadowWorkspace = 'intercepts'; intercepts.classList.add('hidden');
    const stream = panel('shadow-intel-stream', 'LATEST INTERCEPTS // UNASSESSED COLLECTOR OUTPUT', 'shadow-span-2');
    const streamBar = el('div', 'shadow-actions'); streamBar.style.flexWrap = 'wrap';
    controls.streamWindow = selectControl([['24h', 'WINDOW 24H'], ['7d', 'WINDOW 7D'], ['30d', 'WINDOW 30D'], ['all', 'ALL RETAINED']], () => { shadowState.streamOffset = 0; actions.refresh(); });
    controls.streamStatus = selectControl([['', 'ALL STATUS'], ...SHADOW_ITEM_STATUSES.map(status => [status, status.toUpperCase()])], () => { shadowState.streamOffset = 0; actions.refresh(); });
    controls.streamSource = input('SOURCE'); controls.streamSource.style.width = '9rem';
    controls.streamSearch = input('SEARCH TITLE / SUMMARY'); controls.streamSearch.style.width = '13rem';
    controls.streamPager = el('div', 'shadow-record-meta', '0 OF 0');
    streamBar.append(controls.streamWindow, controls.streamStatus, controls.streamSource, controls.streamSearch, button('APPLY', () => { shadowState.streamOffset = 0; actions.refresh(); }), controls.streamPager);
    stream.append(streamBar, el('div', 'shadow-list')); stream.lastChild.id = 'shadow-stream-list';
    intercepts.append(stream);

    const reports = el('main', 'shadow-grid'); reports.dataset.shadowWorkspace = 'reports'; reports.classList.add('hidden');
    const archive = panel('shadow-report-list-panel', 'DOSSIER ARCHIVE // SEALED');
    const archiveBar = el('div', 'shadow-actions'); archiveBar.style.flexWrap = 'wrap';
    controls.archiveWindow = selectControl([['24h', 'WINDOW 24H'], ['7d', 'WINDOW 7D'], ['30d', 'WINDOW 30D'], ['all', 'ALL RETAINED']], () => { shadowState.archiveOffset = 0; actions.refresh(); });
    controls.archiveKind = selectControl([['', 'ALL KINDS'], ...SHADOW_REPORT_KINDS.map(kind => [kind, kind.toUpperCase()])], () => { shadowState.archiveOffset = 0; actions.refresh(); });
    controls.archiveThreat = selectControl([['', 'ALL THREATS'], ...SHADOW_THREATS.map(level => [level, level])], () => { shadowState.archiveOffset = 0; actions.refresh(); });
    controls.archiveSearch = input('SEARCH SUMMARY'); controls.archiveSearch.style.width = '13rem';
    controls.archivePager = el('div', 'shadow-record-meta', '0 OF 0');
    controls.archivePrev = button('PREV', () => { shadowState.archiveOffset = Math.max(0, shadowState.archiveOffset - 20); actions.refresh(); });
    controls.archiveNext = button('NEXT', () => { shadowState.archiveOffset += 20; actions.refresh(); });
    archiveBar.append(controls.archiveWindow, controls.archiveKind, controls.archiveThreat, controls.archiveSearch, controls.archivePrev, controls.archiveNext, controls.archivePager);
    archive.append(archiveBar, el('div', 'shadow-list')); archive.lastChild.id = 'shadow-report-list';
    const viewer = panel('shadow-report-viewer', 'REPORT READER // FULL RECORD + PROVENANCE');
    panelToolbar(viewer, button('EXPORT JSON', () => actions.exportCurrent('json')), button('EXPORT MARKDOWN', () => actions.exportCurrent('markdown')));
    const readerBody = el('div', 'shadow-report-body', 'Select a dossier or inspect a region/vector row.'); readerBody.id = 'shadow-report-body';
    const readerProvenance = el('div', 'shadow-record-meta'); readerProvenance.id = 'shadow-report-provenance';
    viewer.append(readerBody, readerProvenance);
    reports.append(archive, viewer);

    const sources = el('main', 'shadow-grid'); sources.dataset.shadowWorkspace = 'sources'; sources.classList.add('hidden');
    const sourceControl = panel('shadow-source-control', 'EDITABLE SOURCE REGISTRY // HEALTH FROM LAST COLLECTION', 'shadow-span-2');
    const form = el('form', 'shadow-form-grid'); const name = input('Source name'); const url = input('https://…', 'url');
    const kind = selectControl([['rss', 'RSS'], ['telegram', 'TELEGRAM'], ['web', 'WEB']]); const domain = input('military / cyber / energy');
    const add = el('button', 'shadow-button', 'ADD SOURCE'); add.type = 'submit';
    form.append(name, url, kind, domain, add); form.addEventListener('submit', event => { event.preventDefault(); actions.saveNewSource({ name, url, kind, domain }); });
    const list = el('div', 'shadow-list'); list.id = 'shadow-source-list'; sourceControl.append(form, list); sources.append(sourceControl);

    const doctrine = el('main', 'shadow-grid'); doctrine.dataset.shadowWorkspace = 'doctrine'; doctrine.classList.add('hidden');
    const doctrinePanel = panel('shadow-doctrine-panel', 'SHADOW SYSTEM PROMPT', 'shadow-span-2');
    const textarea = el('textarea', 'shadow-textarea'); textarea.id = 'shadow-system-prompt';
    doctrinePanel.append(textarea, el('div', 'shadow-actions')); doctrinePanel.lastChild.append(button('SAVE SEALED DOCTRINE', () => actions.saveDoctrine()));
    doctrine.append(doctrinePanel);

    const flashNode = el('div', 'shadow-flash', 'SHADOW mode standby.'); flashNode.id = 'shadow-flash';
    flashNode.setAttribute('role', 'status'); flashNode.setAttribute('aria-live', 'polite');
    shell.append(header, metrics, tabs, tactical, intercepts, reports, sources, doctrine, flashNode);
    view.replaceChildren(shell);
}

export function activateTab(id) {
    document.querySelectorAll('[data-shadow-workspace]').forEach(node => node.classList.toggle('hidden', node.dataset.shadowWorkspace !== id));
    document.querySelectorAll('[data-shadow-tab]').forEach(node => node.classList.toggle('active', node.dataset.shadowTab === id));
}
