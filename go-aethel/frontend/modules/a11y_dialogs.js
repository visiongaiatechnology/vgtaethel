// STATUS: DIAMANT VGT SUPREME
// Accessible modal confirmation & prompt helpers (replaces blocking window.confirm/prompt).
import { announce } from './a11y.js';

export function showConfirmDialog({ title = 'Bestätigung', message = '', confirmLabel = 'Bestätigen', cancelLabel = 'Abbrechen', danger = false } = {}) {
    return new Promise(resolve => {
        const overlay = document.createElement('div');
        overlay.className = 'modal-overlay aethel-confirm-overlay';
        overlay.setAttribute('role', 'dialog');
        overlay.setAttribute('aria-modal', 'true');

        const card = document.createElement('div');
        card.className = 'glass-card aethel-confirm-card';

        const heading = document.createElement('h3');
        heading.className = 'aethel-confirm-title';
        heading.id = `aethel-confirm-${Date.now()}`;
        heading.textContent = title;
        overlay.setAttribute('aria-labelledby', heading.id);

        const body = document.createElement('p');
        body.className = 'aethel-confirm-body';
        body.textContent = message;

        const actions = document.createElement('div');
        actions.className = 'aethel-confirm-actions';

        const cancelBtn = document.createElement('button');
        cancelBtn.type = 'button';
        cancelBtn.className = 'cyber-button ds-btn-ghost';
        cancelBtn.textContent = cancelLabel;
        cancelBtn.setAttribute('data-a11y-dismiss', '');

        const okBtn = document.createElement('button');
        okBtn.type = 'button';
        okBtn.className = danger ? 'cyber-button ds-btn-danger' : 'cyber-button';
        okBtn.textContent = confirmLabel;
        okBtn.setAttribute('data-a11y-initial-focus', '');

        const close = result => {
            overlay.remove();
            resolve(result);
        };
        cancelBtn.addEventListener('click', () => close(false));
        okBtn.addEventListener('click', () => close(true));
        overlay.addEventListener('click', e => { if (e.target === overlay) close(false); });
        overlay.addEventListener('keydown', e => { if (e.key === 'Escape') close(false); });

        actions.append(cancelBtn, okBtn);
        card.append(heading, body, actions);
        overlay.append(card);
        document.body.append(overlay);
        announce(title + (message ? ': ' + message : ''));
        setTimeout(() => { try { okBtn.focus(); } catch (_) {} }, 10);
    });
}
