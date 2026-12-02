// Split from frontend/modules/vgt_code.js (mechanical move; behaviour unchanged).
// Security mode toggle rendered in the VGT Code header.
import { state } from './state.js';
import { element, showToast } from './vgt_code_core.js';

export async function refreshSecurityMode() {
    try {
        const res = await fetch(`${state.API_BASE}/v1/security/mode`);
        if (!res.ok) return;
        const data = await res.json();
        renderSecurityMode(data.mode);
    } catch (e) {
        console.warn('Security mode query failed', e);
    }
}

export function renderSecurityMode(mode) {
    const btn = element('vgt-code-mode-toggle');
    if (!btn) return;
    const isFull = mode === 'full_access';
    btn.textContent = isFull ? 'VOLLZUGRIFF' : 'INTERAKTIV';
    btn.dataset.mode = mode;
    btn.classList.toggle('full-access', isFull);
    btn.classList.toggle('interactive', !isFull);
    btn.title = isFull
        ? 'Vollzugriff aktiv: Aethel führt zulässige Aktionen autonom ohne Pop-Up aus. Klicken für Interaktiven Modus.'
        : 'Interaktiver Modus aktiv: Aethel fragt per Pop-Up nach Operator-Zustimmung. Klicken für Vollzugriff.';
}

export async function toggleSecurityMode() {
    const btn = element('vgt-code-mode-toggle');
    const current = btn?.dataset.mode || 'full_access';
    const target = current === 'full_access' ? 'interactive' : 'full_access';
    try {
        const res = await fetch(`${state.API_BASE}/v1/security/mode`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ mode: target })
        });
        if (!res.ok) throw new Error(`Status ${res.status}`);
        const data = await res.json();
        renderSecurityMode(data.mode);
        showToast(target === 'full_access' ? 'Sicherheitsmodus: VOLLZUGRIFF aktiviert.' : 'Sicherheitsmodus: INTERAKTIV aktiviert.', 'success');
    } catch (e) {
        console.error('Failed to toggle security mode', e);
        showToast('Umschaltung des Sicherheitsmodus fehlgeschlagen', 'error');
    }
}
