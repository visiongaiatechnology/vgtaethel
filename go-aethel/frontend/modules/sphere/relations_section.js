// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/relations_section.js
// Purpose: Reusable relations panel for Sphere apps outside the Writer (SPH-034).
//
// The Writer has its own panel with a known-document picker. Travel and Planner need the same
// capability without owning a document list, so this module reads, creates and deletes typed
// relations through /v1/sphere/relations and finds link targets through /v1/sphere/search.
//
// Contract: every value is inserted with textContent; an empty graph, a missing confidence and
// a failed request are all named states. Deleting is a two-step action (arm, then confirm) and
// the stored edge id is used, so an accidental click cannot remove the wrong edge.

import { state } from '../state.js';
import { createTitleEditor } from './object_titles.js';

const RELATIONS_PATH = '/v1/sphere/relations';
const SEARCH_PATH = '/v1/sphere/search';
// One title lookup covers at most 20 ids and the endpoint refuses more; the panel resolves at
// most 40 ids per render and keeps the raw id for everything beyond that.
const MAX_TITLE_LOOKUP_IDS = 40;
const MAX_RENDERED_EVIDENCE = 8;

const TYPE_OPTIONS = [
    { value: 'supports', label: 'stützt' },
    { value: 'contradicts', label: 'widerspricht' },
    { value: 'derived_from', label: 'leitet sich ab von' },
    { value: 'depends_on', label: 'hängt ab von' },
    { value: 'cites', label: 'zitiert' },
    { value: 'mentions', label: 'nennt' },
    { value: 'relates_to', label: 'bezieht sich auf' },
    { value: 'supersedes', label: 'ersetzt' },
];

const CONFIDENCE_LABELS = { HIGH: 'HOCH', MEDIUM: 'MITTEL', LOW: 'NIEDRIG', UNASSESSED: 'UNBEWERTET' };

function typeLabel(value) {
    const option = TYPE_OPTIONS.find(entry => entry.value === value);
    return option ? option.label : String(value || '—');
}

