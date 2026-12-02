// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/dashboard.js
// Purpose: Personal operations dashboard backed by one aggregated ViewModel (SPH-052), the
// served widget manifest, per-desktop layouts, and a kernel event stream.
//
// Cards render from the backend manifest (GET /v1/sphere/dashboard/manifest), not from a list
// compiled into this file. Their order and visibility come from the per-desktop layout
// (GET/POST /v1/sphere/dashboard/layout) and are persisted on the backend, so every virtual
// desktop keeps its own arrangement. Live updates arrive over an SSE channel
// (GET /v1/sphere/dashboard/stream); when the browser cannot open an event stream or the stream
// keeps failing, the dashboard falls back to the existing kernel-event polling, and the fixed
// 30 s snapshot refresh always remains as the last line of defence.
//
// Rendering uses DOM construction and textContent only. Widget titles, detail lines and error
// messages are data and are never interpolated into HTML.

import { state } from '../../state.js';
import { registerWindowCleanup } from '../window_manager.js';
import { contextBus } from '../context_bus.js';
import { DESKTOPS } from '../desktop.js';
import {
    readDashboardError,
    fetchDashboardManifest,
    fetchDashboardLayout,
    saveDashboardLayout,
    deriveManifestFromSnapshot,
    defaultLayout,
} from './dashboard_manifest.js';
import {
    createDashboardCard,
    renderDashboardWidget,
    renderDashboardSummary,
    renderDashboardStreamStatus,
    renderDashboardLayoutMessage,
    renderDashboardHiddenCards,
} from './dashboard_cards.js';
import { createDashboardLiveStream } from './dashboard_live.js';

const WEATHER_CITY_KEY = 'aethel_sphere_weather_city';
const DASHBOARD_PATH = '/v1/sphere/dashboard';
// The kernel event bus stays the fallback path; the stream carries the same events.
const EVENTS_PATH = '/v1/sphere/events';
const STREAM_PATH = '/v1/sphere/dashboard/stream';
const REFRESH_MS = 30000;
const EVENT_POLL_MS = 3000;

let refreshTimer = null;
let refreshUnregister = null;
let eventTimer = null;
let eventRefreshTimer = null;
let liveStream = null;
let contextUnsubscribe = null;
let lastEventSeq = 0;
let loading = false;

function openApp(appId, objectId) {
    if (!appId || typeof window.openSphereApp !== 'function') return;
    window.openSphereApp(appId, objectId ? { objectId } : undefined);
}

// Kept as a named function so the deep-link contract stays one explicit call site.
function openWidget(widget) {
    openApp(widget.app_id, widget.object_id);
}

function currentDesktopId() {
    const context = contextBus.getContext();
    const id = context && typeof context.activeDesktop === 'string' ? context.activeDesktop : 'PERSONAL';
    return DESKTOPS.some(entry => entry.id === id) ? id : 'PERSONAL';
}

function boundedMessage(error, fallback) {
    const raw = String(error && error.message ? error.message : error || fallback);
    const cleaned = raw.replace(/[\u0000-\u001f\u007f]/g, ' ').trim().slice(0, 160);
    return cleaned || fallback;
}

function desktopFromContext(context) {
    const id = context && typeof context.activeDesktop === 'string' ? context.activeDesktop : '';
    return DESKTOPS.some(entry => entry.id === id) ? id : '';
}

