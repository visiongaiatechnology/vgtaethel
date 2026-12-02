// STATUS: DIAMANT VGT SUPREME
// Space Dashboard — entry point: bounded fetch, manual sync, layout composition.
// A partial snapshot is rendered as a dashboard with explicit per-source states, not
// as a blanket error banner. Values are never defaulted client-side.
import { state } from './state.js';
import { t } from './i18n.js';
import {
    el, formatAge, isStale, failedSourceCount, retryFailedQuery,
    snapshotSummary, snapshotStateText, NO_DATA
} from './space_dashboard_shared.js';
import {
    buildImager, buildAuroraMap, buildScales, buildWindMag, buildKpCard,
    buildDstCard, buildFlareHistory, buildForecast, buildSourceHealth,
    refreshImageGenerations, spaceImageState
} from './space_dashboard_telemetry.js';
import { buildCharts } from './space_dashboard_charts.js';
import { buildAnalysisConsole, generateSpaceAnalysis, setSpaceAnalysisSnapshot } from './space_dashboard_analysis_pipeline.js';

export { generateSpaceAnalysis };

const STALE_AFTER_MS = 20 * 60 * 1000;
const SYNC_COOLDOWN_MS = 30_000;
const INITIAL_UPLINK_RETRIES_MS = Object.freeze([0, 400, 1200]);
const SNAPSHOT_REQUEST_TIMEOUT_MS = 8000;

let lastWeatherPayload = null;
let lastSyncAt = 0;
let ageTicker = null;
let utcTicker = null;
let syncCooldownUntil = 0;

export function getLastWeatherPayload() {
    return lastWeatherPayload;
}

export async function fetchSpaceWeatherData(opts = {}) {
    const forceImages = !!opts.forceImages;
    const retryFailed = !!opts.retryFailed;
    const container = document.getElementById('space-dashboard-content');
    const button = document.getElementById('btn-refresh-space');
    const retryButton = document.getElementById('btn-retry-failed-sources');
    if (forceImages && !retryFailed && Date.now() < syncCooldownUntil) return;
    try {
        if (button) {
            button.disabled = true;
            button.textContent = 'SYNC…';
        }
        if (retryButton) {
            retryButton.disabled = true;
            retryButton.textContent = 'RETRY…';
        }
        if (forceImages) refreshImageGenerations();
        const query = retryFailed ? retryFailedQuery() : (forceImages ? '?refresh=1' : '');
        const data = await fetchSpaceSnapshotWithRetry(query);
        lastWeatherPayload = data;
        lastSyncAt = Date.now();
        setSpaceAnalysisSnapshot(data);
        renderSpaceDashboardUI(data, { forceImages });
        startAgeTicker();
        if (forceImages && !retryFailed) {
            syncCooldownUntil = Date.now() + SYNC_COOLDOWN_MS;
            startCooldownUI();
        }
    } catch (error) {
        console.error('Space weather snapshot unavailable', error);
        renderSpaceSnapshotUnavailable(container, error);
    } finally {
        if (button && Date.now() >= syncCooldownUntil) {
            button.disabled = false;
            button.textContent = t('space.syncBtn');
        }
        if (retryButton) {
            retryButton.disabled = false;
            retryButton.textContent = t('space.retryBtn');
        }
    }
}

// fetchSpaceSnapshotWithRetry retries transport/HTTP failures only. An honest partial
// snapshot (HTTP 200 + source states) is accepted immediately and never retried.
export async function fetchSpaceSnapshotWithRetry(query) {
    let lastError = null;
    for (let attempt = 0; attempt <= INITIAL_UPLINK_RETRIES_MS.length; attempt += 1) {
        try {
            return await fetchSpaceSnapshotOnce(query);
        } catch (error) {
            lastError = error;
            const delay = INITIAL_UPLINK_RETRIES_MS[attempt];
            if (delay == null) break;
            await new Promise(resolve => window.setTimeout(resolve, delay));
        }
    }
    throw lastError || new Error('Weltraumwetter-Uplink nicht verfügbar');
}

async function fetchSpaceSnapshotOnce(query) {
    const controller = new AbortController();
    const timer = window.setTimeout(() => controller.abort(), SNAPSHOT_REQUEST_TIMEOUT_MS);
    try {
        const response = await fetch(`${state.API_BASE}/v1/space/weather${query}`, {
            cache: 'no-store',
            signal: controller.signal
        });
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        const data = await response.json();
        if (!data || typeof data !== 'object' || !data.sources || typeof data.sources !== 'object') {
            throw new Error('Ungültiger Telemetrie-Snapshot');
        }
        if (!data.fields || typeof data.fields !== 'object') {
            throw new Error('Telemetrie-Snapshot ohne Feld-Availability');
        }
        return data;
    } finally {
        window.clearTimeout(timer);
    }
}

