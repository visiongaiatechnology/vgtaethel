// Split from frontend/modules/chat.js (mechanical move; behaviour unchanged).
// Message rendering: bubbles, streamed thinking, tool box, file-change diff summary.
import { state } from './state.js';
import { escapeHtml, formatMarkdown } from './chat_markdown.js';
import { detectAndExecuteEmbeddedToolCalls } from './chat_market.js';

export function scrollToBottom() {
    const el = document.getElementById("chat-output");
    if (el) el.scrollTop = el.scrollHeight;
}

function getFriendlyModelName(modelId) {
    if (!modelId) return "";
    const parts = modelId.split("/");
    let name = parts[parts.length - 1];
    name = name.replace("-instruct", "").replace("-chat", "");
    return name.toUpperCase();
}

let transientUIIDCounter = 0;
function createTransientUIID(prefix) {
    const bytes = new Uint32Array(2);
    if (globalThis.crypto?.getRandomValues) {
        globalThis.crypto.getRandomValues(bytes);
        return `${prefix}-${Date.now()}-${bytes[0].toString(36)}${bytes[1].toString(36)}`;
    }
    transientUIIDCounter += 1;
    return `${prefix}-${Date.now()}-${transientUIIDCounter}`;
}

function formatChatTimestamp(ts) {
    if (ts == null || ts === "") return "";
    const parsed = typeof ts === "number" ? new Date(ts < 1e12 ? ts * 1000 : ts) : new Date(String(ts));
    if (Number.isNaN(parsed.getTime())) return "";
    return parsed.toLocaleString("de-DE", {
        day: "2-digit",
        month: "2-digit",
        year: "numeric",
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
    });
}

function setMessageTimestamp(messageDiv, timestamp) {
    if (!messageDiv) return;
    const formatted = formatChatTimestamp(timestamp);
    if (!formatted) return;
    let timeEl = messageDiv.querySelector(".msg-timestamp");
    if (!timeEl) {
        timeEl = document.createElement("div");
        timeEl.className = "msg-timestamp font-mono";
        messageDiv.appendChild(timeEl);
    }
    timeEl.textContent = formatted;
    timeEl.setAttribute("title", String(timestamp));
}

