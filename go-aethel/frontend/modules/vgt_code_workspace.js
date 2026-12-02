// Split from frontend/modules/vgt_code.js (mechanical move; behaviour unchanged).
// Workspace tree, editor, project open/close and tab switching.
import { state } from './state.js';
import { element, codeState, decodeResponse, textBlock, showToast } from './vgt_code_core.js';
import { loadCoderSessions, syncSession, ensureSessionPolling } from './vgt_code_run.js';
import { refreshSecurityMode } from './vgt_code_security.js';
import { showConfirmDialog } from './a11y_dialogs.js';

export async function refreshVGTCode() {
    hydrateCoderModels();
    void refreshSecurityMode();
    if (!codeState.project) {
        try {
            const projResp = await fetch(`${state.API_BASE}/v1/code/workspace/project`, { headers: { Accept: 'application/json' } });
            if (projResp.ok) {
                const proj = await projResp.json();
                if (proj?.active && proj.path) {
                    codeState.project = { name: proj.name || 'Project', path: proj.path };
                    setProjectUI(true);
                }
            }
        } catch (_) {}
    }
    await loadCoderSessions();
    if (codeState.activeSessionID) {
        await syncSession(codeState.activeSessionID, false);
        ensureSessionPolling();
    }
    const tree = element('vgt-code-tree');
    if (!tree) return;
    if (!codeState.project) {
        const message = document.createElement('p');
        message.textContent = 'Select a project to browse files.';
        tree.replaceChildren(message);
        return;
    }
    const loading = document.createElement('div');
    loading.className = 'vgt-code-tree-loading';
    loading.textContent = 'INDEXING AUTHORIZED WORKSPACE…';
    tree.replaceChildren(loading);
    try {
        const payload = await decodeResponse(await fetch(`${state.API_BASE}/v1/code/workspace/tree`, { headers: { Accept: 'application/json' } }), 'Workspace index');
        const fragment = document.createDocumentFragment();
        const count = countFiles(payload.entries || []);
        for (const entry of payload.entries || []) fragment.appendChild(renderTreeEntry(entry, 0));
        if (!count) fragment.appendChild(textBlock('vgt-code-tree-loading', 'Workspace is empty.'));
        tree.replaceChildren(fragment);
        element('vgt-code-tree-count').textContent = `${count}${payload.truncated ? '+' : ''}`;
    } catch (error) {
        tree.replaceChildren(textBlock('vgt-code-tree-error', error.message));
    }
}

export function hydrateCoderModels() {
    const models = Array.isArray(state.modelRegistry) ? state.modelRegistry.filter(model => model?.id) : [];
    populateModelSelect(element('vgt-code-worker-model'), models, 'aethel_coder_worker_model', state.currentModel);
    populateModelSelect(element('vgt-code-orchestrator-model'), models.filter(model => model.supports_tools !== false), 'aethel_coder_orchestrator_model', state.orchestratorModel || state.currentModel);
}

export function populateModelSelect(select, models, storageKey, fallback) {
    if (!select) return;
    const currentIDs = Array.from(select.options).map(option => option.value).filter(Boolean);
    const nextIDs = models.map(model => model.id);
    if (currentIDs.length === nextIDs.length && currentIDs.every((id, index) => id === nextIDs[index])) return;
    const remembered = localStorage.getItem(storageKey);
    const selected = nextIDs.includes(remembered) ? remembered : (nextIDs.includes(fallback) ? fallback : nextIDs[0]);
    const fragment = document.createDocumentFragment();
    for (const model of models) {
        const option = document.createElement('option');
        option.value = model.id;
        option.textContent = `${model.provider || 'Local'} · ${model.name || model.id}`;
        fragment.appendChild(option);
    }
    if (!models.length) {
        const option = document.createElement('option');
        option.disabled = true;
        option.textContent = 'No configured model';
        fragment.appendChild(option);
    }
    select.replaceChildren(fragment);
    if (selected) {
        select.value = selected;
        localStorage.setItem(storageKey, selected);
    }
}

export async function openCodeProject() {
    const selector = window.go?.main?.App?.SelectCodeProject;
    try {
        let result;
        if (typeof selector === 'function') {
            result = await selector();
        } else {
            const enteredPath = window.prompt('Server-Projektpfad für VGT Code eingeben (z. B. /opt/projekt):', '');
            if (!enteredPath || !enteredPath.trim()) return;
            const resp = await fetch(`${state.API_BASE}/v1/code/workspace/project`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
                body: JSON.stringify({ path: enteredPath.trim() }),
            });
            result = await decodeResponse(resp, 'Project selection');
        }
        if (!result || result.status === 'cancelled') return;
        if (result.status !== 'success' || !result.path) throw new Error(result.message || 'Project selection failed.');
        codeState.project = { name: result.name || 'Project', path: result.path };
        codeState.activePath = '';
        codeState.originalContent = '';
        setProjectUI(true);
        startNewCodeConversation();
        await refreshVGTCode();
    } catch (error) { showToast(error.message, 'error'); }
}