function renderSpaceSnapshotUnavailable(container, error) {
    if (!container) return;
    container.replaceChildren();
    container.classList.add('space-dashboard-root');
    const banner = el('div', 'space-error-banner');
    banner.append(
        el('strong', '', 'Weltraumwetter-Uplink fehlgeschlagen.'),
        el('span', '', 'Das Aethel-Backend ist nicht erreichbar. Es werden keine Messwerte geschätzt oder erfunden.'),
        el('span', 'space-error-detail', String(error?.message || error || 'unbekannter Fehler'))
    );
    const actions = el('div', 'space-error-actions');
    const retry = el('button', 'space-btn primary', 'SYNC ERNEUT');
    retry.type = 'button';
    retry.addEventListener('click', () => fetchSpaceWeatherData({ forceImages: true }));
    const offline = el('button', 'space-btn', 'OHNE BILDER ERNEUT');
    offline.type = 'button';
    offline.addEventListener('click', () => fetchSpaceWeatherData());
    actions.append(retry, offline);
    container.append(banner, actions);
    updateAgeUI();
}

function startAgeTicker() {
    if (!ageTicker) ageTicker = window.setInterval(updateAgeUI, 30_000);
    if (!utcTicker) {
        utcTicker = window.setInterval(() => {
            const clock = document.getElementById('space-utc-clock');
            if (clock) clock.textContent = new Date().toISOString().slice(11, 19);
        }, 1000);
    }
    updateAgeUI();
}

function updateAgeUI() {
    const ageElement = document.getElementById('space-data-age');
    const staleElement = document.getElementById('space-stale-banner');
    const badge = document.getElementById('space-sync-badge');
    const imageAgeElement = document.getElementById('space-image-age');
    const lastSyncElement = document.getElementById('space-last-sync-time');
    const weatherMs = lastSyncAt;
    const imageMs = spaceImageState.lastImageLoadedAt || lastSyncAt;
    const snapshotStale = !!lastWeatherPayload?.stale;

    if (ageElement) {
        ageElement.textContent = `Telemetrie: ${formatAge(weatherMs)} · SDO: ${formatAge(imageMs)}`;
    }
    if (imageAgeElement) imageAgeElement.textContent = `Bildstand: ${formatAge(imageMs)} · nur bei SYNC`;
    if (lastSyncElement && weatherMs) lastSyncElement.textContent = new Date(weatherMs).toLocaleTimeString();

    const stale = snapshotStale || isStale(weatherMs) || isStale(imageMs);
    if (badge) {
        badge.classList.toggle('online', !stale);
        badge.classList.toggle('stale', stale);
        badge.textContent = stale
            ? 'CACHE-DATEN — STALE, KEIN AUTO-POLL'
            : 'MANUELLER SYNC · KEIN AUTO-POLL';
    }
    if (staleElement) {
        staleElement.hidden = !stale;
        if (stale) {
            staleElement.textContent = snapshotStale
                ? 'Mindestens eine Quelle ist ausgefallen — es werden die letzten echten Messwerte als STALE angezeigt. Keine Werte werden neu geschätzt.'
                : 'Letzter Uplink älter als 20 Minuten. NOAA/NASA werden erst bei „SYNC TELEMETRIE“ erneut angefragt.';
        }
    }
}

function startCooldownUI() {
    const button = document.getElementById('btn-refresh-space');
    const cooldown = document.getElementById('space-cooldown');
    if (!button) return;
    const tick = () => {
        const left = Math.ceil((syncCooldownUntil - Date.now()) / 1000);
        if (left <= 0) {
            button.disabled = false;
            button.textContent = t('space.syncBtn');
            if (cooldown) cooldown.hidden = true;
            return;
        }
        button.disabled = true;
        button.textContent = `COOLDOWN ${left}s`;
        if (cooldown) {
            cooldown.hidden = false;
            cooldown.textContent = `Sync-Cooldown ${left}s (Schutz vor Blacklisting)`;
        }
        window.setTimeout(tick, 1000);
    };
    tick();
}

function snapshotChipClass(snapshotState) {
    return snapshotState === 'ok' ? 'space-chip online' : 'space-chip stale';
}

