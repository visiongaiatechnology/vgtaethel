// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/attachment_section.js
// Purpose: Reusable binary-attachment panel for Sphere objects (SPH-035).
//
// The Writer panel used to be the only attachment UI, and it was Writer-specific. This module
// is the generalized form: it works for any object id, lists/uploads/downloads/deletes through
// /v1/sphere/attachments and optionally offers the orphan-blob prune. The Writer, Research and
// any future app mount the same implementation instead of maintaining copies.
//
// The bytes are stored by the Go engine content-addressed; the panel only sends a multipart
// form and reads metadata. Downloads always go through the server's octet-stream route — the
// panel never renders attachment content itself, so an uploaded .html/.svg cannot execute.

import { state } from '../state.js';

const ATTACHMENTS_PATH = '/v1/sphere/attachments';
const MAX_BYTES = 16 * 1024 * 1024;
const MIB = 1024 * 1024;

function humanBytes(bytes) {
    const size = Number(bytes);
    if (!Number.isFinite(size) || size <= 0) return '0 B';
    if (size < 1024) return `${size} B`;
    const units = ['KB', 'MB', 'GB'];
    let value = size / 1024;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit += 1;
    }
    return `${value.toFixed(1)} ${units[unit]}`;
}

function arrayBufferToBase64(buffer) {
    const bytes = new Uint8Array(buffer);
    let binary = '';
    const chunkSize = 0x8000;
    for (let i = 0; i < bytes.length; i += chunkSize) {
        binary += String.fromCharCode(...bytes.subarray(i, i + chunkSize));
    }
    return btoa(binary);
}

async function readErrorMessage(response) {
    try {
        const body = await response.json();
        if (body && (body.error || body.message)) return body.error || body.message;
    } catch {
        // A non-JSON error body leaves the status line, which is still true.
    }
    return `HTTP ${response.status}`;
}

/**
 * Mount an attachment panel for one Sphere object.
 *
 * @param {HTMLElement} host
 * @param {() => ({id?: string}|null)} getObject object the panel is bound to
 * @param {{title?: string, emptyStatus?: string, prune?: boolean}} [options]
 * @returns {{refresh: () => Promise<void>}}
 */
