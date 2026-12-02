// STATUS: DIAMANT VGT SUPREME
import { state } from './state.js';
import * as api from './api.js';
import { requestRunApproval } from './approval_dialog.js';
import { fetchArtifacts } from './tasks_artifacts.js';

function statusClass(status) {
    if (status === 'running') return 'status-running';
    if (status === 'paused' || status === 'waiting_approval') return 'status-blocked';
    if (status === 'failed' || status === 'cancelled') return 'status-rejected';
    if (status === 'queued') return 'status-pending';
    return 'status-completed';
}

function makeButton(label, action, runID) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = `cyber-button font-mono run-action-button run-action-${action}`;
    button.textContent = label;
    button.addEventListener('click', async () => {
        button.disabled = true;
        try {
            await api.runAction(runID, action);
            await fetchTasksQueue();
        } catch (error) {
            window.showAethelToast?.(`Run-Aktion fehlgeschlagen: ${error.message}`, 'error');
        } finally {
            button.disabled = false;
        }
    });
    return button;
}

function makeApprovalButton(runID) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'cyber-button font-mono run-action-button run-action-approval';
    button.textContent = 'AKTION PRÜFEN';
    button.addEventListener('click', async () => {
        button.disabled = true;
        try {
            const challenge = await api.runAction(runID, 'approval', {});
            const approved = await requestRunApproval(challenge);
            if (!approved) return;
            await api.runAction(runID, 'approval', { approval_token: challenge.approval_token });
            await fetchTasksQueue();
        } catch (error) {
            window.showAethelToast?.(`Freigabe fehlgeschlagen: ${error.message}`, 'error');
        } finally {
            button.disabled = false;
        }
    });
    return button;
}

