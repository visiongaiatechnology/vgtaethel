// Plan-Mode-Review surface (DSH-style reviewed planning).
//
// The agent writes a plan through the `plan_propose` tool; this module shows it,
// lets the operator approve or keep planning, and records the decision through
// the operator API. Plan markdown is rendered from plain blocks built by
// plan_mode_safe_markdown.js with createElement/textContent — plan text is never
// parsed as markup.
//
// Wiring without index.html: modules/ui_modernization.js imports initPlanMode()
// once. Plan detection works for the live persistent-run path by polling the
// operator plans API (the run UI exposes no per-tool event); the legacy chat tool
// path additionally dispatches `aethel:tool-result`, which this module listens to.
// `window.AethelPlanMode.open(planId)` is the documented manual entry point.

import { state } from './state.js';
import { parsePlanMarkdown, parsePlanProposal, planStatusClass, planStatusLabel } from './plan_mode_safe_markdown.js';
import { announce, registerDialog } from './a11y.js';

const API = Object.freeze({
    list: '/v1/agent/plans',
    detail: '/v1/agent/plan',
    approve: '/v1/agent/plan/approve',
    reject: '/v1/agent/plan/reject',
});

const STYLESHEET_HREF = 'styles/plan_mode.css';
const POLL_INTERVAL_MS = 15000;
const FETCH_TIMEOUT_MS = 15000;

let initialized = false;
let ui = null;
let currentPlan = null;
let currentPlanId = '';
let pollingTimer = null;
const dismissedPlanIds = new Set();

function el(tag, className, text) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
}

function ensureStylesheet() {
    if (document.getElementById('plan-mode-stylesheet')) return;
    const link = document.createElement('link');
    link.id = 'plan-mode-stylesheet';
    link.rel = 'stylesheet';
    link.href = STYLESHEET_HREF;
    document.head.appendChild(link);
}

function buildModal() {
    if (ui) return ui;

    const modal = el('div', 'modal-overlay hidden');
    modal.id = 'plan-mode-modal';
    modal.setAttribute('role', 'dialog');
    modal.setAttribute('aria-modal', 'true');
    modal.setAttribute('aria-labelledby', 'plan-mode-title');

    const card = el('div', 'glass-card plan-mode-card');

    const head = el('div', 'plan-mode-head');
    const heading = el('div');
    const kicker = el('p', 'plan-mode-kicker', 'PLAN-MODUS / OPERATOR-REVIEW');
    const title = el('h3', 'plan-mode-title', 'Plan prüfen');
    title.id = 'plan-mode-title';
    // A review card has no primary input; focus the heading so a screen reader hears the
    // dialog purpose first instead of an action that may still be disabled.
    title.setAttribute('tabindex', '-1');
    const objective = el('p', 'plan-mode-objective', '');
    objective.id = 'plan-mode-objective';
    heading.append(kicker, title, objective);
    const status = el('span', 'plan-mode-status plan-mode-status-unknown', 'KEIN PLAN');
    status.id = 'plan-mode-status';
    const close = el('button', 'cyber-button plan-mode-close', 'SCHLIESSEN');
    close.id = 'plan-mode-close-btn';
    close.type = 'button';
    head.append(heading, el('div'), status, close);

    const error = el('p', 'plan-mode-message plan-mode-message-error hidden');
    error.id = 'plan-mode-error';
    error.setAttribute('role', 'alert');
    const info = el('p', 'plan-mode-message plan-mode-message-info hidden');
    info.id = 'plan-mode-info';
    info.setAttribute('role', 'status');
    info.setAttribute('aria-live', 'polite');
    const loading = el('div', 'plan-mode-loading hidden', 'LADE PLAN …');
    loading.id = 'plan-mode-loading';

    const planBody = el('div', 'plan-mode-plan-body');
    planBody.id = 'plan-mode-plan-body';

    const rejectRow = el('div', 'plan-mode-reject-row hidden');
    const rejectLabel = el('label', 'plan-mode-reject-label', 'GRUND FÜR "WEITER PLANEN"');
    rejectLabel.setAttribute('for', 'plan-mode-reject-reason');
    const rejectReason = el('textarea', 'plan-mode-reject-reason');
    rejectReason.id = 'plan-mode-reject-reason';
    rejectReason.placeholder = 'Was soll der Agent an diesem Plan ändern?';
    rejectReason.setAttribute('rows', '3');
    rejectRow.append(rejectLabel, rejectReason);

    const actions = el('div', 'plan-mode-actions');
    const approve = el('button', 'cyber-button ds-btn-ghost', 'PLAN FREIGEBEN');
    approve.id = 'plan-mode-approve-btn';
    approve.type = 'button';
    const reject = el('button', 'cyber-button ds-btn-danger', 'WEITER PLANEN (ABLEHNEN)');
    reject.id = 'plan-mode-reject-btn';
    reject.type = 'button';
    const refresh = el('button', 'cyber-button ds-btn-ghost', 'AKTUALISIEREN');
    refresh.id = 'plan-mode-refresh-btn';
    refresh.type = 'button';
    actions.append(approve, reject, refresh);

    card.append(head, error, info, loading, planBody, rejectRow, actions);
    modal.appendChild(card);
    document.body.appendChild(modal);

    ui = { modal, title, objective, status, error, info, loading, planBody, rejectRow, rejectReason, approve, reject, refresh, close };
    // Shared a11y layer owns focus trap, initial focus (heading), Escape dismissal and
    // focus return; the module keeps its own Escape listener for non-managed contexts.
    registerDialog(modal, { modal: true, initialFocus: title, onDismiss: closePlanMode });
    close.addEventListener('click', closePlanMode);
    approve.addEventListener('click', () => { void approveCurrentPlan(); });
    reject.addEventListener('click', () => { void rejectCurrentPlan(); });
    refresh.addEventListener('click', () => { void loadPendingPlans(true); });
    return ui;
}

