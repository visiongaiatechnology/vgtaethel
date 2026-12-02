// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/dashboard_cards.js
// Purpose: Safe DOM construction for dashboard cards and the status surfaces.
//
// Every string that reaches the DOM comes from textContent, never from an HTML string: widget
// titles, detail lines and backend error text are data. The only presentation metadata kept
// client-side is the icon/accent per widget id; titles, order and visibility come from the
// backend manifest and the per-desktop layout.

// Presentation only. A card without an entry still renders; the manifest owns its title.
const WIDGET_VISUALS = {
    travel: { icon: '🗺', accent: 'var(--vgt-orange)' },
    planner: { icon: '⏰', accent: 'var(--vgt-cyan)' },
    research: { icon: '🔎', accent: 'var(--vgt-purple, #a078ff)' },
    runs: { icon: '▶', accent: 'var(--vgt-green)' },
    markets: { icon: '◇', accent: 'var(--vgt-cyan)' },
    weather: { icon: '☼', accent: 'var(--vgt-cyan)' },
};

const CARD_STYLE = 'background:rgba(255,255,255,0.02); border:1px solid rgba(255,255,255,0.08); border-radius:8px; padding:12px; display:flex; flex-direction:column; gap:6px;';
const CONTROL_STYLE = 'background:none; border:1px solid rgba(255,255,255,0.18); color:var(--vgt-text-dim); border-radius:4px; font-size:10px; line-height:1; padding:2px 5px; cursor:pointer;';

function makeControl(label, title, onClick) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'sphere-dashboard-card-control font-mono';
    button.textContent = label;
    button.title = title;
    button.setAttribute('aria-label', title);
    button.style.cssText = CONTROL_STYLE;
    button.addEventListener('click', event => {
        event.preventDefault();
        event.stopPropagation();
        onClick();
    });
    button.addEventListener('mousedown', event => event.stopPropagation());
    return button;
}

/**
 * Build one card shell. The shell is created once and updated in place, so a refresh never
 * re-mounts the dashboard or steals focus.
 * @param {object} widget manifest entry
 * @param {object} handlers { onOpen, onMoveUp, onMoveDown, onHide }
 */
export function createDashboardCard(widget, handlers) {
    const visual = WIDGET_VISUALS[widget.id] || { icon: '◈', accent: 'var(--vgt-cyan)' };
    const card = document.createElement('article');
    card.className = 'glass-card sphere-dashboard-card';
    card.dataset.widgetId = widget.id;
    card.style.cssText = CARD_STYLE;
    card.setAttribute('aria-label', widget.title || widget.id);

    const head = document.createElement('div');
    head.style.cssText = 'display:flex; justify-content:space-between; align-items:center; gap:8px;';

    const labelEl = document.createElement('strong');
    labelEl.style.cssText = `font-size:11px; color:${visual.accent};`;
    labelEl.textContent = `${visual.icon} ${widget.title || widget.id}`;

    const controls = document.createElement('div');
    controls.className = 'sphere-dashboard-card-controls';
    controls.style.cssText = 'display:flex; gap:3px; flex:0 0 auto;';
    if (handlers && typeof handlers.onMoveUp === 'function') {
        controls.append(
            makeControl('↑', 'Karte nach oben', handlers.onMoveUp),
            makeControl('↓', 'Karte nach unten', handlers.onMoveDown),
            makeControl('✕', 'Karte ausblenden', handlers.onHide),
        );
    }

    head.append(labelEl, controls);

    const valueEl = document.createElement('b');
    valueEl.style.cssText = 'font-size:13px; color:#fff;';
    valueEl.textContent = 'wird geladen …';

    const detailEl = document.createElement('small');
    detailEl.style.cssText = 'color:var(--vgt-text-dim); font-size:10px; line-height:1.5;';
    detailEl.textContent = '';

    const badgeEl = document.createElement('small');
    badgeEl.className = 'sphere-dashboard-card-badge';
    badgeEl.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';
    badgeEl.textContent = '';

    card.append(head, valueEl, badgeEl, detailEl);

    if (handlers && typeof handlers.onOpen === 'function') {
        card.setAttribute('role', 'button');
        card.setAttribute('tabindex', '0');
        card.style.cursor = 'pointer';
        card.addEventListener('click', handlers.onOpen);
        card.addEventListener('keydown', event => {
            if (event.key === 'Enter' || event.key === ' ') {
                event.preventDefault();
                handlers.onOpen();
            }
        });
    }
    return { card, labelEl, badgeEl, valueEl, detailEl, controls };
}

