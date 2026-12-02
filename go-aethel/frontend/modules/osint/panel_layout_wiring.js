// STATUS: DIAMANT VGT SUPREME
// VGT AETHEL - Global Watch panel layout wiring: one wire function per surface.
// Geometry, persistence schema and keyboard primitives live in ./panel_layout.js.

import {
    readGwPanelState,
    writeGwPanelState,
    clampGwPanelSize,
    clampDimension,
    createGwResizeHandle,
    createGwCollapseControl,
} from './panel_layout.js';

function query(selector, root) {
    try {
        return (root || document).querySelector(selector);
    } catch (_) {
        return null;
    }
}

/** Wrap a floating panel's non-header children into one scroll area (no clipped actions). */
function ensurePanelScrollBody(panel, headerSelector) {
    if (!panel) return null;
    let scroll = panel.querySelector(':scope > .gw-panel-scroll');
    if (scroll) return scroll;
    const header = query(headerSelector, panel);
    scroll = document.createElement('div');
    scroll.className = 'gw-panel-scroll';
    Array.from(panel.children).forEach((child) => {
        if (child === header || child.classList.contains('gw-panel-resizer')) return;
        scroll.appendChild(child);
    });
    panel.appendChild(scroll);
    panel.classList.add('gw-panel-layout');
    return scroll;
}

function wireFloatingPanel(options) {
    const panel = query(options.selector);
    if (!panel || panel._gwPanelLayoutBound) return null;
    panel._gwPanelLayoutBound = true;
    const header = query(options.headerSelector, panel);
    const body = query(options.bodySelector, panel);
    const button = query(options.buttonSelector, panel);
    const collapse = createGwCollapseControl({
        panelId: options.id,
        panel,
        header,
        button,
        body,
        panelClass: options.panelClass,
        label: options.label,
    });
    createGwResizeHandle({
        panelId: options.id,
        target: panel,
        dir: 'both',
        minW: options.minW,
        minH: options.minH,
        maxW: options.maxW,
        maxH: options.maxH,
        label: (options.label || 'Panel') + ' vergrößern/verkleinern',
        onToggleCollapse: collapse ? () => collapse.toggleCollapsed() : undefined,
    });
    return { panel, collapse };
}

function wireSelectionPanel() {
    const panel = query('#gw-selection-panel');
    if (!panel || panel._gwPanelLayoutBound) return;
    panel._gwPanelLayoutBound = true;
    const header = query('.gw-selection-head', panel);
    ensurePanelScrollBody(panel, '.gw-selection-head');
    const collapse = createGwCollapseControl({
        panelId: 'selection',
        panel,
        header,
        label: 'Ausgewählte Meldung',
    });
    createGwResizeHandle({
        panelId: 'selection',
        target: panel,
        dir: 'both',
        minW: 250,
        minH: 170,
        maxW: 560,
        maxH: 560,
        label: 'Auswahl-Panel vergrößern/verkleinern',
        onToggleCollapse: collapse ? () => collapse.toggleCollapsed() : undefined,
    });
}

function syncFeedDockCollapseState(dock, host) {
    if (!dock) return;
    const both = dock.classList.contains('gw-news-row-collapsed') && dock.classList.contains('gw-hazard-row-collapsed');
    dock.classList.toggle('gw-both-rows-collapsed', both);
    if (host) host.classList.toggle('gw-feed-dock-collapsed', dock.classList.contains('gw-dock-collapsed'));
}

function wireFeedDock() {
    const dock = query('#gw-feed-panel');
    const newsPanel = query('#gw-news-panel', dock);
    const host = query('#view-global-watch');
    if (!dock || !host || dock._gwPanelLayoutBound) return;
    dock._gwPanelLayoutBound = true;
    dock.classList.add('gw-dock-managed');
    const newsCollapse = createGwCollapseControl({
        panelId: 'news-panel',
        panel: newsPanel || dock,
        header: query('.gw-news-header, .gw-feed-header', newsPanel || dock),
        panelClass: newsPanel ? 'gw-news-collapsed' : 'gw-dock-collapsed',
        label: 'Nachrichtenfeed',
        onApply: (collapsed) => {
            if (newsPanel) dock.classList.toggle('gw-news-row-collapsed', collapsed);
            else dock.classList.toggle('gw-dock-collapsed', collapsed);
            syncFeedDockCollapseState(dock, host);
        },
    });
    createGwResizeHandle({
        panelId: 'feed-dock',
        target: dock,
        appendTo: query('.gw-body-triple', host),
        dir: 'x',
        minW: 240,
        minH: 200,
        maxW: 620,
        maxH: 640,
        className: 'gw-feed-width-resizer',
        label: 'Breite des Nachrichtenfeeds ändern',
        onApply: (width) => host.style.setProperty('--gw-feed-width', width + 'px'),
        onToggleCollapse: newsCollapse ? () => newsCollapse.toggleCollapsed() : undefined,
    });
}

