// Split from frontend/modules/chat.js (mechanical move; behaviour unchanged).
// Durable run lifecycle and composer send/stop control.
import { state } from './state.js';
import { speak, stopSpeaking, resetMicButton } from './voice.js';
import { requestApprovalForRun } from './run_approval_monitor.js';
import { addMessageToScreen, updateMessageWithThinking } from './chat_message.js';
import { saveChatHistory } from './chat_sessions.js';
import { sendMessage } from './chat_send.js';

export function triggerNextInference() {
    if (state.agentPaused) return;
    if (state.agenticTurnCount >= state.maxAgenticTurns) {
        state.agenticTurnCount = 0;
        state.agenticStuckCount = 0;
        console.warn("[Agentic] Turn limit reached; stopping autonomous chain");
        return;
    }
    state.agenticTurnCount++;
    sendMessage(true);
}

const waitForRunPoll = (milliseconds) => new Promise(resolve => setTimeout(resolve, milliseconds));

function updateContextUtilization(inputTokens, outputTokens, cachedTokens = 0, modelID = state.currentModel) {
    const model = state.modelRegistry.find(candidate => candidate.id === modelID);
    const limit = Number(model?.context_tokens || 0);
    const used = Math.max(0, Number(inputTokens || 0)) + Math.max(0, Number(outputTokens || 0));
    const element = document.getElementById('context-utilization');
    if (!element) return;
    const limitLabel = limit >= 1000000
        ? `${(limit / 1000000).toFixed(limit % 1000000 === 0 ? 0 : 2)}M`
        : (limit > 0 ? `${Math.round(limit / 1024)}k` : '—');
    const utilization = limit > 0 ? ` (${Math.min(100, (used / limit) * 100).toFixed(2)}%)` : '';
    const cache = Number(cachedTokens || 0) > 0 ? ` [⚡ Cache: ${Number(cachedTokens).toLocaleString()}]` : '';
    element.textContent = `${used.toLocaleString()} / ${limitLabel}${utilization}${cache}`;
}

async function handlePersistentRunApproval(run) {
    await requestApprovalForRun(run);
}

// ═══════════════════════════════════════════════════════════════════════════
// COMPOSER STATE
// ═══════════════════════════════════════════════════════════════════════════
//
// The composer button sends a message and stops the run it started.
//
// The mode is derived from one place — the active run id — rather than set at each
// transition site. There are six places that assign it, and a control whose state is
// maintained in six places eventually disagrees with five of them.
//
// The stop handler is attached only in stop mode and removed when the mode changes, so
// the send path is left exactly as it was.

function setComposerMode(mode) {
    const button = document.getElementById('btn-send');
    if (!button) return;
    const stopping = mode === 'stop';
    button.dataset.mode = stopping ? 'stop' : 'send';
    button.title = stopping ? 'Lauf anhalten' : 'Absenden';
    button.setAttribute('aria-label', stopping ? 'Laufenden Agentenlauf anhalten' : 'Nachricht absenden');
}

async function cancelActiveRun(button) {
    const runId = state.activeRunId;
    if (!runId) return;

    // The press is acknowledged immediately and the control stops accepting a second one.
    // A queued duplicate cancellation is harmless on the server but reads as an
    // unresponsive button, which is what invites the second press.
    button.dataset.busy = 'true';
    try {
        const response = await fetch(`${state.API_BASE}/v1/runs/${encodeURIComponent(runId)}/cancel`, { method: 'POST' });
        if (!response.ok) throw new Error(await response.text());
        addMessageToScreen('system', '[AGENT RUN ABGEBROCHEN]: Der Lauf wurde auf Anweisung angehalten.');
    } catch (error) {
        // A failed cancellation must say so: the run may still be working, and the
        // operator has to know that the button did not take effect.
        addMessageToScreen('system', `[ABBRUCH FEHLGESCHLAGEN]: ${error.message || error}`);
    } finally {
        delete button.dataset.busy;
        setActiveRun(null);
        resetMicButton();
    }
}

