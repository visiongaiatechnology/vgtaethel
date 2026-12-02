// Split from frontend/modules/chat.js (mechanical move; behaviour unchanged).
// Tool request / approval / execution path (security gate, browser, handoff).
import { state } from './state.js';
import { speak } from './voice.js';
import { fetchKernelLogs, refreshSecurityHUD, openPermissionGate } from './security.js';
import { addMessageToScreen, scrollToBottom } from './chat_message.js';
import { addAgentLog, updateChecklistUI } from './chat_checklist.js';
import { saveChatHistory } from './chat_sessions.js';
import { triggerNextInference } from './chat_run.js';
import { renderChatMarketWidget } from './chat_market.js';

export function showToolRequest(msgId, toolName, args) {
    const msgElement = document.getElementById(msgId);
    if (!msgElement) return;

    document.getElementById(`tool-box-${msgId}`)?.remove();

    const box = document.createElement("div");
    box.className = "tool-request-box";
    box.id = `tool-box-${msgId}`;

    const title = document.createElement("h5");
    title.textContent = `AUTORISIERUNG ERFORDERLICH: [${toolName}]`;
    const pre = document.createElement("pre");
    pre.className = "tool-args";
    pre.textContent = JSON.stringify(args, null, 2);
    const actions = document.createElement("div");
    actions.className = "tool-actions";
    const approve = document.createElement("button");
    approve.className = "btn-approve";
    approve.textContent = "AUSFÜHREN";
    approve.addEventListener("click", () => window.approveTool(msgId, toolName, args, true));
    const reject = document.createElement("button");
    reject.className = "btn-reject";
    reject.textContent = "BLOCKIEREN";
    reject.addEventListener("click", () => rejectTool(msgId));
    actions.replaceChildren(approve, reject);
    box.replaceChildren(title, pre, actions);

    msgElement.appendChild(box);
    scrollToBottom();
}

export function appendToolResult(call, content) {
    state.messageHistory.push({
        role: "tool",
        tool_call_id: call.id,
        name: call.name,
        content
    });
}

function finishQueuedTool(msgId, content, cancelRemaining = false) {
    const active = state.pendingToolQueue.shift();
    if (!active) return;
    appendToolResult(active, content);

    if (cancelRemaining) {
        for (const skipped of state.pendingToolQueue) {
            appendToolResult(skipped, "VGT SECURITY INTERVENTION: Nicht ausgeführt, weil ein vorheriger Tool-Aufruf abgelehnt oder blockiert wurde.");
        }
        state.pendingToolQueue = [];
    }

    state.pendingToolRequest = null;
    state.pendingToolCallId = "";
    state.pendingToolCallName = "";
    saveChatHistory();

    if (state.pendingToolQueue.length > 0 && !cancelRemaining) {
        presentNextQueuedTool(msgId);
        return;
    }
    triggerNextInference();
}

export function presentNextQueuedTool(msgId) {
    const next = state.pendingToolQueue[0];
    if (!next || state.agentPaused) return;

    state.pendingToolCallId = next.id;
    state.pendingToolCallName = next.name;
    showToolRequest(msgId, next.name, next.args);

    const safeAutoTool = next.name === "nexus_save" || next.name === "nexus_recall";
    if (state.isFullAutonomy || safeAutoTool) {
        setTimeout(() => executeApprovedTool(msgId, next.name, next.args), 0);
        return;
    }

    state.pendingToolRequest = { msgId, name: next.name, args: next.args };
    const label = next.name === "sys_exec_cmd" ? "Systembefehl" : next.name === "web_browser" ? "Webbrowser" : next.name;
    speak(`Freigabe für ${label} erforderlich. Bitte freigeben oder ablehnen sagen.`);
}

export function rejectTool(msgId) {
    const box = document.getElementById(`tool-box-${msgId}`);
    if (box) {
        box.innerHTML = `<span class="tool-status-badge status-rejected">SECURITY BLOCK: Ausführung vom Operator blockiert.</span>`;
    }
    
    addAgentLog(`Befehlsausführung vom Operator abgelehnt: ${state.pendingToolCallName || "tool"}`, "warning");

    finishQueuedTool(msgId, "VGT SECURITY INTERVENTION: Operator hat die Ausführung blockiert.", true);
    fetchKernelLogs();
}
window.rejectTool = rejectTool;