function buildRunCard(run) {
    const card = document.createElement('article');
    card.className = 'glass-card run-center-card';

    const header = document.createElement('div');
    header.className = 'run-center-header';
    const identity = document.createElement('div');
    const title = document.createElement('strong');
    title.textContent = run.objective || 'Untitled run';
    const meta = document.createElement('div');
    meta.className = 'run-center-meta';
    meta.textContent = `${run.id} · ${run.profile_id} · ${run.model_id || 'model auto'}`;
    identity.append(title, meta);
    const badge = document.createElement('span');
    badge.className = `tool-status-badge ${statusClass(run.status)}`;
    badge.textContent = String(run.status || 'unknown').toUpperCase();
    header.append(identity, badge);

    const verified = Array.isArray(run.steps) ? run.steps.filter(step => step.status === 'verified').length : 0;
    const total = Array.isArray(run.steps) ? run.steps.length : 0;
    const metrics = document.createElement('div');
    metrics.className = 'run-center-metrics';
    const metricValues = [
        ['FORTSCHRITT', `${verified}/${total}`],
        ['TOOLS', String(run.tool_calls || 0)],
        ['KOSTEN', `$${Number(run.spent_usd || 0).toFixed(4)} / $${Number(run.cost_budget_usd || 0).toFixed(2)}`],
        ['AKTUALISIERT', run.updated_at ? new Date(run.updated_at).toLocaleTimeString() : '—']
    ];
    for (const [label, value] of metricValues) {
        const metric = document.createElement('div');
        const metricLabel = document.createElement('span');
        metricLabel.textContent = label;
        const metricValue = document.createElement('strong');
        metricValue.textContent = value;
        metric.append(metricLabel, metricValue);
        metrics.appendChild(metric);
    }

	const continuity = document.createElement('section');
	continuity.className = 'run-continuity';
	const continuityHeader = document.createElement('div');
	continuityHeader.className = 'run-continuity-header';
	const continuityTitle = document.createElement('strong');
	continuityTitle.textContent = 'COGNITIVE CONTINUITY';
	const continuityPhase = document.createElement('span');
	const cognitiveState = run.continuity || {};
	continuityPhase.textContent = `${String(cognitiveState.tier || 'legacy').toUpperCase()} · ${String(cognitiveState.phase || run.status || 'unknown').toUpperCase()}`;
	continuityHeader.append(continuityTitle, continuityPhase);

	const tokenBudget = cognitiveState.token_budget || {};
	const usedTokens = Number(tokenBudget.input_tokens || 0) + Number(tokenBudget.output_tokens || 0);
	const maxTokens = Number(tokenBudget.max_total_tokens || 0);
	const tokenTrack = document.createElement('div');
	tokenTrack.className = 'run-token-track';
	const tokenFill = document.createElement('span');
	const tokenPercent = maxTokens > 0 ? Math.min(100, (usedTokens / maxTokens) * 100) : 0;
	tokenFill.style.width = `${tokenPercent.toFixed(2)}%`;
	tokenTrack.appendChild(tokenFill);

	const continuityMeta = document.createElement('div');
	continuityMeta.className = 'run-continuity-meta';
	const expectedEffects = Array.isArray(cognitiveState.expected_effects) ? cognitiveState.expected_effects : [];
	const evidence = Array.isArray(cognitiveState.evidence) ? cognitiveState.evidence : [];
	continuityMeta.textContent = `TOKENS ${usedTokens.toLocaleString()} / ${maxTokens.toLocaleString()} · EVIDENZ ${evidence.filter(item => item.verified).length}/${evidence.length} · EFFEKTE ${expectedEffects.length}`;
	continuity.append(continuityHeader, tokenTrack, continuityMeta);
	if (cognitiveState.reflection) {
		const reflection = document.createElement('p');
		reflection.className = 'run-continuity-reflection';
		reflection.textContent = cognitiveState.reflection;
		continuity.appendChild(reflection);
	}

    const steps = document.createElement('div');
    steps.className = 'run-center-steps';

    // Delegation is a durable parent/child relation. An operator reviewing a run
    // must be able to see that part of the work ran as a sub-agent with narrower
    // authority, and where that sub-run's own report lives.
    const delegatedChildren = Array.isArray(run.delegated_run_ids) ? run.delegated_run_ids : [];
    const delegation = document.createElement('section');
    delegation.className = 'run-continuity';
    const delegationHeader = document.createElement('div');
    delegationHeader.className = 'run-continuity-header';
    const delegationTitle = document.createElement('strong');
    delegationTitle.textContent = 'DELEGATION';
    const delegationState = document.createElement('span');
    if (run.parent_run_id) {
        delegationState.textContent = `UNTERAGENT · ELTERNLAUF ${run.parent_run_id} · EBENE ${run.delegation_depth || 1}`;
    } else if (delegatedChildren.length > 0) {
        delegationState.textContent = `${delegatedChildren.length} UNTERAUFTRAG/AEUFE · EBENE 0`;
    } else {
        delegationState.textContent = 'KEINE · DIESER RUN ARBEITET DIREKT';
    }
    delegationHeader.append(delegationTitle, delegationState);
    delegation.appendChild(delegationHeader);
    for (const childID of delegatedChildren) {
        const line = document.createElement('div');
        line.className = 'run-trace-line';
        line.textContent = `UNTERLAUF ${childID}`;
        delegation.appendChild(line);
    }

    for (const step of run.steps || []) {
        const row = document.createElement('div');
        row.className = `run-step run-step-${step.status || 'pending'}`;
        const marker = document.createElement('span');
        marker.className = 'run-step-marker';
        marker.textContent = step.status === 'verified' ? '✓' : step.status === 'running' ? '›' : step.status === 'failed' ? '×' : '·';
        const text = document.createElement('span');
        text.textContent = step.title || step.kind;
        row.append(marker, text);
        if (step.evidence_after) {
            const evidence = document.createElement('code');
            evidence.className = 'run-step-evidence';
            evidence.textContent = step.evidence_changed ? 'VISUAL CHANGE VERIFIED' : 'VISUAL EVIDENCE CAPTURED';
            evidence.title = `Vorher: ${step.evidence_before || '—'}\nNachher: ${step.evidence_after}`;
            row.appendChild(evidence);
        }
        steps.appendChild(row);
    }

    const trace = document.createElement('details');
    trace.className = 'run-center-trace';
    const summary = document.createElement('summary');
    summary.textContent = `TRACE · ${(run.trace || []).length} EVENTS`;
    trace.appendChild(summary);
    for (const event of (run.trace || []).slice(-12).reverse()) {
        const line = document.createElement('div');
        line.className = 'run-trace-line';
        const stamp = event.timestamp ? new Date(event.timestamp).toLocaleTimeString() : '--:--';
        line.textContent = `[${stamp}] ${String(event.event || '').toUpperCase()} · ${event.detail || ''}`;
        trace.appendChild(line);
    }

    const actions = document.createElement('div');
    actions.className = 'run-center-actions';
    if (run.status === 'queued') actions.appendChild(makeButton('START', 'start', run.id));
    if (run.status === 'running') {
        actions.append(makeButton('NÄCHSTER SCHRITT', 'advance', run.id), makeButton('PAUSE', 'pause', run.id), makeButton('ABBRECHEN', 'cancel', run.id));
    }
    if (run.status === 'paused') actions.append(makeButton('FORTSETZEN', 'resume', run.id), makeButton('ABBRECHEN', 'cancel', run.id));
    if (run.status === 'waiting_approval') {
        const waiting = document.createElement('span');
        waiting.className = 'run-waiting-label';
        waiting.textContent = `FREIGABE AUSSTEHEND · ${run.approval_step_id || 'TOOL'}`;
        actions.append(waiting, makeApprovalButton(run.id), makeButton('PAUSE', 'pause', run.id), makeButton('ABBRECHEN', 'cancel', run.id));
    }

    card.append(header, metrics, continuity, delegation, steps, trace, actions);
    return card;
}

