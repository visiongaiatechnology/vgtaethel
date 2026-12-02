// STATUS: DIAMANT VGT SUPREME
// VGT Code status projection — pure data, no DOM and no fetch.
//
// The VGT Code surface shows three contracts that the operator must be able to
// judge at a glance: the plan status (Plan-Review), the verification observation
// of the last build/test run, and whether the run produced a diff. This module
// turns the server payloads into deterministic view states; vgt_code_status.js
// only renders them with DOM text nodes. Keeping the projection pure makes it
// runnable in a real JavaScript runtime test and keeps the labels in one place.

export const PLAN_STATUS_LABELS = Object.freeze({
    pending: 'WARTET AUF FREIGABE',
    approved: 'FREIGEGEBEN',
    rejected: 'ABGELEHNT',
    expired: 'ABGELAUFEN',
});

export const PLAN_STATUS_STATES = Object.freeze({
    pending: 'pending',
    approved: 'approved',
    rejected: 'rejected',
    expired: 'expired',
});

const VERIFICATION_VIEW = Object.freeze({
    NOT_REQUIRED: { state: 'not-required', label: 'NICHT ERFORDERLICH', detail: 'Keine Code-Änderung in diesem Run.' },
    UNVERIFIED: { state: 'pending', label: 'AUSSTEHEND', detail: 'Nach der letzten Änderung ist kein Build/Test-Lauf belegt.' },
    PASSED: { state: 'passed', label: 'BESTÄTIGT', detail: 'Build/Test wurde nach der letzten Änderung erfolgreich ausgeführt.' },
    FAILED: { state: 'failed', label: 'FEHLGESCHLAGEN', detail: 'Der letzte Build/Test-Lauf ist fehlgeschlagen.' },
});

const PLAN_ID_PATTERN = /^plan-[0-9a-f]{8,40}$/i;
const SESSION_PLAN_WINDOW_MS = 60000;

function planTimestamp(plan) {
    const value = Date.parse(plan && plan.created_at);
    return Number.isFinite(value) ? value : 0;
}

function shorten(value, maximum) {
    const text = typeof value === 'string' ? value.trim() : '';
    if (text.length <= maximum) return text;
    return `${text.slice(0, maximum - 1)}…`;
}

function planView(state, label, detail, plan) {
    return {
        state,
        label,
        detail,
        planId: plan && typeof plan.id === 'string' ? plan.id : '',
        objective: plan && typeof plan.objective === 'string' ? plan.objective : '',
        status: plan && typeof plan.status === 'string' ? plan.status : '',
        canReview: state === 'pending',
        canExecute: state === 'approved',
    };
}

// planStatusView selects the newest plan that belongs to the current session.
// Plans created before the session started are ignored: showing an old, already
// reviewed plan as "current" would misrepresent the run's actual gate.
export function planStatusView(plans, sessionStartedAt) {
    if (!Array.isArray(plans)) {
        return planView('unknown', 'NICHT VERFÜGBAR', 'Die Plan-API hat keine Liste geliefert.', null);
    }
    const started = Date.parse(sessionStartedAt);
    let candidates = plans.filter(plan => plan && typeof plan.id === 'string' && plan.id);
    if (Number.isFinite(started)) {
        candidates = candidates.filter(plan => planTimestamp(plan) >= started - SESSION_PLAN_WINDOW_MS);
        if (!candidates.length) {
            return planView('none', 'KEIN PLAN', 'In dieser Session wurde noch kein Plan vorgeschlagen.', null);
        }
    }
    if (!candidates.length) {
        return planView('none', 'KEIN PLAN', 'Es liegt kein Plan vor.', null);
    }
    candidates.sort((left, right) => planTimestamp(right) - planTimestamp(left));
    const plan = candidates[0];
    const status = typeof plan.status === 'string' ? plan.status.toLowerCase() : '';
    const state = PLAN_STATUS_STATES[status] || 'unknown';
    const label = PLAN_STATUS_LABELS[status] || 'UNBEKANNT';
    const detailParts = [shorten(plan.objective, 120), plan.id].filter(Boolean);
    if (status === 'pending') detailParts.push('Freigabe im Plan-Review erforderlich');
    if (status === 'approved') detailParts.push('ausführbar über PLAN AUSFÜHREN');
    if (status === 'expired') detailParts.push('abgelaufen; neuen Plan anfordern');
    if (status === 'rejected' && typeof plan.rejection_reason === 'string' && plan.rejection_reason.trim()) {
        detailParts.push(shorten(plan.rejection_reason, 120));
    }
    return planView(state, label, detailParts.join(' · '), plan);
}

