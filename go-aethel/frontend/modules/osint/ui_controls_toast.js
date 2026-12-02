// VGT AETHEL - Global Watch UI controls: user-facing surface primitives.
// Extracted verbatim from the pre-split ui_controls.js; the public entry is ./ui_controls.js,
// which re-exports showAethelToast / showAethelModal for app.js and ui.js.

import { wireGwModalCard } from './panel_layout_wiring.js';
import { announce, registerDialog } from '../a11y.js';

export function showAethelToast(message, type = 'info') {
    const existing = document.getElementById('aethel-toast');
    if (existing) existing.remove();

    const toast = document.createElement('div');
    toast.id = 'aethel-toast';
    const urgent = type === 'error';
    // A live region announces its *content changes*; the toast is inserted empty and
    // filled in the same tick as the fade-in so screen readers get one announcement.
    toast.setAttribute('role', urgent ? 'alert' : 'status');
    toast.setAttribute('aria-live', urgent ? 'assertive' : 'polite');
    toast.setAttribute('aria-atomic', 'true');

    let borderColor = 'rgba(0,240,255,0.8)';
    let glowColor = 'rgba(0,240,255,0.2)';
    let title = 'INFO';
    if (type === 'success') {
        borderColor = 'rgba(57,255,20,0.8)';
        glowColor = 'rgba(57,255,20,0.2)';
        title = 'SUCCESS';
    } else if (type === 'error') {
        borderColor = 'rgba(255,0,79,0.8)';
        glowColor = 'rgba(255,0,79,0.2)';
        title = 'ALERT';
    }

    toast.style.cssText = `
        position: fixed;
        bottom: 24px;
        right: 24px;
        z-index: 10000;
        min-width: 250px;
        max-width: 350px;
        padding: 12px 16px;
        background: rgba(8,14,28,0.96);
        border: 1px solid ${borderColor};
        border-radius: 6px;
        box-shadow: 0 0 20px ${glowColor};
        color: #fff;
        font-family: var(--font-mono, monospace);
        font-size: 10px;
        opacity: 0;
        transform: translateY(20px);
        transition: opacity 0.3s ease, transform 0.3s cubic-bezier(0.175, 0.885, 0.32, 1.275);
    `;

    const head = document.createElement('div');
    head.style.cssText = `font-weight:bold; color:${borderColor.replace('0.8', '1')}; margin-bottom:4px; letter-spacing:0.08em;`;
    head.textContent = 'AETHEL • ' + title;
    const body = document.createElement('div');
    body.style.cssText = 'font-size:11px; line-height:1.4; color:#fff;';
    body.textContent = String(message ?? '');

    document.body.appendChild(toast);

    setTimeout(() => {
        toast.replaceChildren(head, body);
        toast.style.opacity = '1';
        toast.style.transform = 'translateY(0)';
    }, 50);

    setTimeout(() => {
        toast.style.opacity = '0';
        toast.style.transform = 'translateY(20px)';
        setTimeout(() => toast.remove(), 300);
    }, 4500);
}