export async function fetchTasksQueue() {
    const container = document.getElementById('tasks-list-container');
    if (!container) return;
    try {
        const payload = await api.getRuns();
        const runs = Array.isArray(payload.runs) ? payload.runs : [];
        container.replaceChildren();
        if (runs.length === 0) {
            const empty = document.createElement('div');
            empty.className = 'run-center-empty';
            empty.textContent = 'Noch keine persistenten Agent Runs vorhanden.';
            container.appendChild(empty);
        } else {
            container.append(...runs.map(buildRunCard));
        }
    } catch (error) {
        container.replaceChildren();
        const failure = document.createElement('div');
        failure.className = 'run-center-empty';
        failure.textContent = `Run Center nicht erreichbar: ${error.message}`;
        container.appendChild(failure);
    }
    await fetchArtifacts();
}
export { fetchArtifacts };

export async function addTaskItem() {
    const titleInput = document.getElementById('task-add-text');
    const objectiveInput = document.getElementById('task-add-objective');
    const profileInput = document.getElementById('task-add-schedule');
    const budgetInput = document.getElementById('task-add-interval');
    const modelInput = document.getElementById('task-add-capabilities');
    const startInput = document.getElementById('task-add-risk');
    const title = titleInput?.value.trim() || '';
    const objective = objectiveInput?.value.trim() || title;
    if (!objective) {
        window.showAethelToast?.('Ein Run benötigt ein konkretes Ziel.', 'error');
        return;
    }
    try {
        const run = await api.createRun({
            objective: title && title !== objective ? `${title}: ${objective}` : objective,
            profile_id: profileInput?.value || 'developer',
            model_id: modelInput?.value.trim() || state.currentModel,
            mode: 'chat_agent',
            system_prompt: 'Arbeite als persistenter Aethel-Agent. Plane verifizierbare Schritte, nutze nur zulässige Tools, warte auf erforderliche Freigaben und liefere einen überprüfbaren Abschlussbericht.',
            agent_messages: [{ role: 'user', content: objective }],
            max_agent_turns: 24,
            cost_budget_usd: Number(budgetInput?.value || 2),
            steps: [
                { kind: 'plan', title: 'Ziel und Arbeitsplan validieren' },
                { kind: 'report', title: 'Verifizierten Abschlussbericht erzeugen' }
            ]
        });
        if (startInput?.value === 'start') await api.runAction(run.id, 'start');
        if (titleInput) titleInput.value = '';
        if (objectiveInput) objectiveInput.value = '';
        await fetchTasksQueue();
        await fetchKernelTasks();
    } catch (error) {
        window.showAethelToast?.(`Run konnte nicht erstellt werden: ${error.message}`, 'error');
    }
}

// ────────────────────────────────────────────────────────────────────
// SCHEDULED BACKGROUND TASKS
//
// The kernel task engine, its HTTP endpoint and the agent tools were all in
// place, but nothing in the interface ever called them: unattended work could
// only be created through the chat. This panel is the operator surface for the
// same engine, with the same read-only capability boundary.
// ────────────────────────────────────────────────────────────────────

// AUTONOMOUS_CAPABILITY_CHOICES mirrors the closed set the run engine accepts
// for an unattended task. Declaring anything outside it is rejected server-side,
// so the UI never offers it.
const AUTONOMOUS_CAPABILITY_CHOICES = [
    'intelligence.read',
    'intelligence.manage_sources',
    'weather.read',
    'market.read',
    'browser.open_url'
];

