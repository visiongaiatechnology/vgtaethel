// Split from frontend/modules/chat.js (mechanical move; behaviour unchanged).
// Checklist panel and agent activity log rendering.
import { sanitizeHtml } from './chat_markdown.js';

// Global helpers for checklist close and diff viewer rendering
let isChecklistWired = false;
function wireChecklistClose() {
    if (isChecklistWired) return;
    const btnCloseChecklist = document.getElementById("btn-close-checklist");
    if (btnCloseChecklist) {
        btnCloseChecklist.addEventListener("click", () => {
            const container = document.getElementById("current-task-checklist-items");
            if (container) {
                const isHidden = container.style.display === "none";
                container.style.display = isHidden ? "flex" : "none";
                btnCloseChecklist.textContent = isHidden ? "[ MINIMIEREN ]" : "[ MAXIMIEREN ]";
            }
        });
        isChecklistWired = true;
    }
}

export function addAgentLog(text, type = "info") {
    const container = document.getElementById("agent-logs-container");
    if (!container) return;
    
    if (container.innerHTML.includes("[STANDBY]")) {
        container.innerHTML = "";
    }
    
    const timeStr = new Date().toLocaleTimeString();
    const logDiv = document.createElement("div");
    logDiv.style.borderBottom = "1px solid rgba(255,255,255,0.02)";
    logDiv.style.padding = "4px 0";
    
    let prefix = "[INFO]";
    let colorStyle = "color: var(--vgt-text-dim);";
    if (type === "success") {
        prefix = "[OK]";
        colorStyle = "color: var(--vgt-green);";
    } else if (type === "error") {
        prefix = "[FAIL]";
        colorStyle = "color: var(--vgt-red); font-weight: bold;";
    } else if (type === "warning") {
        prefix = "[WARN]";
        colorStyle = "color: var(--vgt-orange);";
    } else if (type === "tool") {
        prefix = "[TOOL]";
        colorStyle = "color: var(--vgt-cyan); font-weight: bold;";
    }
    
    const timeEl = document.createElement("span");
    timeEl.style.cssText = "color: var(--vgt-text-dim); font-size: 8px;";
    timeEl.textContent = `[${timeStr}] `;
    const textEl = document.createElement("span");
    textEl.style.cssText = colorStyle;
    textEl.textContent = `${prefix} ${text}`;
    logDiv.replaceChildren(timeEl, textEl);
    container.appendChild(logDiv);
    container.scrollTop = container.scrollHeight;
}

export function updateChecklistUI(checklist) {
    wireChecklistClose();
    const panel = document.getElementById("current-task-checklist-panel");
    const container = document.getElementById("current-task-checklist-items");

    // Agent Tracker components
    const agentStepsContainer = document.getElementById("agent-steps-container");
    const agentCurrentFocus = document.getElementById("agent-current-focus");
    const agentStatusLabel = document.getElementById("agent-status-label");

    if (!panel || !container) return;

    if (!checklist || checklist.length === 0) {
        panel.classList.add("hidden");
        container.innerHTML = "";

        if (agentCurrentFocus) agentCurrentFocus.textContent = "Kein aktiver Agenten-Run gestartet.";
        if (agentStatusLabel) {
            agentStatusLabel.textContent = "Bereit für Aufgaben";
            agentStatusLabel.style.color = "var(--vgt-green)";
        }
        if (agentStepsContainer) {
            agentStepsContainer.innerHTML = `<div class="vgt-inline-e9f2faf1">Warte auf einen Agent-Run, um den Plan anzuzeigen...</div>`;
        }
        return;
    }

    panel.classList.remove("hidden");
    container.innerHTML = "";
    if (agentStepsContainer) agentStepsContainer.innerHTML = "";

    let currentFocusText = "";
    let hasActiveStep = false;

    checklist.forEach((item, index) => {
        // Chat list render
        const div = document.createElement("div");
        div.style.display = "flex";
        div.style.alignItems = "center";
        div.style.gap = "8px";
        div.style.padding = "2px 0";

        let statusIcon = "⬜";
        let textStyle = "color: var(--vgt-text-dim);";
        
        if (item.status === "in_progress") {
            statusIcon = "⚡";
            textStyle = "color: var(--vgt-cyan); font-weight: bold;";
            if (!currentFocusText) {
                currentFocusText = item.text;
                hasActiveStep = true;
            }
        } else if (item.status === "done") {
            statusIcon = "✅";
            textStyle = "color: var(--vgt-green); text-decoration: line-through; opacity: 0.7;";
        }

        const iconSpan = document.createElement("span");
        iconSpan.textContent = statusIcon;
        const textSpan = document.createElement("span");
        textSpan.style.cssText = textStyle;
        textSpan.textContent = item.text || "";
        div.replaceChildren(iconSpan, textSpan);
        container.appendChild(div);

        // Agent Tracker render
        if (agentStepsContainer) {
            const stepDiv = document.createElement("div");
            stepDiv.style.border = item.status === "in_progress" ? "1px solid var(--vgt-cyan)" : "1px solid rgba(255,255,255,0.03)";
            stepDiv.style.background = item.status === "in_progress" ? "rgba(0, 240, 255, 0.04)" : "rgba(0, 0, 0, 0.2)";
            stepDiv.style.padding = "10px 14px";
            stepDiv.style.borderRadius = "6px";
            stepDiv.style.display = "flex";
            stepDiv.style.alignItems = "center";
            stepDiv.style.gap = "12px";
            stepDiv.style.fontSize = "11px";

            let stepIcon = `<span class="vgt-inline-67f22013">[ ]</span>`;
            if (item.status === "in_progress") {
                stepIcon = `<span class="animate-pulse vgt-inline-425b87cc">⚡</span>`;
            } else if (item.status === "done") {
                stepIcon = `<span class="vgt-inline-4746b22a">✅</span>`;
            }

            const stepIconWrap = document.createElement("div");
            stepIconWrap.innerHTML = sanitizeHtml(stepIcon);
            const stepText = document.createElement("div");
            stepText.style.cssText = `flex-grow: 1; ${textStyle}`;
            stepText.textContent = item.text || "";
            stepDiv.replaceChildren(stepIconWrap, stepText);
            agentStepsContainer.appendChild(stepDiv);
        }
    });

    if (agentCurrentFocus) {
        if (hasActiveStep) {
            agentCurrentFocus.textContent = `Schritt in Arbeit: "${currentFocusText}"`;
        } else {
            const firstPending = checklist.find(x => x.status === "todo");
            if (firstPending) {
                agentCurrentFocus.textContent = `Nächster Schritt vorbereitet: "${firstPending.text}"`;
            } else {
                agentCurrentFocus.textContent = "Alle geplanten Schritte erfolgreich abgearbeitet.";
            }
        }
    }

    if (agentStatusLabel) {
        const isDone = checklist.every(x => x.status === "done");
        if (isDone) {
            agentStatusLabel.textContent = "PLAN ERFOLGREICH BEENDET";
            agentStatusLabel.style.color = "var(--vgt-green)";
        } else {
            agentStatusLabel.textContent = "AKTIVER AGENTEN-LAUF";
            agentStatusLabel.style.color = "var(--vgt-cyan)";
        }
    }
}