/** Re-enable the hazard splitter (height resize) with pointer + keyboard + aria support. */
export function wireGwHazardSplitter() {
    const splitter = query('#gw-hazard-splitter');
    const panel = query('#gw-hazard-panel');
    const dock = query('#gw-feed-panel');
    const host = query('#view-global-watch');
    if (!splitter || !panel || !dock || splitter._gwBound) return;
    splitter._gwBound = true;
    splitter.classList.add('gw-splitter-active');
    splitter.setAttribute('role', 'separator');
    splitter.setAttribute('tabindex', '0');
    splitter.setAttribute('aria-orientation', 'horizontal');
    splitter.setAttribute('aria-label', 'Höhe der Naturereignisse ändern: Pfeiltasten, Home/End');
    const collapse = createGwCollapseControl({
        panelId: 'hazard',
        panel: query('#gw-hazard-panel'),
        header: query('.gw-hazard-header', panel),
        panelClass: 'gw-hazard-collapsed',
        label: 'Naturereignisse',
        onApply: (collapsed) => {
            dock.classList.toggle('gw-hazard-row-collapsed', collapsed);
            syncFeedDockCollapseState(dock, host);
        },
    });
    const maxHeight = () => {
        const dockHeight = dock.getBoundingClientRect().height || 0;
        const current = panel.getBoundingClientRect().height || 0;
        return Math.max(140, Math.round(dockHeight * 0.72), Math.round(current));
    };
    const setHeight = (value, persist) => {
        const height = clampDimension(Number(value) || 220, 120, maxHeight());
        dock.style.setProperty('--gw-hazard-height', height + 'px');
        splitter.setAttribute('aria-valuemin', '120');
        splitter.setAttribute('aria-valuemax', String(maxHeight()));
        splitter.setAttribute('aria-valuenow', String(height));
        splitter.setAttribute('aria-valuetext', height + ' Pixel Höhe');
        if (persist) writeGwPanelState('hazard', { h: height });
        return height;
    };
    const saved = readGwPanelState('hazard');
    let legacyHeight = null;
    try { legacyHeight = Number(window.localStorage.getItem('aethel.gw.hazardHeight')); } catch (_) { /* optional */ }
    setHeight(saved && saved.h ? saved.h : (Number.isFinite(legacyHeight) && legacyHeight >= 120 ? legacyHeight : 220), false);

    let dragging = false;
    let startY = 0;
    let startHeight = 0;
    splitter.addEventListener('pointerdown', (event) => {
        if (event.pointerType === 'mouse' && event.button !== 0) return;
        dragging = true;
        startY = event.clientY;
        startHeight = panel.getBoundingClientRect().height;
        splitter.classList.add('dragging');
        document.body.style.cursor = 'ns-resize';
        document.body.style.userSelect = 'none';
        event.preventDefault();
    });
    window.addEventListener('pointermove', (event) => {
        if (!dragging) return;
        setHeight(startHeight + (startY - event.clientY), false);
    });
    const stop = () => {
        if (!dragging) return;
        dragging = false;
        splitter.classList.remove('dragging');
        document.body.style.cursor = '';
        document.body.style.userSelect = '';
        setHeight(panel.getBoundingClientRect().height, true);
    };
    window.addEventListener('pointerup', stop);
    window.addEventListener('pointercancel', stop);
    splitter.addEventListener('keydown', (event) => {
        const step = event.shiftKey ? 48 : 16;
        const current = panel.getBoundingClientRect().height || Number(splitter.getAttribute('aria-valuenow')) || 220;
        if (event.key === 'ArrowUp') setHeight(current + step, true);
        else if (event.key === 'ArrowDown') setHeight(current - step, true);
        else if (event.key === 'Home') setHeight(120, true);
        else if (event.key === 'End') setHeight(maxHeight(), true);
        else if (event.key === 'Enter' || event.key === ' ') {
            if (collapse) collapse.toggleCollapsed();
        } else return;
        event.preventDefault();
    });
}

const GW_BRIEFING_BOUNDS = { minW: 380, minH: 280, maxW: 1600, maxH: 1100 };

function positionGwBriefingWindow(overlay, width) {
    const parentWidth = overlay.offsetParent && overlay.offsetParent.clientWidth ? overlay.offsetParent.clientWidth : (window.innerWidth || 1024);
    overlay.style.left = Math.max(12, Math.round((parentWidth - width) / 2)) + 'px';
    overlay.style.top = '12px';
}