/** Render one widget ViewModel. Every branch is an explicit backend status. */
export function renderDashboardWidget(shell, widget) {
    shell.valueEl.style.color = '#fff';
    switch (widget.status) {
        case 'ok':
            shell.badgeEl.textContent = (widget.source || '').toUpperCase();
            shell.valueEl.textContent = widget.value || '—';
            shell.detailEl.textContent = widget.detail || '';
            break;
        case 'empty':
            shell.badgeEl.textContent = '';
            shell.valueEl.style.color = 'var(--vgt-text-dim)';
            shell.valueEl.textContent = widget.value || 'Keine Daten erfasst';
            shell.detailEl.textContent = widget.detail || '';
            break;
        case 'unavailable':
            shell.badgeEl.textContent = '';
            shell.valueEl.style.color = 'var(--vgt-text-dim)';
            shell.valueEl.textContent = widget.value || 'NICHT KONFIGURIERT';
            shell.detailEl.textContent = widget.detail || '';
            break;
        default:
            shell.badgeEl.textContent = '';
            shell.valueEl.textContent = widget.value || 'NICHT ERREICHBAR';
            shell.valueEl.style.color = 'var(--vgt-red, #ff4d4d)';
            shell.detailEl.textContent = widget.detail || widget.error || 'Quelle nicht erreichbar.';
            break;
    }
}

/** Summary line for the greeting card: computed only from the backend's summary counters. */
export function renderDashboardSummary(statusLine, statusNote, summary) {
    const total = Number(summary && summary.total) || 0;
    const ok = Number(summary && summary.ok) || 0;
    const empty = Number(summary && summary.empty) || 0;
    const error = Number(summary && summary.error) || 0;
    const unavailable = Number(summary && summary.unavailable) || 0;
    const answered = ok + empty;

    if (total === 0) {
        statusLine.style.color = 'var(--vgt-text-dim)';
        statusLine.textContent = '○ KEINE QUELLEN';
        statusNote.textContent = 'Der Dashboard-Service meldete keine Widgets.';
        return;
    }
    if (error + unavailable === 0) {
        statusLine.style.color = 'var(--vgt-green)';
        statusLine.textContent = '● VERBUNDEN';
        statusNote.textContent = `${answered} von ${total} Quellen geantwortet`;
        return;
    }
    if (answered === 0) {
        statusLine.style.color = 'var(--vgt-red, #ff4d4d)';
        statusLine.textContent = '○ GETRENNT';
        statusNote.textContent = 'Keine Quelle erreichbar';
        return;
    }
    statusLine.style.color = 'var(--vgt-orange)';
    statusLine.textContent = '◐ TEILWEISE';
    statusNote.textContent = `${answered} von ${total} Quellen geantwortet`;
}

/** Show the live-channel mode next to the snapshot status. */
export function renderDashboardStreamStatus(streamLine, mode, note) {
    const messages = {
        live: { text: '● LIVE', color: 'var(--vgt-green)' },
        reconnect: { text: '◌ VERBINDE …', color: 'var(--vgt-orange)' },
        polling: { text: '◐ POLLING', color: 'var(--vgt-orange)' },
        unsupported: { text: '◐ POLLING', color: 'var(--vgt-orange)' },
        stopped: { text: '○ GETRENNT', color: 'var(--vgt-text-dim)' },
    };
    const message = messages[mode] || messages.stopped;
    streamLine.style.color = message.color;
    streamLine.textContent = message.text;
    streamLine.title = note || '';
}

/** Turn the layout banner into the visible error surface, or clear it. */
export function renderDashboardLayoutMessage(bannerEl, message) {
    bannerEl.textContent = message || '';
    bannerEl.classList.toggle('hidden', !message);
}

/** Restore row for cards this desktop has hidden. */
export function renderDashboardHiddenCards(hostEl, hiddenWidgets, onRestore) {
    hostEl.replaceChildren();
    if (hiddenWidgets.length === 0) {
        hostEl.classList.add('hidden');
        return;
    }
    hostEl.classList.remove('hidden');
    const label = document.createElement('span');
    label.style.cssText = 'font-size:9px; color:var(--vgt-text-dim); text-transform:uppercase; letter-spacing:0.05em;';
    label.textContent = 'Ausgeblendete Karten';
    hostEl.append(label);
    for (const widget of hiddenWidgets) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'sphere-dashboard-restore font-mono';
        button.style.cssText = CONTROL_STYLE + ' display:inline-flex; gap:4px; align-items:center;';
        button.textContent = `＋ ${widget.title || widget.id}`;
        button.title = `${widget.title || widget.id} wieder einblenden`;
        button.addEventListener('click', () => onRestore(widget.id));
        hostEl.append(button);
    }
}
