// AETHEL // RUNTIME LIFECYCLE & COMPOSITOR BUDGET
//
// One place that decides when expensive visual work is allowed to run.
// It is imported by modules/ui_modernization.js, so it always initialises with
// the shell — no index.html change is required.
//
// What it does
//   * window hidden / minimised  -> `html.aethel-motion-paused`, all CSS
//     animations paused (see styles/browser-live.css), registered tickers and
//     render loops resume later.
//   * prefers-reduced-motion     -> `html.aethel-reduced-motion`, decorative
//     motion is disabled app-wide.
//   * mounted-but-inactive view  -> `.viewport-panel[data-aethel-inactive="1"]`,
//     its CSS animations pause and registered view callbacks fire (used to stop
//     canvas / globe render loops for views that are not on screen).
//
// API (also exposed read-only on window.AethelLifecycle for diagnostics):
//   isPageHidden(), prefersReducedMotion(), onVisibilityChange(cb)
//   registerVisibilityPausable({ pause, resume })   -> unsubscribe fn
//   watchViewActivity(element, { onActive, onInactive }) -> unsubscribe fn
//   createFrameLoop(step, { owner, minFrameMs })    -> { start, stop, isRunning }
//   pauseRuntime(), resumeRuntime(), getRuntimeState()
//
// The frame loop helper is throttled and stops itself when the document is
// hidden or its owner view is inactive, so no unbounded requestAnimationFrame
// chain survives in the background.

const MOTION_PAUSED_CLASS = 'aethel-motion-paused';
const REDUCED_MOTION_CLASS = 'aethel-reduced-motion';
const VISIBILITY_ATTR = 'data-aethel-visibility';
const INACTIVE_ATTR = 'data-aethel-inactive';
const VISIBILITY_EVENT = 'aethel:visibility';

const reducedMotionQuery =
    typeof window.matchMedia === 'function'
        ? window.matchMedia('(prefers-reduced-motion: reduce)')
        : null;

const pausables = new Set();
const viewWatchers = new Set();
let rootElement = null;
let initialized = false;
let runtimePaused = false;
let viewObserver = null;

/** True while the document is hidden (minimised window, switched tab). */
export function isPageHidden() {
    return runtimePaused || document.hidden === true;
}

/** True when the operator asked the OS for reduced motion. */
export function prefersReducedMotion() {
    return Boolean(reducedMotionQuery && reducedMotionQuery.matches);
}

/** Subscribe to visibility transitions. cb receives `{ hidden: boolean }`. */
export function onVisibilityChange(callback) {
    if (typeof callback !== 'function') return () => {};
    const handler = event => callback({ hidden: Boolean(event && event.detail && event.detail.hidden) });
    window.addEventListener(VISIBILITY_EVENT, handler);
    return () => window.removeEventListener(VISIBILITY_EVENT, handler);
}

/**
 * Register an imperative pausable (canvas renderer, Cesium viewer, poller).
 * `pause()` runs while hidden, `resume()` when visible again. Returns an
 * unsubscribe function. Errors in one pausable never break the others.
 */
export function registerVisibilityPausable(pausable) {
    if (!pausable || typeof pausable !== 'object') return () => {};
    pausables.add(pausable);
    if (isPageHidden() && typeof pausable.pause === 'function') safeCall(pausable.pause);
    return () => pausables.delete(pausable);
}

/** True when the view is on screen and its animations should run. */
export function isViewActive(element) {
    if (!element || !element.isConnected) return false;
    if (element.classList.contains('hidden')) return false;
    if (element.closest('.hidden')) return false;
    return element.offsetParent !== null || window.getComputedStyle?.(element)?.position === 'fixed';
}

/**
 * Watch a mounted view/panel. Fires `onActive` / `onInactive` on changes of the
 * element's class/style/hidden attributes and pauses its animations in CSS.
 * Returns an unsubscribe function.
 */
export function watchViewActivity(element, handlers) {
    if (!element || typeof MutationObserver !== 'function') return () => {};
    const entry = {
        element,
        active: isViewActive(element),
        handlers: handlers && typeof handlers === 'object' ? handlers : {},
        mutate: null
    };
    entry.refresh = () => {
        const active = isViewActive(element);
        if (active === entry.active) return;
        entry.active = active;
        element.setAttribute(INACTIVE_ATTR, active ? '0' : '1');
        safeCall(active ? entry.handlers.onActive : entry.handlers.onInactive);
    };
    entry.mutate = new MutationObserver(entry.refresh);
    entry.mutate.observe(element, { attributes: true, attributeFilter: ['class', 'style', 'hidden'] });
    element.setAttribute(INACTIVE_ATTR, entry.active ? '0' : '1');
    viewWatchers.add(entry);
    return () => {
        viewWatchers.delete(entry);
        if (entry.mutate) entry.mutate.disconnect();
    };
}

/**
 * requestAnimationFrame loop with a built-in budget:
 *   - stops work while the document is hidden,
 *   - stops work while `options.owner` is an inactive view,
 *   - `minFrameMs` caps the redraw rate (e.g. 33 for 30 FPS decorations).
 * The chain keeps scheduling itself while started, so resume is automatic.
 */