function wireBriefingOverlay() {
    const overlay = query('#gw-briefing-overlay');
    if (!overlay || overlay._gwPanelLayoutBound) return;
    overlay._gwPanelLayoutBound = true;
    const actions = query('.gw-briefing-header-actions', overlay);
    const saved = readGwPanelState('briefing') || {};
    // "collapsed" for this panel means: shown as a compact, resizable window instead of
    // the full-bleed overlay. The label states the mode, not the persistence internals.
    let windowed = saved.collapsed === true;
    const toggle = document.createElement('button');
    toggle.type = 'button';
    toggle.className = 'gw-tool-btn gw-panel-toggle';
    if (actions) actions.insertBefore(toggle, actions.firstChild);
    else overlay.appendChild(toggle);

    const restored = clampGwPanelSize(
        saved.w !== undefined ? saved.w : 900,
        saved.h !== undefined ? saved.h : 620,
        GW_BRIEFING_BOUNDS,
    );

    const handle = createGwResizeHandle({
        panelId: 'briefing',
        target: overlay,
        dir: 'both',
        minW: GW_BRIEFING_BOUNDS.minW,
        minH: GW_BRIEFING_BOUNDS.minH,
        maxW: GW_BRIEFING_BOUNDS.maxW,
        maxH: GW_BRIEFING_BOUNDS.maxH,
        className: 'gw-briefing-resizer',
        label: 'Lagebriefing-Fenster vergrößern/verkleinern',
        onApply: (w, h) => {
            overlay.style.width = w + 'px';
            overlay.style.height = h + 'px';
            positionGwBriefingWindow(overlay, w);
        },
        onToggleCollapse: () => setWindowed(!windowed),
    });

    function setWindowed(next, persist) {
        windowed = next;
        overlay.classList.toggle('gw-overlay-windowed', windowed);
        toggle.textContent = windowed ? 'VOLLBILD' : 'KOMPAKT';
        toggle.setAttribute('aria-pressed', windowed ? 'true' : 'false');
        toggle.setAttribute('aria-expanded', windowed ? 'true' : 'false');
        toggle.setAttribute('aria-label', windowed ? 'Lagebriefing als Vollbild anzeigen' : 'Lagebriefing als kompaktes Fenster anzeigen');
        toggle.title = windowed ? 'Vollbild' : 'Kompaktes, skalierbares Fenster';
        overlay.dataset.gwCollapsed = windowed ? 'true' : 'false';
        if (!windowed) {
            overlay.style.width = '';
            overlay.style.height = '';
            overlay.style.left = '';
            overlay.style.top = '';
        } else {
            const current = readGwPanelState('briefing') || {};
            const size = clampGwPanelSize(
                current.w !== undefined ? current.w : restored.w,
                current.h !== undefined ? current.h : restored.h,
                GW_BRIEFING_BOUNDS,
            );
            overlay.style.width = size.w + 'px';
            overlay.style.height = size.h + 'px';
            positionGwBriefingWindow(overlay, size.w);
            if (handle) {
                handle.setAttribute('aria-valuenow', String(size.w));
                handle.setAttribute('aria-valuetext', size.w + ' × ' + size.h + ' Pixel');
            }
        }
        if (persist) writeGwPanelState('briefing', { collapsed: windowed });
    }
    toggle.addEventListener('click', (event) => {
        event.preventDefault();
        event.stopPropagation();
        setWindowed(!windowed, true);
    });
    setWindowed(windowed, false);
}

function wireSettingsPanel() {
    const panel = query('#gw-settings-modal .gw-settings-panel');
    if (!panel || panel._gwPanelLayoutBound) return;
    panel._gwPanelLayoutBound = true;
    panel.classList.add('gw-panel-layout');
    createGwResizeHandle({
        panelId: 'settings',
        target: panel,
        dir: 'both',
        minW: 440,
        minH: 320,
        maxW: 1200,
        maxH: 1000,
        className: 'gw-settings-resizer',
        label: 'Einstellungs-Panel vergrößern/verkleinern',
    });
    wireSettingsSectionCollapses();
}

