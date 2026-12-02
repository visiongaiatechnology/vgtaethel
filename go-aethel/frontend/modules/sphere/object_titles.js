// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/object_titles.js
// Purpose: Resolve Sphere object titles and rename an evidence document.
//
// Relation panels store counterpart and evidence ids, not titles. The metadata-only lookup
// /v1/sphere/objects?ids= is the bounded way to turn those ids into titles without pulling
// object Data into the browser; unknown ids simply keep their id on screen.
//
// Editing an evidence title uses the existing document update path
// (GET /v1/sphere/documents?id= then PUT /v1/sphere/documents). That route is the one that
// updates the stored SphereObject title and the DocumentObject title together; a generic
// object-title PATCH does not exist, and this module does not invent a second writer.
//
// Every value from the server is inserted with textContent.

import { state } from '../state.js';

const OBJECT_LOOKUP_PATH = '/v1/sphere/objects?ids=';
const DOCUMENTS_PATH = '/v1/sphere/documents';
const MAX_LOOKUP_IDS = 20;
// The object store validates the title in bytes (len(title) > 300 is refused).
const MAX_TITLE_BYTES = 300;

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
 * Resolve ids to `{title, type}`. One lookup covers at most 20 ids; extra ids are returned
 * unresolved rather than requested in an unbounded URL. A failed request yields an empty map,
 * so the caller falls back to the raw ids instead of hiding the graph.
 *
 * @param {string[]} ids
 * @returns {Promise<Map<string, {title: string, type: string}>>}
 */
export async function resolveObjectTitles(ids) {
    const unique = [...new Set(
        (Array.isArray(ids) ? ids : [])
            .map((value) => String(value || '').trim())
            .filter(Boolean)
    )].slice(0, MAX_LOOKUP_IDS);
    const titles = new Map();
    if (unique.length === 0) return titles;
    try {
        const response = await fetch(`${state.API_BASE}${OBJECT_LOOKUP_PATH}${encodeURIComponent(unique.join(','))}`);
        if (!response.ok) return titles;
        const payload = await response.json();
        for (const object of Array.isArray(payload.objects) ? payload.objects : []) {
            if (object && object.id) {
                titles.set(object.id, { title: object.title || '', type: object.type || '' });
            }
        }
    } catch {
        // Keep the ids; a failed lookup must not hide the relation list.
    }
    return titles;
}

function titleByteLength(value) {
    if (typeof TextEncoder === 'function') return new TextEncoder().encode(value).length;
    return value.length;
}

/**
 * Rename a document through the existing document update route.
 *
 * @param {string} id
 * @param {string} title
 * @returns {Promise<{id: string, title: string}>}
 */
export async function renameDocumentTitle(id, title) {
    const objectID = String(id || '').trim();
    if (!objectID) throw new Error('Objekt-ID fehlt.');
    const nextTitle = String(title || '').trim();
    if (!nextTitle) throw new Error('Titel darf nicht leer sein.');
    if (titleByteLength(nextTitle) > MAX_TITLE_BYTES) {
        throw new Error(`Titel ist zu lang (max. ${MAX_TITLE_BYTES} Byte).`);
    }
    const loadResponse = await fetch(`${state.API_BASE}${DOCUMENTS_PATH}?id=${encodeURIComponent(objectID)}`);
    if (!loadResponse.ok) throw new Error(await readErrorMessage(loadResponse));
    const documentObject = await loadResponse.json();
    if (!documentObject || typeof documentObject !== 'object') {
        throw new Error('Dokument ist nicht lesbar.');
    }
    documentObject.title = nextTitle;
    const saveResponse = await fetch(`${state.API_BASE}${DOCUMENTS_PATH}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(documentObject)
    });
    if (!saveResponse.ok) throw new Error(await readErrorMessage(saveResponse));
    return { id: objectID, title: nextTitle };
}

/**
 * Build an inline title editor for one evidence object.
 *
 * Returns null for anything that is not a document: only document evidence has an existing
 * update route that keeps the stored title consistent, so other types stay read-only instead
 * of being half-written. The caller is expected to re-render after `onSaved`.
 *
 * @param {{id: string, title?: string, type?: string, onSaved?: (title: string) => void, onError?: (message: string) => void}} options
 * @returns {HTMLElement|null}
 */
export function createTitleEditor(options) {
    const objectID = String(options && options.id ? options.id : '').trim();
    const objectType = String(options && options.type ? options.type : '').trim();
    if (!objectID || objectType !== 'document') return null;
    const currentTitle = String(options && options.title ? options.title : '').trim();

    const wrapper = document.createElement('span');
    wrapper.style.cssText = 'display:inline-flex; gap:4px; align-items:center;';

    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'cyber-button';
    button.style.cssText = 'font-size:8px; padding:1px 6px; width:auto; background:rgba(255,176,0,0.08); border:1px solid var(--vgt-orange, #ffb000); color:var(--vgt-orange, #ffb000); cursor:pointer;';
    button.textContent = 'TITEL ÄNDERN';
    wrapper.appendChild(button);

    button.addEventListener('click', () => {
        const form = document.createElement('span');
        form.style.cssText = 'display:inline-flex; gap:4px; align-items:center;';

        const input = document.createElement('input');
        input.type = 'text';
        input.value = currentTitle;
        input.maxLength = MAX_TITLE_BYTES;
        input.setAttribute('aria-label', 'Titel des Belegs');
        input.style.cssText = 'width:160px; background:rgba(0,0,0,0.55); color:#fff; border:1px solid rgba(255,255,255,0.2); border-radius:4px; font-size:9px; padding:2px 5px;';

        const saveButton = document.createElement('button');
        saveButton.type = 'button';
        saveButton.className = 'cyber-button';
        saveButton.style.cssText = 'font-size:8px; padding:1px 6px; width:auto; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer;';
        saveButton.textContent = 'SPEICHERN';

        const cancelButton = document.createElement('button');
        cancelButton.type = 'button';
        cancelButton.className = 'cyber-button';
        cancelButton.style.cssText = 'font-size:8px; padding:1px 6px; width:auto; background:none; border:1px solid rgba(255,255,255,0.2); color:var(--vgt-text-dim); cursor:pointer;';
        cancelButton.textContent = 'ABBRECHEN';

        const setBusy = (busy) => {
            saveButton.disabled = busy;
            cancelButton.disabled = busy;
            input.disabled = busy;
        };

        saveButton.addEventListener('click', async () => {
            setBusy(true);
            try {
                const saved = await renameDocumentTitle(objectID, input.value);
                if (typeof options.onSaved === 'function') {
                    options.onSaved(saved.title);
                } else {
                    wrapper.replaceChildren(button);
                }
            } catch (error) {
                setBusy(false);
                if (typeof options.onError === 'function') {
                    options.onError(error.message);
                }
            }
        });
        cancelButton.addEventListener('click', () => wrapper.replaceChildren(button));

        form.append(input, saveButton, cancelButton);
        wrapper.replaceChildren(form);
        input.focus();
    });

    return wrapper;
}