function buildScheduledTaskCard(task) {
    const card = document.createElement('article');
    card.className = 'glass-card run-center-card';

    const header = document.createElement('div');
    header.className = 'run-center-header';
    const identity = document.createElement('div');
    const title = document.createElement('strong');
    title.textContent = task.text || task.objective || 'Unbenannter Auftrag';
    const meta = document.createElement('div');
    meta.className = 'run-center-meta';
    meta.textContent = `${task.id} · ${task.schedule_type || 'once'}${task.scheduled_time ? ' · ' + task.scheduled_time : ''}${task.interval_seconds ? ' · alle ' + task.interval_seconds + 's' : ''}${task.cron_expression ? ' · ' + task.cron_expression : ''} · ${task.model_id || 'Modell automatisch'}`;
    identity.append(title, meta);
    const badge = document.createElement('span');
    badge.className = `tool-status-badge ${statusClass(task.status)}`;
    badge.textContent = String(task.status || 'unknown').toUpperCase();
    header.append(identity, badge);

    const metrics = document.createElement('div');
    metrics.className = 'run-center-metrics';
    const capabilityList = Array.isArray(task.required_capabilities) && task.required_capabilities.length
        ? task.required_capabilities.join(', ')
        : 'keine deklariert';
    const metricValues = [
        ['NAECHSTER LAUF', task.next_run_at ? new Date(task.next_run_at).toLocaleString() : '—'],
        ['LAEUFE', String(task.run_count || 0)],
        ['FAEHIGKEITEN', capabilityList],
        ['LETZTER LAUF', task.last_run_at && task.last_run_at !== 'never' ? new Date(task.last_run_at).toLocaleString() : 'nie']
    ];
    for (const [label, value] of metricValues) {
        const metric = document.createElement('div');
        const metricLabel = document.createElement('span');
        metricLabel.textContent = label;
        const metricValue = document.createElement('strong');
        metricValue.textContent = value;
        metric.append(metricLabel, metricValue);
        metrics.appendChild(metric);
    }

    const report = document.createElement('p');
    report.className = 'run-continuity-reflection';
    report.textContent = `LETZTER BERICHT · ${task.last_report || 'noch kein Lauf'}`;

    const actions = document.createElement('div');
    actions.className = 'run-center-actions';
    actions.append(
        makeScheduledActionButton('JETZT AUSFUEHREN', () => api.runTaskManual(task.id), task.id),
        makeScheduledActionButton('PAUSIEREN', () => api.pauseTaskManual(task.id), task.id),
        makeScheduledActionButton('LOESCHEN', () => api.deleteTask(task.id), task.id)
    );

    card.append(header, metrics, report, actions);
    return card;
}

function makeScheduledActionButton(label, action, taskID) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'cyber-button font-mono run-action-button';
    button.textContent = label;
    button.dataset.taskId = taskID;
    button.addEventListener('click', async () => {
        button.disabled = true;
        try {
            await action();
            await fetchScheduledTasks();
        } catch (error) {
            window.showAethelToast?.(`Auftragsaktion fehlgeschlagen: ${error.message}`, 'error');
        } finally {
            button.disabled = false;
        }
    });
    return button;
}

export async function fetchScheduledTasks() {
    const container = document.getElementById('scheduled-task-container');
    if (!container) return;
    try {
        const payload = await api.getTasks();
        const tasks = Array.isArray(payload) ? payload : (Array.isArray(payload?.tasks) ? payload.tasks : []);
        container.replaceChildren();
        if (tasks.length === 0) {
            const empty = document.createElement('div');
            empty.className = 'run-center-empty';
            empty.textContent = 'Keine zeitgesteuerten Hintergrundauftraege vorhanden.';
            container.appendChild(empty);
            return;
        }
        container.append(...tasks.map(buildScheduledTaskCard));
    } catch (error) {
        container.replaceChildren();
        const failure = document.createElement('div');
        failure.className = 'run-center-empty';
        failure.textContent = `Hintergrundauftraege nicht erreichbar: ${error.message}`;
        container.appendChild(failure);
    }
}

