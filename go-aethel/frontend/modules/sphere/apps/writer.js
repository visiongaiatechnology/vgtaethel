// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/writer.js
// Purpose: VGT Writer 2.0 with Rich Text Canvas, Track Changes Diff Review, Version Snapshots & Export
//
// This module is the Writer's orchestrator: it owns the document state, the document
// lifecycle and the wiring between the editor surface (writer_editor.js), the side panels
// (writer_panels.js) and the shared relations/attachment panels. The rendered DOM and the
// engine calls are unchanged from the single-file version.

import { state } from '../../state.js';
import { contextBus } from '../context_bus.js';
import { sanitizeRichText, htmlToMarkdownRough, buildSphereDocumentExport } from '../../sphere.js';
import {
    getDocument,
    createDocument as createDocumentRequest,
    saveDocument as saveDocumentRequest,
    deleteDocument as deleteDocumentRequest,
    triggerLegacyImport,
} from './writer_documents.js';
import { mountWriterRelations } from './writer_relations.js';
import { mountAttachmentSection } from '../attachment_section.js';
import {
    buildWriterToolbar,
    buildWriterTitleBar,
    buildWriterEditorArea,
    buildWriterStatusBar,
} from './writer_editor.js';
import { buildDocumentRail, createDiffsPanel } from './writer_panels.js';

// The last document the operator had open. A comfort state, not data: the document itself
// lives in the engine. DOC-DEFAULT is gone — it was a hidden global single-document state,
// and there is a real list now.
const LAST_DOCUMENT_KEY = 'aethel_sphere_writer_last_document';
let activeDocumentID = localStorage.getItem(LAST_DOCUMENT_KEY) || '';

/**
 * Render VGT Writer 2.0 inside a window body
 * @param {HTMLElement} body
 */