// verificationView prefers the server-derived observation (the same classifier the
// completion contract enforces). Old sessions persisted before the field existed
// fall back to the validation list and say so instead of pretending to know.
export function verificationView(session) {
    if (!session || typeof session !== 'object') {
        return { state: 'idle', label: '—', detail: 'Keine aktive Session.', required: false, command: '' };
    }
    const verification = session.verification;
    const verificationStatus = verification && typeof verification === 'object' && typeof verification.status === 'string' ? verification.status.trim() : '';
    if (verificationStatus) {
        const status = verificationStatus.toUpperCase();
        const view = VERIFICATION_VIEW[status];
        const command = typeof verification.command === 'string' ? verification.command.trim() : '';
        if (view) {
            return {
                state: view.state,
                label: view.label,
                detail: command || view.detail,
                required: Boolean(verification.required),
                command,
            };
        }
        return { state: 'unknown', label: 'UNBEKANNT', detail: `Unbekannter Verifikationsstatus: ${verification.status}`, required: Boolean(verification.required), command };
    }
    const validations = Array.isArray(session.validation_results) ? session.validation_results.filter(row => row && typeof row.status === 'string') : [];
    if (validations.length) {
        const last = validations[validations.length - 1];
        const command = typeof last.command === 'string' ? last.command.trim() : '';
        if (last.status.toUpperCase() === 'PASS') {
            return { state: 'passed', label: 'BESTÄTIGT', detail: command || 'Validierung bestanden (Bestandssession).', required: true, command };
        }
        if (last.status.toUpperCase() === 'FAIL') {
            return { state: 'failed', label: 'FEHLGESCHLAGEN', detail: command || 'Validierung fehlgeschlagen (Bestandssession).', required: true, command };
        }
        return { state: 'pending', label: 'AUSSTEHEND', detail: command || 'Validierung läuft.', required: true, command };
    }
    const changed = Array.isArray(session.changed_files) ? session.changed_files.length : 0;
    if (changed > 0) {
        return { state: 'unknown', label: 'UNBEKANNT', detail: 'Der Serverstatus fehlt; es liegen Änderungen ohne Verifikationsnachweis vor.', required: true, command: '' };
    }
    return { state: 'not-required', label: 'NICHT ERFORDERLICH', detail: 'Keine Code-Änderung in diesem Run.', required: false, command: '' };
}

// diffView reports whether the run produced repository changes in AGENT scope.
export function diffView(session) {
    if (!session || typeof session !== 'object') {
        return { state: 'idle', label: '—', detail: 'Keine aktive Session.', count: 0 };
    }
    const files = Array.isArray(session.changed_files) ? session.changed_files.filter(Boolean) : [];
    const stats = session.stats && typeof session.stats === 'object' ? session.stats : {};
    const additions = Number.isFinite(stats.lines_added) ? stats.lines_added : 0;
    const deletions = Number.isFinite(stats.lines_deleted) ? stats.lines_deleted : 0;
    if (!files.length) {
        return { state: 'none', label: 'KEINE ÄNDERUNGEN', detail: 'Kein Diff im Agent-Scope.', count: 0 };
    }
    return {
        state: 'present',
        label: `${files.length} DATEI${files.length === 1 ? '' : 'EN'}`,
        detail: `+${additions} −${deletions}`,
        count: files.length,
    };
}

// executePlanInstruction builds the continuation objective for an approved plan.
// It refuses anything that is not a well-formed plan record and a markdown plan:
// a malformed id or a plan without a heading must never be smuggled into a run.
export function executePlanInstruction(plan) {
    if (!plan || typeof plan !== 'object') return '';
    const id = typeof plan.id === 'string' ? plan.id.trim() : '';
    if (!PLAN_ID_PATTERN.test(id)) return '';
    const markdown = typeof plan.plan_markdown === 'string' ? plan.plan_markdown.trim() : '';
    if (!markdown.startsWith('#')) return '';
    const objective = shorten(plan.objective, 500) || '(ohne Zielangabe)';
    return `Führe den vom Operator freigegebenen Plan ${id} aus.\n\nZiel: ${objective}\n\nPLAN APPROVED: ${id}\n\n${markdown}`;
}
