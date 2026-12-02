// Split from frontend/modules/vgt_code.js (mechanical move; behaviour unchanged).
// Shared coder state, DOM lookup, response decoding and formatting helpers.

export const TERMINAL = new Set(['COMPLETED', 'FAILED', 'CANCELLED']);
export const codeState = {
    initialized: false,
    project: null,
    activePath: '',
    originalContent: '',
    activeSessionID: '',
    currentSession: null,
    pollGeneration: 0,
    pollRunning: false,
    conversationSequence: 0,
    completedReportedSession: '',
    scope: 'AGENT',
    diffMode: 'unified',
    activeDiffPath: '',
    activeDiff: null,
    displayedSessionID: '',
};

export function element(id) { return document.getElementById(id); }

export async function decodeResponse(response, label) {
    const type = response.headers.get('content-type') || '';
    const payload = type.includes('application/json') ? await response.json() : { message: (await response.text()).slice(0, 300) };
    if (!response.ok) throw new Error(payload.message || `${label} failed (${response.status})`);
    return payload;
}

export function textBlock(className, text) { const node = document.createElement('p'); node.className = className; node.textContent = text; return node; }
export function formatDuration(ms) { const seconds = Math.max(0, Math.floor(ms / 1000)); return `${String(Math.floor(seconds / 60)).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}`; }
export function showToast(message, type) { if (typeof window.showAethelToast === 'function') window.showAethelToast(message, type); else console[type === 'error' ? 'error' : 'info'](message); }
