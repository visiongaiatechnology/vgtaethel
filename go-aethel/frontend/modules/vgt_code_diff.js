// Split from frontend/modules/vgt_code.js (mechanical move; behaviour unchanged).
// Diff viewer, diff navigation and coder keyboard shortcuts.
import { state } from './state.js';
import { element, codeState, decodeResponse, textBlock, showToast } from './vgt_code_core.js';
import { scopedChanges } from './vgt_code_render.js';
import { switchCodeTab } from './vgt_code_workspace.js';

export async function openDiff(path) {
    if (!codeState.activeSessionID || !path) return;
    try {
        const url = `${state.API_BASE}/v1/coder/sessions/${encodeURIComponent(codeState.activeSessionID)}/diff?path=${encodeURIComponent(path)}&scope=${encodeURIComponent(codeState.scope)}`;
        codeState.activeDiff = await decodeResponse(await fetch(url, { headers: { Accept: 'application/json' } }), 'Diff');
        codeState.activeDiffPath = path;
        element('vgt-code-diff-title').textContent = `${codeState.activeDiff.status} · ${path}`;
        renderDiff();
        switchCodeTab('diff');
    } catch (error) { showToast(error.message, 'error'); }
}

export function setDiffMode(mode) {
    codeState.diffMode = mode;
    element('vgt-code-diff-unified').classList.toggle('active', mode === 'unified');
    element('vgt-code-diff-split').classList.toggle('active', mode === 'split');
    renderDiff();
}

export function renderDiff() {
    const container = element('vgt-code-diff-content');
    const diff = codeState.activeDiff;
    if (!container || !diff) return;
    if (diff.binary) return container.replaceChildren(textBlock('vgt-code-diff-empty', 'Binary file changed. Text diff is unavailable.'));
    const fragment = document.createDocumentFragment();
    for (const hunk of diff.hunks || []) {
        const section = document.createElement('section');
        const header = document.createElement('div');
        header.className = 'vgt-code-diff-hunk';
        header.textContent = hunk.header;
        section.appendChild(header);
        if (codeState.diffMode === 'split') section.appendChild(renderSplitLines(hunk.lines || []));
        else for (const line of hunk.lines || []) section.appendChild(renderUnifiedLine(line));
        fragment.appendChild(section);
    }
    if (!(diff.hunks || []).length) fragment.appendChild(textBlock('vgt-code-diff-empty', 'No textual changes in this scope.'));
    container.replaceChildren(fragment);
}

export function renderUnifiedLine(line) {
    const row = document.createElement('div');
    row.className = `vgt-code-diff-line ${line.kind}`;
    const oldNumber = document.createElement('span'); oldNumber.textContent = line.old_number || '';
    const newNumber = document.createElement('span'); newNumber.textContent = line.new_number || '';
    const code = document.createElement('code'); code.textContent = `${line.kind === 'added' ? '+' : line.kind === 'deleted' ? '-' : ' '}${line.content}`;
    row.append(oldNumber, newNumber, code);
    return row;
}

export function renderSplitLines(lines) {
    const grid = document.createElement('div');
    grid.className = 'vgt-code-diff-split-grid';
    let index = 0;
    while (index < lines.length) {
        const left = lines[index]?.kind === 'deleted' ? lines[index++] : null;
        const right = lines[index]?.kind === 'added' ? lines[index++] : (left ? null : lines[index++]);
        grid.append(renderSplitCell(left, 'deleted'), renderSplitCell(right, right?.kind || 'context'));
    }
    return grid;
}

export function renderSplitCell(line, kind) {
    const cell = document.createElement('div');
    cell.className = `vgt-code-diff-cell ${kind}`;
    const number = document.createElement('span');
    number.textContent = line ? String(kind === 'deleted' ? line.old_number || '' : line.new_number || '') : '';
    const code = document.createElement('code');
    code.textContent = line?.content || '';
    cell.append(number, code);
    return cell;
}

export function navigateDiff(direction) {
    const files = scopedChanges(codeState.currentSession);
    if (!files.length) return;
    const index = Math.max(0, files.findIndex(file => file.path === codeState.activeDiffPath));
    openDiff(files[(index + direction + files.length) % files.length].path);
}

export function askCoderAboutDiff() {
    if (!codeState.activeDiffPath) return;
    element('vgt-code-objective').value = `Review the changes in ${codeState.activeDiffPath}. Check correctness, edge cases, security and tests, then implement any required fixes.`;
    switchCodeTab('chat');
    element('vgt-code-objective').focus();
}

export function handleCoderShortcut(event) {
    const codeView = element('view-code');
    if (!codeView || codeView.classList.contains('hidden')) return;
    if ((event.ctrlKey || event.metaKey) && event.shiftKey && event.key.toLowerCase() === 'd') {
        event.preventDefault();
        const first = scopedChanges(codeState.currentSession)[0];
        if (first) openDiff(first.path);
    } else if (event.key === 'Escape' && !element('vgt-code-diff-pane').classList.contains('hidden')) switchCodeTab('plan');
    else if (!['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement?.tagName) && event.key.toLowerCase() === 'n') navigateDiff(1);
    else if (!['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement?.tagName) && event.key.toLowerCase() === 'p') navigateDiff(-1);
}
