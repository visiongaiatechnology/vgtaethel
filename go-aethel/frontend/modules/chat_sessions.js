// Split from frontend/modules/chat.js (mechanical move; behaviour unchanged).
// Chat session archive: list, load, new, delete, persist, history bootstrap.
import { state } from './state.js';
import { t } from './i18n.js';
import { runPersonalLearning } from './api.js';
import { addMessageToScreen, scrollToBottom } from './chat_message.js';
import { updateChecklistUI } from './chat_checklist.js';

export async function loadSessionsList() {
    const container = document.getElementById("archive-grid");
    if (!container) return;
    container.replaceChildren();
    const loading = document.createElement('div');
    loading.className = 'archive-empty';
    loading.textContent = 'Chat-Archiv wird synchronisiert…';
    container.appendChild(loading);
    try {
        const res = await fetch(`${state.API_BASE}/v1/chat/sessions`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const sessions = await res.json();
        container.replaceChildren();
        if (!sessions || sessions.length === 0) {
            const empty = document.createElement('div');
            empty.className = 'archive-empty';
            empty.textContent = 'Keine archivierten Chat-Impulse vorhanden.';
            container.appendChild(empty);
            return;
        }
        for (const session of sessions) {
            const card = document.createElement('article');
            card.className = `glass-card archive-card${session.id === state.currentSessionId ? ' active' : ''}`;
            const heading = document.createElement('div');
            heading.className = 'archive-card-heading';
            const title = document.createElement('strong');
            title.textContent = session.title || 'Unbenannter Chat';
            title.title = title.textContent;
            const remove = document.createElement('button');
            remove.type = 'button';
            remove.className = 'archive-delete';
            remove.textContent = 'LÖSCHEN';
            remove.addEventListener('click', async () => {
                if (remove.dataset.armed !== 'true') {
                    remove.dataset.armed = 'true';
                    remove.textContent = 'BESTÄTIGEN';
                    setTimeout(() => {
                        if (remove.isConnected && remove.dataset.armed === 'true') {
                            remove.dataset.armed = 'false';
                            remove.textContent = 'LÖSCHEN';
                        }
                    }, 3500);
                    return;
                }
                remove.disabled = true;
                await deleteSession(session.id);
            });
            heading.append(title, remove);
            const meta = document.createElement('div');
            meta.className = 'archive-card-meta';
            const date = document.createElement('time');
            date.textContent = session.timestamp || 'Unbekannt';
            const id = document.createElement('code');
            id.textContent = session.id || '—';
            meta.append(date, id);
            const load = document.createElement('button');
            load.type = 'button';
            load.className = 'cyber-button archive-load';
            load.textContent = session.id === state.currentSessionId ? 'AKTIVER CHAT' : 'CHAT LADEN';
            load.disabled = session.id === state.currentSessionId;
            load.addEventListener('click', () => void loadSessionAndSwitch(session.id));
            card.append(heading, meta, load);
            container.appendChild(card);
        }
    } catch(e) {
        console.error("Failed to load sessions list", e);
        container.replaceChildren();
        const failure = document.createElement('div');
        failure.className = 'archive-empty archive-error';
        failure.textContent = `Chat-Archiv nicht erreichbar: ${e.message}`;
        container.appendChild(failure);
    }
}

export async function loadSessionAndSwitch(id) {
    await loadSession(id);
    import('./ui.js').then(m => m.switchMode("chat"));
}
window.loadSessionAndSwitch = loadSessionAndSwitch;

export async function loadSession(id) {
    if (!id) return;
    state.currentSessionId = id;
    
    // Restore saved model for this session if stored in localStorage
    const savedModel = localStorage.getItem('model_' + id);
    if (savedModel) {
        state.currentModel = savedModel;
        const elDropdown = document.getElementById("model-dropdown");
        if (elDropdown) {
            elDropdown.value = savedModel;
            // Trigger UI updates for live operator panel based on restored model
            elDropdown.dispatchEvent(new Event('change'));
        }
    }
    
    document.querySelectorAll(".session-item").forEach(el => el.classList.remove("active"));
    const elChatOutput = document.getElementById("chat-output");
    
    try {
        const res = await fetch(`${state.API_BASE}/v1/chat/sessions/load?id=${encodeURIComponent(id)}`);
        const historyData = await res.json();
        
        if (elChatOutput) elChatOutput.innerHTML = "";
        state.messageHistory = historyData || [];
        updateChecklistUI([]);
        fetch(`${state.API_BASE}/v1/chat/checklist`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify([])
        }).catch(e => {});
        
        state.messageHistory.forEach((msg) => {
            if (msg.role === "user" || msg.role === "assistant") {
                addMessageToScreen(msg.role, msg.content, msg.reasoning_content, msg.model_id, msg.timestamp || msg.created_at || null);
            } else if (msg.role === "system") {
                if (msg.content.startsWith("[TOOL OUTPUT") || msg.content.includes("VGT PROTOCOL INITIALIZED")) {
                    addMessageToScreen("system", msg.content);
                }
            } else if (msg.role === "tool") {
                addMessageToScreen("system", `[TOOL OUTPUT (${msg.name})]: ${msg.content}`);
            }
        });
        
        scrollToBottom();
        loadSessionsList();
    } catch(e) {
        console.error("Failed to load session", e);
    }
}
window.loadSession = loadSession;

