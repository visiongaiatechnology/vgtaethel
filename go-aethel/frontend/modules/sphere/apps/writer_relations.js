// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/writer_relations.js
// Purpose: The Writer's relation panel — typed, evidence-tied links between documents.
//
// This is the UI half of SPH-034. Before it, a document could only carry scalar id lists;
// a link had no meaning, no provenance and no evidence. The panel reads and creates
// relations through /v1/sphere/relations; the edge itself is stored by the Go engine as a
// first-class object.
//
// Evidence is a set of documents picked from the Writer's own document rail. Every evidence
// id is shown with its stored title, resolved through the metadata-only object lookup so a
// document renamed elsewhere is still named correctly, and a document title can be corrected
// inline through the existing document update route.
//
// No data is invented: an empty graph says so, an absent confidence says UNBEWERTET, and a
// failed request is reported instead of leaving a stale list on screen.

import { state } from '../../state.js';
import { createTitleEditor, resolveObjectTitles } from '../object_titles.js';

const RELATIONS_PATH = '/v1/sphere/relations';
const MAX_EVIDENCE_DOCUMENTS = 8;

export const RELATION_TYPE_OPTIONS = [
    { value: 'supports', label: 'stützt' },
    { value: 'cites', label: 'zitiert' },
    { value: 'mentions', label: 'nennt' },
    { value: 'contradicts', label: 'widerspricht' },
    { value: 'relates_to', label: 'bezieht sich auf' },
];

const CONFIDENCE_LABELS = {
    HIGH: 'HOCH',
    MEDIUM: 'MITTEL',
    LOW: 'NIEDRIG',
    UNASSESSED: 'UNBEWERTET',
};