function clearMessages() {
    if (!ui) return;
    ui.error.classList.add('hidden');
    ui.error.textContent = '';
    ui.info.classList.add('hidden');
    ui.info.textContent = '';
}

function showError(message) {
    if (!ui) return;
    ui.loading.classList.add('hidden');
    ui.error.textContent = String(message || 'Unbekannter Fehler');
    ui.error.classList.remove('hidden');
    announce(`Plan-Modus: ${message || 'Unbekannter Fehler'}`, true);
}

function showInfo(message) {
    if (!ui) return;
    ui.loading.classList.add('hidden');
    ui.info.textContent = String(message || '');
    ui.info.classList.remove('hidden');
    announce(message || '');
}

function showLoading(message) {
    if (!ui) return;
    clearMessages();
    ui.loading.textContent = String(message || 'LADE …');
    ui.loading.classList.remove('hidden');
}

function setBusy(busy) {
    if (!ui) return;
    ui.approve.disabled = busy;
    ui.reject.disabled = busy;
    ui.refresh.disabled = busy;
}

async function requestJSON(url, options = {}) {
    const controller = typeof AbortController === 'function' ? new AbortController() : null;
    const timeout = controller ? window.setTimeout(() => controller.abort(), FETCH_TIMEOUT_MS) : null;
    let response;
    try {
        response = await fetch(`${state.API_BASE}${url}`, {
            ...options,
            headers: { 'Content-Type': 'application/json', ...(options.headers || {}) },
            signal: controller ? controller.signal : undefined,
        });
    } catch (error) {
        throw new Error(error && error.name === 'AbortError' ? 'Zeitüberschreitung der Anfrage' : `Netzwerkfehler: ${error?.message || error}`);
    } finally {
        if (timeout !== null) window.clearTimeout(timeout);
    }
    let payload = null;
    try {
        payload = await response.json();
    } catch (_error) {
        throw new Error(`Antwort ist kein JSON (HTTP ${response.status})`);
    }
    if (!response.ok || (payload && payload.status === 'error')) {
        const reason = payload && (payload.error || payload.code);
        throw new Error(reason || `HTTP ${response.status}`);
    }
    return payload;
}

function renderMarkdownBlocks(container, blocks) {
    const nodes = [];
    for (const block of blocks) {
        switch (block.type) {
            case 'heading':
                nodes.push(el(`h${Math.min(Math.max(Number(block.level) || 1, 1), 6)}`, '', block.text));
                break;
            case 'paragraph':
                nodes.push(el('p', '', block.text));
                break;
            case 'list': {
                const list = el(block.ordered ? 'ol' : 'ul');
                for (const item of block.items) list.appendChild(el('li', '', item));
                nodes.push(list);
                break;
            }
            case 'code':
                nodes.push(el('pre', '', block.text));
                break;
            case 'quote':
                nodes.push(el('blockquote', '', block.text));
                break;
            case 'rule':
                nodes.push(el('hr'));
                break;
            default:
                break;
        }
    }
    container.replaceChildren(...nodes);
}