export function startNewSession() {
    state.currentSessionId = "session_" + Date.now();
    
    if (state.currentModel) {
        localStorage.setItem('model_' + state.currentSessionId, state.currentModel);
    }
    
    const elChatOutput = document.getElementById("chat-output");
    if (elChatOutput) {
        elChatOutput.innerHTML = `
            <div class="system-message font-mono">
                <p>[VGT PROTOCOL INITIALIZED]</p>
                <p data-i18n="chat.sessionReady">${t('chat.sessionReady')}</p>
            </div>
        `;
    }
    state.messageHistory = [];
    saveChatHistory();

    // Reset checklist UI and backend checklist
    updateChecklistUI([]);
    fetch(`${state.API_BASE}/v1/chat/checklist`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify([])
    }).catch(e => console.error("Failed to reset backend checklist", e));
}

export async function deleteSession(id) {
    try {
        const response = await fetch(`${state.API_BASE}/v1/chat/sessions/delete?id=${encodeURIComponent(id)}`, {
            method: 'DELETE'
        });
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        
        if (state.currentSessionId === id) {
            startNewSession();
        } else {
            loadSessionsList();
        }
        window.showAethelToast?.('Chat wurde aus dem lokalen Archiv gelöscht.', 'success');
    } catch(e) {
        console.error("Failed to delete session", e);
        window.showAethelToast?.(`Chat konnte nicht gelöscht werden: ${e.message}`, 'error');
        await loadSessionsList();
    }
}
window.deleteSession = deleteSession;

function triggerPersonalLearning(assistantText) {
    const recentUser = [...state.messageHistory].reverse().find(msg => msg.role === "user");
    const userText = recentUser?.content || "";
    const text = `${userText}\n${assistantText || ""}`.trim();
    if (!text) return;
    runPersonalLearning(text).catch(err => console.debug("Personal learning skipped", err));
}

export async function loadChatHistory() {
    try {
        const res = await fetch(`${state.API_BASE}/v1/chat/sessions`);
        const sessions = await res.json();
        
        if (sessions && sessions.length > 0) {
            await loadSession(sessions[0].id);
        } else {
            startNewSession();
        }
    } catch(e) {
        console.error("Failed to bootstrap chat sessions", e);
        startNewSession();
    }
}

export async function saveChatHistory() {
    if (!state.currentSessionId) {
        state.currentSessionId = "session_" + Date.now();
    }
    // Max 120 Nachrichten in der History (Context Window)
    if (state.messageHistory.length > 120) {
        state.messageHistory = state.messageHistory.slice(-120);
    }
    try {
        await fetch(`${state.API_BASE}/v1/chat/sessions/save`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                id: state.currentSessionId,
                messages: state.messageHistory
            })
        });
        loadSessionsList();
    } catch(e) {
        console.error("Failed to save session chat history", e);
    }
}
