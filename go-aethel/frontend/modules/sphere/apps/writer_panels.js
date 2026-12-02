// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/writer_panels.js
// Purpose: Writer side panels — the document rail and the track-changes review panel
//
// Both panels read the document state owned by writer.js through getter callbacks and report
// through the callbacks they are given. The state stays in one place; these modules only
// know how to show it.

import { listDocuments, getDocument, applyChange } from './writer_documents.js';
import { sanitizeRichText } from '../../sphere.js';

/**
 * Build the document rail — the list of documents beside the work column.
 * @param {{
 *   onOpenDocument: (id: string) => void,
 *   onRemoveDocument: (id: string) => Promise<void>,
 *   getActiveDoc: () => object | null
 * }} handlers
 * @returns {{
 *   rail: HTMLElement,
 *   newDocBtn: HTMLButtonElement,
 *   setRailState: (text: string) => void,
 *   renderRail: () => void,
 *   refreshRail: () => Promise<void>,
 *   getDocuments: () => object[]
 * }}
 */
export function buildDocumentRail({ onOpenDocument, onRemoveDocument, getActiveDoc }) {
    const rail = document.createElement('aside');
    rail.id = 'sphere-writer-doc-rail';
    rail.setAttribute('aria-label', 'Dokumente');
    rail.style.cssText = 'width:190px; flex:0 0 190px; display:flex; flex-direction:column; gap:6px; background:rgba(0,0,0,0.3); border:1px solid rgba(255,255,255,0.08); border-radius:8px; padding:8px; overflow-y:auto;';

    const railHead = document.createElement('div');
    railHead.style.cssText = 'display:flex; justify-content:space-between; align-items:center; gap:6px;';

    const railTitle = document.createElement('strong');
    railTitle.style.cssText = 'font-size:10px; color:var(--vgt-cyan); letter-spacing:0.05em;';
    railTitle.textContent = 'DOKUMENTE';

    const newDocBtn = document.createElement('button');
    newDocBtn.type = 'button';
    newDocBtn.id = 'sphere-writer-new-doc';
    newDocBtn.textContent = '＋ NEU';
    newDocBtn.title = 'Neues Dokument anlegen';
    newDocBtn.style.cssText = 'background:rgba(0,240,255,0.12); border:1px solid rgba(0,240,255,0.35); color:#fff; font-size:9px; padding:2px 6px; border-radius:4px; cursor:pointer; font-family:var(--font-mono);';

    railHead.append(railTitle, newDocBtn);

    const railList = document.createElement('div');
    railList.id = 'sphere-writer-doc-list';
    railList.style.cssText = 'display:flex; flex-direction:column; gap:3px;';

    const railState = document.createElement('small');
    railState.id = 'sphere-writer-doc-state';
    railState.style.cssText = 'font-size:9px; color:var(--vgt-text-dim); line-height:1.4;';
    railState.textContent = 'wird geladen …';

    rail.append(railHead, railList, railState);

    let railDocuments = [];

    const setRailState = (text) => {
        railState.textContent = text;
    };

    const getDocuments = () => railDocuments;

    const renderRail = () => {
        railList.replaceChildren();

        if (railDocuments.length === 0) {
            const empty = document.createElement('small');
            empty.style.cssText = 'font-size:10px; color:var(--vgt-text-dim); line-height:1.5;';
            empty.textContent = 'Noch kein Dokument. Lege mit ＋ NEU eines an.';
            railList.appendChild(empty);
            return;
        }

        for (const doc of railDocuments) {
            const item = document.createElement('div');
            item.dataset.docId = doc.id;
            const activeDoc = getActiveDoc();
            const isActive = activeDoc && activeDoc.id === doc.id;
            item.style.cssText = `display:flex; align-items:center; gap:4px; padding:4px 6px; border-radius:4px; cursor:pointer; font-size:10px; line-height:1.3; ${isActive ? 'background:rgba(0,240,255,0.14); border:1px solid rgba(0,240,255,0.3);' : 'border:1px solid transparent;'}`;

            const label = document.createElement('span');
            label.style.cssText = 'flex:1; min-width:0; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; color:#fff;';
            label.textContent = doc.title || 'Ohne Titel';
            label.title = doc.title || 'Ohne Titel';

            const remove = document.createElement('button');
            remove.type = 'button';
            remove.textContent = '✕';
            remove.title = 'Dokument löschen (wiederherstellbar)';
            remove.style.cssText = 'background:none; border:none; color:var(--vgt-text-dim); cursor:pointer; font-size:10px; padding:0 2px; flex:0 0 auto;';
            remove.addEventListener('click', async (event) => {
                // The rail row is also the open action, so the delete must not open it too.
                event.stopPropagation();
                try {
                    await onRemoveDocument(doc.id);
                } catch (error) {
                    setRailState(`Löschen fehlgeschlagen: ${error.message}`);
                }
            });

            item.append(label, remove);
            item.addEventListener('click', () => { onOpenDocument(doc.id); });
            railList.appendChild(item);
        }
    };

    const refreshRail = async () => {
        try {
            railDocuments = await listDocuments();
            renderRail();
            setRailState(`${railDocuments.length} ${railDocuments.length === 1 ? 'Dokument' : 'Dokumente'}`);
        } catch (error) {
            railList.replaceChildren();
            setRailState(`Dokumente nicht ladbar: ${error.message}`);
        }
    };

    return { rail, newDocBtn, setRailState, renderRail, refreshRail, getDocuments };
}