const onComposerStop = (event) => {
    const button = event.currentTarget;
    if (button.dataset.mode !== 'stop') return;
    event.preventDefault();
    void cancelActiveRun(button);
};

export function setActiveRun(runId) {
    state.activeRunId = runId || null;
    const button = document.getElementById('btn-send');
    if (button) {
        if (runId) {
            setComposerMode('stop');
            button.removeEventListener('click', onComposerStop);
            button.addEventListener('click', onComposerStop);
        } else {
            setComposerMode('send');
            button.removeEventListener('click', onComposerStop);
        }
    }
    return state.activeRunId;
}

export async function sendMessageViaPersistentRun() {
    const input = document.getElementById('user-input');
    const prompt = input?.value.trim() || '';
    if (!prompt) return;

    if (state.activeRunId) {
        await fetch(`${state.API_BASE}/v1/runs/${encodeURIComponent(state.activeRunId)}/cancel`, { method: 'POST' }).catch(() => {});
    }
    stopSpeaking();
    if (input) input.value = '';
    const userTimestamp = new Date().toISOString();
    addMessageToScreen('user', prompt, null, null, userTimestamp);
    state.messageHistory.push({ role: 'user', content: prompt, timestamp: userTimestamp });
    await saveChatHistory();

    const msgId = addMessageToScreen('assistant', '', null, state.currentModel, null);
    state.currentAssistantMsgIndex = msgId;
    const startedAt = Date.now();
    updateMessageWithThinking(msgId, 'Persistenter Agent Run wird initialisiert…', '', startedAt);
    const uiModule = await import('./ui.js');
    const systemPrompt = uiModule.getCombinedSystemPrompt();
    const controlActive = !!(document.getElementById('view-control') && !document.getElementById('view-control').classList.contains('hidden'));
    const liveOperator = controlActive || state.isSphereActive;
    const globalWatchRequest = prompt.startsWith('[GLOBAL WATCH OPERATOR]');
    const profile = state.isSphereActive ? 'sphere_workspace' : (controlActive ? 'browser_operator' : (globalWatchRequest ? 'global_watch_operator' : 'aethel_runtime'));

    const createRes = await fetch(`${state.API_BASE}/v1/chat/runs`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
            objective: prompt,
            profile_id: profile,
            model_id: state.currentModel,
            orchestrator_model_id: state.orchestratorModel || state.currentModel,
            reasoning_effort: state.reasoningEffort || 'auto',
            system_prompt: systemPrompt,
            messages: state.messageHistory,
            cost_budget_usd: 2,
            max_agent_turns: state.maxAgenticTurns,
            live_operator_active: liveOperator,
            sphere_active: state.isSphereActive
        })
    });
    if (!createRes.ok) throw new Error(await createRes.text());
    let run = await createRes.json();
    setActiveRun(run.id);

    let modelRedirectWarning = "";
    if (run.model_id && run.model_id !== state.currentModel) {
        modelRedirectWarning = `⚠️ [SYSTEM WARNING]: Provider für '${state.currentModel}' ist nicht konfiguriert. Automatisch umgeleitet auf '${run.model_id}'.\n\n`;
    }

    // The Go runner owns the durable lifecycle. The UI polls it and never
    // cancels a healthy run just because it takes long: a repository coding
    // session legitimately runs for many minutes.
    const pollDeadline = Date.now() + 45 * 60 * 1000;
    let lastRunState = run;
    while (Date.now() < pollDeadline) {
        const response = await fetch(`${state.API_BASE}/v1/runs/${encodeURIComponent(run.id)}`);
        if (!response.ok) throw new Error(await response.text());
        run = await response.json();
        lastRunState = run;
        const tokenBudget = run?.continuity?.token_budget;
        if (tokenBudget) {
            updateContextUtilization(tokenBudget.input_tokens, tokenBudget.output_tokens, tokenBudget.cached_tokens, run.model_id || state.currentModel);
        }
        const lastTrace = Array.isArray(run.trace) && run.trace.length ? run.trace[run.trace.length - 1] : null;
        const progress = `${(run.steps || []).filter(step => step.status === 'verified').length}/${(run.steps || []).length}`;
        const thinking = `${modelRedirectWarning}${String(run.status || '').toUpperCase()} · Schritt ${progress}${lastTrace ? `\n${lastTrace.detail}` : ''}`;
        updateMessageWithThinking(msgId, thinking, run.final_report || '', startedAt, false);

        if (run.status === 'waiting_approval') {
            await handlePersistentRunApproval(run);
        } else if (run.status === 'completed') {
            const report = String(run.final_report || 'Run abgeschlossen.').trim();
            if ((run.steps || []).some(step => step.tool_name === 'sphere_write_document' && step.status === 'verified')) {
                window.dispatchEvent(new CustomEvent('aethel:sphere-document-updated'));
            }
            const doneTimestamp = new Date().toISOString();
            updateMessageWithThinking(msgId, '', report, startedAt, true, doneTimestamp);
            state.messageHistory.push({ role: 'assistant', content: report, model_id: run.model_id || state.currentModel, run_id: run.id, timestamp: doneTimestamp });
            await saveChatHistory();
            speak(report);
            setActiveRun(null);
            resetMicButton();
            return;
        } else if (run.status === 'failed' || run.status === 'cancelled') {
            const errorText = run.failure_reason || `Run ${run.status}.`;
            updateMessageWithThinking(msgId, '', `${modelRedirectWarning}[AGENT RUN ${String(run.status).toUpperCase()}]: ${errorText}`, startedAt, true);
            setActiveRun(null);
            resetMicButton();
            return;
        } else if (run.status === 'paused') {
            updateMessageWithThinking(msgId, '', `${modelRedirectWarning}${describePausedRun(run)}`, startedAt, true);
            setActiveRun(run.id);
            resetMicButton();
            return;
        }
        await waitForRunPoll(750);
    }
    // The polling window closed but the durable run is still alive. Detach from
    // the poll loop instead of reporting a failure: the work continues and the
    // Run Center shows the live state.
    setActiveRun(lastRunState?.id || run.id);
    updateMessageWithThinking(msgId, '', `[AGENT RUN LÄUFT WEITER]: Die Anzeige hat nach 45 Minuten auf den Run Center umgeschaltet. Der Run ${state.activeRunId} arbeitet weiter; sein Verlauf und die Fortsetzung stehen im Run Center bereit.`, startedAt, true);
    resetMicButton();
}

// describePausedRun explains why the durable run paused. A pause is always
// resumable and never discards context, so the operator must see the real
// reason instead of a generic cost-limit notice.
function describePausedRun(run) {
    const trace = Array.isArray(run.trace) ? run.trace : [];
    const pauseEvents = new Set([
        'budget_paused', 'turn_limit_paused', 'tool_fault_budget_paused',
        'completion_contract_paused', 'provider_unavailable', 'loop_guard_paused',
        'recovery_paused'
    ]);
    let reason = '';
    for (let index = trace.length - 1; index >= 0; index--) {
        if (pauseEvents.has(trace[index].event)) {
            reason = String(trace[index].detail || '').trim();
            break;
        }
    }
    const verified = (run.steps || []).filter(step => step.status === 'verified' && step.tool_name).length;
    const header = `[AGENT RUN PAUSIERT]: Der Run ${run.id} ist angehalten und kann fortgesetzt werden.`;
    const detail = reason ? `\nGrund: ${reason}` : '';
    const evidence = verified > 0 ? `\nBereits verifizierte Werkzeugevidenz: ${verified}.` : '';
    return `${header}${detail}${evidence}\nFortsetzen im Run Center — der vollständige Kontext bleibt erhalten.`;
}