export function showAethelModal({ title, contentHtml, contentNode, onSave }) {
    const existing = document.getElementById('aethel-custom-modal');
    if (existing) existing.remove();

    const overlay = document.createElement('div');
    overlay.id = 'aethel-custom-modal';
    overlay.setAttribute('role', 'dialog');
    overlay.setAttribute('aria-modal', 'true');
    overlay.setAttribute('aria-labelledby', 'aethel-modal-title');
    overlay.style.cssText = 'position:fixed; top:0; left:0; width:100vw; height:100vh; background:rgba(2,4,12,0.85); backdrop-filter:blur(8px); z-index:9999; display:flex; align-items:center; justify-content:center; opacity:0; transition:opacity 0.2s ease;';

    const card = document.createElement('div');
    card.className = 'glass-card';
    card.style.cssText = 'background:rgba(8,14,28,0.97); border:1px solid rgba(0,240,255,0.4); border-radius:10px; box-shadow:0 0 35px rgba(0,240,255,0.25); padding:24px; min-width:340px; max-width:500px; width:90%; transform:scale(0.95); transition:transform 0.2s cubic-bezier(0.175, 0.885, 0.32, 1.15); color:#fff; font-family:var(--font-mono, monospace); position:relative;';

    const closeBtn = document.createElement('button');
    closeBtn.id = 'aethel-modal-close';
    closeBtn.type = 'button';
    closeBtn.textContent = '×';
    closeBtn.setAttribute('aria-label', 'Dialog schließen');
    closeBtn.setAttribute('data-a11y-dismiss', '');
    closeBtn.style.cssText = 'position:absolute; top:12px; right:12px; background:none; border:none; color:rgba(255,255,255,0.6); cursor:pointer; font-size:16px; line-height:1; font-family:var(--font-mono);';

    const brand = document.createElement('div');
    brand.style.cssText = 'font-size:9px; color:#0ff; margin-bottom:6px; letter-spacing:0.1em; font-weight:bold;';
    brand.textContent = 'AETHEL CORE // SYSTEM INTERFACE';

    const titleEl = document.createElement('div');
    titleEl.style.cssText = 'font-size:13px; font-weight:700; color:#fff; margin-bottom:18px; border-bottom:1px solid rgba(0,240,255,0.2); padding-bottom:8px;';
    titleEl.id = 'aethel-modal-title';
    titleEl.setAttribute('tabindex', '-1');
    titleEl.textContent = String(title ?? '');

    const body = document.createElement('div');
    body.id = 'aethel-modal-body';
    body.style.cssText = 'font-size:11px; margin-bottom:20px; line-height:1.45;';
    if (contentNode) {
        body.appendChild(contentNode);
    } else if (contentHtml) {
        body.innerHTML = contentHtml;
    }

    const errEl = document.createElement('div');
    errEl.id = 'aethel-modal-error';
    errEl.setAttribute('role', 'alert');
    errEl.setAttribute('aria-live', 'assertive');
    errEl.style.cssText = 'color:#ff004f; font-size:10px; margin-bottom:12px; display:none; min-height:15px;';

    const actions = document.createElement('div');
    actions.style.cssText = 'display:flex; justify-content:flex-end; gap:10px;';
    const cancelBtn = document.createElement('button');
    cancelBtn.id = 'aethel-modal-cancel';
    cancelBtn.type = 'button';
    cancelBtn.className = 'cyber-button';
    cancelBtn.setAttribute('data-a11y-dismiss', '');
    cancelBtn.style.cssText = 'font-size:10px; padding:6px 12px; background:rgba(255,255,255,0.05); border-color:rgba(255,255,255,0.2); color:#fff; width:auto;';
    cancelBtn.textContent = 'CANCEL';
    const submitBtn = document.createElement('button');
    submitBtn.id = 'aethel-modal-submit';
    submitBtn.type = 'button';
    submitBtn.className = 'cyber-button';
    submitBtn.style.cssText = 'font-size:10px; padding:6px 12px; width:auto; border-color:#0ff; color:#0ff;';
    submitBtn.textContent = 'CONFIRM';
    actions.append(cancelBtn, submitBtn);

    card.append(closeBtn, brand, titleEl, body, errEl, actions);
    overlay.appendChild(card);
    document.body.appendChild(overlay);
    // Every modal is operator-readable: bounded card, scrollable body, drag resizable corner.
    wireGwModalCard(card);

    setTimeout(() => {
        overlay.style.opacity = '1';
        card.style.transform = 'scale(1)';
    }, 10);

    const close = () => {
        overlay.style.opacity = '0';
        card.style.transform = 'scale(0.95)';
        setTimeout(() => overlay.remove(), 200);
    };

    closeBtn.onclick = close;
    cancelBtn.onclick = close;

    // Focus trap, initial focus (title), Escape dismissal and focus return.
    registerDialog(overlay, { modal: true, initialFocus: titleEl, onDismiss: close });

    overlay.onclick = (e) => {
        if (e.target === overlay) close();
    };

    submitBtn.onclick = async () => {
        errEl.style.display = 'none';
        try {
            submitBtn.disabled = true;
            submitBtn.textContent = 'PROCESSING...';
            if (typeof onSave === 'function') {
                await onSave(close);
            } else {
                close();
            }
        } catch (err) {
            errEl.textContent = (err && err.message) ? err.message : 'An error occurred';
            errEl.style.display = 'block';
            submitBtn.disabled = false;
            submitBtn.textContent = 'CONFIRM';
            announce((err && err.message) ? err.message : 'Aktion fehlgeschlagen', true);
        }
    };
}

window.showAethelModal = showAethelModal;
window.showAethelToast = showAethelToast;
