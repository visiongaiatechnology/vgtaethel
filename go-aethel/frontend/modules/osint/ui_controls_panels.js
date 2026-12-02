// VGT AETHEL - Global Watch UI controls: collapsibles, draggable float panels, hazard splitter.
// Extracted verbatim from the pre-split ui_controls.js; the public entry is ./ui_controls.js.
// Layout ownership (resize, collapse, persistence, keyboard) lives in ./panel_layout.js.

import { clampGwPanelPosition } from './projection.js';
import { wireGwPanelLayout, wireGwHazardSplitter } from './panel_layout_wiring.js';

export function wireGwCollapsibles() {
    document.querySelectorAll('[data-gw-collapse-btn]').forEach(btn => {
        if (btn._gwBound) return;
        btn._gwBound = true;
        btn.addEventListener('click', (e) => {
            e.preventDefault();
            const key = btn.getAttribute('data-gw-collapse-btn');
            const body = document.querySelector(`[data-gw-collapse-body="${key}"]`);
            if (!body) return;
            const open = !body.classList.contains('collapsed');
            body.classList.toggle('collapsed', open);
            btn.setAttribute('aria-expanded', open ? 'false' : 'true');
            const chev = btn.querySelector('.gw-collapse-chevron');
            if (chev) chev.textContent = open ? '▸' : '▾';
        });
    });
}

export function makeGwPanelDraggable(panelEl, handleEl, storageKey) {
    if (!panelEl || !handleEl || handleEl.dataset.gwDragBound === 'true') return;
    handleEl.dataset.gwDragBound = 'true';
    let dragging = false;
    let ox = 0, oy = 0, startL = 0, startT = 0;

    const applyPos = (left, top) => {
        const host = panelEl.offsetParent || document.getElementById('view-global-watch') || document.body;
        const hw = host.clientWidth || window.innerWidth;
        const hh = host.clientHeight || window.innerHeight;
        const clamped = clampGwPanelPosition(left, top, panelEl.offsetWidth, panelEl.offsetHeight, hw, hh);
        panelEl.style.left = clamped.left + 'px';
        panelEl.style.top = clamped.top + 'px';
        panelEl.style.right = 'auto';
        panelEl.style.bottom = 'auto';
        if (storageKey) {
            try {
                sessionStorage.setItem(storageKey, JSON.stringify({ left: clamped.left, top: clamped.top }));
            } catch (_) {}
        }
    };

    if (storageKey) {
        try {
            const raw = sessionStorage.getItem(storageKey);
            if (raw) {
                const p = JSON.parse(raw);
                if (typeof p.left === 'number' && typeof p.top === 'number') {
                    applyPos(p.left, p.top);
                }
            }
        } catch (_) {}
    }

    handleEl.addEventListener('pointerdown', (e) => {
        if (panelEl.closest('.gw-left-rail')) return;
        if (e.target.closest('button, input, select, a, textarea')) return;
        dragging = true;
        ox = e.clientX;
        oy = e.clientY;
        const rect = panelEl.getBoundingClientRect();
        const host = panelEl.offsetParent || document.getElementById('view-global-watch') || document.body;
        const hostRect = host.getBoundingClientRect();
        startL = rect.left - hostRect.left;
        startT = rect.top - hostRect.top;
        panelEl.style.zIndex = String(80 + Math.floor(Date.now() % 1000));
        try { handleEl.setPointerCapture(e.pointerId); } catch (_) {}
        e.preventDefault();
    });
    handleEl.addEventListener('pointermove', (e) => {
        if (!dragging) return;
        applyPos(startL + (e.clientX - ox), startT + (e.clientY - oy));
    });
    const end = () => { dragging = false; };
    handleEl.addEventListener('pointerup', end);
    handleEl.addEventListener('pointercancel', end);
}

export function wireGwFloatPanels() {
    // Resize handles, collapse controls and persisted geometry for every GW surface.
    wireGwPanelLayout();

    const risk = document.getElementById('gw-risk-hud');
    const riskHead = document.getElementById('gw-risk-hud-head') || risk?.querySelector('.gw-risk-hud-head');
    if (risk && riskHead) {
        makeGwPanelDraggable(risk, riskHead, 'aethel_gw_risk_hud_pos');
        risk.classList.add('gw-float-panel');
    }

    const sel = document.getElementById('gw-selection-panel');
    const selHead = sel?.querySelector('.gw-selection-head');
    if (sel && selHead) makeGwPanelDraggable(sel, selHead, 'aethel_gw_selection_pos');

    const contact = document.getElementById('gw-contact-hud');
    const contactHead = document.getElementById('gw-contact-hud-head') || contact?.querySelector('.gw-contact-hud-head');
    if (contact && contactHead) {
        makeGwPanelDraggable(contact, contactHead, 'aethel_gw_contact_hud_pos');
        contact.classList.add('gw-float-panel');
    }
}

export function wireHazardPanelSplitter() {
    // The hazard height splitter (#gw-hazard-splitter) is owned by the layout module so
    // pointer, keyboard and persistence share one implementation.
    wireGwHazardSplitter();
}