/**
 * Build the track-changes review panel. It renders the pending proposals of the active
 * document and answers them through the engine; the Writer supplies the document state.
 * @param {{
 *   getActiveDoc: () => object | null,
 *   setActiveDoc: (doc: object) => void,
 *   editorArea: HTMLElement,
 *   saveStatus: HTMLElement,
 *   updateMetrics: () => void,
 *   setRailState: (text: string) => void
 * }} deps
 * @returns {{ container: HTMLElement, renderDiffs: () => void }}
 */
export function createDiffsPanel({ getActiveDoc, setActiveDoc, editorArea, saveStatus, updateMetrics, setRailState }) {
    // 3. Track Changes Diff Notification Banner (renders if pending proposals exist)
    const diffsContainer = document.createElement('div');
    diffsContainer.id = 'sphere-writer-diffs-container';
    diffsContainer.style.cssText = 'display:none; flex-direction:column; gap:6px;';

    // ── Track changes ───────────────────────────────────────────────────────────────────
    //
    // This container was created, set to display:none and never filled. The engine has
    // produced pending proposals since it was written and the agent tool can create them, so
    // an AI edit arrived in the store and the operator was never told it existed. This is the
    // operator's half of SPH-072: changes are shown and answered, not applied silently.
    const renderDiffs = () => {
        diffsContainer.replaceChildren();

        const activeDoc = getActiveDoc();
        const pending = activeDoc && Array.isArray(activeDoc.pending_diffs)
            ? activeDoc.pending_diffs.filter((diff) => diff && diff.status === 'pending')
            : [];

        if (pending.length === 0) {
            diffsContainer.style.display = 'none';
            return;
        }

        diffsContainer.style.display = 'flex';

        const heading = document.createElement('strong');
        heading.style.cssText = 'font-size:10px; color:var(--vgt-orange); letter-spacing:0.05em;';
        heading.textContent = `${pending.length} VORGESCHLAGENE ÄNDERUNG${pending.length === 1 ? '' : 'EN'}`;
        diffsContainer.appendChild(heading);

        for (const diff of pending) {
            const card = document.createElement('div');
            card.dataset.diffId = diff.diff_id;
            card.style.cssText = 'background:rgba(255,123,0,0.07); border:1px solid rgba(255,123,0,0.3); border-radius:6px; padding:8px 10px; display:flex; flex-direction:column; gap:5px;';

            const meta = document.createElement('small');
            meta.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';
            meta.textContent = `${diff.proposed_by || 'Unbekannt'} · ${diff.explanation || 'ohne Begründung'}`;

            const before = document.createElement('div');
            before.style.cssText = 'font-size:11px; color:rgba(255,255,255,0.55); text-decoration:line-through; white-space:pre-wrap; word-break:break-word;';
            before.textContent = diff.original_text || '(leer)';

            const after = document.createElement('div');
            after.style.cssText = 'font-size:11px; color:#fff; white-space:pre-wrap; word-break:break-word;';
            after.textContent = diff.proposed_text || '(leer)';

            const actions = document.createElement('div');
            actions.style.cssText = 'display:flex; gap:6px; justify-content:flex-end;';

            const reject = document.createElement('button');
            reject.type = 'button';
            reject.textContent = 'ABLEHNEN';
            reject.style.cssText = 'background:none; border:1px solid rgba(255,77,77,0.5); color:#ff8080; font-size:9px; padding:2px 8px; border-radius:4px; cursor:pointer; font-family:var(--font-mono);';

            const accept = document.createElement('button');
            accept.type = 'button';
            accept.textContent = 'ANNEHMEN';
            accept.style.cssText = 'background:rgba(57,255,20,0.12); border:1px solid rgba(57,255,20,0.45); color:#fff; font-size:9px; padding:2px 8px; border-radius:4px; cursor:pointer; font-family:var(--font-mono);';

            const answer = async (shouldAccept) => {
                accept.disabled = true;
                reject.disabled = true;
                try {
                    await applyChange(activeDoc.id, diff.diff_id, shouldAccept);
                    // Re-read rather than patching local state: accepting a change rewrites the
                    // document body and adds a version, and guessing what the engine did is how
                    // the view and the store drift apart.
                    const updated = await getDocument(activeDoc.id);
                    setActiveDoc(updated);
                    editorArea.innerHTML = sanitizeRichText(updated.content_html || '');
                    updateMetrics();
                    renderDiffs();
                    saveStatus.textContent = shouldAccept ? 'ÄNDERUNG ÜBERNOMMEN' : 'ÄNDERUNG ABGELEHNT';
                } catch (error) {
                    accept.disabled = false;
                    reject.disabled = false;
                    saveStatus.textContent = 'ÄNDERUNG FEHLGESCHLAGEN';
                    setRailState(`Änderung fehlgeschlagen: ${error.message}`);
                }
            };

            accept.addEventListener('click', () => { void answer(true); });
            reject.addEventListener('click', () => { void answer(false); });

            actions.append(reject, accept);
            card.append(meta, before, after, actions);
            diffsContainer.appendChild(card);
        }
    };

    return { container: diffsContainer, renderDiffs };
}