function renderPlan(plan) {
    if (!ui || !plan) return;
    currentPlan = plan;
    currentPlanId = String(plan.id || '');
    clearMessages();
    ui.loading.classList.add('hidden');
    ui.status.textContent = planStatusLabel(plan.status);
    ui.status.className = `plan-mode-status ${planStatusClass(plan.status)}`;
    ui.title.textContent = 'Plan prüfen';
    ui.objective.textContent = String(plan.objective || '');
    const blocks = parsePlanMarkdown(plan.plan_markdown);
    if (blocks.length === 0) {
        ui.planBody.replaceChildren(el('div', 'plan-mode-plan-empty', 'Der Plan enthält keinen darstellbaren Inhalt.'));
    } else {
        renderMarkdownBlocks(ui.planBody, blocks);
    }
    const pending = plan.status === 'pending';
    ui.rejectRow.classList.toggle('hidden', !pending);
    ui.rejectReason.value = '';
    ui.approve.disabled = !pending;
    ui.reject.disabled = !pending;
    ui.refresh.disabled = false;
    ui.approve.classList.toggle('hidden', !pending);
    ui.reject.classList.toggle('hidden', !pending);
    if (plan.status === 'rejected' && plan.rejection_reason) {
        showInfo(`Operator-Feedback: ${plan.rejection_reason}`);
    }
    ui.modal.classList.remove('hidden');
}

function renderPlanList(plans) {
    if (!ui) return;
    currentPlan = null;
    currentPlanId = '';
    clearMessages();
    ui.loading.classList.add('hidden');
    ui.status.textContent = 'PLAN-REVIEW';
    ui.status.className = 'plan-mode-status plan-mode-status-unknown';
    ui.title.textContent = 'Plan-Review';
    ui.objective.textContent = 'Offene und zuletzt geprüfte Plan-Vorschläge des Agenten.';
    ui.rejectRow.classList.add('hidden');
    ui.approve.classList.add('hidden');
    ui.reject.classList.add('hidden');
    ui.approve.disabled = true;
    ui.reject.disabled = true;
    ui.refresh.disabled = false;
    if (!plans.length) {
        ui.planBody.replaceChildren(el('div', 'plan-mode-plan-empty', 'Keine Pläne vorhanden. Der Agent legt einen Plan über das Werkzeug plan_propose vor.'));
    } else {
        const list = el('ul', 'plan-mode-list');
        for (const plan of plans) {
            const item = el('li');
            const button = el('button', '', String(plan.objective || plan.id || 'Plan'));
            button.type = 'button';
            button.appendChild(el('small', '', `${planStatusLabel(plan.status)} · ${String(plan.id || '')}`));
            button.addEventListener('click', () => { void openPlan(plan.id); });
            item.appendChild(button);
            list.appendChild(item);
        }
        ui.planBody.replaceChildren(list);
    }
    ui.modal.classList.remove('hidden');
}

async function loadPlan(planId) {
    showLoading('LADE PLAN …');
    try {
        const payload = await requestJSON(`${API.detail}?id=${encodeURIComponent(planId)}`);
        if (!payload || !payload.plan) throw new Error('Die Antwort enthält keinen Plan.');
        renderPlan(payload.plan);
    } catch (error) {
        showError(`Plan konnte nicht geladen werden: ${error.message}`);
        ui.status.textContent = 'FEHLER';
        ui.status.className = 'plan-mode-status plan-mode-status-rejected';
    }
}

// openPlan(planId) opens one plan; without an id it opens the recent list.
export async function openPlan(planId) {
    buildModal();
    ensureStylesheet();
    ui.modal.classList.remove('hidden');
    const id = String(planId || '').trim();
    if (!id) {
        await showRecentPlans();
        return;
    }
    dismissedPlanIds.delete(id);
    currentPlanId = id;
    await loadPlan(id);
}

