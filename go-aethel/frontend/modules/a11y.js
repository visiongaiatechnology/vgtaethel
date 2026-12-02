// VGT AETHEL - shared accessibility layer (P12c / task-22).
//
// One owner for the keyboard and screen-reader behaviour of the shell surfaces:
//   * dialog semantics: role="dialog", aria-modal, accessible-name fallback
//   * focus trap, initial focus and focus return for *modal* dialogs
//   * Escape dismissal for the topmost dialog that exposes a dismiss control
//   * live-region announcements for status and error surfaces
//   * Enter/Space activation for non-native controls that only have click handlers
//
// No application logic lives here: every handler either delegates to an existing click
// handler (el.click()) or only changes ARIA attributes. Loaded once from app.js.
//
// Contract used by callers:
//   registerDialog(el, { modal, label, onDismiss, initialFocus })
//   announce(message, urgent?)
//   activateOnKeyboard(el, { label })

const DIALOG_SELECTOR = '[role="dialog"], .modal-overlay';
const FOCUSABLE_SELECTOR = [
    'a[href]',
    'button:not([disabled])',
    'input:not([disabled]):not([type="hidden"])',
    'select:not([disabled])',
    'textarea:not([disabled])',
    '[tabindex]:not([tabindex="-1"])',
    '[contenteditable="true"]',
    'summary',
].join(',');

const entries = new WeakMap();
const modalStack = [];
let observer = null;
let initialized = false;
let statusRegion = null;
let alertRegion = null;

export function isElementVisible(element) {
    if (!element || element.nodeType !== 1 || !element.isConnected) return false;
    if (element.closest('.hidden')) return false;
    const rects = element.getClientRects();
    if (!rects || rects.length === 0) return false;
    const style = window.getComputedStyle(element);
    return style.display !== 'none' && style.visibility !== 'hidden' && style.visibility !== 'collapse';
}

function focusableWithin(root) {
    return Array.from(root.querySelectorAll(FOCUSABLE_SELECTOR))
        .filter((element) => element.tabIndex >= 0 && isElementVisible(element));
}

function focusElement(element) {
    if (!element || typeof element.focus !== 'function') return false;
    try {
        element.focus({ preventScroll: true });
        return document.activeElement === element;
    } catch (_error) {
        try { element.focus(); } catch (_ignored) { return false; }
        return document.activeElement === element;
    }
}

function ensureAccessibleName(element, options) {
    if (element.hasAttribute('aria-label') || element.hasAttribute('aria-labelledby')) return;
    const heading = element.querySelector('h1, h2, h3, h4, h5, h6, [role="heading"]');
    if (heading) {
        if (!heading.id) heading.id = (element.id || 'aethel-dialog') + '-title';
        element.setAttribute('aria-labelledby', heading.id);
        return;
    }
    if (options && options.label) element.setAttribute('aria-label', String(options.label));
}

function initialFocusTarget(entry) {
    const explicit = entry.options.initialFocus;
    if (explicit) {
        const node = typeof explicit === 'string' ? entry.el.querySelector(explicit) : explicit;
        if (node && isElementVisible(node)) return node;
    }
    const marked = entry.el.querySelector('[autofocus], [data-a11y-initial-focus]');
    if (marked && isElementVisible(marked)) return marked;
    const items = focusableWithin(entry.el);
    return items.length ? items[0] : entry.el;
}

function activateDialog(entry) {
    if (entry.active || !isElementVisible(entry.el)) return;
    entry.active = true;
    const previous = document.activeElement;
    entry.previous = previous instanceof HTMLElement && previous !== document.body ? previous : null;
    modalStack.push(entry);
    window.setTimeout(() => {
        if (!entry.active) return;
        const target = initialFocusTarget(entry);
        if (target === entry.el && !entry.el.hasAttribute('tabindex')) entry.el.setAttribute('tabindex', '-1');
        focusElement(target);
    }, 0);
}