export async function closeCodeProject() {
    if (isDirty()) {
        const confirmed = await showConfirmDialog({
            title: 'Projekt schließen',
            message: 'Projekt schließen und ungespeicherte Änderungen verwerfen?',
            confirmLabel: 'Schließen & verwerfen',
            cancelLabel: 'Abbrechen',
        });
        if (!confirmed) return;
    }
    codeState.project = null;
    codeState.activePath = '';
    const closer = window.go?.main?.App?.CloseCodeProject;
    if (typeof closer === 'function') {
        await closer().catch(error => console.warn('Project close binding failed', error));
    } else {
        await fetch(`${state.API_BASE}/v1/code/workspace/project`, { method: 'DELETE' }).catch(() => {});
    }
    setProjectUI(false);
}

export function setProjectUI(active) {
    const name = active ? codeState.project.name : 'No project open';
    element('vgt-code-project-name').textContent = name;
    element('vgt-code-env-project').textContent = active ? name : 'No local project';
    element('vgt-code-access-state').textContent = active ? 'READ / WRITE' : 'NONE';
    element('vgt-code-empty').classList.toggle('hidden', active);
    element('vgt-code-chat-pane').classList.toggle('hidden', !active);
    element('vgt-code-close-project').disabled = !active;
    element('vgt-code-refresh').disabled = !active;
    element('vgt-code-run').disabled = !active;
    if (!active) {
        switchCodeTab('chat');
        element('vgt-code-active-file').textContent = 'Conversation';
        element('vgt-code-tree-count').textContent = '0';
        refreshVGTCode();
    }
}

export function switchCodeTab(tab) {
    document.querySelectorAll('#vgt-code-tabs [data-code-tab]').forEach(button => button.classList.toggle('active', button.dataset.codeTab === tab));
    const hasContent = Boolean(codeState.project) || Boolean(codeState.activeSessionID) || Boolean(codeState.currentSession);
    element('vgt-code-empty').classList.toggle('hidden', hasContent || tab !== 'chat');
    element('vgt-code-chat-pane').classList.toggle('hidden', !hasContent || tab !== 'chat');
    element('vgt-code-editor-pane').classList.toggle('hidden', tab !== 'editor');
    element('vgt-code-plan-pane').classList.toggle('hidden', tab !== 'plan');
    element('vgt-code-diff-pane').classList.toggle('hidden', tab !== 'diff');
    element('view-agent')?.classList.toggle('hidden', tab !== 'team');
}

export function startNewCodeConversation() {
    if (!codeState.project) return;
    codeState.conversationSequence++;
    codeState.activeSessionID = '';
    codeState.displayedSessionID = '';
    element('vgt-code-objective').value = '';
    const welcome = document.createElement('div');
    welcome.className = 'vgt-code-welcome';
    const title = document.createElement('strong');
    title.textContent = `New task in ${codeState.project.name}`;
    const detail = document.createElement('span');
    detail.textContent = 'Describe the outcome. VGT Code will inspect, implement and verify it in the background.';
    welcome.append(title, detail);
    element('vgt-code-chat-messages').replaceChildren(welcome);
    switchCodeTab('chat');
    element('vgt-code-objective').focus();
}

export function countFiles(entries) { return entries.reduce((count, entry) => count + (entry.kind === 'file' ? 1 : countFiles(entry.children || [])), 0); }

export function renderTreeEntry(entry, depth) {
    const wrapper = document.createElement('div');
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'vgt-code-tree-item';
    button.dataset.kind = entry.kind;
    button.dataset.path = entry.path;
    button.style.paddingLeft = `${7 + Math.min(depth, 8) * 11}px`;
    const icon = document.createElement('span');
    icon.className = 'vgt-code-tree-icon';
    icon.textContent = entry.kind === 'directory' ? '▾' : fileGlyph(entry.name);
    const name = document.createElement('span');
    name.textContent = entry.name;
    button.append(icon, name);
    wrapper.appendChild(button);
    if (entry.kind === 'directory') {
        const children = document.createElement('div');
        children.className = 'vgt-code-tree-children';
        for (const child of entry.children || []) children.appendChild(renderTreeEntry(child, depth + 1));
        button.addEventListener('click', () => { children.hidden = !children.hidden; icon.textContent = children.hidden ? '▸' : '▾'; });
        wrapper.appendChild(children);
    } else button.addEventListener('click', () => openCodeFile(entry.path, button));
    return wrapper;
}