function relationTypeLabel(value) {
    const option = RELATION_TYPE_OPTIONS.find((entry) => entry.value === value);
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

/**
 * Mount the relation panel for the Writer.
 *
 * @param {HTMLElement} host container the panel is rendered into
 * @param {() => ({id?: string, title?: string}|null)} getActiveDocument
 * @param {() => Array<{id: string, title?: string}>} getKnownDocuments
 * @returns {{refresh: () => Promise<void>}}
 */
export function mountWriterRelations(host, getActiveDocument, getKnownDocuments) {
    if (!host) return { refresh: async () => {} };

    const section = document.createElement('section');
    section.id = 'sphere-writer-relations';
    section.setAttribute('aria-label', 'Dokumentverknüpfungen');
    section.style.cssText = 'display:flex; flex-direction:column; gap:6px; padding:8px 10px; background:rgba(0,0,0,0.28); border:1px solid rgba(255,255,255,0.08); border-radius:8px; max-height:240px; overflow-y:auto;';

    const head = document.createElement('div');
    head.style.cssText = 'display:flex; justify-content:space-between; align-items:center; gap:8px;';

    const title = document.createElement('strong');
    title.style.cssText = 'font-size:10px; color:var(--vgt-purple); letter-spacing:0.05em;';
    title.textContent = 'VERKNÜPFUNGEN // BELEGT';

    const status = document.createElement('span');
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    status.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';

    head.append(title, status);

    const list = document.createElement('div');
    list.style.cssText = 'display:flex; flex-direction:column; gap:4px;';

    const form = document.createElement('div');
    form.style.cssText = 'display:flex; gap:6px; align-items:center; flex-wrap:wrap;';

    const targetSelect = document.createElement('select');
    targetSelect.setAttribute('aria-label', 'Zieldokument');
    targetSelect.style.cssText = 'flex:1; min-width:120px; background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:2px 4px;';

    const typeSelect = document.createElement('select');
    typeSelect.setAttribute('aria-label', 'Beziehungstyp');
    typeSelect.style.cssText = 'background:rgba(0,0,0,0.5); color:#fff; border:1px solid rgba(255,255,255,0.15); border-radius:4px; font-size:10px; padding:2px 4px;';
    for (const option of RELATION_TYPE_OPTIONS) {
        const element = document.createElement('option');
        element.value = option.value;
        element.textContent = option.label;
        typeSelect.appendChild(element);
    }

    const linkButton = document.createElement('button');
    linkButton.type = 'button';
    linkButton.className = 'cyber-button';
    linkButton.style.cssText = 'font-size:9px; padding:2px 8px; width:auto; background:rgba(138,43,226,0.16); border:1px solid var(--vgt-purple); color:var(--vgt-purple); cursor:pointer;';
    linkButton.textContent = 'VERKNÜPFEN';

    form.append(targetSelect, typeSelect, linkButton);

    // Evidence picker: the documents of this Writer, never free-text ids. A link can only
    // claim evidence that exists, so the checkboxes are rebuilt from the rail on every refresh.
    const evidenceSection = document.createElement('div');
    evidenceSection.style.cssText = 'display:flex; flex-direction:column; gap:4px; border-top:1px solid rgba(255,255,255,0.06); padding-top:6px;';

    const evidenceHead = document.createElement('div');
    evidenceHead.style.cssText = 'display:flex; justify-content:space-between; align-items:baseline; gap:8px;';

    const evidenceTitle = document.createElement('strong');
    evidenceTitle.style.cssText = 'font-size:9px; color:var(--vgt-cyan); letter-spacing:0.04em;';
    evidenceTitle.textContent = 'BELEGE // DOKUMENTE';

    const evidenceStatus = document.createElement('span');
    evidenceStatus.setAttribute('role', 'status');
    evidenceStatus.setAttribute('aria-live', 'polite');
    evidenceStatus.style.cssText = 'font-size:8px; color:var(--vgt-text-dim);';
    evidenceStatus.textContent = `max. ${MAX_EVIDENCE_DOCUMENTS}`;

    evidenceHead.append(evidenceTitle, evidenceStatus);

    const evidenceList = document.createElement('div');
    evidenceList.style.cssText = 'display:flex; flex-direction:column; gap:2px; max-height:100px; overflow-y:auto;';

    evidenceSection.append(evidenceHead, evidenceList);

    section.append(head, list, form, evidenceSection);
    host.replaceChildren(section);

    const selectedEvidenceIDs = new Set();

    const setStatus = (text, color) => {
        status.textContent = text;
        status.style.color = color || 'var(--vgt-text-dim)';
    };

    const knownTitle = (id) => {
        const documents = typeof getKnownDocuments === 'function' ? getKnownDocuments() : [];
        const match = Array.isArray(documents) ? documents.find((document) => document && document.id === id) : null;
        return match && match.title ? match.title : id;
    };

    const knownDocuments = () => {
        const documents = typeof getKnownDocuments === 'function' ? getKnownDocuments() : [];
        return Array.isArray(documents) ? documents.filter((document) => document && document.id) : [];
    };

    const updateEvidenceStatus = () => {
        evidenceStatus.textContent = selectedEvidenceIDs.size > 0
            ? `${selectedEvidenceIDs.size} AUSGEWÄHLT`
            : `max. ${MAX_EVIDENCE_DOCUMENTS}`;
    };

    const populateTargets = (active) => {
        const documents = knownDocuments();
        const previous = targetSelect.value;
        targetSelect.replaceChildren();
        const candidates = documents.filter((document) => document.id !== (active && active.id));
        if (candidates.length === 0) {
            const empty = document.createElement('option');
            empty.value = '';
            empty.textContent = 'Kein weiteres Dokument';
            targetSelect.appendChild(empty);
            targetSelect.disabled = true;
            linkButton.disabled = true;
            return;
        }
        targetSelect.disabled = false;
        linkButton.disabled = false;
        // "candidate", not "document": a loop variable named document shadows the DOM document
        // and made createElement a runtime error whenever a second document existed.
        for (const candidate of candidates) {
            const option = document.createElement('option');
            option.value = candidate.id;
            option.textContent = candidate.title || candidate.id;
            targetSelect.appendChild(option);
        }
        if (candidates.some((document) => document.id === previous)) {
            targetSelect.value = previous;
        }
    };

    const populateEvidence = (active) => {
        const candidates = knownDocuments().filter((document) => document.id !== (active && active.id));
        const available = new Set(candidates.map((document) => document.id));
        for (const id of [...selectedEvidenceIDs]) {
            if (!available.has(id)) selectedEvidenceIDs.delete(id);
        }
        evidenceList.replaceChildren();
        if (candidates.length === 0) {
            const empty = document.createElement('span');
            empty.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';
            empty.textContent = 'Kein weiteres Dokument als Beleg verfügbar.';
            evidenceList.appendChild(empty);
            updateEvidenceStatus();
            return;
        }
        for (const candidate of candidates.slice(0, MAX_EVIDENCE_DOCUMENTS)) {
            const label = document.createElement('label');
            label.style.cssText = 'display:flex; gap:6px; align-items:center; font-size:9px; color:rgba(255,255,255,0.82);';

            const checkbox = document.createElement('input');
            checkbox.type = 'checkbox';
            checkbox.value = candidate.id;
            checkbox.checked = selectedEvidenceIDs.has(candidate.id);
            checkbox.addEventListener('change', () => {
                if (checkbox.checked) {
                    if (selectedEvidenceIDs.size >= MAX_EVIDENCE_DOCUMENTS) {
                        checkbox.checked = false;
                        setStatus(`MAX. ${MAX_EVIDENCE_DOCUMENTS} BELEGE`, 'var(--vgt-orange)');
                        return;
                    }
                    selectedEvidenceIDs.add(candidate.id);
                } else {
                    selectedEvidenceIDs.delete(candidate.id);
                }
                updateEvidenceStatus();
            });

            const text = document.createElement('span');
            text.style.cssText = 'flex:1; min-width:0; overflow:hidden; text-overflow:ellipsis; white-space:nowrap;';
            text.textContent = candidate.title || candidate.id;
            if (candidate.title) text.title = candidate.title;

            // The rail document is the shared in-memory record the Writer renders; updating its
            // title keeps the rail coherent after a rename that was already committed to disk.
            const titleEditor = createTitleEditor({
                id: candidate.id,
                title: candidate.title || '',
                type: 'document',
                onSaved: (savedTitle) => {
                    candidate.title = savedTitle;
                    setStatus('TITEL AKTUALISIERT', 'var(--vgt-green)');
                    void refresh();
                },
                onError: (message) => setStatus(`TITEL NICHT GESPEICHERT: ${message}`, 'var(--vgt-red)'),
            });
            label.append(checkbox, text);
            if (titleEditor) label.appendChild(titleEditor);
            evidenceList.appendChild(label);
        }
        updateEvidenceStatus();
    };

    const evidenceEntries = (evidenceIDs, titles) => {
        const evidenceBox = document.createElement('span');
        evidenceBox.style.cssText = 'display:flex; flex-wrap:wrap; gap:4px; align-items:center; font-size:8px; color:var(--vgt-cyan);';
        const chip = document.createElement('span');
        chip.textContent = `${evidenceIDs.length} BELEG${evidenceIDs.length === 1 ? '' : 'E'}`;
        evidenceBox.appendChild(chip);
        for (const evidenceID of evidenceIDs) {
            const entry = document.createElement('span');
            entry.style.cssText = 'display:inline-flex; gap:3px; align-items:center;';
            const resolved = titles.get(evidenceID) || null;
            const evidenceTitleText = resolved && resolved.title ? resolved.title : '';
            entry.textContent = evidenceTitleText ? `${evidenceTitleText} · ${evidenceID}` : evidenceID;
            if (evidenceTitleText) entry.title = evidenceID;
            const titleEditor = createTitleEditor({
                id: evidenceID,
                title: evidenceTitleText,
                type: resolved ? resolved.type : '',
                onSaved: () => {
                    setStatus('TITEL AKTUALISIERT', 'var(--vgt-green)');
                    void refresh();
                },
                onError: (message) => setStatus(`TITEL NICHT GESPEICHERT: ${message}`, 'var(--vgt-red)'),
            });
            if (titleEditor) entry.appendChild(titleEditor);
            evidenceBox.appendChild(entry);
        }
        return evidenceBox;
    };

    const renderRelations = (relations, active, titles) => {
        list.replaceChildren();
        if (!relations.length) {
            setStatus('Keine Verknüpfungen erfasst.');
            return;
        }
        setStatus(`${relations.length} Verknüpfung${relations.length === 1 ? '' : 'en'}`);
        for (const relation of relations) {
            const row = document.createElement('article');
            row.style.cssText = 'display:flex; gap:6px; align-items:baseline; flex-wrap:wrap; font-size:10px; color:rgba(255,255,255,0.82); border-left:2px solid rgba(138,43,226,0.5); padding-left:6px;';

            const partnerID = relation.from_id === active.id ? relation.to_id : relation.from_id;
            const direction = document.createElement('span');
            direction.style.cssText = 'color:var(--vgt-purple); white-space:nowrap;';
            direction.textContent = relation.from_id === active.id ? '→' : '←';

            const partner = document.createElement('strong');
            partner.style.color = '#fff';
            const resolvedPartner = titles.get(partnerID) || null;
            partner.textContent = resolvedPartner && resolvedPartner.title ? resolvedPartner.title : knownTitle(partnerID);
            if (resolvedPartner && resolvedPartner.title) partner.title = partnerID;

            const meta = document.createElement('span');
            meta.style.cssText = 'color:var(--vgt-text-dim);';
            meta.textContent = `${relationTypeLabel(relation.type)} · ${confidenceLabel(relation.confidence)}${relation.note ? ' · ' + relation.note : ''}`;

            row.append(direction, partner, meta);
            const evidenceIDs = Array.isArray(relation.evidence_ids) ? relation.evidence_ids : [];
            if (evidenceIDs.length > 0) {
                row.appendChild(evidenceEntries(evidenceIDs, titles));
            }
            list.appendChild(row);
        }
    };

    const resetEvidence = () => {
        selectedEvidenceIDs.clear();
        updateEvidenceStatus();
    };

    const refresh = async () => {
        const active = typeof getActiveDocument === 'function' ? getActiveDocument() : null;
        if (!active || !active.id) {
            list.replaceChildren();
            form.style.display = 'none';
            evidenceSection.style.display = 'none';
            setStatus('Kein Dokument geöffnet.');
            return;
        }
        form.style.display = 'flex';
        evidenceSection.style.display = 'flex';
        populateTargets(active);
        populateEvidence(active);
        try {
            const response = await fetch(`${state.API_BASE}${RELATIONS_PATH}?object=${encodeURIComponent(active.id)}`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            const relations = Array.isArray(payload.relations) ? payload.relations : [];
            const lookupIDs = [];
            for (const relation of relations) {
                lookupIDs.push(relation.from_id === active.id ? relation.to_id : relation.from_id);
                for (const evidenceID of Array.isArray(relation.evidence_ids) ? relation.evidence_ids : []) {
                    lookupIDs.push(evidenceID);
                }
            }
            const titles = await resolveObjectTitles(lookupIDs);
            renderRelations(relations, active, titles);
        } catch (error) {
            list.replaceChildren();
            setStatus(`NICHT GELADEN: ${error.message}`, 'var(--vgt-red)');
        }
    };

    linkButton.addEventListener('click', async () => {
        const active = typeof getActiveDocument === 'function' ? getActiveDocument() : null;
        if (!active || !active.id) {
            setStatus('Kein Dokument geöffnet.', 'var(--vgt-red)');
            return;
        }
        const target = targetSelect.value;
        if (!target) {
            setStatus('Kein Zieldokument ausgewählt.', 'var(--vgt-red)');
            return;
        }
        linkButton.disabled = true;
        setStatus('VERKNÜPFE …', 'var(--vgt-cyan)');
        try {
            const payload = {
                from_id: active.id,
                to_id: target,
                type: typeSelect.value,
                provenance: 'operator',
            };
            if (selectedEvidenceIDs.size > 0) payload.evidence_ids = [...selectedEvidenceIDs];
            const response = await fetch(`${state.API_BASE}${RELATIONS_PATH}`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify(payload),
            });
            if (!response.ok) throw new Error(await readErrorMessage(response));
            resetEvidence();
            setStatus('VERKNÜPFT', 'var(--vgt-green)');
            await refresh();
        } catch (error) {
            setStatus(`NICHT VERKNÜPFT: ${error.message}`, 'var(--vgt-red)');
        } finally {
            linkButton.disabled = false;
        }
    });

    void refresh();
    return { refresh };
}
