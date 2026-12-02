// STATUS: DIAMANT VGT SUPREME
// VGT AETHEL - Global Watch panel layout manager.
//
// One owner for the resize handles, collapse controls, keyboard operation, aria state and
// persisted geometry of every Global Watch surface: the floating HUDs (risk, contacts,
// selection, explain drawer), the docked feed/hazard column, the briefing overlay, the
// settings panel, the article reader and the shared Aethel modal card.
//
// This module intentionally has no imports. The browser smoke harness loads it standalone,
// and ui_controls_panels.js wires it into initGlobalWatch.
//
// Persistence: localStorage key "aethel.gw.panel.<panel-id>", versioned JSON
//   {"v":1,"w":320,"h":240,"collapsed":false}
// Values are validated (finite, positive, known schema version) and clamped against the live
// viewport on application, so a corrupt or stale entry falls back to the shipped layout
// instead of blowing a panel up beyond the screen.

export const GW_PANEL_STATE_VERSION = 1;
export const GW_PANEL_STORAGE_PREFIX = 'aethel.gw.panel.';
export const GW_PANEL_MIN_TOUCH = 24;

let storageWarningShown = false;

function warnStorageOnce(error) {
    if (storageWarningShown) return;
    storageWarningShown = true;
    console.warn('[GLOBAL WATCH] Panel-Layout kann nicht persistiert werden:', error && error.message ? error.message : error);
}

export function gwPanelStorageKey(id) {
    return GW_PANEL_STORAGE_PREFIX + String(id == null ? 'panel' : id);
}

function finiteNumber(value) {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : null;
}

/** Validate one stored entry. Returns null for a foreign version or a non-object entry. */
export function sanitizeGwPanelState(raw) {
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
    if (finiteNumber(raw.v) !== GW_PANEL_STATE_VERSION) return null;
    const state = { collapsed: raw.collapsed === true };
    const w = finiteNumber(raw.w);
    const h = finiteNumber(raw.h);
    if (w !== null && w > 0) state.w = Math.round(w);
    if (h !== null && h > 0) state.h = Math.round(h);
    return state;
}

export function readGwPanelState(id) {
    try {
        const raw = window.localStorage.getItem(gwPanelStorageKey(id));
        if (!raw) return null;
        return sanitizeGwPanelState(JSON.parse(raw));
    } catch (error) {
        warnStorageOnce(error);
        return null;
    }
}

/** Merge+persist a partial state. A failed write degrades to session-only layout, loudly. */
export function writeGwPanelState(id, patch) {
    const current = readGwPanelState(id) || { collapsed: false };
    const next = {
        v: GW_PANEL_STATE_VERSION,
        collapsed: patch && patch.collapsed !== undefined ? patch.collapsed === true : current.collapsed === true,
    };
    const w = patch && patch.w !== undefined ? finiteNumber(patch.w) : finiteNumber(current.w);
    const h = patch && patch.h !== undefined ? finiteNumber(patch.h) : finiteNumber(current.h);
    if (w !== null && w > 0) next.w = Math.round(w);
    if (h !== null && h > 0) next.h = Math.round(h);
    try {
        window.localStorage.setItem(gwPanelStorageKey(id), JSON.stringify(next));
    } catch (error) {
        warnStorageOnce(error);
    }
    return next;
}

export function clampDimension(value, min, max) {
    return Math.round(Math.max(min, Math.min(max, value)));
}

/** Clamp a requested size into the per-panel bounds and the live viewport. */
export function clampGwPanelSize(w, h, bounds) {
    const minW = finiteNumber(bounds && bounds.minW) || 200;
    const minH = finiteNumber(bounds && bounds.minH) || 120;
    const vw = Math.max(360, window.innerWidth || 1024);
    const vh = Math.max(360, window.innerHeight || 700);
    const maxW = Math.min(finiteNumber(bounds && bounds.maxW) || 720, vw - 24);
    const maxH = Math.min(finiteNumber(bounds && bounds.maxH) || 640, vh - 40);
    const width = finiteNumber(w);
    const height = finiteNumber(h);
    return {
        w: clampDimension(width === null ? minW : width, minW, Math.max(minW, maxW)),
        h: clampDimension(height === null ? minH : height, minH, Math.max(minH, maxH)),
    };
}

/**
 * Create a focusable resize grip inside or beside a panel.
 * Keyboard: Arrow keys resize (Shift = 48px steps), Home/End jump to bounds,
 * Enter/Space toggles the linked collapse control.
 */
