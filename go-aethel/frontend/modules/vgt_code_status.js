// STATUS: DIAMANT VGT SUPREME
// VGT Code plan / verification / diff status panel.
//
// The panel is wired by vgt_code_init.js and fed by renderSession() in
// vgt_code_run.js; index.html stays untouched (mounting happens from the shell
// module, like the plan-mode surface). It shows the three contract gates the
// operator has to judge: the Plan-Review status of the current session, the last
// build/test observation after the final edit, and whether the run produced a
// diff. All values are rendered as DOM text nodes — never markup — and every API
// failure is shown in the panel instead of being swallowed.
//
// The pure projection lives in vgt_code_status_model.js so it can be executed by
// a real JavaScript runtime test without a DOM.

import { state } from './state.js';
import { element, TERMINAL, showToast } from './vgt_code_core.js';
import { planStatusView, verificationView, diffView, executePlanInstruction } from './vgt_code_status_model.js';

const PLAN_LIST_PATH = '/v1/agent/plans?limit=10';
const PLAN_DETAIL_PATH = '/v1/agent/plan?id=';
const PLAN_REFRESH_MS = 8000;

const STATUS_COLORS = Object.freeze({
    'not-required': 'rgba(214,232,240,.6)',
    none: 'rgba(214,232,240,.6)',
    idle: 'rgba(214,232,240,.45)',
    pending: '#efbb61',
    present: '#55e5ff',
    passed: '#5ae1b4',
    approved: '#5ae1b4',
    failed: '#ff697d',
    rejected: '#ff697d',
    expired: '#9aa7b4',
    unknown: '#c9a7ff',
    loading: '#55e5ff',
});

let initialized = false;
let panel = null;
let refs = null;
let currentSession = null;
let activePlanID = '';
let planCache = { sessionID: '', fetchedAt: 0, plans: null, error: '' };
let planRequestRunning = false;

export function initVGTStatusPanel() {
    if (initialized) return;
    initialized = true;
    mount();
    // The session poll stops when the run reaches a terminal state, so the panel
    // keeps polling the Plan-Review decision itself while a proposed plan is still
    // pending: the operator may approve it after the run has reported.
    if (window.setInterval) {
        window.setInterval(() => {
            if (!currentSession) return;
            const active = !TERMINAL.has(currentSession.status);
            if (!active && !cachedHasPendingPlan()) return;
            if (Date.now() - planCache.fetchedAt < PLAN_REFRESH_MS) return;
            void refreshPlanStatus();
        }, PLAN_REFRESH_MS);
    }
}

function cachedHasPendingPlan() {
    return Array.isArray(planCache.plans) && planCache.plans.some(plan => plan && plan.status === 'pending');
}

function mount() {
    if (panel && panel.isConnected) return;
    const livebar = element('vgt-code-livebar');
    const main = document.querySelector('#view-code .vgt-code-main');
    panel = document.createElement('section');
    panel.id = 'vgt-code-status-panel';
    panel.className = 'vgt-code-status-panel';
    panel.setAttribute('aria-label', 'VGT Code plan, verification and diff status');
    panel.style.cssText = 'display:flex;flex-wrap:wrap;gap:6px 16px;align-items:center;padding:7px 12px;border-top:1px solid rgba(158,216,230,.14);background:rgba(5,17,25,.55);position:relative;z-index:2;font:600 10px/1.5 var(--a-font-tech,monospace);letter-spacing:.03em;';
    const planGroup = statusGroup('PLAN');
    const verifyGroup = statusGroup('VERIFY');
    const diffGroup = statusGroup('DIFF');
    refs = {
        plan: planGroup,
        verify: verifyGroup,
        diff: diffGroup,
        planReview: statusButton('vgt-code-plan-review', 'PLAN PRÜFEN', reviewPlan),
        planExecute: statusButton('vgt-code-plan-execute', 'PLAN AUSFÜHREN', () => { void executeApprovedPlan(); }),
    };
    planGroup.wrapper.append(refs.planReview, refs.planExecute);
    panel.append(planGroup.wrapper, verifyGroup.wrapper, diffGroup.wrapper);
    if (livebar && livebar.parentElement) livebar.after(panel);
    else if (main) main.appendChild(panel);
    renderPlan();
    renderVerification();
    renderDiff();
}

