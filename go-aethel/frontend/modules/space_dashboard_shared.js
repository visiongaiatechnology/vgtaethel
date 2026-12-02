// STATUS: DIAMANT VGT SUPREME
// Space Dashboard — shared, import-free helpers.
//
// This module contains only pure helpers plus DOM factories. It is deliberately
// import-free so the Go runtime tests (goja) can execute the availability logic
// without a browser. No value is ever defaulted to a plausible number here.
export const SPACE_STATE = Object.freeze({
    OK: 'ok',
    TIMEOUT: 'timeout',
    UNREACHABLE: 'unreachable',
    NOT_CONFIGURED: 'not_configured',
    INVALID: 'invalid',
    UNKNOWN: 'unknown'
});

export const SPACE_SNAPSHOT_STATE = Object.freeze({
    OK: 'ok',
    PARTIAL: 'partial',
    UNAVAILABLE: 'unavailable',
    STALE: 'stale'
});

export const NO_DATA = 'KEINE DATEN';
export const UPLINK_NA = 'UPLINK N/A';

export function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text != null) node.textContent = text;
    return node;
}

export function panel(title, accent, bodyNodes, extraClass = '') {
    const card = el('section', `space-panel accent-${accent} ${extraClass}`.trim());
    const head = el('header', 'space-panel-head', title);
    const body = el('div', 'space-panel-body');
    for (const node of bodyNodes) body.appendChild(node);
    card.append(head, body);
    return card;
}

export function barFill(pct, className) {
    const track = el('div', 'space-bar-track');
    const fill = el('div', 'space-bar-fill' + (className ? ` ${className}` : ''));
    const width = Number.isFinite(Number(pct)) ? Math.max(0, Math.min(100, Number(pct))) : 0;
    fill.style.width = `${width}%`;
    track.appendChild(fill);
    return track;
}

export function splitBar(value, negScale, posScale) {
    const wrap = el('div', 'space-split-bar');
    const negSide = el('div', 'space-split-neg');
    const posSide = el('div', 'space-split-pos');
    const negFill = el('div', 'space-split-fill is-neg');
    const posFill = el('div', 'space-split-fill is-pos');
    if (value < 0) {
        negFill.style.width = `${Math.min(100, (Math.abs(value) / negScale) * 100)}%`;
        posFill.style.width = '0%';
    } else {
        negFill.style.width = '0%';
        posFill.style.width = `${Math.min(100, (value / posScale) * 100)}%`;
    }
    negSide.appendChild(negFill);
    posSide.appendChild(posFill);
    wrap.append(negSide, posSide);
    return wrap;
}

export function scaleSegments(level, max, tone) {
    const wrap = el('div', 'space-scale-bar');
    const filled = Math.max(0, Math.min(max, Number(level) || 0));
    for (let i = 1; i <= max; i += 1) {
        wrap.appendChild(el('div', 'space-scale-seg' + (i <= filled ? ` is-on tone-${tone}` : '')));
    }
    return wrap;
}

export function sourceState(data, sourceId) {
    const status = data?.sources?.[sourceId];
    if (!status || typeof status.state !== 'string') return SPACE_STATE.UNKNOWN;
    return status.state;
}

export function sourceStatus(data, sourceId) {
    return data?.sources?.[sourceId] || null;
}

// fieldInfo resolves one snapshot field to its explicit availability.
// `available` is true only when the backend marked the field `ok` AND delivered a value.
export function fieldInfo(data, field) {
    const state = data?.fields?.[field];
    const value = data?.[field];
    const stateName = typeof state?.state === 'string' ? state.state : SPACE_STATE.UNKNOWN;
    const available = stateName === SPACE_STATE.OK && value !== null && value !== undefined;
    return {
        field,
        available,
        value: available ? value : null,
        state: stateName,
        source: state?.source || '',
        updatedAt: state?.updated_at || '',
        stale: !!state?.stale,
        derived: !!state?.derived,
        detail: state?.detail || ''
    };
}

