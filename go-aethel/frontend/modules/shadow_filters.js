// STATUS: DIAMANT VGT SUPREME
// Pure SHADOW filter/query helpers.
//
// This module has no DOM and no fetch: it turns the operator's filter state into
// explicit, bounded query strings and into honest empty-state/label text. Keeping
// it pure lets the Go suite execute the shipped file directly (same pattern as
// modules/global_watch_projection.js), so a broken query string fails the suite
// instead of silently returning an unfiltered list in the browser.

export const SHADOW_WINDOWS = Object.freeze(['24h', '7d', '30d', 'all']);
export const SHADOW_LEVELS = Object.freeze(['STABLE', 'TENSION', 'ESCALATION', 'WAR']);
export const SHADOW_ACTIONS = Object.freeze(['STRIKE', 'ATTACK', 'INVASION', 'BLOCKADE', 'OCCUPATION', 'PROXY_ATTACK', 'CYBER_ATTACK', 'MILITARY_SUPPORT']);
export const SHADOW_THREATS = Object.freeze(['LOW', 'MEDIUM', 'HIGH', 'CRITICAL']);
export const SHADOW_REPORT_KINDS = Object.freeze(['batch', 'daily']);
export const SHADOW_ITEM_STATUSES = Object.freeze(['pending', 'processed', 'stale']);

export const SHADOW_DEFAULT_FILTERS = Object.freeze({
    window: '24h',
    level: '',
    region: '',
    actor: '',
    action: '',
    evidenceOnly: false,
    kind: '',
    threat: '',
    status: '',
    source: '',
    domain: '',
    search: ''
});

export function createShadowFilterState(overrides) {
    var state = {};
    for (var key in SHADOW_DEFAULT_FILTERS) {
        if (Object.prototype.hasOwnProperty.call(SHADOW_DEFAULT_FILTERS, key)) state[key] = SHADOW_DEFAULT_FILTERS[key];
    }
    if (overrides && typeof overrides === 'object') {
        for (var name in overrides) {
            if (!Object.prototype.hasOwnProperty.call(overrides, name)) continue;
            var value = overrides[name];
            state[name] = typeof value === 'string' ? value.trim() : value;
        }
    }
    if (SHADOW_WINDOWS.indexOf(state.window) === -1) state.window = '24h';
    if (state.level && SHADOW_LEVELS.indexOf(String(state.level).toUpperCase()) === -1) state.level = '';
    if (state.action && SHADOW_ACTIONS.indexOf(String(state.action).toUpperCase()) === -1) state.action = '';
    if (state.threat && SHADOW_THREATS.indexOf(String(state.threat).toUpperCase()) === -1) state.threat = '';
    if (state.kind && SHADOW_REPORT_KINDS.indexOf(String(state.kind).toLowerCase()) === -1) state.kind = '';
    if (state.status && SHADOW_ITEM_STATUSES.indexOf(String(state.status).toLowerCase()) === -1) state.status = '';
    return state;
}

function appendParameter(parts, name, value) {
    if (value === undefined || value === null) return;
    var text = String(value).trim();
    if (text === '') return;
    parts.push(encodeURIComponent(name) + '=' + encodeURIComponent(text));
}

function baseQuery(filters, skippedWindow) {
    var parts = [];
    if (!skippedWindow) appendParameter(parts, 'window', filters.window);
    return parts;
}

export function shadowRegionQuery(filters) {
    var parts = baseQuery(filters, false);
    if (filters.window === 'all') appendParameter(parts, 'scope', 'history');
    appendParameter(parts, 'conflict_level', filters.level);
    appendParameter(parts, 'region', filters.region);
    if (filters.evidenceOnly) appendParameter(parts, 'evidence_only', '1');
    return parts.length ? '?' + parts.join('&') : '';
}

export function shadowLinkQuery(filters) {
    var parts = baseQuery(filters, false);
    if (filters.window === 'all') appendParameter(parts, 'scope', 'history');
    appendParameter(parts, 'actor', filters.actor);
    appendParameter(parts, 'action', filters.action);
    appendParameter(parts, 'conflict_level', filters.level);
    if (filters.evidenceOnly) appendParameter(parts, 'evidence_only', '1');
    return parts.length ? '?' + parts.join('&') : '';
}