function statusGroup(label) {
    const wrapper = document.createElement('div');
    wrapper.className = 'vgt-code-status-group';
    wrapper.style.cssText = 'display:inline-flex;align-items:baseline;gap:6px;min-width:0;';
    const tag = document.createElement('span');
    tag.className = 'vgt-code-status-tag';
    tag.textContent = label;
    tag.style.cssText = 'color:rgba(158,216,230,.72);font-size:9px;letter-spacing:.13em;';
    const value = document.createElement('strong');
    value.className = 'vgt-code-status-value';
    value.style.cssText = 'font:700 10px/1.2 var(--a-font-tech,monospace);white-space:nowrap;';
    const detail = document.createElement('span');
    detail.className = 'vgt-code-status-detail';
    detail.style.cssText = 'color:rgba(214,232,240,.62);font-weight:400;max-width:340px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;';
    wrapper.append(tag, value, detail);
    return { wrapper, value, detail };
}

function statusButton(id, caption, handler) {
    const button = document.createElement('button');
    button.id = id;
    button.type = 'button';
    button.className = 'vgt-code-status-action';
    button.textContent = caption;
    button.hidden = true;
    button.style.cssText = 'border:1px solid rgba(239,187,97,.42);border-radius:3px;background:rgba(239,187,97,.09);color:#efbb61;font:700 8px/1.3 var(--a-font-tech,monospace);letter-spacing:.08em;padding:3px 7px;cursor:pointer;';
    button.addEventListener('click', handler);
    return button;
}

function applyView(group, view) {
    if (!group) return;
    group.value.textContent = view.label || '—';
    group.value.dataset.state = view.state || 'unknown';
    group.value.style.color = STATUS_COLORS[view.state] || STATUS_COLORS.unknown;
    group.detail.textContent = view.detail || '';
    group.detail.title = view.detail || '';
}

// renderVGTStatus is called on every session poll. It refreshes the plan list at
// most every PLAN_REFRESH_MS while the run is active and once per session change.
export function renderVGTStatus(session) {
    if (!initialized) initVGTStatusPanel();
    if (!panel) return;
    const sessionID = session && session.session_id ? session.session_id : '';
    if (sessionID !== planCache.sessionID) {
        planCache = { sessionID, fetchedAt: 0, plans: null, error: '' };
        activePlanID = '';
    }
    currentSession = session || null;
    renderVerification();
    renderDiff();
    renderPlan();
    if (!sessionID) return;
    const active = !TERMINAL.has(currentSession.status);
    const stale = Date.now() - planCache.fetchedAt >= PLAN_REFRESH_MS;
    // First render fetches once; a live run or a plan awaiting review refreshes
    // periodically; a failed fetch is retried on the same cadence, not per poll.
    if ((planCache.plans === null && !planCache.error) || (stale && (active || cachedHasPendingPlan()))) void refreshPlanStatus();
}