export function fieldStateLabel(state) {
    switch (state) {
        case SPACE_STATE.OK: return 'OK';
        case SPACE_STATE.TIMEOUT: return 'TIMEOUT';
        case SPACE_STATE.UNREACHABLE: return UPLINK_NA;
        case SPACE_STATE.NOT_CONFIGURED: return 'NICHT KONFIGURIERT';
        case SPACE_STATE.INVALID: return 'UNGÜLTIGE ANTWORT';
        default: return NO_DATA;
    }
}

// unavailableText explains why a value is missing instead of showing a number.
export function unavailableText(state) {
    if (state === SPACE_STATE.UNREACHABLE || state === SPACE_STATE.TIMEOUT || state === SPACE_STATE.INVALID) {
        return UPLINK_NA;
    }
    return NO_DATA;
}

export function formatNumber(value, decimals) {
    const numeric = Number(value);
    if (!Number.isFinite(numeric)) return null;
    return numeric.toFixed(Number.isInteger(decimals) ? decimals : 1);
}

// metricText is the single spelling for rendering one telemetry value.
export function metricText(info, opts = {}) {
    if (!info || !info.available) return unavailableText(info?.state);
    const text = formatNumber(info.value, opts.decimals);
    if (text === null) return unavailableText(info?.state);
    return opts.unit ? `${text} ${opts.unit}` : text;
}

export function snapshotCounts(data) {
    const sources = data?.sources && typeof data.sources === 'object' ? data.sources : {};
    const counts = { total: 0, ok: 0, failed: 0, notConfigured: 0, stale: 0 };
    for (const status of Object.values(sources)) {
        counts.total += 1;
        countSourceStatus(counts, status);
    }
    return counts;
}

function countSourceStatus(counts, status) {
    if (status?.state === SPACE_STATE.OK) {
        counts.ok += 1;
    } else if (status?.state === SPACE_STATE.NOT_CONFIGURED) {
        counts.notConfigured += 1;
    } else {
        counts.failed += 1;
    }
    if (status?.stale) counts.stale += 1;
}

export function snapshotStateText(data) {
    const state = data?.snapshot_state;
    if (state === SPACE_SNAPSHOT_STATE.OK) return 'SNAPSHOT VOLLSTÄNDIG';
    if (state === SPACE_SNAPSHOT_STATE.PARTIAL) return 'SNAPSHOT TEILWEISE';
    if (state === SPACE_SNAPSHOT_STATE.STALE) return 'SNAPSHOT VERALTET (CACHE)';
    return 'SNAPSHOT OHNE DATEN';
}

export function snapshotSummary(data) {
    const counts = snapshotCounts(data);
    const parts = [`${counts.ok}/${counts.total} Quellen online`];
    if (counts.notConfigured) parts.push(`${counts.notConfigured} nicht konfiguriert`);
    if (counts.failed) parts.push(`${counts.failed} fehlgeschlagen`);
    if (data?.stale) parts.push('Cache-Daten als veraltet markiert');
    return parts.join(' · ');
}

export function failedSourceCount(data) {
    const failed = data?.failed_sources;
    if (Array.isArray(failed)) return failed.length;
    const counts = snapshotCounts(data);
    return counts.failed;
}

export function retryFailedQuery() {
    return '?refresh=1&retry=failed';
}

export function formatAge(ms) {
    if (!ms || ms <= 0) return 'noch nicht geladen';
    const age = Date.now() - ms;
    if (age < 45000) return 'gerade eben';
    const mins = Math.floor(age / 60000);
    if (mins < 60) return `vor ${mins} Min.`;
    const hours = Math.floor(mins / 60);
    const rem = mins % 60;
    return rem ? `vor ${hours} Std. ${rem} Min.` : `vor ${hours} Std.`;
}

export function isStale(ms) {
    return !ms || Date.now() - ms >= 20 * 60 * 1000;
}

export function boolAttr(value) {
    return value ? '1' : '0';
}