export function mountAttachmentSection(host, getObject, options = {}) {
    if (!host) return { refresh: async () => {} };

    const titleText = options.title || 'ANHÄNGE // DATEIEN';
    const emptyStatus = options.emptyStatus || 'Kein Objekt geöffnet.';
    const allowPrune = options.prune === true;
    const showStats = options.stats === true;

    const section = document.createElement('section');
    section.className = 'sphere-attachments-section';
    section.setAttribute('aria-label', 'Anhänge');
    section.style.cssText = 'display:flex; flex-direction:column; gap:6px; padding:8px 10px; background:rgba(0,0,0,0.28); border:1px solid rgba(255,255,255,0.08); border-radius:8px; max-height:180px; overflow-y:auto;';

    const head = document.createElement('div');
    head.style.cssText = 'display:flex; justify-content:space-between; align-items:center; gap:8px;';

    const title = document.createElement('strong');
    title.style.cssText = 'font-size:10px; color:var(--vgt-cyan); letter-spacing:0.05em;';
    title.textContent = titleText;

    const status = document.createElement('span');
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    status.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';

    head.append(title, status);

    const list = document.createElement('div');
    list.style.cssText = 'display:flex; flex-direction:column; gap:4px;';

    // Measured store size, not an estimate; only hosts that ask for it render the line.
    const statsLine = document.createElement('div');
    statsLine.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';
    statsLine.setAttribute('role', 'status');
    statsLine.setAttribute('aria-live', 'polite');
    statsLine.textContent = showStats ? 'SPEICHER: wird gemessen …' : '';
    if (showStats) section.appendChild(statsLine);

    // The quota is the enforced store limit. It is read from and written to the settings
    // surface instead of being a constant in this module; hosts that only display attachments
    // (no stats) do not render the editor.
    const quotaBox = document.createElement('div');
    quotaBox.style.cssText = 'display:flex; gap:6px; align-items:center; flex-wrap:wrap; font-size:9px; color:var(--vgt-text-dim);';

    const quotaInput = document.createElement('input');
    quotaInput.type = 'number';
    quotaInput.min = '1';
    quotaInput.step = '1';
    quotaInput.disabled = true;
    quotaInput.setAttribute('aria-label', 'Speicherkontingent in MiB');
    quotaInput.style.cssText = 'width:80px; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:9px; padding:2px 4px;';

    const quotaSaveButton = document.createElement('button');
    quotaSaveButton.type = 'button';
    quotaSaveButton.className = 'cyber-button';
    quotaSaveButton.disabled = true;
    quotaSaveButton.style.cssText = 'font-size:8px; padding:1px 6px; width:auto; background:rgba(255,176,0,0.08); border:1px solid var(--vgt-orange, #ffb000); color:var(--vgt-orange, #ffb000); cursor:pointer;';
    quotaSaveButton.textContent = 'KONTINGENT SPEICHERN';

    const quotaHint = document.createElement('span');
    quotaHint.textContent = 'MiB';

    quotaBox.append(quotaInput, quotaSaveButton, quotaHint);

    const form = document.createElement('div');
    form.style.cssText = 'display:flex; gap:6px; align-items:center; flex-wrap:wrap;';

    const fileInput = document.createElement('input');
    fileInput.type = 'file';
    fileInput.style.display = 'none';

    const uploadButton = document.createElement('button');
    uploadButton.type = 'button';
    uploadButton.className = 'cyber-button';
    uploadButton.style.cssText = 'font-size:9px; padding:2px 8px; width:auto; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer;';
    uploadButton.textContent = 'DATEI ANHÄNGEN';
    uploadButton.disabled = true;

    const hint = document.createElement('span');
    hint.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';
    hint.textContent = 'max. 16 MB';

    form.append(fileInput, uploadButton, hint);
    section.append(head, list, form);
    // The quota editor sits below the upload row: it is maintenance, not a per-file action.
    if (showStats) section.appendChild(quotaBox);
    host.replaceChildren(section);

    const setStatus = (text, color) => {
        status.textContent = text;
        status.style.color = color || 'var(--vgt-text-dim)';
    };

    let uploading = false;

    const renderAttachments = (attachmentList) => {
        list.replaceChildren();
        if (attachmentList.length === 0) {
            setStatus('Keine Anhänge erfasst.');
            return;
        }
        setStatus(`${attachmentList.length} Anhang${attachmentList.length === 1 ? '' : 'e'}`);
        for (const attachment of attachmentList) {
            const row = document.createElement('article');
            row.style.cssText = 'display:flex; gap:8px; align-items:baseline; font-size:10px; color:rgba(255,255,255,0.82); border-left:2px solid rgba(0,240,255,0.45); padding-left:6px;';

            const name = document.createElement('strong');
            name.style.color = '#fff';
            name.textContent = attachment.file_name || attachment.id;

            const meta = document.createElement('span');
            meta.style.cssText = 'color:var(--vgt-text-dim); flex:1;';
            meta.textContent = `${humanBytes(attachment.size_bytes)} · ${attachment.content_type || 'unbekannter Typ'}`;

            const link = document.createElement('a');
            link.href = `${state.API_BASE}${ATTACHMENTS_PATH}?id=${encodeURIComponent(attachment.id)}&download=1`;
            link.textContent = '↓ LADEN';
            link.style.cssText = 'color:var(--vgt-cyan); text-decoration:none; font-size:9px;';
            link.setAttribute('download', attachment.file_name || 'anhang.bin');

            // Deleting is a two-step action: the engine tombstones the metadata, so a stray
            // click must not remove an attachment the operator still needs.
            const removeButton = document.createElement('button');
            removeButton.type = 'button';
            removeButton.className = 'cyber-button';
            removeButton.style.cssText = 'font-size:8px; padding:1px 6px; width:auto; background:rgba(255,0,79,0.08); border:1px solid rgba(255,0,79,0.5); color:var(--vgt-red); cursor:pointer;';
            removeButton.textContent = 'LÖSCHEN';
            let armed = false;
            removeButton.addEventListener('click', async () => {
                if (!armed) {
                    armed = true;
                    removeButton.textContent = 'WIRKLICH?';
                    return;
                }
                removeButton.disabled = true;
                try {
                    const response = await fetch(`${state.API_BASE}${ATTACHMENTS_PATH}?id=${encodeURIComponent(attachment.id)}`, { method: 'DELETE' });
                    if (!response.ok) throw new Error(await readErrorMessage(response));
                    setStatus('ANHANG GELÖSCHT', 'var(--vgt-green)');
                    await refresh();
                } catch (error) {
                    setStatus(`LÖSCHEN FEHLGESCHLAGEN: ${error.message}`, 'var(--vgt-red)');
                    removeButton.disabled = false;
                    armed = false;
                    removeButton.textContent = 'LÖSCHEN';
                }
            });

            row.append(name, meta, link, removeButton);
            list.appendChild(row);
        }
    };

    const refreshStats = async () => {
        if (!showStats) return;
        try {
            const response = await fetch(`${state.API_BASE}${ATTACHMENTS_PATH}?stats=1`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            const stats = payload.stats || {};
            const live = Number(stats.live_objects) || 0;
            const bytes = Number(stats.live_bytes) || 0;
            const quota = Number(stats.quota_bytes) || 0;
            const blobBytes = Number(stats.blob_bytes) || 0;
            const orphans = Number(stats.orphan_files) || 0;
            const overQuota = quota > 0 && blobBytes > quota;
            const quotaText = quota > 0 ? ` / ${humanBytes(quota)}` : '';
            statsLine.style.color = overQuota ? 'var(--vgt-red)' : 'var(--vgt-text-dim)';
            statsLine.textContent = `SPEICHER: ${live} OBJEKTE · ${humanBytes(bytes)}${quotaText}${orphans > 0 ? ` · ${orphans} VERWAIST` : ''}${overQuota ? ' · KONTINGENT ÜBERSCHRITTEN' : ''}`;
        } catch (error) {
            statsLine.style.color = 'var(--vgt-orange)';
            statsLine.textContent = `SPEICHER NICHT LESBAR: ${error.message}`;
        }
    };

    // The editor is bound to the server's own bounds; the client never hardcodes a range that
    // could drift from attachments.ValidateQuotaBytes.
    const refreshQuota = async () => {
        if (!showStats) return;
        try {
            const response = await fetch(`${state.API_BASE}${ATTACHMENTS_PATH}?quota=1`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            const quota = payload.quota || {};
            const quotaBytes = Number(quota.quota_bytes) || 0;
            const minimum = Number(quota.min_quota_bytes) || MIB;
            const maximum = Number(quota.max_quota_bytes) || 0;
            quotaInput.min = String(Math.max(1, Math.round(minimum / MIB)));
            quotaInput.max = String(Math.max(1, Math.round(maximum / MIB)));
            if (document.activeElement !== quotaInput) {
                quotaInput.value = String(Math.round(quotaBytes / MIB));
            }
            quotaHint.style.color = 'var(--vgt-text-dim)';
            quotaHint.textContent = `MiB · ${quotaInput.min}–${quotaInput.max}`;
            quotaInput.disabled = false;
            quotaSaveButton.disabled = false;
        } catch (error) {
            quotaHint.style.color = 'var(--vgt-orange)';
            quotaHint.textContent = `KONTINGENT NICHT LESBAR: ${error.message}`;
            quotaInput.disabled = true;
            quotaSaveButton.disabled = true;
        }
    };

    const saveQuota = async () => {
        const megabytes = Number(quotaInput.value);
        const minimum = Number(quotaInput.min) || 1;
        const maximum = Number(quotaInput.max) || 0;
        if (!Number.isInteger(megabytes) || megabytes < minimum || (maximum > 0 && megabytes > maximum)) {
            setStatus(`KONTINGENT UNGÜLTIG: ganze MiB zwischen ${minimum} und ${maximum} angeben.`, 'var(--vgt-red)');
            return;
        }
        quotaSaveButton.disabled = true;
        setStatus('SPEICHERE KONTINGENT …', 'var(--vgt-cyan)');
        try {
            const response = await fetch(`${state.API_BASE}${ATTACHMENTS_PATH}?quota=1`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ quota_bytes: megabytes * MIB })
            });
            if (!response.ok) throw new Error(await readErrorMessage(response));
            setStatus('KONTINGENT GESPEICHERT', 'var(--vgt-green)');
            await refresh();
        } catch (error) {
            setStatus(`KONTINGENT NICHT GESPEICHERT: ${error.message}`, 'var(--vgt-red)');
            quotaSaveButton.disabled = false;
        }
    };

    const refresh = async () => {
        const active = typeof getObject === 'function' ? getObject() : null;
        if (!active || !active.id) {
            list.replaceChildren();
            uploadButton.disabled = true;
            setStatus(emptyStatus);
            await refreshStats();
            await refreshQuota();
            return;
        }
        uploadButton.disabled = uploading;
        try {
            const response = await fetch(`${state.API_BASE}${ATTACHMENTS_PATH}?object=${encodeURIComponent(active.id)}`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            renderAttachments(Array.isArray(payload.attachments) ? payload.attachments : []);
        } catch (error) {
            list.replaceChildren();
            setStatus(`NICHT GELADEN: ${error.message}`, 'var(--vgt-red)');
        }
        await refreshStats();
        await refreshQuota();
    };

    const upload = async (file) => {
        const active = typeof getObject === 'function' ? getObject() : null;
        if (!active || !active.id) {
            setStatus(emptyStatus, 'var(--vgt-red)');
            return;
        }
        if (!file) return;
        if (file.size > MAX_BYTES) {
            setStatus(`DATEI ZU GROSS: ${humanBytes(file.size)} (max. 16 MB)`, 'var(--vgt-red)');
            return;
        }
        if (file.size === 0) {
            setStatus('LEERE DATEI wird nicht angehängt.', 'var(--vgt-red)');
            return;
        }
        uploading = true;
        uploadButton.disabled = true;
        setStatus('LADE HOCH …', 'var(--vgt-cyan)');
        try {
            const rawBuffer = await file.arrayBuffer();
            if (!rawBuffer || rawBuffer.byteLength === 0) {
                setStatus('LEERE DATEI wird nicht angehängt.', 'var(--vgt-red)');
                return;
            }
            const safeMime = file.type || 'application/octet-stream';
            const inMemoryFile = new File([rawBuffer], file.name, { type: safeMime });
            const formData = new FormData();
            formData.append('object_id', active.id);
            formData.append('file', inMemoryFile, file.name);
            let response = await fetch(`${state.API_BASE}${ATTACHMENTS_PATH}`, { method: 'POST', body: formData });
            if (!response.ok) {
                const firstErr = await readErrorMessage(response);
                // WebView2 AssetServer COM IStream can yield an empty multipart part on wails.localhost:
                // retry cleanly with bounded JSON base64 payload containing the exact file bytes.
                if (/file is empty|multipart|file part/i.test(firstErr)) {
                    response = await fetch(`${state.API_BASE}${ATTACHMENTS_PATH}`, {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({
                            object_id: active.id,
                            file_name: file.name,
                            content_type: safeMime,
                            data_base64: arrayBufferToBase64(rawBuffer)
                        })
                    });
                    if (!response.ok) throw new Error(await readErrorMessage(response));
                } else {
                    throw new Error(firstErr);
                }
            }
            setStatus('HOCHGELADEN', 'var(--vgt-green)');
            await refresh();
        } catch (error) {
            setStatus(`NICHT HOCHGELADEN: ${error.message}`, 'var(--vgt-red)');
        } finally {
            uploading = false;
            uploadButton.disabled = false;
            fileInput.value = '';
        }
    };

    // Deleted attachments leave their blob on disk until the prune runs. Only hosts that
    // actually offer maintenance (the Writer) pass prune:true.
    if (allowPrune) {
        const pruneButton = document.createElement('button');
        pruneButton.type = 'button';
        pruneButton.className = 'cyber-button';
        pruneButton.style.cssText = 'font-size:9px; padding:2px 8px; width:auto; background:rgba(255,123,0,0.1); border:1px solid var(--vgt-orange); color:var(--vgt-orange); cursor:pointer;';
        pruneButton.textContent = 'BLOBS BEREINIGEN';
        pruneButton.addEventListener('click', async () => {
            pruneButton.disabled = true;
            setStatus('BEREINIGE BLOBS …', 'var(--vgt-cyan)');
            try {
                const response = await fetch(`${state.API_BASE}${ATTACHMENTS_PATH}?prune=1`, { method: 'POST' });
                if (!response.ok) throw new Error(await readErrorMessage(response));
                const payload = await response.json();
                const removed = Number(payload.removed) || 0;
                setStatus(removed > 0 ? `${removed} BLOB${removed === 1 ? '' : 'S'} BEREINIGT` : 'KEINE VERWAISTEN BLOBS', 'var(--vgt-green)');
                await refresh();
            } catch (error) {
                setStatus(`BEREINIGUNG FEHLGESCHLAGEN: ${error.message}`, 'var(--vgt-red)');
            } finally {
                pruneButton.disabled = false;
            }
        });
        form.appendChild(pruneButton);
    }

    uploadButton.addEventListener('click', () => fileInput.click());
    fileInput.addEventListener('change', () => {
        const file = fileInput.files && fileInput.files[0];
        void upload(file);
    });
    quotaSaveButton.addEventListener('click', () => void saveQuota());

    void refresh();
    return { refresh };
}