function deactivateDialog(entry) {
    if (!entry.active) return;
    entry.active = false;
    const index = modalStack.indexOf(entry);
    if (index >= 0) modalStack.splice(index, 1);
    const previous = entry.previous;
    entry.previous = null;
    if (modalStack.length > 0) return;
    if (!previous || !isElementVisible(previous)) return;
    window.setTimeout(() => {
        if (modalStack.length === 0 && isElementVisible(previous)) focusElement(previous);
    }, 0);
}

function syncDialog(entry) {
    if (isElementVisible(entry.el)) {
        if (entry.modal) activateDialog(entry);
    } else {
        deactivateDialog(entry);
    }
}

function dismissDialog(entry) {
    const options = entry.options;
    if (typeof options.onDismiss === 'function') {
        try {
            return options.onDismiss(entry.el) !== false;
        } catch (error) {
            console.error('[a11y] dialog dismiss handler failed', error);
            return false;
        }
    }
    const control = entry.el.querySelector('[data-a11y-dismiss]');
    if (control) {
        try {
            control.click();
            return true;
        } catch (error) {
            console.error('[a11y] dialog dismiss control failed', error);
        }
    }
    return false;
}

function trapTab(event, entry) {
    const items = focusableWithin(entry.el);
    if (items.length === 0) {
        event.preventDefault();
        focusElement(entry.el);
        return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    const current = document.activeElement;
    if (!entry.el.contains(current)) {
        event.preventDefault();
        focusElement(event.shiftKey ? last : first);
        return;
    }
    if (!event.shiftKey && current === last) {
        event.preventDefault();
        focusElement(first);
    } else if (event.shiftKey && current === first) {
        event.preventDefault();
        focusElement(last);
    }
}

function focusedDialogEntry() {
    const active = document.activeElement;
    if (!active || typeof active.closest !== 'function') return null;
    const dialog = active.closest(DIALOG_SELECTOR);
    return dialog ? entries.get(dialog) || null : null;
}

function onKeyDown(event) {
    if (event.defaultPrevented) return;
    const modal = modalStack.length ? modalStack[modalStack.length - 1] : null;
    if (event.key === 'Tab') {
        if (modal && modal.modal) trapTab(event, modal);
        return;
    }
    if (event.key !== 'Escape') return;
    const target = modal || focusedDialogEntry();
    if (!target) return;
    if (dismissDialog(target)) {
        // The dialog's own handler must not run twice for one Escape press.
        event.preventDefault();
        event.stopPropagation();
    }
}

export function registerDialog(element, options = {}) {
    if (!element || element.nodeType !== 1) return null;
    const existing = entries.get(element);
    if (existing) {
        Object.assign(existing.options, options || {});
        if (existing.modal && !element.hasAttribute('aria-modal') && existing.options.modal !== false) {
            element.setAttribute('aria-modal', 'true');
        }
        syncDialog(existing);
        return existing;
    }
    const entry = { el: element, options: options || {}, modal: false, active: false, previous: null };
    entries.set(element, entry);
    if (!element.hasAttribute('role')) element.setAttribute('role', 'dialog');
    const modal = options.modal === true || element.getAttribute('aria-modal') === 'true' || element.classList.contains('modal-overlay');
    entry.modal = modal && options.modal !== false;
    if (entry.modal && !element.hasAttribute('aria-modal')) element.setAttribute('aria-modal', 'true');
    ensureAccessibleName(element, entry.options);
    syncDialog(entry);
    return entry;
}

function registerAll() {
    document.querySelectorAll(DIALOG_SELECTOR).forEach((element) => {
        if (!entries.has(element)) registerDialog(element);
    });
}

function onMutations(mutations) {
    let scanNeeded = false;
    for (const mutation of mutations) {
        if (!mutation.target || mutation.target.nodeType !== 1) {
            if (mutation.type === 'childList') scanNeeded = true;
            continue;
        }
        const target = mutation.target;
        const own = entries.get(target);
        if (own) {
            syncDialog(own);
            continue;
        }
        if (typeof target.closest === 'function') {
            const dialog = target.closest(DIALOG_SELECTOR);
            const parentEntry = dialog ? entries.get(dialog) : null;
            if (parentEntry) syncDialog(parentEntry);
        }
        if (mutation.type === 'childList') scanNeeded = true;
    }
    if (scanNeeded) {
        // Nodes can also disappear without a class change (overlay.remove()); drop those
        // entries so a stale, detached dialog can never keep the focus trap.
        modalStack.slice().forEach((entry) => {
            if (!isElementVisible(entry.el)) deactivateDialog(entry);
        });
        registerAll();
    }
}

function observeDialogs() {
    if (observer || typeof MutationObserver !== 'function') return;
    registerAll();
    observer = new MutationObserver(onMutations);
    observer.observe(document.documentElement, {
        subtree: true,
        childList: true,
        attributes: true,
        attributeFilter: ['class', 'hidden', 'style', 'aria-hidden', 'role', 'aria-modal'],
    });
}

function ensureLiveRegions() {
    if (statusRegion || !document.body) return;
    statusRegion = document.createElement('div');
    statusRegion.id = 'aethel-a11y-status';
    statusRegion.className = 'a11y-live-region';
    statusRegion.setAttribute('role', 'status');
    statusRegion.setAttribute('aria-live', 'polite');
    statusRegion.setAttribute('aria-atomic', 'true');
    alertRegion = document.createElement('div');
    alertRegion.id = 'aethel-a11y-alert';
    alertRegion.className = 'a11y-live-region';
    alertRegion.setAttribute('role', 'alert');
    alertRegion.setAttribute('aria-live', 'assertive');
    alertRegion.setAttribute('aria-atomic', 'true');
    document.body.append(statusRegion, alertRegion);
}

/** Announce a status/error line to screen readers without moving focus. */
export function announce(message, urgent = false) {
    ensureLiveRegions();
    const region = urgent ? alertRegion : statusRegion;
    if (!region || message === undefined || message === null || String(message) === '') return;
    region.textContent = '';
    window.setTimeout(() => { region.textContent = String(message); }, 30);
}

/** Make an element that only has a click handler operable with Enter and Space. */
export function activateOnKeyboard(element, options = {}) {
    if (!element) return element;
    if (!element.hasAttribute('role')) element.setAttribute('role', options.role || 'button');
    if (!element.hasAttribute('tabindex')) element.setAttribute('tabindex', '0');
    if (options.label && !element.hasAttribute('aria-label') && !element.hasAttribute('aria-labelledby')) {
        element.setAttribute('aria-label', String(options.label));
    }
    if (element.dataset.a11yKeyboardBound === 'true') return element;
    element.dataset.a11yKeyboardBound = 'true';
    element.addEventListener('keydown', (event) => {
        if (event.target !== element) return;
        if (event.key !== 'Enter' && event.key !== ' ' && event.key !== 'Spacebar') return;
        event.preventDefault();
        element.click();
    });
    return element;
}

function enhanceSidebarSections() {
    document.querySelectorAll('.nav-section-header[data-section]').forEach((header) => {
        if (!header.hasAttribute('role')) header.setAttribute('role', 'button');
        if (!header.hasAttribute('tabindex')) header.setAttribute('tabindex', '0');
        const section = header.getAttribute('data-section');
        if (section && !header.hasAttribute('aria-controls')) {
            header.setAttribute('aria-controls', 'nav-section-' + section);
        }
        if (!header.hasAttribute('aria-expanded')) {
            header.setAttribute('aria-expanded', header.classList.contains('collapsed') ? 'false' : 'true');
        }
        activateOnKeyboard(header);
    });
}

function enhanceCustomControls() {
    const fullMachine = document.getElementById('sidebar-full-machine-row');
    if (fullMachine) {
        activateOnKeyboard(fullMachine, { label: 'Vollautonomen Modus steuern (Full Autonomy)' });
    }
}

function enhanceStaticControls() {
    enhanceSidebarSections();
    enhanceCustomControls();
}

/** Idempotent entry point, called once from app.js before the auth gate is resolved. */
export function initAccessibility() {
    if (initialized || typeof document === 'undefined') return;
    initialized = true;
    ensureLiveRegions();
    enhanceStaticControls();
    observeDialogs();
    document.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('aethel:a11y-refresh', enhanceStaticControls);
}