export function addMessageToScreen(role, content, reasoning_content = null, model_id = null, timestamp = undefined) {
    const elChatOutput = document.getElementById("chat-output");
    if (!elChatOutput) return "";

    // Intercept system/tool output and bundle it inside a collapsible activity log console
    if (role === "system") {
        let consoleEl = state.activeConsoleId ? document.getElementById(state.activeConsoleId) : null;
        if (!consoleEl) {
            const consoleId = createTransientUIID("console");
            state.activeConsoleId = consoleId;
            
            consoleEl = document.createElement("details");
            consoleEl.className = "working-console";
            consoleEl.id = consoleId;
            consoleEl.setAttribute("open", "");
            consoleEl.innerHTML = `
                <summary>🛠️ AETHEL ARBEITSPROZESS (AKTIVE AUSFÜHRUNG)</summary>
                <div class="console-log-body"></div>
            `;
            elChatOutput.appendChild(consoleEl);
        }
        
        const logBody = consoleEl.querySelector(".console-log-body");
        if (logBody && content) {
            const logLine = document.createElement("div");
            logLine.className = "console-log-line";
            
            // Highlight tool results vs general status warnings
            if (content.startsWith("[TOOL OUTPUT")) {
                logLine.style.color = "var(--vgt-green)";
            } else if (content.startsWith("[VGT SECURITY")) {
                logLine.style.color = "var(--vgt-orange)";
            } else if (content.startsWith("[SYSTEM ERROR") || content.startsWith("[GROQ API ERROR")) {
                logLine.style.color = "var(--vgt-red)";
            }
            
            logLine.textContent = content;
            logBody.appendChild(logLine);
            logBody.scrollTop = logBody.scrollHeight;
        }
        scrollToBottom();
        return state.activeConsoleId;
    }

    const messageDiv = document.createElement("div");
    messageDiv.className = `message ${role}`;

    const msgId = createTransientUIID("msg");
    messageDiv.id = msgId;

    let headerText = "SYSTEM // OVERWATCH";
    if (role === "user") headerText = "OPERATOR // TERMINAL";
    if (role === "assistant") {
        headerText = "AETHEL // CORTEX";
        if (model_id) {
            headerText += ` [${getFriendlyModelName(model_id)}]`;
        }
    }
    let bodyHtml = "";
    if (role === "assistant" && reasoning_content) {
        bodyHtml += `<details class="thinking-details vgt-inline-a0b9ca64"><summary class="vgt-inline-517fe0e8">🧠 THOUGHT PROCESS</summary><div class="thinking-content vgt-inline-74191084">${escapeHtml(reasoning_content)}</div></details>`;
    }
    const rendered = formatMarkdown(content);
    if (content && content.length > 600) {
        bodyHtml += `<div class="msg-collapsible collapsed"><div class="msg-content">${rendered}</div><div class="msg-fade-overlay"></div><button class="msg-toggle-btn vgt-inline-6b439284">▶ ENTFALTEN (${content.length})</button></div>`;
    } else {
        bodyHtml += rendered;
    }
    const messageHeader = document.createElement('div');
    messageHeader.className = 'msg-header';
    messageHeader.textContent = headerText;
    const messageBody = document.createElement('div');
    messageBody.className = 'msg-body';
    const parsedBody = new DOMParser().parseFromString(bodyHtml, 'text/html');
    for (const child of Array.from(parsedBody.body.childNodes)) messageBody.appendChild(document.importNode(child, true));
    messageDiv.append(messageHeader, messageBody);
    const effectiveTs = timestamp === undefined ? new Date().toISOString() : timestamp;
    if (effectiveTs) setMessageTimestamp(messageDiv, effectiveTs);
    elChatOutput.appendChild(messageDiv);
    const toggle = messageDiv.querySelector('.msg-toggle-btn');
    if (toggle) {
        toggle.addEventListener('click', function() {
            const container = messageDiv.querySelector('.msg-collapsible');
            if (container) {
                const isCollapsed = container.classList.contains('collapsed');
                if (isCollapsed) {
                    container.classList.remove('collapsed');
                    this.textContent = '▼ EINGEKLAPPT';
                } else {
                    container.classList.add('collapsed');
                    this.textContent = `▶ ENTFALTEN (${content.length})`;
                }
            }
        });
    }
    while (elChatOutput.children.length > 10) {
        if (elChatOutput.firstChild) elChatOutput.removeChild(elChatOutput.firstChild);
    }
    scrollToBottom();
    return msgId;
}

export function updateMessageBody(msgId, content) {
    const msgElement = document.getElementById(msgId);
    if (msgElement) {
        const body = msgElement.querySelector(".msg-body");
        if (body) {
            body.innerHTML = formatMarkdown(content);
        }
    }
    scrollToBottom();
}