export async function executeApprovedTool(msgId, name, args, approvalToken = "") {
    if (state.agentPaused) {
        const pausedBox = document.getElementById(`tool-box-${msgId}`);
        if (pausedBox) pausedBox.textContent = "AUSFÜHRUNG PAUSIERT – Operator muss fortsetzen.";
        return;
    }
    const box = document.getElementById(`tool-box-${msgId}`);
    if (box) {
        box.innerHTML = `<div class="font-mono text-xs animate-pulse text-vgt-cyan">Sende Befehl an Kernel...</div>`;
    }

    if (name === "web_browser") {
        document.getElementById("browser-tab-title").textContent = "VERBINDE...";
        document.getElementById("browser-url-input").value = args.url || (args.search_query ? `Suche: ${args.search_query}` : "Lade...");
        document.getElementById("browser-placeholder").classList.remove("hidden");
        document.getElementById("browser-screenshot").classList.add("hidden");
    }

    addAgentLog(`Sende Befehl an Kernel: [${name}]`, "tool");

    try {
        const res = await fetch(`${state.API_BASE}/v1/tools/execute`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                name: name,
                args: args,
                approval_token: approvalToken || undefined
            })
        });
        
        const data = await res.json();
        fetchKernelLogs();
        refreshSecurityHUD();

        if (data.status === "success") {
            addAgentLog(`Befehl [${name}] erfolgreich beendet.`, "success");
            if (data.checklist) {
                updateChecklistUI(data.checklist);
            }
            if (data.file_changes) {
                if (!window.currentFileChanges) window.currentFileChanges = [];
                data.file_changes.forEach(c => {
                    const existing = window.currentFileChanges.find(x => x.path === c.path);
                    if (existing) {
                        existing.added += c.added;
                        existing.removed += c.removed;
                    } else {
                        window.currentFileChanges.push(c);
                    }
                });
            }
        } else if (data.status !== "security_intervention" && data.status !== "security_blocked") {
            addAgentLog(`Befehl [${name}] fehlgeschlagen: ${data.error || "Unbekannter Fehler"}`, "error");
        }

        if (data.status === "security_intervention") {
			state.pendingToolRequest = {
				msgIndex: msgId,
				name,
				args,
				riskLevel: data.risk_level,
				approvalToken: data.approval_token || ""
			};
            addAgentLog(`Sicherheitsprüfung erfordert Operator-Zustimmung für: [${name}]`, "warning");
            if (box) {
                box.innerHTML = `<span class="tool-status-badge status-rejected vgt-inline-1a9332cc">SECURITY GATE: Bestätigung ausstehend...</span>`;
            }
            openPermissionGate(name, data.capability, data.risk_level, data.risk_score, data.threats, args, msgId, data.approval_token || "");
            return;
        }

        if (data.status === "security_blocked") {
            addAgentLog(`Befehl permanent blockiert (VGT FIREWALL): [${name}]`, "error");
            if (box) {
                box.innerHTML = `<span class="tool-status-badge status-rejected">SECURITY BLOCK: Aktion permanent blockiert (FORBIDDEN).</span>`;
            }
            speak("Systembefehl wurde permanent blockiert.");

            const blockedMsg = `[VGT SECURITY BLOCK]: ${data.message || "Aktion verboten."}`;
            addMessageToScreen("system", blockedMsg);

            finishQueuedTool(msgId, "VGT SECURITY INTERVENTION: Aktion permanent blockiert (FORBIDDEN).", true);
            return;
        }

        const resultText = data.status === "success" ? data.result : `ERROR: ${data.error}`;
        window.dispatchEvent(new CustomEvent('aethel:tool-result', { detail: { name, status: data.status, result: resultText } }));
        
        if (box) {
            box.innerHTML = `<span class="tool-status-badge status-completed">EXECUTED SUCCESSFULLY</span>`;
        }

        if (name === "web_browser") {
            if (data.status === "success") {

                let title = "Geladene Seite";
                let finalURL = args.url || "";
                
                const resultStr = data.result;
                const urlMatch = resultStr.match(/URL:\s*(.*)/);
                const titleMatch = resultStr.match(/Titel:\s*(.*)/);
                
                if (urlMatch) finalURL = urlMatch[1].split("\n")[0].trim();
                if (titleMatch) title = titleMatch[1].split("\n")[0].trim();
                
                document.getElementById("browser-tab-title").textContent = title;
                document.getElementById("browser-url-input").value = finalURL;
                
                document.getElementById("browser-screenshot").src = `${state.API_BASE}/browser/screenshot.png?t=${Date.now()}`;
                document.getElementById("browser-screenshot").classList.remove("hidden");
                document.getElementById("browser-placeholder").classList.add("hidden");
            } else {
                document.getElementById("browser-tab-title").textContent = "Browser Fehler";
                document.getElementById("browser-url-input").value = "about:error";
            }
        }

        if (name === "agent_handoff" && data.status === "success") {
            try {
                const promptRes = await fetch(`${state.API_BASE}/v1/tools/execute`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ name: "fs_read_file", args: { path: "./vgt_workspace/handoff_payload.md" } })
                });
                const promptData = await promptRes.json();
                if (promptData.status === "success") {
                    openHandoffModal(args.agent_name, promptData.result);
                }
            } catch(e) {
                console.error("Handoff payload fetch failed", e);
            }
        }

        if (name === "market_lookup" && data.status === "success") {
            window.dispatchEvent(new CustomEvent('aethel:sphere-market', { detail: { symbols: args.symbols || [] } }));
            renderChatMarketWidget(msgId, data.result);
        }
        if (name === "sphere_write_document" && data.status === "success") {
            window.dispatchEvent(new CustomEvent('aethel:sphere-document-updated'));
        }

        const responseMsg = `[TOOL OUTPUT (${name})]: ${resultText}`;
        addMessageToScreen("system", responseMsg);
        
        finishQueuedTool(msgId, resultText);

    } catch (e) {
        console.error("Tool exec error", e);
        if (box) {
            const failure = document.createElement('span');
            failure.className = 'tool-status-badge status-failed';
            failure.textContent = `CONNECTION FAILED: ${String(e.message || 'unknown error')}`;
            box.replaceChildren(failure);
        }
        
        if (name === "web_browser") {
            document.getElementById("browser-tab-title").textContent = "Browser Fehler";
            document.getElementById("browser-url-input").value = "about:error";
        }
        finishQueuedTool(msgId, `ERROR: Tool execution request failed: ${e.message}`);
        fetchKernelLogs();
    }
}

window.approveTool = function(msgId, name, args, approvalToken = "") {
    executeApprovedTool(msgId, name, args, approvalToken);
};

export function openHandoffModal(agentName, content) {
    const modal = document.getElementById("handoff-modal");
    const badge = document.getElementById("handoff-agent-badge");
    const body = document.getElementById("handoff-modal-content");
    
    if (badge) badge.textContent = agentName.toUpperCase();
    if (body) body.textContent = content;
    
    if (modal) modal.classList.remove("hidden");
}
