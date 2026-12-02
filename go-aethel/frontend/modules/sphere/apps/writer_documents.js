// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/writer_documents.js
// Purpose: The Writer's document store — one spelling of the engine contract.
//
// WHY THIS FILE EXISTS
//
// The Writer used to persist through /v1/sphere/document: one raw HTML file, one document,
// no list, no versions, no delete. The canonical service is /v1/sphere/documents over the
// document engine — object-store backed, revisioned, with track changes and snapshots — and
// it was reachable from the agent tool and from tests but from no part of the UI.
//
// Every call to that service lives here. A second place that spells these paths is how the
// two drifted apart in the first place.
//
// The legacy endpoint is still used for exactly one thing: the first load, when the engine
// has no documents yet. The backend mirrors the legacy file into the engine on that request
// (SPH-070), so the operator's existing text arrives without them doing anything.

import { state } from '../../state.js';

const ENGINE_PATH = '/v1/sphere/documents';
const LEGACY_PATH = '/v1/sphere/document';

async function request(path, options = {}) {
    const response = await fetch(`${state.API_BASE}${path}`, options);
    if (!response.ok) {
        // The handler answers with a JSON error body. Surfacing it beats "HTTP 500".
        let detail = `HTTP ${response.status}`;
        try {
            const body = await response.json();
            if (body && body.error) detail = body.error;
        } catch {
            // A non-JSON error body leaves the status line, which is still true.
        }
        throw new Error(detail);
    }
    const text = await response.text();
    return text ? JSON.parse(text) : {};
}

/** List every live document, newest first. */
export async function listDocuments() {
    const payload = await request(ENGINE_PATH);
    const documents = Array.isArray(payload.documents) ? payload.documents : [];
    return documents.slice().sort((a, b) => String(b.last_modified || '').localeCompare(String(a.last_modified || '')));
}

export async function getDocument(id) {
    if (!id) throw new Error('Keine Dokument-ID angegeben.');
    return request(`${ENGINE_PATH}?id=${encodeURIComponent(id)}`);
}

export async function createDocument(title, contentHTML = '', author = 'OPERATOR') {
    return request(ENGINE_PATH, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title: title || 'Neues Dokument', content_html: contentHTML, author }),
    });
}

/**
 * Save a document.
 *
 * The whole DocumentObject goes back, not just the body: the handler decodes it into the
 * engine's type, and sending a partial object would blank the fields it did not carry —
 * versions, pending diffs, links.
 */
export async function saveDocument(doc) {
    if (!doc || !doc.id) throw new Error('Kein Dokument zum Speichern.');
    return request(ENGINE_PATH, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(doc),
    });
}

/** Withdraw a document. Reversible: the content stays until it is purged. */
export async function deleteDocument(id) {
    if (!id) throw new Error('Keine Dokument-ID angegeben.');
    return request(`${ENGINE_PATH}?id=${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function restoreDocument(id) {
    if (!id) throw new Error('Keine Dokument-ID angegeben.');
    return request(`${ENGINE_PATH}?id=${encodeURIComponent(id)}&restore=1`, { method: 'DELETE' });
}

/**
 * Accept or reject a pending track-change proposal.
 *
 * The engine has produced these since it was written and the agent tool can create them, but
 * nothing in the UI ever showed one: the Writer had a container for them that was created,
 * hidden and never filled. An AI that proposes an edit the operator cannot see or answer is
 * an AI that silently does nothing.
 */
export async function applyChange(documentID, diffID, accept) {
    if (!documentID) throw new Error('Keine Dokument-ID angegeben.');
    if (!diffID) throw new Error('Keine Diff-ID angegeben.');
    return request(`${ENGINE_PATH}/apply_change`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ document_id: documentID, diff_id: diffID, accept: Boolean(accept) }),
    });
}

/**
 * Propose a change. The Writer does not call this yet — the operator's own edits are saved
 * directly — but it is the same contract the agent tool uses, so a later "suggest instead of
 * replace" mode has one place to go.
 */
export async function proposeChange(documentID, explanation, originalSnippet, proposedSnippet) {
    if (!documentID) throw new Error('Keine Dokument-ID angegeben.');
    return request(`${ENGINE_PATH}/propose_change`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
            document_id: documentID,
            explanation,
            original_snippet: originalSnippet,
            proposed_snippet: proposedSnippet,
        }),
    });
}

/**
 * Trigger the legacy file's migration into the engine and report whether it produced a
 * document. Called once when the list comes back empty, so the operator's existing work
 * appears instead of an empty editor.
 *
 * The response is the legacy HTML, which this function deliberately discards: the caller
 * lists documents again and reads it from the engine, so there is one code path that loads
 * a document rather than two.
 */
export async function triggerLegacyImport() {
    const response = await fetch(`${state.API_BASE}${LEGACY_PATH}`);
    return response.ok;
}
