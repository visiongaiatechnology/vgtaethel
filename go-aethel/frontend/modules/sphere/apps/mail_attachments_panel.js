// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/mail_attachments_panel.js
// Purpose: Reading-pane section that lists a mail's attachments and imports one into Sphere.
//
// Security properties:
//   - the browser never receives attachment bytes; the server fetches the selected attachment
//     and stores it with the content-addressed attachment engine,
//   - every sender-controlled value (file name, type) is inserted with textContent,
//   - an attachment over 16 MB is shown as ZU GROSS and has no import button.

import { state } from '../../state.js';
import { humanBytes, readErrorMessage, sectionHeading } from './mail_support.js';

const MESSAGE_ATTACHMENTS_PATH = '/v1/mail/attachments';
const SPHERE_SEARCH_PATH = '/v1/sphere/search';
const DEFAULT_FOLDER = 'INBOX';

/**
 * Build the attachment nodes for one message's reading pane.
 * @param {object} message StoredMessage from /v1/mail/message
 * @returns {Promise<HTMLElement[]>} nodes to append to the detail pane
 */
export async function buildMailAttachmentNodes(message) {
    const folder = message.folder || DEFAULT_FOLDER;
    const uid = Number(message.uid);
    if (!Number.isFinite(uid) || uid <= 0) return [];

    let payload;
    try {
        const response = await fetch(`${state.API_BASE}${MESSAGE_ATTACHMENTS_PATH}?folder=${encodeURIComponent(folder)}&uid=${encodeURIComponent(uid)}`);
        if (!response.ok) throw new Error(await readErrorMessage(response));
        payload = await response.json();
    } catch (error) {
        const failure = document.createElement('div');
        failure.style.cssText = 'font-size:10px; color:var(--vgt-red);';
        failure.textContent = `ANHÄNGE NICHT LADBAR: ${error.message}`;
        return [failure];
    }

    const attachments = Array.isArray(payload.attachments) ? payload.attachments : [];
    if (attachments.length === 0) return [];

    const targetRow = document.createElement('div');
    targetRow.style.cssText = 'display:flex; gap:6px; align-items:center; flex-wrap:wrap;';

    const targetInput = document.createElement('input');
    targetInput.type = 'search';
    targetInput.placeholder = 'Zielobjekt suchen (min. 2 Zeichen)';
    targetInput.setAttribute('aria-label', 'Zielobjekt für Anhang-Import');
    targetInput.style.cssText = 'flex:1; min-width:140px; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:3px 6px;';

    const targetButton = document.createElement('button');
    targetButton.type = 'button';
    targetButton.className = 'cyber-button';
    targetButton.style.cssText = 'font-size:9px; padding:2px 8px; width:auto; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer;';
    targetButton.textContent = 'ZIEL SUCHEN';

    const targetSelect = document.createElement('select');
    targetSelect.setAttribute('aria-label', 'Sphere-Zielobjekt');
    targetSelect.style.cssText = 'width:100%; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:2px 4px;';

    const importStatus = document.createElement('span');
    importStatus.setAttribute('role', 'status');
    importStatus.setAttribute('aria-live', 'polite');
    importStatus.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';

    targetRow.append(targetInput, targetButton, targetSelect);

    const list = document.createElement('div');
    list.style.cssText = 'display:flex; flex-direction:column; gap:3px;';
    for (const attachment of attachments) {
        const row = document.createElement('div');
        row.style.cssText = 'display:flex; gap:8px; align-items:baseline; font-size:10px; color:rgba(255,255,255,0.85); border-left:2px solid rgba(0,240,255,0.45); padding-left:6px;';

        const name = document.createElement('strong');
        name.textContent = attachment.file_name || `Anhang ${attachment.index}`;

        const meta = document.createElement('span');
        meta.style.cssText = 'color:var(--vgt-text-dim); flex:1;';
        meta.textContent = `${humanBytes(attachment.size_bytes)} · ${attachment.content_type || 'unbekannter Typ'}`;

        if (attachment.too_large) {
            const tooLarge = document.createElement('span');
            tooLarge.style.cssText = 'font-size:9px; color:var(--vgt-orange);';
            tooLarge.textContent = 'ZU GROSS (max. 16 MB)';
            row.append(name, meta, tooLarge);
            list.appendChild(row);
            continue;
        }

        const importButton = document.createElement('button');
        importButton.type = 'button';
        importButton.className = 'cyber-button';
        importButton.style.cssText = 'font-size:8px; padding:1px 6px; width:auto; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer;';
        importButton.textContent = 'IN SPHERE IMPORTIEREN';
        importButton.addEventListener('click', async () => {
            const target = targetSelect.value;
            if (!target) {
                importStatus.style.color = 'var(--vgt-orange)';
                importStatus.textContent = 'KEIN ZIEL GEWÄHLT';
                return;
            }
            importButton.disabled = true;
            importStatus.style.color = 'var(--vgt-cyan)';
            importStatus.textContent = 'IMPORTIERE …';
            try {
                const importResponse = await fetch(`${state.API_BASE}${MESSAGE_ATTACHMENTS_PATH}`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ folder, uid, index: attachment.index, object_id: target })
                });
                if (!importResponse.ok) throw new Error(await readErrorMessage(importResponse));
                const imported = await importResponse.json();
                const stored = imported && imported.attachment ? imported.attachment : null;
                importStatus.style.color = 'var(--vgt-green)';
                importStatus.textContent = `IMPORTIERT: ${stored && stored.file_name ? stored.file_name : (attachment.file_name || 'Anhang')} → ${target}`;
            } catch (error) {
                importStatus.style.color = 'var(--vgt-red)';
                importStatus.textContent = `IMPORT FEHLGESCHLAGEN: ${error.message}`;
            } finally {
                importButton.disabled = false;
            }
        });
        row.append(name, meta, importButton);
        list.appendChild(row);
    }

    const searchTargets = async () => {
        const query = targetInput.value.trim();
        if (query.length < 2) {
            importStatus.style.color = 'var(--vgt-orange)';
            importStatus.textContent = 'SUCHBEGRIFF ZU KURZ';
            return;
        }
        targetSelect.replaceChildren();
        importStatus.style.color = 'var(--vgt-cyan)';
        importStatus.textContent = 'SUCHE ZIEL …';
        try {
            const searchResponse = await fetch(`${state.API_BASE}${SPHERE_SEARCH_PATH}?q=${encodeURIComponent(query)}`);
            if (!searchResponse.ok) throw new Error(await readErrorMessage(searchResponse));
            const searchPayload = await searchResponse.json();
            const results = Array.isArray(searchPayload.results) ? searchPayload.results.filter(entry => entry && entry.id) : [];
            if (results.length === 0) {
                importStatus.style.color = 'var(--vgt-orange)';
                importStatus.textContent = 'KEINE ZIELOBJEKTE GEFUNDEN';
                return;
            }
            for (const result of results) {
                const option = document.createElement('option');
                option.value = result.id;
                option.textContent = `${result.title || '(ohne Titel)'} · ${result.type || '?'} · ${result.id}`;
                targetSelect.appendChild(option);
            }
            importStatus.style.color = 'var(--vgt-cyan)';
            importStatus.textContent = `${results.length} ZIEL-KANDIDATEN`;
        } catch (error) {
            importStatus.style.color = 'var(--vgt-red)';
            importStatus.textContent = `ZIEL-SUCHE FEHLGESCHLAGEN: ${error.message}`;
        }
    };
    targetButton.addEventListener('click', () => void searchTargets());
    targetInput.addEventListener('keydown', (event) => {
        if (event.key === 'Enter') {
            event.preventDefault();
            void searchTargets();
        }
    });

    return [sectionHeading('ANHÄNGE DER MAIL', 'var(--vgt-cyan)'), targetRow, importStatus, list];
}
