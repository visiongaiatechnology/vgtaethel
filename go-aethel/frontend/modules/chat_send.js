// Split from frontend/modules/chat.js (mechanical move; behaviour unchanged).
// Legacy chat send / streaming inference path (the Go run runner owns the live path).
import { state } from './state.js';
import { speak, stopSpeaking, resetMicButton } from './voice.js';
import { updateMemoryCount } from './memory.js';
import { addMessageToScreen, updateMessageBody, updateMessageWithThinking, appendFileChangesToMessage } from './chat_message.js';
import { appendToolResult, presentNextQueuedTool } from './chat_tools.js';
import { sendMessageViaPersistentRun, triggerNextInference, setActiveRun } from './chat_run.js';
import { saveChatHistory } from './chat_sessions.js';

export async function sendMessage(isContinuation = false) {
	if (!isContinuation) {
		try {
			await sendMessageViaPersistentRun();
		} catch (error) {
			console.error('Persistent agent run failed', error);
			addMessageToScreen('system', `[AGENT RUN ERROR]: ${error.message}`);
			setActiveRun(null);
			resetMicButton();
		}
		return;
	}
	// Legacy continuation calls are intentionally ignored. The Go runner owns
	// all subsequent model/tool turns and persists them independently of the UI.
	return;

    const input = document.getElementById("user-input");
    if (!input) return;

    if (!isContinuation) {
        state.agentPaused = false;
        if (state.pendingToolQueue.length > 0) {
            for (const queuedCall of state.pendingToolQueue) {
                appendToolResult(queuedCall, "VGT OPERATOR INTERRUPTION: Nicht ausgeführt, weil der Operator eine neue Anfrage gestartet hat.");
            }
            state.pendingToolQueue = [];
            state.pendingToolRequest = null;
            state.pendingToolCallId = "";
            state.pendingToolCallName = "";
            saveChatHistory();
        }
        window.currentFileChanges = [];
        state.activeConsoleId = null;
        state.agenticTurnCount = 0;
        state.agenticStuckCount = 0;
    }


    let prompt = "";
    if (!isContinuation) {
        prompt = input.value.trim();
        if (!prompt) return;

        if (state.pendingToolRequest) {
            const { handlePendingToolResponse } = await import('./voice.js');
            if (handlePendingToolResponse(prompt)) {
                input.value = "";
                return;
            }
        }

        stopSpeaking();

        if (state.recognition && state.isVoiceCallActive) {
            try { state.recognition.stop(); } catch(e) {}
        }

        input.value = "";
        
        addMessageToScreen("user", prompt);
        state.messageHistory.push({ role: "user", content: prompt });
        saveChatHistory();
    } else {
        stopSpeaking();
    }

    const elBtnMic = document.getElementById("btn-mic");
    const elSpeechIndicator = document.getElementById("speech-indicator");
    if (elBtnMic) elBtnMic.className = "mic-button processing";
    if (elSpeechIndicator) elSpeechIndicator.textContent = "Kortex verarbeitet Sequenz...";

    const msgId = addMessageToScreen("assistant", "", null, state.currentModel);
    state.currentAssistantMsgIndex = msgId;
    let fullResponseText = "";
    let thinkingText = "";
    const toolBuffers = new Map();
    let hasCommittedToolCall = false;
    const inferenceStartTime = Date.now();
    let thinkingTimer = null;
    let inferenceController = null;

    // Track whether the PREVIOUS run finished with a tool response pending.
    // This allows us to detect when the model outputs reasoning text after
    // a tool result but then stops without requesting another tool.
    const hadToolResultContext = !!isContinuation &&
        state.messageHistory.length > 0 &&
        state.messageHistory[state.messageHistory.length - 1]?.role === "tool";

    // Start periodic timer to update elapsed thinking time and keep UI alive/responsive
    thinkingTimer = setInterval(() => {
        updateMessageWithThinking(msgId, thinkingText, fullResponseText, inferenceStartTime);
    }, 100);

    try {
        // Build message list for this inference call
        // When continuing after a tool result, inject an agentic push message
        // to force the model to continue its plan without asking for user input.
        let messagesForInference = [...state.messageHistory];
        let injectedContinuationMsg = false;
        if (isContinuation) {
            // Check if the last message in history is a tool result
            const lastMsg = messagesForInference[messagesForInference.length - 1];
            if (lastMsg && lastMsg.role === "tool") {
                // The protocol is sent as a user turn so every provider adapter
                // preserves the original system instruction unchanged.
                messagesForInference = [
                    ...messagesForInference,
                    {
                        role: "user",
                        content: "[AGENT CONTROL]: Tool-Ergebnis empfangen. Prüfe das Ergebnis, führe nur den nächsten notwendigen Schritt aus oder liefere eine Abschlussantwort. Wiederhole keine fehlgeschlagene Aktion blind."
                    }
                ];
                injectedContinuationMsg = true;
            }
        }

        const uiModule = await import('./ui.js');
        const systemPromptText = uiModule.getCombinedSystemPrompt();

        state.activeInferenceController?.abort();
        inferenceController = new AbortController();
        state.activeInferenceController = inferenceController;
        const res = await fetch(`${state.API_BASE}/v1/chat`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            signal: inferenceController.signal,
            body: JSON.stringify({
                model_id: state.currentModel,
                reasoning_effort: state.reasoningEffort || 'auto',
                messages: messagesForInference,
                temperature: 0.15,
                use_tools: true,
                system_prompt: systemPromptText,
                live_operator_active: !!(document.getElementById("view-control") && !document.getElementById("view-control").classList.contains("hidden")) || state.isSphereActive,
                sphere_active: state.isSphereActive
            })
        });


        if (!res.body) {
            updateMessageBody(msgId, "[CORE ERROR]: Kein Stream empfangen.");
            resetMicButton();
            return;
        }

        const reader = res.body.getReader();
        const decoder = new TextDecoder("utf-8");
        let streamBuffer = "";

        while (true) {
            const { value, done } = await reader.read();
            if (done) break;

            streamBuffer += decoder.decode(value, { stream: true });
            const lines = streamBuffer.split("\n");
            streamBuffer = lines.pop();

            for (const line of lines) {
                if (line.startsWith("data:")) {
                    let data = line.slice(5);
                    if (line.startsWith("data: ")) data = line.slice(6);
                    if (data.endsWith("\r")) data = data.slice(0, -1);

                    if (data.startsWith("[[TOOL_DELTA]]:")) {
                        const jsonStr = data.slice(15).trim();
                        try {
                            const delta = JSON.parse(jsonStr);
                            for (const call of Array.isArray(delta) ? delta : []) {
                                const key = String(call.index ?? call.id ?? toolBuffers.size);
                                const buffer = toolBuffers.get(key) || { index: Number(call.index ?? 0), id: "", name: "", args: "" };
                                if (call.id) buffer.id = call.id;
                                if (call.function?.name) buffer.name = call.function.name;
                                if (call.function?.arguments) buffer.args += call.function.arguments;
                                toolBuffers.set(key, buffer);
                            }
                        } catch (e) {
                            console.error("Tool Delta parsing failed", e);
                        }
                    }
                    else if (data.trim() === "[[TOOL_COMMIT]]") {
                        const calls = [...toolBuffers.values()]
                            .sort((a, b) => a.index - b.index)
                            .filter(call => call.id && call.name && /^[a-z][a-z0-9_]{1,63}$/.test(call.name));
                        if (calls.length === 0 || calls.length !== toolBuffers.size || calls.some(call => {
                            try { JSON.parse(call.args || "{}"); return false; } catch (_) { return true; }
                        })) {
                            fullResponseText += "\n[SYSTEM ERROR]: Ungültiger Tool-Aufruf vom Modell verworfen.";
                            updateMessageWithThinking(msgId, thinkingText, fullResponseText, inferenceStartTime);
                            toolBuffers.clear();
                            continue;
                        }

                        state.messageHistory.push({
                            role: "assistant",
                            content: fullResponseText || null,
                            tool_calls: calls.map(call => ({
                                id: call.id,
                                type: "function",
                                function: { name: call.name, arguments: call.args }
                            })),
                            model_id: state.currentModel
                        });
                        saveChatHistory();
                        hasCommittedToolCall = true;
                        state.pendingToolQueue = calls.map(call => ({ ...call, args: JSON.parse(call.args || "{}") }));
                        toolBuffers.clear();
                        presentNextQueuedTool(msgId);
                    }
                    else if (data.startsWith("[[THINKING]]:")) {
                        const chunk = data.slice(13);
                        thinkingText += chunk.replaceAll("[VGT_NL]", "\n");
                        updateMessageWithThinking(msgId, thinkingText, fullResponseText, inferenceStartTime);
                    }
                    else if (data.startsWith("[[USAGE]]:")) {
                        const jsonStr = data.slice(10).trim();
                        try {
                            const usage = JSON.parse(jsonStr);
                            const activeModel = state.modelRegistry.find(candidate => candidate.id === state.currentModel);
                            const maxContext = Math.max(1, Number(activeModel?.context_tokens || 0));
                            const pct = ((usage.total_tokens / maxContext) * 100).toFixed(2);
                            const elContext = document.getElementById("context-utilization");
                            if (elContext) {
                                const contextLabel = maxContext >= 1000000 ? "1M" : `${Math.round(maxContext / 1024)}k`;
                                let txt = `${usage.total_tokens.toLocaleString()} / ${contextLabel} (${pct}%)`;
                                if (usage.prompt_cache_hit_tokens > 0) {
                                    txt += ` [⚡ Cache Hit: ${usage.prompt_cache_hit_tokens.toLocaleString()}]`;
                                }
                                elContext.textContent = txt;
                            }
                        } catch (e) {
                            console.error("Usage parsing failed", e);
                        }
                    }
                    else if (data.startsWith("[[FILE_CHANGES]]:")) {
                        const jsonStr = data.slice(17).trim();
                        try {
                            const changes = JSON.parse(jsonStr);
                            if (!window.currentFileChanges) window.currentFileChanges = [];
                            changes.forEach(c => {
                                const existing = window.currentFileChanges.find(x => x.path === c.path);
                                if (existing) {
                                    existing.added += c.added;
                                    existing.removed += c.removed;
                                } else {
                                    window.currentFileChanges.push(c);
                                }
                            });
                        } catch (e) {
                            console.error("File changes parsing failed", e);
                        }
                    }
                    else if (data.startsWith("[SYSTEM ERROR]") || /^\[[A-Z]+ API ERROR \d+\]/.test(data)) {
                        fullResponseText += `\n${data}`;
                        updateMessageWithThinking(msgId, thinkingText, fullResponseText, inferenceStartTime);
                    }
                    else {
                        fullResponseText += data.replaceAll("[VGT_NL]", "\n");
                        updateMessageWithThinking(msgId, thinkingText, fullResponseText, inferenceStartTime);
                    }
                }
            }
        }

        // Handle empty API responses to prevent UI hangs
        if (!fullResponseText.trim() && !thinkingText.trim()) {
            if (hadToolResultContext) {
                state.agenticStuckCount++;
                if (state.agenticStuckCount <= 2) {
                    console.warn(`[Agentic] Empty response recovery #${state.agenticStuckCount}`);
                    const el = document.getElementById(msgId);
                    if (el) el.remove();
                    setTimeout(() => triggerNextInference(), 1500);
                } else {
                    state.agenticStuckCount = 0;
                    updateMessageBody(msgId, "[CORE ERROR]: Der Agent hat nach dem Tool-Ergebnis wiederholt leer geantwortet. Die Sequenz wurde sicher beendet.");
                }
                return;
            }
            updateMessageBody(msgId, "[CORE ERROR]: Der Provider hat eine leere Antwort geliefert. Bitte Modell oder Verbindung prüfen.");
        }

        const displayText = fullResponseText.trim();
        updateMessageWithThinking(msgId, thinkingText, displayText, inferenceStartTime, true);

        if (fullResponseText.trim() || thinkingText.trim()) {
            if (hasCommittedToolCall) {
                const lastMsg = state.messageHistory[state.messageHistory.length - 1];
                if (lastMsg && lastMsg.role === "assistant") {
                    lastMsg.content = fullResponseText || null;
                    lastMsg.reasoning_content = thinkingText || null;
                    lastMsg.model_id = state.currentModel;
                }
            } else {
                state.messageHistory.push({
                    role: "assistant",
                    content: fullResponseText || "",
                    reasoning_content: thinkingText || null,
                    model_id: state.currentModel
                });
            }
            saveChatHistory();

            const visibleText = fullResponseText.trim();
            speak(visibleText);

            if (window.currentFileChanges && window.currentFileChanges.length > 0) {
                appendFileChangesToMessage(msgId, window.currentFileChanges);
            }
            
            // Legacy continuation loop is unreachable; the persistent Go runner owns the chain.
            const isAgenticRun = hasCommittedToolCall || hadToolResultContext;

            if (false && isAgenticRun) {
                setTimeout(() => {
                    state.agenticStuckCount = 0;
                    triggerNextInference();
                }, 2000);
            } else if (hadToolResultContext && !hasCommittedToolCall && !fullResponseText.trim()) {
                // The model received a tool result, output reasoning text,
                // but made no new tool call or text reply.
                // This is the "reasoning-then-stop" hang. Auto-recover.
                if (!state.agenticStuckCount) state.agenticStuckCount = 0;
                state.agenticStuckCount++;

                if (state.agenticStuckCount <= 4) {
                    console.warn(`[Agentic] Stuck recovery #${state.agenticStuckCount} — re-pushing continuation after reasoning block`);
                    setTimeout(() => triggerNextInference(), 1800);
                } else {
                    state.agenticStuckCount = 0;
                    console.warn("[Agentic] Max stuck recoveries reached — stopping chain");
                }
            } else {
                // Normal text reply or finished agentic run — reset stuck counter
                state.agenticStuckCount = 0;
                if (!hasCommittedToolCall) state.agenticTurnCount = 0;
            }
        }
        
    } catch (e) {
        if (e?.name === "AbortError") {
            updateMessageBody(msgId, "[OPERATOR]: Aktuelle Inferenz wurde abgebrochen.");
            return;
        }
        console.error("Inference fetch error", e);
        updateMessageBody(msgId, `[CONNECTION TIMEOUT]: ${e.message}`);
    } finally {
        if (thinkingTimer) {
            clearInterval(thinkingTimer);
        }
        if (state.activeInferenceController === inferenceController) state.activeInferenceController = null;
        resetMicButton();
        updateMemoryCount();
        import('./ui.js').then(m => m.refreshAPICosts());
    }
}