function confidenceLabel(value) {
    if (!value) return 'UNBEWERTET';
    return CONFIDENCE_LABELS[value] || String(value);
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

// Resolve ids to their stored title and type, in bounded chunks of 20 (the lookup's own
// limit). A failed chunk keeps the raw ids; the graph must stay readable when a lookup fails.
async function resolveTitles(ids) {
    const unique = [...new Set(ids.filter(Boolean))].slice(0, MAX_TITLE_LOOKUP_IDS);
    const titles = new Map();
    for (let start = 0; start < unique.length; start += 20) {
        const chunk = unique.slice(start, start + 20);
        try {
            const response = await fetch(`${state.API_BASE}/v1/sphere/objects?ids=${encodeURIComponent(chunk.join(','))}`);
            if (!response.ok) continue;
            const payload = await response.json();
            for (const object of Array.isArray(payload.objects) ? payload.objects : []) {
                if (object && object.id) {
                    titles.set(object.id, { title: object.title || '', type: object.type || '' });
                }
            }
        } catch {
            // Leave the ids unresolved for this chunk; the next render retries.
        }
    }
    return titles;
}

/**
 * Build a relations section for one Sphere object.
 * @param {{objectId: string, title?: string}} options
 * @returns {HTMLElement}
 */
export function createRelationsSection(options) {
    const objectId = String(options && options.objectId ? options.objectId : '').trim();
    const section = document.createElement('section');
    section.className = 'sphere-relations-section';
    section.setAttribute('aria-label', options && options.title ? options.title : 'Verknüpfungen');
    section.style.cssText = 'display:flex; flex-direction:column; gap:8px; background:rgba(0,0,0,0.3); border:1px solid rgba(138,43,226,0.3); border-radius:8px; padding:10px;';

    const head = document.createElement('div');
    head.style.cssText = 'display:flex; justify-content:space-between; align-items:center; gap:8px; flex-wrap:wrap;';

    const heading = document.createElement('strong');
    heading.style.cssText = 'font-size:10px; letter-spacing:0.05em; color:var(--vgt-purple, #a078ff);';
    heading.textContent = 'VERKNÜPFTE OBJEKTE // BELEGT';

    const status = document.createElement('span');
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    status.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';

    head.append(heading, status);
    section.appendChild(head);

    const list = document.createElement('div');
    list.style.cssText = 'display:flex; flex-direction:column; gap:4px;';
    section.appendChild(list);

    const form = document.createElement('div');
    form.style.cssText = 'display:flex; flex-direction:column; gap:6px; border-top:1px solid rgba(255,255,255,0.08); padding-top:8px;';

    const searchRow = document.createElement('div');
    searchRow.style.cssText = 'display:flex; gap:6px; align-items:center; flex-wrap:wrap;';

    const searchInput = document.createElement('input');
    searchInput.type = 'search';
    searchInput.placeholder = 'Zielobjekt suchen (min. 2 Zeichen)';
    searchInput.setAttribute('aria-label', 'Zielobjekt suchen');
    searchInput.style.cssText = 'flex:1; min-width:140px; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:3px 6px;';

    const searchButton = document.createElement('button');
    searchButton.type = 'button';
    searchButton.className = 'cyber-button';
    searchButton.style.cssText = 'font-size:9px; padding:2px 8px; width:auto; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer;';
    searchButton.textContent = 'SUCHEN';

    searchRow.append(searchInput, searchButton);

    const targetSelect = document.createElement('select');
    targetSelect.setAttribute('aria-label', 'Zielobjekt');
    targetSelect.style.cssText = 'width:100%; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:2px 4px;';

    const linkRow = document.createElement('div');
    linkRow.style.cssText = 'display:flex; gap:6px; align-items:center; flex-wrap:wrap;';

    const typeSelect = document.createElement('select');
    typeSelect.setAttribute('aria-label', 'Beziehungstyp');
    typeSelect.style.cssText = 'flex:1; min-width:120px; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:2px 4px;';
    for (const option of TYPE_OPTIONS) {
        const element = document.createElement('option');
        element.value = option.value;
        element.textContent = option.label;
        typeSelect.appendChild(element);
    }

    const noteInput = document.createElement('input');
    noteInput.type = 'text';
    noteInput.placeholder = 'Begründung (optional)';
    noteInput.maxLength = 2000;
    noteInput.setAttribute('aria-label', 'Begründung');
    noteInput.style.cssText = 'flex:1.4; min-width:120px; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:3px 6px;';

    const linkButton = document.createElement('button');
    linkButton.type = 'button';
    linkButton.className = 'cyber-button';
    linkButton.style.cssText = 'font-size:9px; padding:2px 8px; width:auto; background:rgba(138,43,226,0.16); border:1px solid var(--vgt-purple, #a078ff); color:var(--vgt-purple, #a078ff); cursor:pointer;';
    linkButton.textContent = 'VERKNÜPFEN';

    // Optional evidence picker: a link can name the objects that support it. Only live
    // objects returned by the search can be selected, so no evidence id is invented.
    const evidenceRow = document.createElement('div');
    evidenceRow.style.cssText = 'display:flex; gap:6px; align-items:center; flex-wrap:wrap;';

    const evidenceInput = document.createElement('input');
    evidenceInput.type = 'search';
    evidenceInput.placeholder = 'Beleg suchen (optional, min. 2 Zeichen)';
    evidenceInput.setAttribute('aria-label', 'Belegobjekt suchen');
    evidenceInput.style.cssText = 'flex:1; min-width:140px; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:3px 6px;';

    const evidenceButton = document.createElement('button');
    evidenceButton.type = 'button';
    evidenceButton.className = 'cyber-button';
    evidenceButton.style.cssText = 'font-size:9px; padding:2px 8px; width:auto; background:rgba(0,240,255,0.08); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer;';
    evidenceButton.textContent = 'BELEGE SUCHEN';

    const evidenceResults = document.createElement('div');
    evidenceResults.style.cssText = 'display:flex; flex-direction:column; gap:3px; max-height:110px; overflow-y:auto;';

    evidenceRow.append(evidenceInput, evidenceButton);

    linkRow.append(typeSelect, noteInput, linkButton);
    form.append(searchRow, targetSelect, linkRow, evidenceRow, evidenceResults);
    section.appendChild(form);

    const setStatus = (text, color) => {
        status.textContent = text;
        status.style.color = color || 'var(--vgt-text-dim)';
    };

    const renderRow = (relation, titles) => {
        const row = document.createElement('div');
        row.style.cssText = 'display:flex; align-items:center; gap:6px; flex-wrap:wrap; font-size:10px; color:rgba(255,255,255,0.85); padding:3px 0; border-bottom:1px solid rgba(255,255,255,0.05);';

        const outgoing = relation.from_id === objectId;
        const arrow = document.createElement('span');
        arrow.style.cssText = 'color:var(--vgt-cyan);';
        arrow.textContent = outgoing ? '→' : '←';

        const typeChip = document.createElement('span');
        typeChip.style.cssText = 'font-size:8px; background:rgba(138,43,226,0.2); color:var(--vgt-purple, #a078ff); padding:1px 5px; border-radius:3px; border:1px solid var(--vgt-purple, #a078ff); white-space:nowrap;';
        typeChip.textContent = typeLabel(relation.type);

        const otherID = outgoing ? relation.to_id : relation.from_id;
        // A resolved title improves readability; when the lookup did not return one, the id is
        // shown alone rather than an invented label.
        const resolvedOther = titles.get(otherID) || null;
        const title = resolvedOther && resolvedOther.title ? resolvedOther.title : '';

        const otherId = document.createElement('code');
        otherId.style.cssText = 'font-size:10px; color:#fff; word-break:break-all;';
        otherId.textContent = title ? `${title} · ${otherID}` : otherID;
        if (title) otherId.title = otherID;

        const confidence = document.createElement('span');
        confidence.style.cssText = 'font-size:8px; color:var(--vgt-text-dim);';
        confidence.textContent = confidenceLabel(relation.confidence);

        const evidenceIDs = Array.isArray(relation.evidence_ids) ? relation.evidence_ids : [];
        const evidenceChip = document.createElement('span');
        evidenceChip.style.cssText = 'font-size:8px; color:var(--vgt-cyan);';
        evidenceChip.textContent = evidenceIDs.length > 0
            ? `${evidenceIDs.length} BELEG${evidenceIDs.length === 1 ? '' : 'E'}`
            : '';

        // Evidence is rendered with its resolved title, never as a bare id when a title
        // exists. The rename control only appears for document evidence: the document route
        // is the update path that keeps the stored title and the document body in step.
        const evidenceBox = document.createElement('span');
        evidenceBox.style.cssText = 'display:inline-flex; flex-wrap:wrap; gap:4px; font-size:8px; color:var(--vgt-text-dim);';
        for (const evidenceID of evidenceIDs.slice(0, MAX_RENDERED_EVIDENCE)) {
            const entry = document.createElement('span');
            entry.style.cssText = 'display:inline-flex; gap:3px; align-items:center; color:var(--vgt-cyan);';
            const resolvedEvidence = titles.get(evidenceID) || null;
            const evidenceTitle = resolvedEvidence && resolvedEvidence.title ? resolvedEvidence.title : '';
            entry.textContent = evidenceTitle ? `${evidenceTitle} · ${evidenceID}` : evidenceID;
            if (evidenceTitle) entry.title = evidenceID;
            const titleEditor = createTitleEditor({
                id: evidenceID,
                title: evidenceTitle,
                type: resolvedEvidence ? resolvedEvidence.type : '',
                onSaved: () => {
                    setStatus('TITEL AKTUALISIERT', 'var(--vgt-green)');
                    void refresh();
                },
                onError: (message) => setStatus(`TITEL NICHT GESPEICHERT: ${message}`, 'var(--vgt-red)')
            });
            if (titleEditor) entry.appendChild(titleEditor);
            evidenceBox.appendChild(entry);
        }
        if (evidenceIDs.length > MAX_RENDERED_EVIDENCE) {
            const more = document.createElement('span');
            more.textContent = `+${evidenceIDs.length - MAX_RENDERED_EVIDENCE} weitere`;
            evidenceBox.appendChild(more);
        }

        const note = document.createElement('span');
        note.style.cssText = 'flex:1; min-width:80px; font-size:9px; color:var(--vgt-text-dim);';
        const noteText = String(relation.note || '');
        note.textContent = noteText.length > 160 ? `${noteText.slice(0, 160)}…` : noteText;

        const deleteButton = document.createElement('button');
        deleteButton.type = 'button';
        deleteButton.className = 'cyber-button';
        deleteButton.style.cssText = 'font-size:8px; padding:1px 6px; width:auto; background:rgba(255,0,79,0.08); border:1px solid rgba(255,0,79,0.5); color:var(--vgt-red); cursor:pointer;';
        deleteButton.textContent = 'LÖSCHEN';
        let armed = false;
        deleteButton.addEventListener('click', async () => {
            if (!armed) {
                armed = true;
                deleteButton.textContent = 'WIRKLICH?';
                return;
            }
            deleteButton.disabled = true;
            try {
                const response = await fetch(`${state.API_BASE}${RELATIONS_PATH}?id=${encodeURIComponent(relation.id)}`, { method: 'DELETE' });
                if (!response.ok) throw new Error(await readErrorMessage(response));
                setStatus('GELÖSCHT', 'var(--vgt-green)');
                await refresh();
            } catch (error) {
                setStatus(`LÖSCHEN FEHLGESCHLAGEN: ${error.message}`, 'var(--vgt-red)');
                deleteButton.disabled = false;
                armed = false;
                deleteButton.textContent = 'LÖSCHEN';
            }
        });

        row.append(arrow, typeChip, otherId, confidence, evidenceChip, evidenceBox, note, deleteButton);
        return row;
    };

    const refresh = async () => {
        if (!objectId) {
            setStatus('KEINE OBJEKT-ID', 'var(--vgt-red)');
            return;
        }
        list.replaceChildren();
        setStatus('LADE …');
        try {
            const response = await fetch(`${state.API_BASE}${RELATIONS_PATH}?object=${encodeURIComponent(objectId)}`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            const relations = Array.isArray(payload.relations) ? payload.relations : [];
            if (relations.length === 0) {
                const empty = document.createElement('div');
                empty.style.cssText = 'font-size:10px; color:var(--vgt-text-dim);';
                empty.textContent = 'Keine Verknüpfungen erfasst.';
                list.appendChild(empty);
                setStatus('0 VERKNÜPFUNGEN');
                return;
            }
            const counterpartIDs = [];
            for (const relation of relations) {
                const counterpart = relation.from_id === objectId ? relation.to_id : relation.from_id;
                counterpartIDs.push(counterpart);
                // Evidence titles come from the same bounded lookup, so an evidence chip can
                // show "Titel · ID" instead of forcing the operator to decode ids.
                for (const evidenceID of Array.isArray(relation.evidence_ids) ? relation.evidence_ids : []) {
                    counterpartIDs.push(evidenceID);
                }
            }
            const titles = await resolveTitles(counterpartIDs);
            for (const relation of relations) list.appendChild(renderRow(relation, titles));
            setStatus(`${relations.length} VERKNÜPFUNG${relations.length === 1 ? '' : 'EN'}`);
        } catch (error) {
            setStatus(`VERKNÜPFUNGEN NICHT LADBAR: ${error.message}`, 'var(--vgt-red)');
        }
    };

    const searchTargets = async () => {
        const query = searchInput.value.trim();
        if (query.length < 2) {
            setStatus('SUCHBEGRIFF ZU KURZ', 'var(--vgt-orange)');
            return;
        }
        targetSelect.replaceChildren();
        setStatus('SUCHE …', 'var(--vgt-cyan)');
        try {
            const response = await fetch(`${state.API_BASE}${SEARCH_PATH}?q=${encodeURIComponent(query)}`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            const results = Array.isArray(payload.results) ? payload.results.filter(item => item && item.id && item.id !== objectId) : [];
            if (results.length === 0) {
                setStatus('KEINE TREFFER', 'var(--vgt-orange)');
                return;
            }
            for (const result of results) {
                const option = document.createElement('option');
                option.value = result.id;
                option.textContent = `${result.title || '(ohne Titel)'} · ${result.type || '?'} · ${result.id}`;
                targetSelect.appendChild(option);
            }
            setStatus(`${results.length} TREFFER`, 'var(--vgt-cyan)');
        } catch (error) {
            setStatus(`SUCHE FEHLGESCHLAGEN: ${error.message}`, 'var(--vgt-red)');
        }
    };

    const selectedEvidence = () => Array.from(evidenceResults.querySelectorAll('input[type="checkbox"]:checked')).map(checkbox => checkbox.value);

    const searchEvidence = async () => {
        const query = evidenceInput.value.trim();
        if (query.length < 2) {
            setStatus('BELEG-SUCHBEGRIFF ZU KURZ', 'var(--vgt-orange)');
            return;
        }
        evidenceResults.replaceChildren();
        setStatus('SUCHE BELEGE …', 'var(--vgt-cyan)');
        try {
            const response = await fetch(`${state.API_BASE}${SEARCH_PATH}?q=${encodeURIComponent(query)}`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            const results = Array.isArray(payload.results) ? payload.results.filter(item => item && item.id && item.id !== objectId) : [];
            if (results.length === 0) {
                setStatus('KEINE BELEGE GEFUNDEN', 'var(--vgt-orange)');
                return;
            }
            let shown = 0;
            for (const result of results) {
                if (shown >= 8) break;
                const label = document.createElement('label');
                label.style.cssText = 'display:flex; gap:6px; align-items:center; font-size:9px; color:rgba(255,255,255,0.82);';
                const checkbox = document.createElement('input');
                checkbox.type = 'checkbox';
                checkbox.value = result.id;
                const text = document.createElement('span');
                text.style.cssText = 'flex:1; min-width:0;';
                text.textContent = `${result.title || '(ohne Titel)'} · ${result.id}`;
                // A picked evidence title can be corrected before it is linked; only document
                // evidence is editable, because that is the update path the server owns.
                const titleEditor = createTitleEditor({
                    id: result.id,
                    title: result.title || '',
                    type: result.type || '',
                    onSaved: () => {
                        setStatus('TITEL AKTUALISIERT', 'var(--vgt-green)');
                        void searchEvidence();
                        void refresh();
                    },
                    onError: (message) => setStatus(`TITEL NICHT GESPEICHERT: ${message}`, 'var(--vgt-red)')
                });
                label.append(checkbox, text);
                if (titleEditor) label.appendChild(titleEditor);
                evidenceResults.appendChild(label);
                shown += 1;
            }
            setStatus(`${shown} BELEG-KANDIDATEN`, 'var(--vgt-cyan)');
        } catch (error) {
            setStatus(`BELEG-SUCHE FEHLGESCHLAGEN: ${error.message}`, 'var(--vgt-red)');
        }
    };

    const createLink = async () => {
        const target = targetSelect.value;
        if (!target) {
            setStatus('KEIN ZIEL GEWÄHLT', 'var(--vgt-orange)');
            return;
        }
        linkButton.disabled = true;
        setStatus('VERKNÜPFE …', 'var(--vgt-cyan)');
        try {
            const payload = {
                from_id: objectId,
                to_id: target,
                type: typeSelect.value,
                provenance: 'operator',
                note: noteInput.value.trim()
            };
            const evidenceIDs = selectedEvidence();
            if (evidenceIDs.length > 0) payload.evidence_ids = evidenceIDs;
            const response = await fetch(`${state.API_BASE}${RELATIONS_PATH}`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(payload)
            });
            if (!response.ok) throw new Error(await readErrorMessage(response));
            noteInput.value = '';
            evidenceInput.value = '';
            evidenceResults.replaceChildren();
            setStatus('VERKNÜPFT', 'var(--vgt-green)');
            await refresh();
        } catch (error) {
            setStatus(`VERKNÜPFEN FEHLGESCHLAGEN: ${error.message}`, 'var(--vgt-red)');
        } finally {
            linkButton.disabled = false;
        }
    };

    searchButton.addEventListener('click', () => void searchTargets());
    searchInput.addEventListener('keydown', (event) => {
        if (event.key === 'Enter') {
            event.preventDefault();
            void searchTargets();
        }
    });
    linkButton.addEventListener('click', () => void createLink());
    evidenceButton.addEventListener('click', () => void searchEvidence());
    evidenceInput.addEventListener('keydown', (event) => {
        if (event.key === 'Enter') {
            event.preventDefault();
            void searchEvidence();
        }
    });
    void refresh();

    return section;
}