function wireSettingsSectionCollapses() {
    const sections = document.querySelectorAll('#gw-settings-modal .gw-settings-section');
    sections.forEach((section, index) => {
        if (!section || section._gwSectionCollapseBound) return;
        section._gwSectionCollapseBound = true;
        const key = 'settings.' + (section.id || 'section-' + index);
        let header = section.querySelector('.gw-settings-section-head');
        if (!header) {
            const title = section.querySelector('h3');
            if (!title) return;
            header = title;
        }
        const toggle = document.createElement('button');
        toggle.type = 'button';
        toggle.className = 'gw-panel-toggle gw-settings-section-toggle';
        header.appendChild(toggle);
        const saved = readGwPanelState(key);
        const apply = (collapsed, persist) => {
            section.classList.toggle('gw-section-collapsed', collapsed);
            toggle.setAttribute('aria-expanded', collapsed ? 'false' : 'true');
            toggle.setAttribute('aria-label', 'Abschnitt ' + (section.id || String(index + 1)) + (collapsed ? ' ausklappen' : ' einklappen'));
            toggle.title = collapsed ? 'Abschnitt ausklappen' : 'Abschnitt einklappen';
            toggle.textContent = collapsed ? '▸' : '▾';
            if (persist) writeGwPanelState(key, { collapsed });
        };
        apply(saved ? saved.collapsed === true : false, false);
        toggle.addEventListener('click', (event) => {
            event.preventDefault();
            event.stopPropagation();
            apply(!section.classList.contains('gw-section-collapsed'), true);
        });
    });
}

function wireReaderShell() {
    const shell = query('#gw-report-reader .gw-report-reader-shell');
    if (!shell || shell._gwPanelLayoutBound) return;
    shell._gwPanelLayoutBound = true;
    shell.classList.add('gw-panel-layout');
    createGwResizeHandle({
        panelId: 'reader',
        target: shell,
        dir: 'both',
        minW: 440,
        minH: 320,
        maxW: 1280,
        maxH: 1000,
        className: 'gw-reader-resizer',
        label: 'Artikel-Reader vergrößern/verkleinern',
    });
}

/** Wire every Global Watch surface. Idempotent; safe to call from initGlobalWatch once. */
export function wireGwPanelLayout() {
    if (typeof document === 'undefined') return;
    if (window.__gwPanelLayoutWired) return;
    window.__gwPanelLayoutWired = true;

    wireFloatingPanel({
        id: 'risk-hud',
        selector: '#gw-risk-hud',
        headerSelector: '#gw-risk-hud-head',
        buttonSelector: '#gw-risk-hud-collapse',
        bodySelector: '#gw-risk-hud-body',
        panelClass: 'gw-risk-hud-collapsed',
        label: 'Regionales Risiko',
        minW: 190, minH: 130, maxW: 560, maxH: 520,
    });
    const contactHud = query('#gw-contact-hud');
    if (contactHud && contactHud.closest('.gw-left-rail')) {
        if (!contactHud._gwPanelLayoutBound) {
            contactHud._gwPanelLayoutBound = true;
            createGwCollapseControl({
                panelId: 'contact-hud',
                panel: contactHud,
                header: query('#gw-contact-hud-head', contactHud),
                button: query('#gw-contact-hud-collapse', contactHud),
                body: query('#gw-contact-hud-body', contactHud),
                panelClass: 'gw-contact-hud-collapsed',
                label: 'Lokale Kontakte',
            });
        }
    } else {
        wireFloatingPanel({
            id: 'contact-hud',
            selector: '#gw-contact-hud',
            headerSelector: '#gw-contact-hud-head',
            buttonSelector: '#gw-contact-hud-collapse',
            bodySelector: '#gw-contact-hud-body',
            panelClass: 'gw-contact-hud-collapsed',
            label: 'Lokale Kontakte',
            minW: 190, minH: 110, maxW: 520, maxH: 460,
        });
    }
    wireSelectionPanel();
    wireFloatingPanel({
        id: 'explain',
        selector: '#gw-explain-drawer',
        headerSelector: '.gw-explain-head',
        bodySelector: '#gw-explain-body',
        panelClass: 'gw-panel-collapsed',
        label: 'Risiko-Erklärung',
        minW: 240, minH: 140, maxW: 560, maxH: 480,
    });
    wireFeedDock();
    wireGwHazardSplitter();
    wireBriefingOverlay();
    wireSettingsPanel();
    wireReaderShell();
}

/** A modal card is created per open; give it a resize grip and a bounded, scrollable body. */
export function wireGwModalCard(card) {
    if (!card || card._gwModalLayoutBound) return;
    card._gwModalLayoutBound = true;
    card.classList.add('gw-modal-resizable');
    const panelId = 'aethel-modal';
    createGwResizeHandle({
        panelId,
        target: card,
        dir: 'both',
        minW: 340,
        minH: 240,
        maxW: 900,
        maxH: 900,
        className: 'gw-modal-resizer',
        label: 'Dialog vergrößern/verkleinern',
    });
    const body = card.querySelector('#aethel-modal-body');
    if (body) body.classList.add('gw-modal-scroll');
}