/** Build the static dashboard chrome once; it is updated in place afterwards. */
function buildDashboardShell(body) {
    const container = document.createElement('div');
    container.className = 'sphere-dashboard-container font-mono';
    container.style.cssText = 'display:flex; flex-direction:column; height:100%; gap:12px; overflow-y:auto; padding-right:4px; color:#fff;';

    const greetingCard = document.createElement('article');
    greetingCard.className = 'glass-card';
    greetingCard.style.cssText = 'background:linear-gradient(135deg, rgba(0,240,255,0.08), rgba(0,0,0,0.5)); border:1px solid var(--vgt-cyan); border-radius:10px; padding:16px; display:flex; justify-content:space-between; align-items:center; gap:12px;';

    const greetText = document.createElement('div');
    const kicker = document.createElement('span');
    kicker.style.cssText = 'font-size:10px; color:var(--vgt-cyan); letter-spacing:0.05em; font-weight:bold;';
    kicker.textContent = 'AETHEL // PERSONAL OPERATIONS';
    const salutation = document.createElement('h2');
    salutation.style.cssText = 'margin:2px 0 0; font-size:18px; color:#fff;';
    salutation.textContent = 'Guten Tag, Operator.';
    const stamp = document.createElement('small');
    stamp.style.cssText = 'color:var(--vgt-text-dim); font-size:11px;';
    const now = new Date();
    stamp.textContent = `${now.toLocaleDateString('de-DE', { weekday: 'long', day: '2-digit', month: 'long', year: 'numeric' })} · ${now.toLocaleTimeString('de-DE', { hour: '2-digit', minute: '2-digit' })}`;
    greetText.append(kicker, salutation, stamp);

    const statusBadge = document.createElement('div');
    statusBadge.style.cssText = 'text-align:right; font-size:11px; flex:0 0 auto;';
    const statusLine = document.createElement('span');
    statusLine.style.cssText = 'color:var(--vgt-text-dim); font-weight:bold;';
    statusLine.textContent = '○ VERBINDUNG WIRD GEPRÜFT';
    const statusNote = document.createElement('small');
    statusNote.style.cssText = 'color:var(--vgt-text-dim); display:block;';
    statusNote.textContent = 'Dashboard-Service';
    const streamLine = document.createElement('small');
    streamLine.className = 'sphere-dashboard-stream-status font-mono';
    streamLine.style.cssText = 'color:var(--vgt-text-dim); display:block;';
    streamLine.textContent = '◌ STREAM';
    statusBadge.append(statusLine, statusNote, streamLine);
    greetingCard.append(greetText, statusBadge);

    const layoutBanner = document.createElement('div');
    layoutBanner.className = 'glass-card sphere-dashboard-layout-error hidden';
    layoutBanner.setAttribute('role', 'alert');
    layoutBanner.style.cssText = 'border:1px solid var(--vgt-red, #ff4d4d); background:rgba(255,77,77,0.08); color:var(--vgt-red, #ff4d4d); border-radius:8px; padding:8px 10px; font-size:10px; line-height:1.5;';

    const grid = document.createElement('div');
    grid.className = 'sphere-dashboard-grid';
    grid.style.cssText = 'display:grid; grid-template-columns:1fr 1fr; gap:10px;';

    const hiddenRow = document.createElement('div');
    hiddenRow.className = 'sphere-dashboard-hidden hidden';
    hiddenRow.style.cssText = 'display:flex; flex-wrap:wrap; gap:6px; align-items:center;';

    container.append(greetingCard, layoutBanner, grid, hiddenRow);
    body.appendChild(container);
    return { statusLine, statusNote, streamLine, layoutBanner, grid, hiddenRow };
}