export function fileGlyph(name) {
    const extension = name.includes('.') ? name.split('.').pop().toLowerCase() : '';
    if (['js', 'ts', 'jsx', 'tsx'].includes(extension)) return '◆';
    if (['go', 'rs', 'py', 'java', 'cs'].includes(extension)) return '◇';
    if (['json', 'yaml', 'yml', 'toml'].includes(extension)) return '≡';
    return '·';
}

export async function openCodeFile(path, button) {
    if (!path || !codeState.project) return showToast('Open the matching project before reading this file.', 'error');
    if (isDirty()) {
        const confirmed = await showConfirmDialog({
            title: 'Ungespeicherte Änderungen',
            message: 'Ungespeicherte Änderungen verwerfen und neue Datei laden?',
            confirmLabel: 'Verwerfen & öffnen',
            cancelLabel: 'Abbrechen',
        });
        if (!confirmed) return;
    }
    setFileStatus('LOADING');
    try {
        const payload = await decodeResponse(await fetch(`${state.API_BASE}/v1/code/workspace/file?path=${encodeURIComponent(path)}`, { headers: { Accept: 'application/json' } }), 'File read');
        codeState.activePath = payload.path;
        codeState.originalContent = payload.content;
        const editor = element('vgt-code-content');
        editor.value = payload.content;
        editor.disabled = false;
        document.querySelectorAll('.vgt-code-tree-item.active').forEach(node => node.classList.remove('active'));
        button?.classList.add('active');
        element('vgt-code-active-file').textContent = payload.path;
        element('vgt-code-editor-title').textContent = payload.path;
        syncEditorMetrics();
        updateDirtyState();
        switchCodeTab('editor');
    } catch (error) { setFileStatus('READ FAILED'); showToast(error.message, 'error'); }
}

export async function saveActiveFile() {
    const editor = element('vgt-code-content');
    if (!codeState.activePath || !editor || editor.disabled || !isDirty()) return;
    setFileStatus('SNAPSHOTTING');
    element('vgt-code-save').disabled = true;
    try {
        const payload = await decodeResponse(await fetch(`${state.API_BASE}/v1/code/workspace/file`, {
            method: 'PUT', headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
            body: JSON.stringify({ path: codeState.activePath, content: editor.value }),
        }), 'File save');
        codeState.originalContent = editor.value;
        updateDirtyState();
        showToast(`Saved with recovery snapshot ${payload.snapshot_id}`, 'success');
        if (codeState.activeSessionID) await syncSession(codeState.activeSessionID, false);
    } catch (error) { setFileStatus('SAVE FAILED'); showToast(error.message, 'error'); element('vgt-code-save').disabled = false; }
}

export function isDirty() { const editor = element('vgt-code-content'); return Boolean(codeState.activePath && editor && editor.value !== codeState.originalContent); }
export function updateDirtyState() { const dirty = isDirty(); element('vgt-code-save').disabled = !dirty; setFileStatus(dirty ? 'MODIFIED' : (codeState.activePath ? 'SAVED' : 'READ ONLY')); }
export function setFileStatus(value) { if (element('vgt-code-file-state')) element('vgt-code-file-state').textContent = value; }
export function syncEditorMetrics() {
    const editor = element('vgt-code-content');
    if (!editor) return;
    const count = Math.max(1, editor.value.split('\n').length);
    element('vgt-code-lines').textContent = Array.from({ length: count }, (_, index) => index + 1).join('\n');
    const prefix = editor.value.slice(0, editor.selectionStart);
    const line = prefix.split('\n').length;
    element('vgt-code-position').textContent = `LN ${line} · COL ${prefix.length - prefix.lastIndexOf('\n')}`;
}

export function appendChatMessage(role, content) {
    const message = document.createElement('div');
    message.className = `vgt-code-message ${role}`;
    message.textContent = content;
    element('vgt-code-chat-messages')?.appendChild(message);
    if (element('vgt-code-chat-messages')) element('vgt-code-chat-messages').scrollTop = element('vgt-code-chat-messages').scrollHeight;
}
export function renderReport(text, failed) { const report = element('vgt-code-run-report'); if (report) { report.textContent = text; report.classList.toggle('error', failed); } }
export function setRunState(value) { if (element('vgt-code-run-state')) element('vgt-code-run-state').textContent = value; }
