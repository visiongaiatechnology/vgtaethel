// Case Workspace dialog primitives and DOM helpers, moved verbatim from
// ./case_workspace.js (repository 500-line rule). The public entry keeps the
// window bridge and all case flows; it imports these helpers from here.
const API = '/v1/intelligence/';

function byID(id) { return document.getElementById(id); }

function element(tag, className = '', text = '') {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== '') node.textContent = String(text);
    return node;
}

function toast(message, type = 'info') {
    if (typeof window.showAethelToast === 'function') {
        window.showAethelToast(message, type);
        return;
    }
    const region = byID('case-status-region');
    if (region) {
        region.textContent = message;
        region.dataset.status = type;
    }
}

async function api(path, options = {}) {
    const response = await fetch(API + path, {
        headers: { 'Content-Type': 'application/json' },
        ...options,
    });
    if (!response.ok) {
        const detail = (await response.text().catch(() => '')).slice(0, 500);
        throw new Error(`HTTP ${response.status}${detail ? ` · ${detail}` : ''}`);
    }
    return response.json();
}

function safeHTTPSURL(value) {
    try {
        const parsed = new URL(String(value || ''));
        return parsed.protocol === 'https:' && !parsed.username && !parsed.password ? parsed : null;
    } catch (_) {
        return null;
    }
}

// An absent or invalid confidence is 0 ("unassessed"), never a pre-filled number the
// operator did not choose. The dialogs used to default to 65/70.
function clampConfidence(value, fallback = 0) {
    const parsed = Number.parseInt(String(value), 10);
    return Number.isFinite(parsed) ? Math.max(0, Math.min(100, parsed)) : fallback;
}

function downloadMarkdown(filename, content) {
    const blob = new Blob([String(content || '')], { type: 'text/markdown;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = filename;
    anchor.click();
    setTimeout(() => URL.revokeObjectURL(url), 1500);
}

function closeCaseDialog(overlay, result, resolve) {
    overlay.remove();
    resolve(result);
}

function showCaseDialog({ title, description = '', fields = [], confirmLabel = 'BESTÄTIGEN', danger = false }) {
    return new Promise(resolve => {
        const overlay = element('div', 'case-dialog-overlay');
        overlay.setAttribute('role', 'dialog');
        overlay.setAttribute('aria-modal', 'true');
        const panel = element('form', `case-dialog${danger ? ' case-dialog-danger' : ''}`);
        const heading = element('header', 'case-dialog-header');
        const identity = element('div', 'case-dialog-identity');
        identity.append(element('span', 'case-dialog-kicker', 'CASE WORKSPACE // OPERATOR INPUT'), element('h3', '', title));
        const close = element('button', 'case-dialog-close', '×');
        close.type = 'button';
        close.setAttribute('aria-label', 'Dialog schließen');
        heading.append(identity, close);
        panel.appendChild(heading);
        if (description) panel.appendChild(element('p', 'case-dialog-description', description));

        const controls = new Map();
        const fieldGrid = element('div', 'case-dialog-fields');
        fields.forEach((field, index) => {
            const wrapper = element('label', `case-dialog-field${field.wide ? ' case-dialog-field-wide' : ''}`);
            wrapper.appendChild(element('span', '', field.label));
            let control;
            if (field.type === 'textarea') {
                control = document.createElement('textarea');
                control.rows = field.rows || 5;
            } else if (field.type === 'select') {
                control = document.createElement('select');
                (field.options || []).forEach(optionValue => {
                    const option = document.createElement('option');
                    const optionObject = typeof optionValue === 'object' ? optionValue : { value: optionValue, label: optionValue };
                    option.value = String(optionObject.value);
                    option.textContent = String(optionObject.label);
                    control.appendChild(option);
                });
            } else {
                control = document.createElement('input');
                control.type = field.type || 'text';
            }
            control.name = field.name;
            control.value = String(field.value ?? '');
            control.placeholder = field.placeholder || '';
            control.required = field.required !== false;
            if (field.min != null) control.min = String(field.min);
            if (field.max != null) control.max = String(field.max);
            if (field.minLength) control.minLength = field.minLength;
            if (field.maxLength) control.maxLength = field.maxLength;
            wrapper.appendChild(control);
            fieldGrid.appendChild(wrapper);
            controls.set(field.name, control);
            if (index === 0) setTimeout(() => control.focus(), 0);
        });
        if (fields.length) panel.appendChild(fieldGrid);

        const error = element('div', 'case-dialog-error');
        error.hidden = true;
        panel.appendChild(error);
        const actions = element('footer', 'case-dialog-actions');
        const cancel = element('button', 'cyber-button case-dialog-cancel', 'ABBRECHEN');
        cancel.type = 'button';
        const submit = element('button', `cyber-button case-dialog-confirm${danger ? ' danger' : ''}`, confirmLabel);
        submit.type = 'submit';
        actions.append(cancel, submit);
        panel.appendChild(actions);
        overlay.appendChild(panel);
        document.body.appendChild(overlay);

        let escape;
        const dismiss = () => {
            if (escape) document.removeEventListener('keydown', escape);
            closeCaseDialog(overlay, null, resolve);
        };
        close.addEventListener('click', dismiss);
        cancel.addEventListener('click', dismiss);
        overlay.addEventListener('mousedown', event => { if (event.target === overlay) dismiss(); });
        escape = event => {
            if (event.key === 'Escape') {
                document.removeEventListener('keydown', escape);
                dismiss();
            }
        };
        document.addEventListener('keydown', escape);
        panel.addEventListener('submit', event => {
            event.preventDefault();
            const values = {};
            for (const [name, control] of controls) {
                const value = control.value.trim();
                if (control.required && !value) {
                    error.textContent = `${control.closest('label')?.firstElementChild?.textContent || name} ist erforderlich.`;
                    error.hidden = false;
                    control.focus();
                    return;
                }
                values[name] = value;
            }
            document.removeEventListener('keydown', escape);
            closeCaseDialog(overlay, values, resolve);
        });
    });
}

async function confirmDestructive(title, description) {
    return Boolean(await showCaseDialog({ title, description, fields: [], confirmLabel: 'DAUERHAFT LÖSCHEN', danger: true }));
}

export { API, byID, element, toast, api, safeHTTPSURL, clampConfidence, downloadMarkdown, showCaseDialog, confirmDestructive };