export async function renderDashboardApp(body) {
    if (!body) return;
    if (liveStream) {
        liveStream.stop();
        liveStream = null;
    }
    stopEventPolling();
    if (refreshTimer) {
        clearInterval(refreshTimer);
        refreshTimer = null;
    }
    if (eventRefreshTimer) {
        clearTimeout(eventRefreshTimer);
        eventRefreshTimer = null;
    }
    if (contextUnsubscribe) {
        contextUnsubscribe();
        contextUnsubscribe = null;
    }
    body.replaceChildren();

    const shell = buildDashboardShell(body);
    const { statusLine, statusNote, streamLine, layoutBanner, grid, hiddenRow } = shell;
    let desktop = currentDesktopId();
    let manifest = null;
    let layout = null;
    const cardShells = new Map();
    const latestWidgets = new Map();

    const setLayoutMessage = message => renderDashboardLayoutMessage(layoutBanner, message);
    const windowIsHidden = () => {
        const windowEl = body.closest('.sphere-window');
        return windowEl ? windowEl.classList.contains('hidden') : false;
    };

    function ensureShell(manifestWidget) {
        let cardShell = cardShells.get(manifestWidget.id);
        if (cardShell) return cardShell;
        cardShell = createDashboardCard(manifestWidget, {
            onOpen: () => {
                const current = latestWidgets.get(manifestWidget.id);
                if (current) {
                    openWidget(current);
                    return;
                }
                openApp(manifestWidget.deepLinkApp, '');
            },
            onMoveUp: () => moveCard(manifestWidget.id, -1),
            onMoveDown: () => moveCard(manifestWidget.id, 1),
            onHide: () => setCardVisible(manifestWidget.id, false),
        });
        cardShells.set(manifestWidget.id, cardShell);
        return cardShell;
    }

    function hiddenManifestWidgets() {
        if (!layout) return [];
        const byID = new Map(manifest.widgets.map(widget => [widget.id, widget]));
        return layout.cards
            .filter(card => !card.visible && byID.has(card.id))
            .map(card => byID.get(card.id));
    }

    function renderBoard() {
        if (!manifest || !layout) {
            grid.replaceChildren();
            return;
        }
        const byID = new Map(manifest.widgets.map(widget => [widget.id, widget]));
        const ordered = layout.cards.slice().sort((left, right) => (left.order - right.order) || String(left.id).localeCompare(String(right.id)));
        const placed = new Set();
        for (const card of ordered) {
            const manifestWidget = byID.get(card.id);
            if (!manifestWidget) continue; // a layout may reference a retired card; it is dropped
            placed.add(card.id);
            const cardShell = ensureShell(manifestWidget);
            if (card.visible) {
                grid.appendChild(cardShell.card); // append moves the existing node into order
            } else if (cardShell.card.parentElement === grid) {
                cardShell.card.remove();
            }
        }
        for (const [id, cardShell] of Array.from(cardShells.entries())) {
            if (placed.has(id)) continue;
            cardShell.card.remove();
            cardShells.delete(id);
        }
        renderDashboardHiddenCards(hiddenRow, hiddenManifestWidgets(), id => setCardVisible(id, true));
    }

    async function reloadLayout() {
        if (!manifest) return;
        try {
            layout = await fetchDashboardLayout(state.API_BASE, desktop, manifest);
            setLayoutMessage('');
        } catch (error) {
            layout = defaultLayout(desktop, manifest);
            setLayoutMessage(`Layout für ${desktop} nicht geladen: ${boundedMessage(error, 'unbekannter Fehler')} – Standardreihenfolge aktiv.`);
        }
        renderBoard();
    }

    async function persistLayout(nextCards) {
        if (!manifest || !layout) return;
        const previous = layout;
        layout = { ...layout, cards: nextCards };
        renderBoard();
        try {
            layout = await saveDashboardLayout(state.API_BASE, layout, manifest);
            setLayoutMessage('');
        } catch (error) {
            layout = previous; // rollback: a change the backend refused must not look saved
            setLayoutMessage(`Layout konnte nicht gespeichert werden: ${boundedMessage(error, 'unbekannter Fehler')}`);
        }
        renderBoard();
    }

    function orderedCards() {
        if (!layout) return [];
        return layout.cards.slice().sort((left, right) => (left.order - right.order) || String(left.id).localeCompare(String(right.id)));
    }

    function moveCard(id, delta) {
        const cards = orderedCards();
        const index = cards.findIndex(card => card.id === id);
        const target = index + delta;
        if (index < 0 || target < 0 || target >= cards.length) return;
        const [moved] = cards.splice(index, 1);
        cards.splice(target, 0, moved);
        void persistLayout(cards.map((card, position) => ({ id: card.id, order: position, visible: card.visible })));
    }

    function setCardVisible(id, visible) {
        const next = orderedCards().map((card, position) => ({
            id: card.id,
            order: position,
            visible: card.id === id ? visible : card.visible,
        }));
        void persistLayout(next);
    }

    async function loadSnapshot() {
        if (loading) return;
        loading = true;
        const city = localStorage.getItem(WEATHER_CITY_KEY) || '';
        try {
            const query = city ? `?city=${encodeURIComponent(city)}` : '';
            const response = await fetch(`${state.API_BASE}${DASHBOARD_PATH}${query}`);
            if (!response.ok) throw new Error(await readDashboardError(response));
            const snapshot = await response.json();
            const widgets = Array.isArray(snapshot.widgets) ? snapshot.widgets : [];
            latestWidgets.clear();
            for (const widget of widgets) {
                if (widget && typeof widget.id === 'string') latestWidgets.set(widget.id, widget);
            }
            if (!manifest) {
                // The manifest endpoint is the contract, but a snapshot still names real
                // widgets. Rendering those keeps the dashboard usable and says it is degraded.
                manifest = deriveManifestFromSnapshot(snapshot);
                await reloadLayout();
                const layoutProblem = layoutBanner.textContent;
                setLayoutMessage(layoutProblem
                    ? `Widget-Manifest nicht verfügbar. ${layoutProblem}`
                    : 'Widget-Manifest nicht verfügbar – Karten aus dem Live-Snapshot abgeleitet.');
            }
            for (const manifestWidget of manifest.widgets) {
                const cardShell = cardShells.get(manifestWidget.id);
                if (!cardShell) continue;
                const viewModel = latestWidgets.get(manifestWidget.id);
                if (viewModel) {
                    renderDashboardWidget(cardShell, viewModel);
                } else {
                    renderDashboardWidget(cardShell, {
                        id: manifestWidget.id,
                        status: 'error',
                        value: 'NICHT IM SNAPSHOT',
                        detail: 'Der Dashboard-Service lieferte dieses Widget nicht.',
                    });
                }
            }
            renderDashboardSummary(statusLine, statusNote, snapshot.summary);
        } catch (error) {
            // A complete failure means no widget payload at all; every shell must say so.
            statusLine.style.color = 'var(--vgt-red, #ff4d4d)';
            statusLine.textContent = '○ GETRENNT';
            statusNote.textContent = boundedMessage(error, 'Dashboard-Service nicht erreichbar.');
            for (const cardShell of cardShells.values()) {
                renderDashboardWidget(cardShell, { status: 'error', value: 'NICHT ERREICHBAR', detail: 'Dashboard-Service nicht erreichbar.' });
            }
        } finally {
            loading = false;
        }
    }

    function handleKernelEvent(seq) {
        const value = Number(seq);
        if (!Number.isFinite(value) || value <= 0) {
            console.warn('[DASHBOARD] kernel event without a usable sequence:', seq);
            return;
        }
        if (value <= lastEventSeq) return;
        lastEventSeq = value;
        if (windowIsHidden()) return;
        if (eventRefreshTimer) return; // coalesce a burst of events into one snapshot read
        eventRefreshTimer = setTimeout(() => {
            eventRefreshTimer = null;
            void loadSnapshot();
        }, 150);
    }

    function pollEvents() {
        if (windowIsHidden()) return;
        const poll = async () => {
            try {
                const response = await fetch(`${state.API_BASE}${EVENTS_PATH}?since=${lastEventSeq}&limit=50`);
                if (!response.ok) return; // the fixed snapshot refresh remains the fallback
                const payload = await response.json();
                const latest = Number(payload.latest_seq) || 0;
                const events = Array.isArray(payload.events) ? payload.events : [];
                const hasNew = latest > lastEventSeq || (lastEventSeq === 0 && events.length > 0);
                lastEventSeq = latest;
                if (hasNew) await loadSnapshot();
            } catch (error) {
                // A transient poll failure must not tear down the dashboard; the timer retries.
                console.warn('[DASHBOARD] event poll failed:', boundedMessage(error, 'event bus unreachable'));
            }
        };
        void poll();
    }

    function startEventPolling() {
        if (eventTimer) return;
        eventTimer = setInterval(pollEvents, EVENT_POLL_MS);
    }

    function stopEventPolling() {
        if (!eventTimer) return;
        clearInterval(eventTimer);
        eventTimer = null;
    }

    function startLiveStream() {
        if (liveStream) liveStream.stop();
        liveStream = createDashboardLiveStream({
            apiBase: state.API_BASE,
            streamPath: STREAM_PATH,
            getCursor: () => lastEventSeq,
            onEvent: handleKernelEvent,
            onStatus: (mode, note) => {
                renderDashboardStreamStatus(streamLine, mode, note);
                if (mode === 'polling' || mode === 'unsupported') startEventPolling();
                if (mode === 'live') stopEventPolling();
            },
        });
        liveStream.start();
    }

    async function loadManifest() {
        try {
            manifest = await fetchDashboardManifest(state.API_BASE);
            setLayoutMessage('');
        } catch (error) {
            manifest = null;
            setLayoutMessage(`Widget-Manifest nicht verfügbar: ${boundedMessage(error, 'unbekannter Fehler')}`);
        }
        if (manifest) await reloadLayout();
        renderBoard();
    }

    renderDashboardStreamStatus(streamLine, 'reconnect', 'Stream wird gestartet …');
    await loadManifest();
    await loadSnapshot();

    if (refreshTimer) clearInterval(refreshTimer);
    refreshTimer = setInterval(() => {
        if (windowIsHidden()) return;
        void loadSnapshot();
    }, REFRESH_MS);

    contextUnsubscribe = contextBus.on('context:changed', context => {
        const nextDesktop = desktopFromContext(context);
        if (!nextDesktop || nextDesktop === desktop) return;
        desktop = nextDesktop;
        if (manifest) {
            void reloadLayout();
        }
    });

    startLiveStream();

    // Closing the window stops the stream, the fallback poll and the refresh timer; a re-render
    // replaces the hook instead of stacking a second one.
    if (refreshUnregister) {
        refreshUnregister();
        refreshUnregister = null;
    }
    const windowEl = body.closest('.sphere-window');
    if (windowEl) {
        refreshUnregister = registerWindowCleanup(windowEl, () => {
            if (refreshTimer) {
                clearInterval(refreshTimer);
                refreshTimer = null;
            }
            stopEventPolling();
            if (eventRefreshTimer) {
                clearTimeout(eventRefreshTimer);
                eventRefreshTimer = null;
            }
            if (contextUnsubscribe) {
                contextUnsubscribe();
                contextUnsubscribe = null;
            }
            if (liveStream) {
                liveStream.stop();
                liveStream = null;
            }
            renderDashboardStreamStatus(streamLine, 'stopped', 'Dashboard-Fenster geschlossen.');
        });
    }
}