export function shadowItemQuery(filters, limit, offset) {
    var parts = [];
    appendParameter(parts, 'window', filters.window);
    appendParameter(parts, 'source', filters.source);
    appendParameter(parts, 'domain', filters.domain);
    appendParameter(parts, 'status', filters.status);
    appendParameter(parts, 'q', filters.search);
    appendParameter(parts, 'limit', limit);
    appendParameter(parts, 'offset', offset);
    return parts.length ? '?' + parts.join('&') : '';
}

export function shadowReportQuery(filters, limit, offset) {
    var parts = baseQuery(filters, false);
    appendParameter(parts, 'kind', filters.kind);
    appendParameter(parts, 'threat_level', filters.threat);
    appendParameter(parts, 'q', filters.search);
    appendParameter(parts, 'limit', limit);
    appendParameter(parts, 'offset', offset);
    return parts.length ? '?' + parts.join('&') : '';
}

export function shadowWindowLabel(filters) {
    var window = filters && filters.window ? String(filters.window) : 'all';
    return window === 'all' ? 'ALL RETAINED' : 'WINDOW ' + window.toUpperCase();
}

export function shadowFilterSummary(filters) {
    if (!filters) return 'NO ACTIVE FILTER';
    var parts = [shadowWindowLabel(filters)];
    parts.push(filters.level ? 'LEVEL ' + String(filters.level).toUpperCase() : 'ALL LEVELS');
    if (filters.region) parts.push('REGION ' + String(filters.region).toUpperCase());
    if (filters.actor) parts.push('ACTOR ' + String(filters.actor).toUpperCase());
    if (filters.action) parts.push('ACTION ' + String(filters.action).toUpperCase());
    if (filters.evidenceOnly) parts.push('EVIDENCE-BOUND ONLY');
    return parts.join(' // ');
}

export function shadowArchiveSummary(filters) {
    if (!filters) return 'NO ACTIVE FILTER';
    var parts = [shadowWindowLabel(filters)];
    parts.push(filters.kind ? String(filters.kind).toUpperCase() + ' ONLY' : 'ALL DOSSIER KINDS');
    parts.push(filters.threat ? 'THREAT ' + String(filters.threat).toUpperCase() : 'ALL THREAT LEVELS');
    if (filters.search) parts.push('SEARCH "' + String(filters.search).toUpperCase() + '"');
    return parts.join(' // ');
}

export function shadowAuthorityLabel(authority) {
    switch (authority) {
        case 'ai_evidence_bound_dossiers': return 'AI-EVIDENCE-BOUND // MODEL INFERENCE';
        case 'unassessed_collected_intel': return 'UNASSESSED COLLECTOR OUTPUT';
        case 'sealed_shadow_dossiers': return 'SEALED DOSSIER PROJECTION';
        case 'derived_from_sealed_shadow_state': return 'DERIVED FROM SEALED STATE';
        default: return 'AUTHORITY NOT STATED';
    }
}

export function shadowEvidenceLabel(count) {
    if (!count || !count.total) return 'NO EVIDENCE IDS';
    return count.resolved + '/' + count.total + ' EVIDENCE RESOLVED';
}

export function shadowEmptyState(kind, meta, filters) {
    var labels = {
        regions: 'NO EVIDENCE-BOUND REGION ASSESSMENT',
        links: 'NO EVIDENCE-BOUND CONFLICT VECTOR',
        items: 'NO RETAINED INTERCEPT',
        reports: 'NO SEALED DOSSIER',
        sources: 'NO COLLECTABLE SOURCE'
    };
    var base = labels[kind] || 'NO DATA';
    if (!meta) return base + ' // THE SHADOW BACKEND RETURNED NO RESULT; NOTHING IS SHOWN INSTEAD OF STALE DATA.';
    var parts = [base];
    if (filters) parts.push(shadowFilterSummary(filters));
    var gaps = Array.isArray(meta.data_gaps) ? meta.data_gaps : [];
    if (meta.total === 0 && gaps.length) parts.push(gaps[0]);
    return parts.join(' // ');
}

export function shadowPagerLabel(meta) {
    if (!meta || !meta.total) return '0 OF 0';
    var start = (meta.offset || 0) + 1;
    var end = (meta.offset || 0) + Math.min(meta.limit || 0, Math.max(0, meta.total - (meta.offset || 0)));
    if (end < start) end = start;
    return start + '-' + end + ' OF ' + meta.total;
}