function buildHeader(data, forceImages) {
    const header = el('div', 'space-mission-header');
    const left = el('div');
    const live = el('div', 'space-live-line');
    live.append(el('span', 'space-live-dot'), el('span', '', 'VGT SOLAR COMMAND // MISSION CONTROL'));
    left.append(
        live,
        el('h3', '', 'SOLAR COMMAND · QUELLENATTRIBIERTE TELEMETRIE'),
        el('div', 'space-data-age', 'Telemetrie: — · SDO: —')
    );
    left.querySelector('.space-data-age').id = 'space-data-age';

    const right = el('div', 'space-mission-actions');
    const utcBox = el('div', 'space-utc-box');
    utcBox.append(el('div', 'space-metric-label', 'SYSTEMZEIT UTC'), el('div', 'space-utc-clock', '—'));
    utcBox.querySelector('.space-utc-clock').id = 'space-utc-clock';
    const syncMeta = el('div', 'space-sync-meta');
    syncMeta.append(el('div', 'space-metric-label', 'LETZTES UPDATE'), el('div', '', '—'));
    syncMeta.lastChild.id = 'space-last-sync-time';

    const stateChip = el('span', snapshotChipClass(data.snapshot_state), snapshotStateText(data));
    stateChip.id = 'space-snapshot-state';
    const cacheChip = el('span', 'space-chip', `CACHE ${String(data.cache || 'miss').toUpperCase()}`);
    cacheChip.id = 'space-cache-state';
    const badge = el('span', 'space-chip online', 'MANUELLER SYNC · KEIN AUTO-POLL');
    badge.id = 'space-sync-badge';

    const refresh = el('button', 'space-btn', 'SYNC TELEMETRIE');
    refresh.type = 'button';
    refresh.id = 'btn-refresh-space';
    refresh.addEventListener('click', () => fetchSpaceWeatherData({ forceImages: true }));

    const retryFailed = el('button', 'space-btn compact', t('space.retryBtn'));
    retryFailed.type = 'button';
    retryFailed.id = 'btn-retry-failed-sources';
    const failed = failedSourceCount(data);
    retryFailed.disabled = failed === 0;
    retryFailed.textContent = failed ? `${t('space.retryBtn')} (${failed})` : t('space.retryBtn');
    retryFailed.addEventListener('click', () => fetchSpaceWeatherData({ retryFailed: true }));

    right.append(utcBox, syncMeta, stateChip, cacheChip, badge, retryFailed, refresh);
    header.append(left, right);
    return header;
}

export function renderSpaceDashboardUI(data, opts = {}) {
    const forceImages = !!opts.forceImages;
    const container = document.getElementById('space-dashboard-content');
    if (!container) return;
    container.replaceChildren();
    container.classList.add('space-dashboard-root');

    const header = buildHeader(data, forceImages);

    const staleBanner = el('div', 'space-stale-banner');
    staleBanner.id = 'space-stale-banner';
    staleBanner.hidden = true;
    const cooldown = el('div', 'space-cooldown');
    cooldown.id = 'space-cooldown';
    cooldown.hidden = true;

    const grid = el('div', 'space-mission-grid space-mission-grid-sc');
    const colLeft = el('div', 'space-col space-col-left');
    colLeft.append(buildImager(data, forceImages), buildAuroraMap(data, forceImages));

    const colCenter = el('div', 'space-col space-col-center');
    colCenter.append(buildScales(data), buildCharts(data), buildForecast(data));

    const colRight = el('div', 'space-col space-col-right');
    colRight.append(buildKpCard(data), buildDstCard(data), buildWindMag(data), buildFlareHistory(data));

    grid.append(colLeft, colCenter, colRight, buildSourceHealth(data));

    const summary = el('div', 'space-snapshot-summary');
    summary.id = 'space-snapshot-summary';
    summary.textContent = `${snapshotStateText(data)} · ${snapshotSummary(data)}`;
    if (data.snapshot_state !== 'ok') summary.classList.add('is-partial');

    container.append(header, summary, staleBanner, cooldown, grid, buildAnalysisConsole());
    updateAgeUI();
    const utc = document.getElementById('space-utc-clock');
    if (utc) utc.textContent = new Date().toISOString().slice(11, 19);

    // Unavailable markers must be visible without relying on colour alone.
    for (const node of container.querySelectorAll('.space-value-missing')) {
        node.setAttribute('aria-label', NO_DATA);
    }
    if (data.snapshot_state === 'partial' || data.snapshot_state === 'unavailable') {
        container.dataset.partial = '1';
    } else {
        delete container.dataset.partial;
    }
}

export function initSpaceDashboard() {
    fetchSpaceWeatherData({ forceImages: true });
    startAgeTicker();
    if (!window.__aethelSpaceLangBound) {
        window.__aethelSpaceLangBound = true;
        window.addEventListener('aethel:language-changed', () => {
            if (lastWeatherPayload) renderSpaceDashboardUI(lastWeatherPayload);
        });
    }
}

// Stable accessor for callers that only need the last payload.
export function pushSpaceDashboardState() {
    return lastWeatherPayload;
}