async function showRecentPlans() {
    showLoading('LADE PLÄNE …');
    try {
        const payload = await requestJSON(`${API.list}?limit=20`);
        renderPlanList(Array.isArray(payload.plans) ? payload.plans : []);
    } catch (error) {
        showError(`Pläne konnten nicht geladen werden: ${error.message}`);
    }
}

async function approveCurrentPlan() {
    if (!currentPlan || currentPlan.status !== 'pending') return;
    setBusy(true);
    showLoading('FREIGABE WIRD GESPEICHERT …');
    try {
        const payload = await requestJSON(API.approve, {
            method: 'POST',
            body: JSON.stringify({ id: currentPlan.id }),
        });
        if (!payload || !payload.plan) throw new Error('Die Antwort enthält keinen Plan.');
        renderPlan(payload.plan);
        showInfo('Plan freigegeben. Der Operator kann die Ausführung jetzt im Chat anweisen.');
    } catch (error) {
        showError(`Freigabe fehlgeschlagen: ${error.message}`);
    } finally {
        setBusy(false);
    }
}

async function rejectCurrentPlan() {
    if (!ui) return;
    if (!currentPlan || currentPlan.status !== 'pending') return;
    const reason = String(ui.rejectReason.value || '').trim();
    if (!reason) {
        showError('Bitte einen Grund angeben — der Agent braucht konkretes Feedback zum Weiterplanen.');
        ui.rejectReason.focus();
        return;
    }
    setBusy(true);
    showLoading('ABLEHNUNG WIRD GESPEICHERT …');
    try {
        const payload = await requestJSON(API.reject, {
            method: 'POST',
            body: JSON.stringify({ id: currentPlan.id, reason }),
        });
        if (!payload || !payload.plan) throw new Error('Die Antwort enthält keinen Plan.');
        renderPlan(payload.plan);
        showInfo('Plan abgelehnt. Der Agent erhält den Grund und plant weiter.');
    } catch (error) {
        showError(`Ablehnung fehlgeschlagen: ${error.message}`);
    } finally {
        setBusy(false);
    }
}

export function closePlanMode() {
    if (!ui) return;
    if (currentPlanId) dismissedPlanIds.add(currentPlanId);
    ui.modal.classList.add('hidden');
    currentPlan = null;
}

async function loadPendingPlans(forceList = false) {
    if (!initialized || document.hidden) return;
    let payload;
    try {
        payload = await requestJSON(`${API.list}?limit=10`);
    } catch (error) {
        // Background detection must not interrupt the operator with a toast every
        // 15 s. The failure is real and logged; a manual open or approve/reject
        // surfaces it in the modal's error area.
        console.warn('[PlanMode] plan polling failed', error);
        return;
    }
    const plans = Array.isArray(payload.plans) ? payload.plans : [];
    const pending = plans.find((plan) => plan.status === 'pending' && !dismissedPlanIds.has(plan.id) && plan.id !== currentPlanId);
    if (!pending) {
        if (forceList && ui && ui.modal.classList.contains('hidden')) {
            ui.modal.classList.remove('hidden');
        }
        if (forceList && ui && !currentPlanId) renderPlanList(plans);
        return;
    }
    if (ui && !ui.modal.classList.contains('hidden')) return;
    await openPlan(pending.id);
}

function onToolResult(event) {
    const detail = event && event.detail;
    if (!detail || detail.name !== 'plan_propose' || detail.status !== 'success') return;
    const proposal = parsePlanProposal(detail.result);
    if (!proposal) return;
    void openPlan(proposal.planId);
}

function onKeyDown(event) {
    if (!ui || event.key !== 'Escape' || ui.modal.classList.contains('hidden')) return;
    closePlanMode();
}

// initPlanMode is called once from modules/ui_modernization.js. It is idempotent.
export function initPlanMode() {
    if (initialized) return;
    initialized = true;
    ensureStylesheet();
    buildModal();
    window.addEventListener('aethel:tool-result', onToolResult);
    window.addEventListener('keydown', onKeyDown);
    window.AethelPlanMode = Object.freeze({
        open: (planId) => openPlan(planId),
        close: closePlanMode,
        refresh: () => loadPendingPlans(true),
    });
    void loadPendingPlans();
    if (pollingTimer === null) {
        pollingTimer = window.setInterval(() => { void loadPendingPlans(); }, POLL_INTERVAL_MS);
    }
}
