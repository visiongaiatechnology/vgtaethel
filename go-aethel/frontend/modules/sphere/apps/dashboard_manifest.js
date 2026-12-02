// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/dashboard_manifest.js
// Purpose: Widget-manifest and per-desktop-layout contract for the dashboard (SPH-052 follow-up).
//
// The dashboard renders the backend's widget manifest, not a list compiled into the browser.
// This module validates what the server sends before any card is built: the manifest decides
// which cards exist, the layout decides their order and visibility for the current virtual
// desktop. A malformed or oversized payload is refused with an Error the UI shows, never
// rendered as if it were a card.

const MANIFEST_SCHEMA_VERSION = 1;
const MAX_WIDGETS = 32;
const MAX_LAYOUT_CARDS = 32;
const MAX_ORDER = 1024;
const MAX_TITLE_CHARS = 120;
const MAX_TOKEN_CHARS = 64;
const ID_PATTERN = /^[a-z0-9._-]{1,64}$/;

export const DASHBOARD_MANIFEST_PATH = '/v1/sphere/dashboard/manifest';
export const DASHBOARD_LAYOUT_PATH = '/v1/sphere/dashboard/layout';

function contractError(message) {
    throw new Error(message);
}

function boundedToken(value) {
    if (typeof value !== 'string') return '';
    const token = value.trim().slice(0, MAX_TOKEN_CHARS);
    return ID_PATTERN.test(token) ? token : '';
}

function boundedTitle(value, fallback) {
    if (typeof value !== 'string') return fallback;
    const cleaned = value.replace(/[\u0000-\u001f\u007f]/g, '').trim();
    if (!cleaned) return fallback;
    return cleaned.slice(0, MAX_TITLE_CHARS);
}

function validOrder(value) {
    return Number.isInteger(value) && value >= 0 && value <= MAX_ORDER;
}

/** Read a JSON error body without throwing over a non-JSON error response. */
export async function readDashboardError(response) {
    try {
        const body = await response.json();
        if (body && (body.error || body.message)) {
            return String(body.error || body.message).slice(0, 160);
        }
    } catch (error) {
        // A non-JSON error body leaves the HTTP status, which is still true.
        console.warn('[DASHBOARD] error body was not JSON:', error);
    }
    return `HTTP ${response.status}`;
}

/**
 * Validate and normalise the served widget manifest.
 * @param {unknown} payload
 * @returns {{schemaVersion:number, widgets:Array<object>, count:number, derived:boolean}}
 */
export function normalizeManifest(payload) {
    if (!payload || typeof payload !== 'object') contractError('Widget-Manifest ist kein Objekt.');
    const schemaVersion = Number(payload.schema_version);
    if (!Number.isInteger(schemaVersion) || schemaVersion < 1 || schemaVersion > MANIFEST_SCHEMA_VERSION) {
        contractError(`Widget-Manifest hat eine unbekannte Version (${String(payload.schema_version).slice(0, 16)}).`);
    }
    if (!Array.isArray(payload.widgets)) contractError('Widget-Manifest enthält keine Widgetliste.');
    if (payload.widgets.length === 0 || payload.widgets.length > MAX_WIDGETS) {
        contractError(`Widget-Manifest enthält ${payload.widgets.length} Karten (erlaubt 1..${MAX_WIDGETS}).`);
    }
    const seen = new Set();
    const widgets = [];
    for (const raw of payload.widgets) {
        if (!raw || typeof raw !== 'object') contractError('Widget-Manifest enthält einen ungültigen Eintrag.');
        const id = typeof raw.id === 'string' ? raw.id.trim().slice(0, 64) : '';
        if (!ID_PATTERN.test(id)) contractError('Widget-Manifest enthält eine ungültige Karten-ID.');
        if (seen.has(id)) contractError(`Widget-ID ${id} kommt doppelt vor.`);
        seen.add(id);
        const widget = {
            id,
            title: boundedTitle(raw.title, id),
            objectType: boundedToken(raw.object_type),
            capability: boundedToken(raw.capability),
            deepLinkApp: boundedToken(raw.deep_link_app),
            order: validOrder(raw.order) ? raw.order : widgets.length,
        };
        if (!widget.capability || !widget.deepLinkApp) {
            contractError(`Widget ${id} nennt keine Capability oder Ziel-App.`);
        }
        widgets.push(widget);
    }
    widgets.sort((left, right) => (left.order - right.order) || left.id.localeCompare(right.id));
    return { schemaVersion, widgets, count: widgets.length, derived: false };
}

/**
 * Build a manifest from a dashboard snapshot. This is the honest degraded path when the
 * manifest endpoint is unavailable: cards are still rendered from real backend widget IDs and
 * titles, and the UI states that the manifest could not be loaded.
 */