export function updateMessageWithThinking(msgId, thinking, content, startTime, isFinished = false, timestamp = null) {
    const msgElement = document.getElementById(msgId);
    if (msgElement) {
        const body = msgElement.querySelector(".msg-body");
        if (body) {
            let html = "";
            if (!isFinished || thinking) {
                let elapsedText = "0.0s";
                if (startTime) {
                    elapsedText = ((Date.now() - startTime) / 1000).toFixed(1) + "s";
                }
                const openAttr = isFinished ? "" : "open";
                const loader = isFinished ? "" : `
                    <span class="thinking-spinner vgt-inline-5bc8a0f7"></span>
                    <style>@keyframes spin { to { transform: rotate(360deg); } }</style>
                `;
                const contentText = escapeHtml(thinking ? thinking : (isFinished ? "Analyse abgeschlossen." : "Kortex analysiert Aufgabe..."));
                const activeToolName = state.pendingToolCallName || (state.pendingToolQueue && state.pendingToolQueue[0]?.name);
                const toolBadge = activeToolName ? `<span class="vgt-inline-c1570082">⚡ BEFEHL: [${escapeHtml(activeToolName)}]</span>` : "";

                html += `
                    <details class="thinking-details vgt-inline-593b5c3f" ${openAttr}>
                        <summary class="vgt-inline-e8fc31e5">
                            <div class="vgt-inline-dee67890">
                                ${loader}
                                <span>🧠 CORTEX DENKPROZESS</span>
                                ${toolBadge}
                            </div>
                            <span class="vgt-inline-89910260">${elapsedText}</span>
                        </summary>
                        <div class="thinking-content vgt-inline-ce99dd7e">${contentText}</div>
                    </details>
                `;
            }
            let renderedContent = formatMarkdown(content);
            if (!isFinished && content) {
                const cursorHTML = `<span class="chat-cursor vgt-inline-5df96fa0"></span><style>@keyframes chat-cursor-blink { 50% { opacity: 0; } }</style>`;
                const lastTagRegex = /(<\/p>|<\/li>|<\/code>|<\/td>|<\/div>|<\/pre>|<\/h[1-6]>)(<\/[a-z]+>|\s)*$/i;
                if (lastTagRegex.test(renderedContent)) {
                    renderedContent = renderedContent.replace(lastTagRegex, (match, p1, p2) => cursorHTML + p1 + (p2 || ""));
                } else {
                    renderedContent += cursorHTML;
                }
            }
            html += renderedContent;
            body.innerHTML = html;

            if (isFinished && content) {
                detectAndExecuteEmbeddedToolCalls(content, msgId);
            }
        }
        if (isFinished) {
            setMessageTimestamp(msgElement, timestamp || new Date().toISOString());
        }
    }

    if (isFinished && state.activeConsoleId) {
        const consoleEl = document.getElementById(state.activeConsoleId);
        if (consoleEl) {
            consoleEl.removeAttribute("open"); // Collapse intermediate activity window
        }
        state.activeConsoleId = null; // Clear out active log target reference
    }

    scrollToBottom();
}

export function appendFileChangesToMessage(msgId, changes) {
    if (!changes || changes.length === 0) return;

    const msgElement = document.getElementById(msgId);
    if (!msgElement) return;

    const body = msgElement.querySelector(".msg-body");
    if (!body) return;

    const oldBox = body.querySelector(".file-changes-box");
    if (oldBox) oldBox.remove();

    let totalAdded = 0;
    let totalRemoved = 0;
    changes.forEach(c => {
        totalAdded += c.added;
        totalRemoved += c.removed;
    });

    let html = `
        <div class="file-changes-box vgt-inline-d64d5a78">
            <details open class="vgt-inline-3e3261ae">
                <summary class="vgt-inline-b786c289">
                    <span>📁 ${changes.length} Datei${changes.length > 1 ? 'en' : ''} geändert (+${totalAdded} -${totalRemoved} Zeilen)</span>
                    <span class="vgt-inline-dff64c31">[ DETAILS ]</span>
                </summary>
                <div class="vgt-inline-2e222999">
    `;

    changes.forEach(c => {
        const safeFile = escapeHtml(c.file || "");
        const safePath = escapeHtml(c.path || "");
        const added = Number.isFinite(Number(c.added)) ? Number(c.added) : 0;
        const removed = Number.isFinite(Number(c.removed)) ? Number(c.removed) : 0;
        html += `
            <div class="vgt-inline-4e0cdc50">
                <span class="vgt-inline-24e2c294">📄 ${safeFile}</span>
                <span class="vgt-inline-30fe20f3">${safePath}</span>
                <span class="vgt-inline-624a8b66">
                    <span class="vgt-inline-4746b22a">+${added}</span> 
                    <span class="vgt-inline-a98c6141">-${removed}</span>
                </span>
            </div>
        `;
    });

    html += `
                </div>
            </details>
        </div>
    `;

    body.insertAdjacentHTML('beforeend', html);
    scrollToBottom();
}
