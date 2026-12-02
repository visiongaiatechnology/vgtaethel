// Split from frontend/modules/vgt_code.js (mechanical move; behaviour unchanged).
// Coder session lifecycle: start/stop, history, polling and run health.
import { state } from './state.js';
import { element, TERMINAL, codeState, decodeResponse, textBlock, showToast } from './vgt_code_core.js';
import { setProjectUI, switchCodeTab, refreshVGTCode, appendChatMessage, renderReport, setRunState, isDirty } from './vgt_code_workspace.js';
import { renderEvents, renderChanges, renderValidations, renderLiveBar } from './vgt_code_render.js';
import { renderVGTStatus } from './vgt_code_status.js';
import { initializeSessionConversation, renderConversationActivity } from './vgt_code_conversation.js';
import { showConfirmDialog } from './a11y_dialogs.js';

export async function startCodeRun() {
    const input = element('vgt-code-objective');
    const request = input?.value.trim() || '';
    if (!codeState.project) return showToast('Open a project folder first.', 'error');
    if (!request) { input?.focus(); return showToast('Define an agent objective first.', 'error'); }
    if (isDirty()) {
        const proceed = await showConfirmDialog({
            title: 'Ungespeicherte Änderungen',
            message: 'Die aktive Datei enthält ungespeicherte Änderungen. Agent trotzdem starten?',
            confirmLabel: 'Trotzdem starten',
            cancelLabel: 'Abbrechen',
        });
        if (!proceed) return;
    }
    const worker = element('vgt-code-worker-model')?.value || '';
    const orchestrator = element('vgt-code-orchestrator-model')?.value || '';
    if (!worker || !orchestrator) return showToast('Select both coding models first.', 'error');
    appendChatMessage('user', request);
    input.value = '';
    setRunState('STARTING');
    element('vgt-code-run').disabled = true;
    try {
        const session = await decodeResponse(await fetch(`${state.API_BASE}/v1/coder/sessions`, {
            method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
            body: JSON.stringify({
                request,
                worker_model: worker,
                orchestrator_model: orchestrator,
                reasoning_effort: element('vgt-code-reasoning')?.value || 'auto',
                max_turns: Number(element('vgt-code-turns')?.value || 16),
            }),
        }), 'Coder session');
        codeState.activeSessionID = session.session_id;
        codeState.completedReportedSession = '';
        renderSession(session);
        await loadCoderSessions();
        ensureSessionPolling(true);
    } catch (error) {
        setRunState('FAILED');
        renderReport(error.message, true);
        element('vgt-code-run').disabled = false;
    }
}

export async function stopCodeRun() {
    const sessionID = codeState.activeSessionID;
    const button = element('vgt-code-stop');
    if (!sessionID || TERMINAL.has(codeState.currentSession?.status)) return;
    button.disabled = true;
    button.textContent = 'Abbruch läuft…';
    try {
        const session = await decodeResponse(await fetch(`${state.API_BASE}/v1/coder/sessions/${encodeURIComponent(sessionID)}/cancel`, {
            method: 'POST', headers: { Accept: 'application/json' },
        }), 'Coder cancel');
        renderSession(session);
        showToast('Run gestoppt. Weitere Modellschritte werden verworfen.', 'success');
    } catch (error) {
        showToast(error.message, 'error');
    } finally {
        button.disabled = false;
        button.textContent = '■ Run stoppen';
    }
}

export async function loadCoderSessions() {
    try {
        const payload = await decodeResponse(await fetch(`${state.API_BASE}/v1/coder/sessions?limit=50`, { headers: { Accept: 'application/json' } }), 'Session history');
        renderSessionHistory(payload.sessions || []);
        if (!codeState.activeSessionID) {
            const active = (payload.sessions || []).find(session => !TERMINAL.has(session.status));
            if (active) {
                codeState.activeSessionID = active.session_id;
                if (!codeState.project) {
                    codeState.project = {
                        name: active.project_name || 'Workspace Project',
                        path: active.project_root || '.',
                        root: active.project_root || '.'
                    };
                    setProjectUI(true);
                }
                renderSession(active);
                ensureSessionPolling();
            }
        }
    } catch (error) { console.warn('VGT Coder history unavailable', error); }
}