export async function renderWriterApp(body) {
    if (!body) return;
    body.replaceChildren();

    // The loaded DocumentObject is kept whole, because saving it back needs the fields this
    // view does not edit: versions, pending diffs, links. Sending a partial object would
    // blank them.
    let activeDoc = null;

    const container = document.createElement('div');
    container.className = 'sphere-writer-container font-mono';
    container.style.cssText = 'display:flex; flex-direction:column; height:100%; gap:8px; color:#fff;';

    // One row: the document rail beside the work column. The rail is what turns the Writer
    // from "a document" into "documents" (SPH-062/067) — before this the app could hold
    // exactly one, and which one was decided by a file path on the server.
    const row = document.createElement('div');
    row.style.cssText = 'display:flex; gap:8px; flex:1; min-height:0;';

    const workColumn = document.createElement('div');
    workColumn.style.cssText = 'display:flex; flex-direction:column; gap:8px; flex:1; min-width:0;';

    const rail = buildDocumentRail({
        onOpenDocument: (id) => { void openDocument(id); },
        onRemoveDocument: (id) => removeDocument(id),
        getActiveDoc: () => activeDoc
    });

    const { titleBar, titleInput, saveStatus, inspectorBtn } = buildWriterTitleBar();
    const editorArea = buildWriterEditorArea();
    const { statusbar, updateMetrics } = buildWriterStatusBar(editorArea);

    const diffsPanel = createDiffsPanel({
        getActiveDoc: () => activeDoc,
        setActiveDoc: (doc) => { activeDoc = doc; },
        editorArea,
        saveStatus,
        updateMetrics,
        setRailState: rail.setRailState
    });

    const toolbar = buildWriterToolbar({
        onSendTo: () => {
            const titleVal = document.getElementById('sphere-writer-title')?.value || 'Dokument';
            const editor = document.getElementById('sphere-editor-area');
            contextBus.openSendToDialog({
                sourceApp: 'writer',
                title: titleVal,
                content: editor ? editor.innerHTML : ''
            });
        },
        onExport: (format) => { void exportDocument(format); }
    });

    const pageStage = document.createElement('div');
    pageStage.className = 'sphere-writer-stage';
    pageStage.style.cssText = 'flex:1; min-height:0; overflow-y:auto; padding:14px 18px; background:rgba(2,5,13,0.72); border:1px solid rgba(255,255,255,0.06); border-radius:8px;';
    pageStage.appendChild(editorArea);

    // Collapsible Inspector Drawer: holds Relations + Attachments without cramping the page canvas.
    const inspectorDrawer = document.createElement('aside');
    inspectorDrawer.id = 'sphere-writer-inspector';
    inspectorDrawer.setAttribute('aria-label', 'Dokument-Inspektor');
    inspectorDrawer.style.cssText = 'display:none; width:285px; flex:0 0 285px; flex-direction:column; gap:10px; overflow-y:auto; padding:8px; background:rgba(4,9,20,0.85); border:1px solid rgba(110,225,255,0.14); border-radius:8px;';

    // 6. Typed relations between this document and the rest of the Sphere store.
    const relationsHost = document.createElement('div');
    relationsHost.id = 'sphere-writer-relations-host';

    // 7. Binary attachments of this document (SPH-035).
    const attachmentsHost = document.createElement('div');
    attachmentsHost.id = 'sphere-writer-attachments-host';

    inspectorDrawer.append(relationsHost, attachmentsHost);

    let inspectorOpen = false;
    inspectorBtn?.addEventListener('click', () => {
        inspectorOpen = !inspectorOpen;
        inspectorDrawer.style.display = inspectorOpen ? 'flex' : 'none';
        inspectorBtn.style.background = inspectorOpen ? 'rgba(0,240,255,0.22)' : 'rgba(0,240,255,0.08)';
        inspectorBtn.style.borderColor = inspectorOpen ? 'var(--vgt-cyan)' : 'rgba(0,240,255,0.28)';
    });

    container.append(row);
    body.appendChild(container);

    workColumn.append(toolbar, titleBar, diffsPanel.container, pageStage, statusbar);
    row.append(rail.rail, workColumn, inspectorDrawer);

    const relationsPanel = mountWriterRelations(relationsHost, () => activeDoc, () => rail.getDocuments());
    const attachmentsPanel = mountAttachmentSection(attachmentsHost, () => activeDoc, {
        title: 'ANHÄNGE // DATEIEN',
        prune: true,
        stats: true
    });

    const setRailState = rail.setRailState;

    const openDocument = async (id) => {
        saveStatus.textContent = 'LÄDT …';
        try {
            const doc = await getDocument(id);
            activeDoc = doc;
            activeDocumentID = doc.id;
            localStorage.setItem(LAST_DOCUMENT_KEY, doc.id);
            editorArea.innerHTML = sanitizeRichText(doc.content_html || '');
            titleInput.value = doc.title || 'Ohne Titel';
            updateMetrics();
            rail.renderRail();
            diffsPanel.renderDiffs();
            void relationsPanel.refresh();
            void attachmentsPanel.refresh();
            saveStatus.textContent = 'GELADEN';
        } catch (error) {
            saveStatus.textContent = 'LADEFEHLER';
            setRailState(`Öffnen fehlgeschlagen: ${error.message}`);
        }
    };

    const createDocument = async () => {
        saveStatus.textContent = 'ERSTELLT …';
        try {
            // A new document starts empty. Putting the previous document's text into it would
            // duplicate content the operator did not ask to duplicate.
            const created = await createDocumentRequest('Neues Dokument', '', 'OPERATOR');
            await rail.refreshRail();
            await openDocument(created.id);
        } catch (error) {
            saveStatus.textContent = 'FEHLER';
            setRailState(`Anlegen fehlgeschlagen: ${error.message}`);
        }
    };

    const removeDocument = async (id) => {
        await deleteDocumentRequest(id);
        if (activeDoc && activeDoc.id === id) {
            activeDoc = null;
            editorArea.replaceChildren();
            titleInput.value = '';
            updateMetrics();
            diffsPanel.renderDiffs();
            void relationsPanel.refresh();
            void attachmentsPanel.refresh();
        }
        await rail.refreshRail();
    };

    // ── Autosave ────────────────────────────────────────────────────────────────────────
    //
    // The status line reports what actually happened. The old version showed "AETHEL LIVE-SYNC"
    // as a permanent label and "GESPEICHERT" for any 2xx, so a save that silently did nothing
    // looked identical to one that worked.
    let saveTimeout = null;

    const saveActiveDocument = async () => {
        if (!activeDoc) {
            // Nothing is open, so there is nothing to save into. Saying so beats a spinner.
            saveStatus.textContent = 'KEIN DOKUMENT';
            return;
        }
        saveStatus.textContent = 'SPEICHERT …';
        try {
            const clean = sanitizeRichText(editorArea.innerHTML);
            const title = titleInput.value.trim() || 'Ohne Titel';
            const updated = { ...activeDoc, title, content_html: clean };
            await saveDocumentRequest(updated);

            // Re-read so the versions and metrics the server computed are the ones held here.
            // Without this the next save would push back a document whose versions list is one
            // revision behind, and the engine would record a stale history.
            activeDoc = await getDocument(activeDoc.id);
            titleInput.value = activeDoc.title || title;
            saveStatus.textContent = 'GESPEICHERT';
            diffsPanel.renderDiffs();
            await rail.refreshRail();
        } catch (error) {
            saveStatus.textContent = 'SPEICHERFEHLER';
            setRailState(`Speichern fehlgeschlagen: ${error.message}`);
        }
    };

    const triggerDebouncedSave = () => {
        if (saveTimeout) clearTimeout(saveTimeout);
        saveTimeout = setTimeout(() => { void saveActiveDocument(); }, 800);
    };

    editorArea.addEventListener('input', () => {
        saveStatus.textContent = 'UNGESPEICHERT';
        updateMetrics();
        triggerDebouncedSave();
    });

    titleInput.addEventListener('input', () => {
        saveStatus.textContent = 'UNGESPEICHERT';
        triggerDebouncedSave();
    });

    rail.newDocBtn.addEventListener('click', () => { void createDocument(); });

    // Sanitized paste handler
    editorArea.addEventListener('paste', (e) => {
        e.preventDefault();
        const text = (e.originalEvent || e).clipboardData.getData('text/plain');
        const cleanText = text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
        document.execCommand('insertHTML', false, cleanText);
        triggerDebouncedSave();
    });

    // ── Initial load ────────────────────────────────────────────────────────────────────
    //
    // On a fresh installation the engine is empty while the operator's work sits in the
    // legacy file. Asking for the legacy document once makes the backend mirror it into the
    // engine (SPH-070); the list is then re-read so there is exactly one path that opens a
    // document.
    try {
        await rail.refreshRail();
        if (rail.getDocuments().length === 0) {
            setRailState('Suche bestehendes Dokument …');
            await triggerLegacyImport();
            await rail.refreshRail();
        }
        const railDocuments = rail.getDocuments();
        if (railDocuments.length > 0) {
            const preferred = railDocuments.find((doc) => activeDocumentID && doc.id === activeDocumentID) || railDocuments[0];
            await openDocument(preferred.id);
        } else {
            setRailState('Kein Dokument vorhanden.');
            saveStatus.textContent = 'KEIN DOKUMENT';
        }
    } catch (error) {
        saveStatus.textContent = 'LADEFEHLER';
        setRailState(`Start fehlgeschlagen: ${error.message}`);
    }

    // Export runs on the server, from the typed tree.
    //
    // The browser used to do this with a handful of regular expressions over the edited HTML,
    // which cannot tell a heading from a paragraph containing the same text and cannot escape
    // what it does not understand. The server parses the stored document, so the conversion is
    // a mapping rather than a guess, and the same implementation serves the agent tool and a
    // future Astraea bridge.
    //
    // The local conversion remains as the fallback for a server that cannot be reached: an
    // export that works offline and is slightly rougher beats one that refuses. The fallback
    // is announced in the status line rather than used silently.
    const exportDocument = async (format) => {
        const serverFormat = format === 'md' || format === 'markdown' ? 'markdown' : 'html';
        let body = null;
        let mime = serverFormat === 'markdown' ? 'text/markdown;charset=utf-8' : 'text/html;charset=utf-8';

        if (activeDoc) {
            try {
                const response = await fetch(`${state.API_BASE}/v1/sphere/documents/export?id=${encodeURIComponent(activeDoc.id)}&format=${serverFormat}`);
                if (response.ok) {
                    body = await response.text();
                } else {
                    let detail = `HTTP ${response.status}`;
                    try {
                        const parsed = await response.json();
                        if (parsed && parsed.error) detail = parsed.error;
                    } catch {
                        // A non-JSON error body leaves the status line, which is still true.
                    }
                    saveStatus.textContent = 'EXPORT FEHLGESCHLAGEN';
                    setRailState(`Export: ${detail}`);
                }
            } catch {
                // Unreachable server: fall through to the local conversion below.
            }
        }

        if (body === null) {
            const pack = buildSphereDocumentExport(editorArea.innerHTML, format);
            body = pack.body;
            mime = pack.mime;
            saveStatus.textContent = 'EXPORT LOKAL (Server nicht erreichbar)';
        }

        const title = titleInput.value || 'aethel-document';
        const filename = `${title.replace(/[^a-zA-Z0-9._-]+/g, '-')}.${serverFormat === 'markdown' ? 'md' : 'html'}`;
        const blob = new Blob([body], { type: mime });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = filename;
        a.click();
        setTimeout(() => URL.revokeObjectURL(url), 2000);
    };
}