export function createGwResizeHandle(spec) {
    if (!spec || !spec.target || spec.target._gwResizeHandle) return null;
    const target = spec.target;
    const dir = spec.dir === 'x' || spec.dir === 'y' ? spec.dir : 'both';
    const bounds = {
        minW: finiteNumber(spec.minW) || 200,
        minH: finiteNumber(spec.minH) || 120,
        maxW: finiteNumber(spec.maxW) || 720,
        maxH: finiteNumber(spec.maxH) || 640,
    };
    const handle = document.createElement('div');
    handle.className = 'gw-panel-resizer gw-panel-resizer-' + dir + (spec.className ? ' ' + spec.className : '');
    handle.setAttribute('role', 'separator');
    handle.setAttribute('tabindex', '0');
    handle.setAttribute('aria-orientation', dir === 'y' ? 'horizontal' : 'vertical');
    handle.setAttribute('aria-label', spec.label || 'Panelgröße ändern: Pfeiltasten, Home/End, Enter zum Ein-/Ausklappen');
    if (spec.panelId) handle.dataset.gwResizerFor = String(spec.panelId);
    target._gwResizeHandle = handle;

    const size = {
        w: Math.max(target.offsetWidth || 0, bounds.minW),
        h: Math.max(target.offsetHeight || 0, bounds.minH),
    };

    const syncAria = () => {
        const current = dir === 'y' ? size.h : size.w;
        const minimum = dir === 'y' ? bounds.minH : bounds.minW;
        const maximum = dir === 'y' ? bounds.maxH : bounds.maxW;
        handle.setAttribute('aria-valuemin', String(minimum));
        handle.setAttribute('aria-valuemax', String(maximum));
        handle.setAttribute('aria-valuenow', String(Math.round(current)));
        handle.setAttribute('aria-valuetext', dir === 'y' ? size.h + ' Pixel Höhe' : size.w + ' × ' + size.h + ' Pixel');
    };

    const apply = (w, h, persist) => {
        const clamped = clampGwPanelSize(dir === 'y' ? size.w : w, dir === 'x' ? size.h : h, bounds);
        size.w = clamped.w;
        size.h = clamped.h;
        if (typeof spec.onApply === 'function') {
            try {
                spec.onApply(size.w, size.h);
            } catch (error) {
                console.warn('[GLOBAL WATCH] Panel-Resize konnte nicht angewendet werden:', error);
            }
        } else {
            if (dir !== 'y') target.style.width = size.w + 'px';
            if (dir !== 'x') target.style.height = size.h + 'px';
            target.classList.add('gw-panel-sized');
        }

        clampGwPanelIntoViewport(target);
        syncAria();
        if (persist && spec.panelId) {
            writeGwPanelState(spec.panelId, {
                w: dir === 'y' ? undefined : size.w,
                h: dir === 'x' ? undefined : size.h,
            });
        }
    };

    let dragging = false;
    let startX = 0;
    let startY = 0;
    let startW = 0;
    let startH = 0;

    handle.addEventListener('pointerdown', (event) => {
        if (event.pointerType === 'mouse' && event.button !== 0) return;
        dragging = true;
        startX = event.clientX;
        startY = event.clientY;
        const rect = target.getBoundingClientRect();
        startW = Math.round(rect.width);
        startH = Math.round(rect.height);
        handle.classList.add('gw-panel-resizer-active');
        try { handle.setPointerCapture(event.pointerId); } catch (_) { /* no capture needed for mouse */ }
        event.preventDefault();
        event.stopPropagation();
    });
    handle.addEventListener('pointermove', (event) => {
        if (!dragging) return;
        const dx = dir === 'y' ? 0 : event.clientX - startX;
        const dy = dir === 'x' ? 0 : event.clientY - startY;
        apply(startW + dx, startH + dy, false);
        event.preventDefault();
    });
    const finishDrag = () => {
        if (!dragging) return;
        dragging = false;
        handle.classList.remove('gw-panel-resizer-active');
        apply(size.w, size.h, true);
    };
    handle.addEventListener('pointerup', finishDrag);
    handle.addEventListener('pointercancel', finishDrag);

    handle.addEventListener('keydown', (event) => {
        const step = event.shiftKey ? 48 : 16;
        const width = size.w;
        const height = size.h;
        let nextW = width;
        let nextH = height;
        switch (event.key) {
        case 'ArrowLeft': nextW -= step; break;
        case 'ArrowRight': nextW += step; break;
        case 'ArrowUp': nextH -= step; break;
        case 'ArrowDown': nextH += step; break;
        case 'Home': nextW = bounds.minW; nextH = bounds.minH; break;
        case 'End': nextW = bounds.maxW; nextH = bounds.maxH; break;
        case 'Enter':
        case ' ':
            if (typeof spec.onToggleCollapse === 'function') {
                event.preventDefault();
                spec.onToggleCollapse();
            }
            return;
        default:
            return;
        }
        event.preventDefault();
        apply(dir === 'y' ? width : nextW, dir === 'x' ? height : nextH, true);
    });

    (spec.appendTo || target).appendChild(handle);
    const saved = spec.panelId ? readGwPanelState(spec.panelId) : null;
    if (saved && (finiteNumber(saved.w) !== null || finiteNumber(saved.h) !== null)) {
        apply(saved.w !== undefined ? saved.w : size.w, saved.h !== undefined ? saved.h : size.h, false);
    } else {
        syncAria();
    }
    return handle;
}