export function renderSessionHistory(sessions) {
    const list = element('vgt-code-conversations');
    if (!list) return;
    const fragment = document.createDocumentFragment();
    for (const session of sessions) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'vgt-code-conversation';
        button.classList.toggle('active', session.session_id === codeState.activeSessionID);
        const title = document.createElement('strong');
        title.textContent = session.user_request || 'Coding session';
        const meta = document.createElement('small');
        meta.textContent = `${session.status} · ${session.worker_model}`;
        button.append(title, meta);
        button.addEventListener('click', async () => {
            codeState.activeSessionID = session.session_id;
            if (!codeState.project) {
                codeState.project = {
                    name: session.project_name || 'Workspace Project',
                    path: session.project_root || '.',
                    root: session.project_root || '.'
                };
                setProjectUI(true);
            }
            renderSession(session);
            switchCodeTab('chat');
            document.querySelectorAll('#vgt-code-conversations .vgt-code-conversation').forEach(b => {
                b.classList.toggle('active', b === button);
            });
            await syncSession(session.session_id, false);
            ensureSessionPolling(true);
        });
        fragment.appendChild(button);
    }
    if (!sessions.length) fragment.appendChild(textBlock('', 'No conversations yet'));
    list.replaceChildren(fragment);
}

export function ensureSessionPolling(restart = false) {
    if (!codeState.activeSessionID) return;
    if (restart) codeState.pollGeneration++;
    if (codeState.pollRunning && !restart) return;
    const generation = ++codeState.pollGeneration;
    codeState.pollRunning = true;
    void pollSession(generation);
}

export async function pollSession(generation) {
    while (generation === codeState.pollGeneration && codeState.activeSessionID) {
        try {
            const session = await syncSession(codeState.activeSessionID, false);
            if (!session || TERMINAL.has(session.status)) break;
        } catch (error) {
            setRunState('SYNC ERROR');
            renderReport(error.message, true);
        }
        await new Promise(resolve => window.setTimeout(resolve, document.hidden ? 2500 : 1000));
    }
    if (generation === codeState.pollGeneration) codeState.pollRunning = false;
}

export async function syncSession(sessionID, focus) {
    const session = await decodeResponse(await fetch(`${state.API_BASE}/v1/coder/sessions/${encodeURIComponent(sessionID)}`, { headers: { Accept: 'application/json' } }), 'Coder session');
    renderSession(session);
    if (focus) switchCodeTab('plan');
    return session;
}

export function renderSession(session) {
    codeState.currentSession = session;
	if (codeState.displayedSessionID !== session.session_id) {
		codeState.displayedSessionID = session.session_id;
		initializeSessionConversation(session);
	}
    setRunState(session.status || 'UNKNOWN');
    element('vgt-code-run-id').textContent = session.session_id || 'NO ACTIVE SESSION';
    element('vgt-code-run').disabled = !codeState.project || !TERMINAL.has(session.status);
    const active = !TERMINAL.has(session.status);
    element('vgt-code-stop')?.classList.toggle('hidden', !active);
    renderRunHealth(session);
    renderEvents(session.events || []);
    renderChanges(session);
    renderValidations(session.validation_results || []);
    renderLiveBar(session);
	renderConversationActivity(session);
    renderVGTStatus(session);
    if (session.agent_summary) renderReport(session.agent_summary, session.status === 'FAILED');
    else renderReport(`${session.status} // ${session.user_request || 'Coding session'}`, session.status === 'FAILED');
    const lastEvent = (session.events || []).at(-1);
    element('vgt-code-mini-activity').textContent = `${session.status} · ${session.worker_model}\n${lastEvent?.summary || lastEvent?.title || 'Preparing execution'}`;
    if (TERMINAL.has(session.status) && codeState.completedReportedSession !== session.session_id) {
        codeState.completedReportedSession = session.session_id;
		void refreshVGTCode();
    }
}

export function renderRunHealth(session) {
    const health = element('vgt-code-run-health');
    if (!health) return;
    const last = session.last_activity_at ? new Date(session.last_activity_at).getTime() : Date.now();
    const quietSeconds = Math.max(0, Math.floor((Date.now() - last) / 1000));
    const stateName = session.health || (TERMINAL.has(session.status) ? 'TERMINAL' : quietSeconds >= 90 ? 'STALLED' : quietSeconds >= 30 ? 'QUIET' : 'HEALTHY');
    health.dataset.health = stateName;
    health.textContent = session.health_message || (stateName === 'STALLED' ? `KEIN HEARTBEAT · ${quietSeconds}s` : stateName === 'QUIET' ? `MODELL ARBEITET · ${quietSeconds}s` : stateName === 'TERMINAL' ? session.status : 'LIVE · HEARTBEAT OK');
}