export async function addScheduledTask() {
    const text = document.getElementById('sched-add-text')?.value.trim() || '';
    const objective = document.getElementById('sched-add-objective')?.value.trim() || text;
    if (!objective) {
        window.showAethelToast?.('Ein Hintergrundauftrag benoetigt ein vollstaendiges Ziel.', 'error');
        return;
    }
    const scheduleType = document.getElementById('sched-add-type')?.value || 'once';
    const declared = (document.getElementById('sched-add-capabilities')?.value || '')
        .split(',').map(value => value.trim()).filter(Boolean);
    const rejected = declared.filter(value => !AUTONOMOUS_CAPABILITY_CHOICES.includes(value));
    if (rejected.length > 0) {
        window.showAethelToast?.(`Nicht freigegeben fuer unbeaufsichtigte Laeufe: ${rejected.join(', ')}`, 'error');
        return;
    }
    if (declared.length === 0) {
        window.showAethelToast?.('Mindestens eine lesende Faehigkeit muss deklariert werden.', 'error');
        return;
    }
    const payload = {
        text: text || objective.slice(0, 120),
        objective,
        schedule_type: scheduleType,
        scheduled_time: scheduleType === 'daily' ? (document.getElementById('sched-add-time')?.value || '07:30') : '',
        interval_seconds: scheduleType === 'interval' ? Number(document.getElementById('sched-add-interval')?.value || 3600) : 0,
        cron_expression: scheduleType === 'cron' ? (document.getElementById('sched-add-cron')?.value || '').trim() : '',
        required_capabilities: declared,
        model_id: document.getElementById('sched-add-model')?.value.trim() || '',
        notify_popup: !!document.getElementById('sched-add-notify')?.checked
    };
    try {
        const result = await api.addTask(payload);
        if (result?.status === 'error' || result?.error) throw new Error(result.error || 'Auftrag wurde abgelehnt.');
        for (const id of ['sched-add-text', 'sched-add-objective', 'sched-add-cron']) {
            const field = document.getElementById(id);
            if (field) field.value = '';
        }
        window.showAethelToast?.('Hintergrundauftrag angelegt.', 'success');
        await fetchScheduledTasks();
    } catch (error) {
        window.showAethelToast?.(`Auftrag konnte nicht angelegt werden: ${error.message}`, 'error');
    }
}

// ────────────────────────────────────────────────────────────────────
// ACTIVE RUN SUMMARY (compact head of the Run Center)
// ────────────────────────────────────────────────────────────────────

export async function fetchKernelTasks() {
    const container = document.getElementById('task-checklist-container');
    if (!container) return;
    try {
        const payload = await api.getRuns();
        const active = (payload.runs || []).filter(run => !['completed', 'failed', 'cancelled'].includes(run.status)).slice(0, 5);
        container.replaceChildren();
        if (active.length === 0) {
            const empty = document.createElement('div');
            empty.className = 'run-center-empty compact';
            empty.textContent = 'Keine aktiven Runs.';
            container.appendChild(empty);
            return;
        }
        for (const run of active) {
            const item = document.createElement('div');
            item.className = 'task-item';
            const dot = document.createElement('div');
            dot.className = 'task-checkbox font-mono';
            const label = document.createElement('span');
            label.className = 'task-item-label';
            label.textContent = `${run.status.toUpperCase()} · ${run.objective}`;
            item.append(dot, label);
            container.appendChild(item);
        }
    } catch (error) {
        console.error('Failed to fetch runs', error);
    }
}

export function setupTasksUIEvents() {
    document.getElementById('task-btn-add')?.addEventListener('click', addTaskItem);
    document.getElementById('sched-btn-add')?.addEventListener('click', addScheduledTask);
    document.getElementById('sched-list-refresh')?.addEventListener('click', fetchScheduledTasks);
    // The panel is populated on first paint and then kept current by the same
    // refresh cadence that drives the run list.
    void fetchScheduledTasks();
    const view = document.getElementById('view-tasks');
    const expand = document.getElementById('run-list-expand');
    const toggle = force => {
        const enabled = typeof force === 'boolean' ? force : !view?.classList.contains('run-list-expanded');
        view?.classList.toggle('run-list-expanded', enabled);
        expand?.setAttribute('aria-pressed', String(enabled));
        if (expand) expand.textContent = enabled ? 'Zurück zur Übersicht' : 'Großansicht';
    };
    expand?.addEventListener('click', () => toggle());
    document.addEventListener('keydown', event => {
        if (event.key === 'Escape' && view?.classList.contains('run-list-expanded')) toggle(false);
    });
}