/**
 * Create or adopt a collapse control. The rendered state is always visible: chevron, title,
 * aria-expanded and a data attribute on the panel, plus the hidden content it controls.
 */
export function createGwCollapseControl(options) {
    if (!options || !options.panel || options.panel._gwCollapseControl) return null;
    const panel = options.panel;
    const panelClass = options.panelClass || 'gw-panel-collapsed';
    let toggle = options.button || null;
    if (!toggle && options.header) {
        toggle = document.createElement('button');
        toggle.type = 'button';
        toggle.textContent = '▾';
        options.header.appendChild(toggle);
    }
    if (!toggle) return null;
    toggle.classList.add('gw-panel-toggle');
    if (!toggle.getAttribute('aria-expanded')) toggle.setAttribute('aria-expanded', 'true');
    if (options.body && options.body.id && !toggle.getAttribute('aria-controls')) {
        toggle.setAttribute('aria-controls', options.body.id);
    }
    if (options.panelId) toggle.dataset.gwCollapseFor = String(options.panelId);

    const isCollapsed = () => panel.classList.contains(panelClass);
    const apply = (collapsed, persist) => {
        panel.classList.toggle(panelClass, collapsed);
        panel.dataset.gwCollapsed = collapsed ? 'true' : 'false';
        if (options.body) options.body.classList.toggle(options.bodyClass || 'collapsed', collapsed);
        toggle.setAttribute('aria-expanded', collapsed ? 'false' : 'true');
        toggle.setAttribute('aria-label', (options.label || 'Bereich') + (collapsed ? ' ausklappen' : ' einklappen'));
        toggle.title = collapsed ? 'Ausklappen (Enter)' : 'Einklappen (Enter)';
        toggle.textContent = collapsed ? '▸' : '▾';
        if (typeof options.onApply === 'function') {
            try { options.onApply(collapsed); } catch (error) { console.warn('[GLOBAL WATCH] Collapse-State nicht angewendet:', error); }
        }
        if (persist && options.panelId) writeGwPanelState(options.panelId, { collapsed });
    };

    const control = {
        toggle,
        isCollapsed,
        setCollapsed: (collapsed, persist) => apply(collapsed === true, persist !== false),
        toggleCollapsed: () => apply(!isCollapsed(), true),
    };
    const saved = options.panelId ? readGwPanelState(options.panelId) : null;
    apply(saved ? saved.collapsed === true : options.defaultCollapsed === true, false);

    if (!toggle._gwBound) {
        toggle._gwBound = true;
        toggle.addEventListener('click', (event) => {
            event.preventDefault();
            event.stopPropagation();
            control.toggleCollapsed();
        });
        toggle.addEventListener('keydown', (event) => {
            if (event.key === 'ArrowLeft') {
                event.preventDefault();
                apply(true, true);
            } else if (event.key === 'ArrowRight') {
                event.preventDefault();
                apply(false, true);
            }
        });
    }
    panel._gwCollapseControl = control;
    return control;
}
/**
 * Shift a floating panel left just enough that its right edge stays inside the viewport.
 * `style.left` is relative to the offsetParent while getBoundingClientRect() is viewport
 * relative, so the correction must be applied to the current offset, not the absolute rect
 * (the earlier version added the parent offset twice and left the panel outside on mobile).
 */
export function clampGwPanelIntoViewport(target) {
    if (!target || typeof target.getBoundingClientRect !== 'function' || typeof window === 'undefined') return;
    const rect = target.getBoundingClientRect();
    const maxRight = (window.innerWidth || 0) - 8;
    const overflow = rect.right - maxRight;
    if (overflow <= 0) return;
    const parent = target.offsetParent;
    const currentLeft = target.offsetLeft || 0;
    const parentLeft = parent && typeof parent.getBoundingClientRect === 'function' ? parent.getBoundingClientRect().left : 0;
    const minLeft = 4 - Math.round(parentLeft);
    target.style.left = Math.max(minLeft, Math.round(currentLeft - overflow)) + 'px';
    target.style.right = 'auto';
}

if (typeof window !== 'undefined' && !window.__gwFloatClampBound) {
    window.__gwFloatClampBound = true;
    window.addEventListener('resize', () => {
        document.querySelectorAll('#view-global-watch .gw-float-panel.gw-panel-sized, #view-global-watch .gw-selection-panel.gw-panel-sized')
            .forEach((panel) => clampGwPanelIntoViewport(panel));
    });
}