export function deriveManifestFromSnapshot(snapshot) {
    const rawWidgets = snapshot && Array.isArray(snapshot.widgets) ? snapshot.widgets : [];
    const seen = new Set();
    const widgets = [];
    for (const raw of rawWidgets) {
        if (!raw || typeof raw.id !== 'string') continue;
        const id = raw.id.trim().slice(0, 64);
        if (!ID_PATTERN.test(id) || seen.has(id)) continue;
        seen.add(id);
        widgets.push({
            id,
            title: boundedTitle(raw.title, id),
            objectType: '',
            capability: 'object.read',
            deepLinkApp: boundedToken(raw.app_id),
            order: widgets.length,
            derived: true,
        });
        if (widgets.length >= MAX_WIDGETS) break;
    }
    if (widgets.length === 0) contractError('Der Dashboard-Snapshot enthielt keine Widgets.');
    return { schemaVersion: 0, widgets, count: widgets.length, derived: true };
}

/** Default arrangement: manifest order, everything visible. */
export function defaultLayout(desktop, manifest) {
    const cards = manifest.widgets.map((widget, index) => ({ id: widget.id, order: index, visible: true }));
    return { desktop, cards, schemaVersion: MANIFEST_SCHEMA_VERSION, updatedAt: null, saved: false };
}

/**
 * Merge a stored layout with the current manifest. Unknown cards are dropped (a card that no
 * longer exists must not keep a slot), missing cards are appended visible (a new widget must
 * not be invisible by accident), and order values are re-canonicalised.
 */
export function mergeLayout(payload, desktop, manifest) {
    if (!payload || typeof payload !== 'object') contractError('Layout ist kein Objekt.');
    if (typeof payload.desktop !== 'string' || payload.desktop.trim().toUpperCase() !== desktop) {
        contractError('Layout gehört zu einem anderen Desktop.');
    }
    if (!Array.isArray(payload.cards)) contractError('Layout enthält keine Kartenliste.');
    if (payload.cards.length > MAX_LAYOUT_CARDS) {
        contractError(`Layout enthält ${payload.cards.length} Karten (erlaubt höchstens ${MAX_LAYOUT_CARDS}).`);
    }
    const known = new Set(manifest.widgets.map(widget => widget.id));
    const accepted = [];
    const seen = new Set();
    for (const raw of payload.cards) {
        if (!raw || typeof raw !== 'object') continue;
        const id = typeof raw.id === 'string' ? raw.id : '';
        if (!known.has(id) || seen.has(id)) continue;
        seen.add(id);
        accepted.push({
            id,
            order: validOrder(raw.order) ? raw.order : accepted.length,
            visible: raw.visible !== false,
        });
    }
    accepted.sort((left, right) => (left.order - right.order) || left.id.localeCompare(right.id));
    const cards = accepted.map((card, index) => ({ id: card.id, order: index, visible: card.visible }));
    for (const widget of manifest.widgets) {
        if (!seen.has(widget.id)) {
            cards.push({ id: widget.id, order: cards.length, visible: true });
        }
    }
    const updatedAt = typeof payload.updated_at === 'string' && payload.updated_at.trim() ? payload.updated_at : null;
    return { desktop, cards, schemaVersion: MANIFEST_SCHEMA_VERSION, updatedAt, saved: Boolean(updatedAt) };
}

/** Body shape for a save request: sequential canonical orders, no client-side extras. */
export function serializeLayout(layout) {
    return {
        desktop: layout.desktop,
        cards: layout.cards.map((card, index) => ({ id: card.id, order: index, visible: card.visible === true })),
    };
}

export async function fetchDashboardManifest(apiBase) {
    const response = await fetch(`${apiBase}${DASHBOARD_MANIFEST_PATH}`);
    if (!response.ok) throw new Error(await readDashboardError(response));
    return normalizeManifest(await response.json());
}

export async function fetchDashboardLayout(apiBase, desktop, manifest) {
    const response = await fetch(`${apiBase}${DASHBOARD_LAYOUT_PATH}?desktop=${encodeURIComponent(desktop)}`);
    if (!response.ok) throw new Error(await readDashboardError(response));
    return mergeLayout(await response.json(), desktop, manifest);
}

export async function saveDashboardLayout(apiBase, layout, manifest) {
    const response = await fetch(`${apiBase}${DASHBOARD_LAYOUT_PATH}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(serializeLayout(layout)),
    });
    if (!response.ok) throw new Error(await readDashboardError(response));
    const saved = mergeLayout(await response.json(), layout.desktop, manifest);
    // A saved layout is by definition persisted; the server stamps updated_at, but an older
    // server that omitted it must not make the UI claim the layout is unsaved.
    return { ...saved, saved: true };
}