function renderPlan() {
    if (!refs) return;
    if (!currentSession) {
        applyView(refs.plan, { state: 'idle', label: '—', detail: 'Keine aktive Session.' });
        refs.planReview.hidden = true;
        refs.planExecute.hidden = true;
        activePlanID = '';
        return;
    }
    if (planCache.error) {
        applyView(refs.plan, { state: 'unknown', label: 'NICHT VERFÜGBAR', detail: planCache.error });
        refs.planReview.hidden = true;
        refs.planExecute.hidden = true;
        activePlanID = '';
        return;
    }
    if (planCache.plans === null) {
        applyView(refs.plan, { state: 'loading', label: 'LÄDT…', detail: 'Plan-Status wird gelesen.' });
        refs.planReview.hidden = true;
        refs.planExecute.hidden = true;
        return;
    }
    const view = planStatusView(planCache.plans, currentSession.started_at);
    activePlanID = view.planId || '';
    const reviewAvailable = typeof window.AethelPlanMode?.open === 'function';
    let detail = view.detail || '';
    if (view.canReview && !reviewAvailable) detail = `${detail} · Plan-Review nicht geladen`;
    applyView(refs.plan, { ...view, detail });
    refs.planReview.hidden = !(view.canReview && activePlanID);
    refs.planReview.disabled = !reviewAvailable;
    refs.planReview.title = reviewAvailable ? 'Plan im Plan-Review öffnen' : 'Plan-Review-Modul ist nicht geladen';
    refs.planExecute.hidden = !(view.canExecute && activePlanID);
}

function renderVerification() {
    if (!refs) return;
    applyView(refs.verify, verificationView(currentSession));
}

function renderDiff() {
    if (!refs) return;
    applyView(refs.diff, diffView(currentSession));
}

async function refreshPlanStatus() {
    if (planRequestRunning) return;
    const sessionID = currentSession && currentSession.session_id ? currentSession.session_id : '';
    if (!sessionID) return;
    planRequestRunning = true;
    try {
        const response = await fetch(`${state.API_BASE}${PLAN_LIST_PATH}`, { headers: { Accept: 'application/json' } });
        if (!response.ok) throw new Error(`Plan-Status konnte nicht gelesen werden (${response.status})`);
        const payload = await response.json();
        if (sessionID !== planCache.sessionID) return; // stale response for a previous session
        planCache.plans = Array.isArray(payload.plans) ? payload.plans : null;
        planCache.error = planCache.plans === null ? 'Die Plan-API lieferte keine Planliste.' : '';
        planCache.fetchedAt = Date.now();
    } catch (error) {
        if (sessionID === planCache.sessionID) {
            planCache.error = error && error.message ? error.message : 'Plan-Status ist nicht verfügbar.';
            planCache.fetchedAt = Date.now();
        }
    } finally {
        planRequestRunning = false;
        renderPlan();
    }
}

function reviewPlan() {
    if (!activePlanID) return;
    if (typeof window.AethelPlanMode?.open === 'function') {
        window.AethelPlanMode.open(activePlanID);
        return;
    }
    showToast('Plan-Review ist in dieser Oberfläche nicht geladen.', 'error');
}

// executeApprovedPlan hands an operator-approved plan to the composer. It never
// starts a run on its own: the operator still presses Run, which keeps the
// explicit second decision in human hands.
async function executeApprovedPlan() {
    if (!activePlanID) return;
    refs.planExecute.disabled = true;
    try {
        const response = await fetch(`${state.API_BASE}${PLAN_DETAIL_PATH}${encodeURIComponent(activePlanID)}`, { headers: { Accept: 'application/json' } });
        if (!response.ok) throw new Error(`Plan konnte nicht geladen werden (${response.status})`);
        const payload = await response.json();
        const instruction = executePlanInstruction(payload.plan || {});
        if (!instruction) throw new Error('Der Plan ist unvollständig (Markdown-Überschrift fehlt).');
        const objective = element('vgt-code-objective');
        if (!objective) throw new Error('Der Auftrags-Editor ist nicht verfügbar.');
        objective.value = instruction;
        objective.dispatchEvent(new Event('input', { bubbles: true }));
        objective.focus();
        showToast(`Plan ${activePlanID} in den Auftrag übernommen. Run starten, um ihn auszuführen.`, 'success');
    } catch (error) {
        const message = error && error.message ? error.message : 'Plan konnte nicht übernommen werden.';
        showToast(message, 'error');
        if (refs && refs.plan.detail) refs.plan.detail.textContent = `PLAN AUSFÜHREN FEHLGESCHLAGEN: ${message}`;
    } finally {
        refs.planExecute.disabled = false;
    }
}
