// STATUS: DIAMANT VGT SUPREME
// Shared SHADOW workspace plumbing: the single mutable surface state object, the
// form-control registry and the small DOM/fetch helpers. No rendering decisions
// live here; shadow_panels.js builds the chrome and shadow_osint.js renders data.

export const SHADOW_API = '/v1/shadow';
export const SHADOW_PAGE_SIZE = 20;

export const shadowState = {
    status: {},
    cache: {},
    sources: [],
    regions: [],
    regionMeta: null,
    conflictLinks: [],
    linkMeta: null,
    items: [],
    itemMeta: null,
    reports: [],
    reportMeta: null,
    latestReport: null,
    currentReportID: '',
    selection: null,
    archiveOffset: 0,
    streamOffset: 0
};

export const controls = {};

export function el(tag, className = '', text = '') {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== '') node.textContent = String(text);
    return node;
}

export function button(text, handler, className = 'shadow-button') {
    const node = el('button', className, text); node.type = 'button'; node.addEventListener('click', handler); return node;
}

export function input(placeholder = '', type = 'text') {
    const node = el('input', 'shadow-input'); node.type = type; node.placeholder = placeholder; return node;
}

export function selectControl(options, onChange) {
    const node = el('select', 'shadow-select');
    options.forEach(([value, label]) => { const option = el('option', '', label); option.value = value; node.append(option); });
    if (onChange) node.addEventListener('change', onChange);
    return node;
}

export function toggleControl(label, onChange) {
    const wrap = el('label', 'shadow-record-meta'); wrap.style.display = 'inline-flex'; wrap.style.alignItems = 'center'; wrap.style.gap = '6px';
    const node = el('input', 'shadow-toggle'); node.type = 'checkbox';
    if (onChange) node.addEventListener('change', onChange);
    wrap.append(node, document.createTextNode(label));
    return { wrap, node };
}

export function flash(message, level = 'info') {
    const node = document.getElementById('shadow-flash'); if (!node) return; node.textContent = message; node.dataset.level = level;
}

export function panel(id, title, className = '') {
    const root = el('section', `shadow-panel ${className}`.trim()); root.id = id;
    const head = el('div', 'shadow-panel-head'); head.append(el('h2', '', title)); root.append(head); return root;
}

export function panelToolbar(root, ...nodes) {
    const toolbar = el('div', 'shadow-actions'); toolbar.style.flexWrap = 'wrap'; toolbar.append(...nodes);
    const head = root.querySelector('.shadow-panel-head'); if (head) head.append(toolbar); return toolbar;
}

export function metric(id, label) {
    const root = el('div', 'shadow-metric'); const value = el('strong', '', '0'); value.id = `shadow-metric-${id}`; root.append(value, el('span', '', label)); return root;
}

export function record(title, metadata = [], detail = '') {
    const root = el('article', 'shadow-record'); root.append(el('div', 'shadow-record-title', title));
    const meta = el('div', 'shadow-record-meta'); metadata.forEach(value => meta.append(el('span', '', value))); root.append(meta);
    if (detail) root.append(el('div', 'shadow-report-body', detail)); return root;
}

export async function request(path, options = {}) {
    const controller = new AbortController();
    const timeoutMs = path === '/analyze' || path === '/daily' ? 180000 : 30000;
    const timeout = window.setTimeout(() => controller.abort(), timeoutMs);
    try {
        const response = await fetch(SHADOW_API + path, { credentials: 'same-origin', ...options, signal: options.signal || controller.signal });
        if (!response.ok) {
            let message = `HTTP ${response.status}`;
            try { message = String((await response.json()).error || message); } catch (_) { /* opaque body fallback */ }
            throw new Error(message);
        }
        const type = response.headers.get('content-type') || '';
        return type.includes('json') ? response.json() : response.text();
    } finally {
        window.clearTimeout(timeout);
    }
}

export function jsonRequest(path, method, body) {
    return request(path, { method, headers: { 'Content-Type': 'application/json', 'Accept': 'application/json' }, body: JSON.stringify(body) });
}

export async function downloadResponse(response, filename) {
    const blob = await response.blob(); const url = URL.createObjectURL(blob);
    const link = el('a'); link.href = url; link.download = filename; link.click(); URL.revokeObjectURL(url);
}
