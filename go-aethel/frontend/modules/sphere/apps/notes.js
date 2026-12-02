// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/notes.js
// Purpose: Scratch Notes backed by the Sphere object store (not localStorage)
//
// The note used to live only in localStorage['aethel_sphere_notes']: a browser-profile
// reset deleted it, and /v1/sphere/search could not find it because it was not an object.
// It is now read from and written to /v1/sphere/notes, the same store the rest of Sphere
// uses, and the save status on screen is the outcome of a real request — never a guess.

import { contextBus } from '../context_bus.js';
import { state } from '../../state.js';
import { createRelationsSection } from '../relations_section.js';
import { mountAttachmentSection } from '../attachment_section.js';

const NOTES_PATH = '/v1/sphere/notes';
const SAVE_DEBOUNCE_MS = 600;

function formatSavedAt(value) {
    if (!value) return 'gerade eben';
    const parsed = new Date(value);
    if (Number.isNaN(parsed.getTime())) return 'gerade eben';
    return parsed.toLocaleTimeString('de-DE', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

async function readErrorMessage(response) {
    try {
        const body = await response.json();
        if (body && body.message) return body.message;
        if (body && body.error) return body.error;
    } catch {
        // A non-JSON error body leaves the status line, which is still true.
    }
    return `HTTP ${response.status}`;
}

export function renderNotesApp(body) {
    if (!body) return;
    body.replaceChildren();

    const container = document.createElement('div');
    container.className = 'font-mono';
    container.style.cssText = 'display:flex; flex-direction:column; gap:8px; height:100%; color:#fff;';

    const header = document.createElement('div');
    header.style.cssText = 'display:flex; justify-content:space-between; align-items:center; gap:8px;';

    const kicker = document.createElement('div');
    kicker.style.cssText = 'font-size:10px; color:var(--vgt-orange); letter-spacing:0.05em; font-weight:bold;';
    kicker.textContent = 'SCHNELLNOTIZEN // SCRATCHPAD';

    const btnSendTo = document.createElement('button');
    btnSendTo.type = 'button';
    btnSendTo.className = 'cyber-button';
    btnSendTo.style.cssText = 'font-size:9px; padding:2px 8px; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer; width:auto;';
    btnSendTo.textContent = '➔ SEND TO...';

    header.append(kicker, btnSendTo);

    const textarea = document.createElement('textarea');
    textarea.className = 'sphere-notes-textarea';
    textarea.placeholder = 'Gedanken, Snippets, Notizen…';
    textarea.style.cssText = 'flex:1; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.08); border-radius:6px; padding:12px; color:rgba(255,255,255,0.9); font-size:12px; font-family:var(--font-mono); resize:none; outline:none; line-height:1.5;';

    // The save status is a visible outcome, not decoration: "gespeichert" appears only
    // after the server answered, and every failure is written here in red.
    const saveStatus = document.createElement('div');
    saveStatus.setAttribute('role', 'status');
    saveStatus.setAttribute('aria-live', 'polite');
    saveStatus.style.cssText = 'font-size:10px; color:var(--vgt-text-dim);';

    const setStatus = (text, color) => {
        saveStatus.textContent = text;
        saveStatus.style.color = color || 'var(--vgt-text-dim)';
    };

    // The scratch note is one fixed Sphere object; the GET response carries its id, so the
    // shared relation/attachment panels can be mounted before the first save.
    const relationsHost = document.createElement('div');
    relationsHost.style.cssText = 'flex:0 0 auto; max-height:200px; overflow-y:auto;';

    const filesHost = document.createElement('div');
    filesHost.style.cssText = 'flex:0 0 auto;';

    let noteObjectID = '';

    function mountNotePanels() {
        relationsHost.replaceChildren();
        filesHost.replaceChildren();
        if (!noteObjectID) return;
        relationsHost.appendChild(createRelationsSection({ objectId: noteObjectID, title: 'Verknüpfungen der Notiz' }));
        mountAttachmentSection(filesHost, () => (noteObjectID ? { id: noteObjectID } : null), {
            title: 'NOTIZ-DATEIEN',
            emptyStatus: 'Notiz nicht geladen.'
        });
    }

    let pendingSave = null;
    let saving = false;
    let dirty = false;

    const saveNote = async () => {
        if (pendingSave) {
            clearTimeout(pendingSave);
            pendingSave = null;
        }
        if (saving) {
            // A second save is started by the finally block only when the note is
            // still dirty, so two requests cannot overwrite each other's status.
            dirty = true;
            return;
        }
        saving = true;
        dirty = false;
        setStatus('SPEICHERN…', 'var(--vgt-cyan)');
        try {
            const response = await fetch(`${state.API_BASE}${NOTES_PATH}`, {
                method: 'PUT',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ content: textarea.value, author: 'OPERATOR' })
            });
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            const updatedAt = payload.note ? payload.note.updated_at : null;
            setStatus(`GESPEICHERT · ${formatSavedAt(updatedAt)}`, 'var(--vgt-green)');
        } catch (error) {
            setStatus(`NICHT GESPEICHERT: ${error.message}`, 'var(--vgt-red)');
        } finally {
            saving = false;
            if (dirty) {
                void saveNote();
            }
        }
    };

    const scheduleSave = () => {
        dirty = true;
        setStatus('UNGESPEICHERT…', 'var(--vgt-orange)');
        if (pendingSave) clearTimeout(pendingSave);
        pendingSave = setTimeout(() => void saveNote(), SAVE_DEBOUNCE_MS);
    };

    const loadNote = async () => {
        setStatus('LADE NOTIZ…');
        textarea.disabled = true;
        try {
            const response = await fetch(`${state.API_BASE}${NOTES_PATH}`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            noteObjectID = typeof payload.object_id === 'string' ? payload.object_id : '';
            mountNotePanels();
            const note = payload.note;
            if (!note) {
                textarea.value = '';
                setStatus('NEUE NOTIZ · noch nicht gespeichert');
            } else {
                textarea.value = note.content || '';
                setStatus(`GESPEICHERT · ${formatSavedAt(note.updated_at)}`, 'var(--vgt-green)');
            }
        } catch (error) {
            // The editor stays usable, but it must not imply that text is stored.
            textarea.value = '';
            setStatus(`NICHT GELADEN: ${error.message} — Eingaben werden nicht gespeichert`, 'var(--vgt-red)');
        } finally {
            textarea.disabled = false;
        }
    };

    textarea.addEventListener('input', scheduleSave);
    textarea.addEventListener('blur', () => {
        if (dirty) void saveNote();
    });

    btnSendTo.addEventListener('click', () => {
        if (textarea.value.trim()) {
            contextBus.openSendToDialog({
                sourceApp: 'notes',
                title: 'Scratch Note',
                content: textarea.value
            });
        }
    });

    container.append(header, textarea, saveStatus, relationsHost, filesHost);
    body.appendChild(container);
    void loadNote();
}
