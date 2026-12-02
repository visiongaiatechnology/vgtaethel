// Split from frontend/modules/vgt_code.js (mechanical move; behaviour unchanged).
// Coder run surfaces: event list, changed files, validations and live bar.
import { element, TERMINAL, codeState, textBlock, formatDuration } from './vgt_code_core.js';
import { openDiff } from './vgt_code_diff.js';

export function renderEvents(events) {
    const list = element('vgt-code-event-list');
    if (!list) return;
    const fragment = document.createDocumentFragment();
    for (const event of events.slice(-200)) {
        const detail = document.createElement('details');
        detail.className = `vgt-code-event ${String(event.status || '').toLowerCase()}`;
        const summary = document.createElement('summary');
        const type = document.createElement('span');
        type.className = 'vgt-code-event-seq';
        type.textContent = event.type || 'EVENT';
        const title = document.createElement('span');
        title.className = 'vgt-code-event-name';
        title.textContent = event.title || event.type || 'Event';
        const status = document.createElement('span');
        status.className = 'vgt-code-event-status';
        status.textContent = event.status || '';
        summary.append(type, title, status);
        const body = document.createElement('pre');
        body.textContent = [event.summary, event.path && `PATH: ${event.path}`, event.command && `COMMAND: ${event.command}`].filter(Boolean).join('\n');
        detail.append(summary, body);
        fragment.appendChild(detail);
    }
    if (!events.length) fragment.appendChild(textBlock('vgt-code-empty-event', 'Run accepted. Waiting for the first durable event.'));
    list.replaceChildren(fragment);
}

export function scopedChanges(session) {
    if (!session) return [];
    if (codeState.scope === 'WORKTREE') return session.worktree_files || [];
    if (codeState.scope === 'BRANCH') return session.branch_files || [];
    return session.changed_files || [];
}

export function renderChanges(session) {
    const list = element('vgt-code-changes');
    if (!list) return;
    const files = scopedChanges(session);
    const additions = files.reduce((sum, file) => sum + (file.additions || 0), 0);
    const deletions = files.reduce((sum, file) => sum + (file.deletions || 0), 0);
    element('vgt-code-changes-summary').textContent = `${files.length} files · +${additions} -${deletions}`;
    const fragment = document.createDocumentFragment();
    for (const file of files) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'vgt-code-change';
        const status = document.createElement('b');
        status.textContent = file.status?.slice(0, 1) || 'M';
        const path = document.createElement('span');
        path.textContent = file.path;
        const stats = document.createElement('small');
        stats.textContent = file.binary ? 'BINARY' : `+${file.additions || 0} -${file.deletions || 0}`;
        button.append(status, path, stats);
        button.addEventListener('click', () => openDiff(file.path));
        fragment.appendChild(button);
    }
    if (!files.length) fragment.appendChild(textBlock('', 'No repository changes.'));
    list.replaceChildren(fragment);
}

export function renderValidations(results) {
    const list = element('vgt-code-validation');
    if (!list) return;
    const fragment = document.createDocumentFragment();
    for (const result of results) {
        const row = document.createElement('details');
        row.className = `vgt-code-validation-row ${String(result.status).toLowerCase()}`;
        const summary = document.createElement('summary');
        summary.textContent = `${result.status} · ${result.name}`;
        const output = document.createElement('pre');
        output.textContent = [result.command, result.output].filter(Boolean).join('\n');
        row.append(summary, output);
        fragment.appendChild(row);
    }
    if (!results.length) fragment.appendChild(textBlock('', 'No validation results.'));
    list.replaceChildren(fragment);
}

export function renderLiveBar(session) {
    const stats = session.stats || {};
    const active = !TERMINAL.has(session.status);
    element('vgt-code-livebar').classList.toggle('hidden', !active && !stats.files_changed);
    element('vgt-code-live-state').textContent = session.status;
    element('vgt-code-live-files').textContent = String(stats.files_changed || 0);
    element('vgt-code-live-added').textContent = `+${stats.lines_added || 0}`;
    element('vgt-code-live-deleted').textContent = `-${stats.lines_deleted || 0}`;
    element('vgt-code-live-tests').textContent = `${stats.tests_passed || 0} / ${stats.tests_failed || 0}`;
    element('vgt-code-live-elapsed').textContent = formatDuration(stats.duration_ms || session.duration_ms || 0);
}