export function createFrameLoop(step, options) {
    const opts = options || {};
    const owner = opts.owner || null;
    const minFrameMs = Number.isFinite(opts.minFrameMs) ? Math.max(0, opts.minFrameMs) : 0;
    let active = false;
    let rafId = 0;
    let lastFrame = 0;
    let lastStep = 0;

    const shouldRun = now => {
        if (!active) return false;
        if (isPageHidden()) return false;
        if (owner && !isViewActive(owner)) return false;
        if (minFrameMs > 0 && lastStep !== 0 && now - lastStep < minFrameMs) return false;
        return true;
    };

    const loop = now => {
        if (!active) return;
        rafId = window.requestAnimationFrame(loop);
        if (!shouldRun(now)) {
            lastFrame = now;
            return;
        }
        const delta = lastFrame === 0 ? 0 : now - lastFrame;
        lastFrame = now;
        lastStep = now;
        try {
            step(delta, now);
        } catch (error) {
            // Surface instead of swallowing: a failing loop must be visible.
            console.error('Aethel frame loop stopped after error:', error);
            stop();
        }
    };

    function start() {
        if (active) return;
        active = true;
        lastFrame = 0;
        lastStep = 0;
        rafId = window.requestAnimationFrame(loop);
    }

    function stop() {
        active = false;
        if (rafId) window.cancelAnimationFrame(rafId);
        rafId = 0;
    }

    return { start, stop, isRunning: () => active };
}

/** Pause all decorative motion and registered renderers. */
export function pauseRuntime() {
    if (runtimePaused) return;
    runtimePaused = true;
    applyRuntimeState();
}

/** Resume decorative motion and registered renderers. */
export function resumeRuntime() {
    if (!runtimePaused) return;
    runtimePaused = false;
    applyRuntimeState();
}

/** Diagnostic snapshot for headless verification and issue reports. */
export function getRuntimeState() {
    return {
        initialized,
        pageHidden: isPageHidden(),
        documentHidden: document.hidden === true,
        runtimePaused,
        reducedMotion: prefersReducedMotion(),
        motionPausedClass: Boolean(rootElement && rootElement.classList.contains(MOTION_PAUSED_CLASS)),
        visibilityAttr: rootElement ? rootElement.getAttribute(VISIBILITY_ATTR) : null,
        registeredPausables: pausables.size,
        watchedViews: viewWatchers.size
    };
}

function applyRuntimeState() {
    if (!rootElement) return;
    const hidden = isPageHidden();
    rootElement.classList.toggle(MOTION_PAUSED_CLASS, hidden);
    rootElement.classList.toggle(REDUCED_MOTION_CLASS, prefersReducedMotion());
    rootElement.setAttribute(VISIBILITY_ATTR, hidden ? 'hidden' : 'visible');
    for (const pausable of pausables) {
        const method = hidden ? pausable.pause : pausable.resume;
        safeCall(method, pausable);
    }
    window.dispatchEvent(new CustomEvent(VISIBILITY_EVENT, { detail: { hidden } }));
}

function onDocumentVisibilityChange() {
    if (document.hidden) pauseRuntime();
    else resumeRuntime();
}

function onReducedMotionChange() {
    if (!rootElement) return;
    rootElement.classList.toggle(REDUCED_MOTION_CLASS, prefersReducedMotion());
}

function safeCall(method, receiver) {
    if (typeof method !== 'function') return;
    try {
        method.call(receiver || null);
    } catch (error) {
        console.warn('Aethel lifecycle callback failed:', error);
    }
}

function initViewActivityObserver() {
    const panels = document.querySelectorAll('.viewport-panel');
    panels.forEach(panel => {
        if (panel.getAttribute(INACTIVE_ATTR) === null) {
            panel.setAttribute(INACTIVE_ATTR, isViewActive(panel) ? '0' : '1');
        }
    });
    if (typeof MutationObserver !== 'function' || panels.length === 0) return;
    viewObserver = new MutationObserver(mutations => {
        for (const mutation of mutations) {
            const target = mutation.target;
            if (!target || !target.classList) continue;
            const active = isViewActive(target);
            const next = active ? '0' : '1';
            if (target.getAttribute(INACTIVE_ATTR) !== next) target.setAttribute(INACTIVE_ATTR, next);
        }
    });
    panels.forEach(panel => viewObserver.observe(panel, { attributes: true, attributeFilter: ['class', 'style', 'hidden'] }));
    const appShell = document.getElementById('app-container');
    if (appShell) {
        const appObserver = new MutationObserver(() => refreshViewActivity());
        appObserver.observe(appShell, { attributes: true, attributeFilter: ['class', 'style', 'hidden'] });
    }
}

export function refreshViewActivity() {
    document.querySelectorAll('.viewport-panel').forEach(panel => {
        const next = isViewActive(panel) ? '0' : '1';
        if (panel.getAttribute(INACTIVE_ATTR) !== next) {
            panel.setAttribute(INACTIVE_ATTR, next);
        }
    });
}

/**
 * Initialise once. Safe to call from several modules: subsequent calls are no-ops.
 */
export function initPerfLifecycle() {
    if (initialized) return getRuntimeState();
    initialized = true;
    rootElement = document.documentElement;
    document.addEventListener('visibilitychange', onDocumentVisibilityChange, { passive: true });
    window.addEventListener('pagehide', pauseRuntime, { passive: true });
    window.addEventListener('pageshow', () => { if (!document.hidden) resumeRuntime(); }, { passive: true });
    window.addEventListener('focus', () => { if (!document.hidden && runtimePaused) resumeRuntime(); }, { passive: true });
    if (reducedMotionQuery) {
        if (typeof reducedMotionQuery.addEventListener === 'function') {
            reducedMotionQuery.addEventListener('change', onReducedMotionChange);
        } else if (typeof reducedMotionQuery.addListener === 'function') {
            reducedMotionQuery.addListener(onReducedMotionChange);
        }
    }
    applyRuntimeState();
    initViewActivityObserver();
    if (typeof window !== 'undefined') {
        window.AethelLifecycle = Object.freeze({
            isPageHidden,
            prefersReducedMotion,
            onVisibilityChange,
            registerVisibilityPausable,
            watchViewActivity,
            createFrameLoop,
            isViewActive,
            pauseRuntime,
            resumeRuntime,
            getRuntimeState
        });
    }
    return getRuntimeState();
}
