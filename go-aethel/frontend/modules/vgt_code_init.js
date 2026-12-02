// Split from frontend/modules/vgt_code.js (mechanical move; behaviour unchanged).
// VGT Code mount: binds the workspace controls and keyboard shortcuts once.
import { state } from './state.js';
import { element, codeState } from './vgt_code_core.js';
import { refreshVGTCode, saveActiveFile, openCodeProject, closeCodeProject, startNewCodeConversation, setProjectUI, hydrateCoderModels, switchCodeTab, openCodeFile, syncEditorMetrics, updateDirtyState } from './vgt_code_workspace.js';
import { startCodeRun, stopCodeRun, loadCoderSessions } from './vgt_code_run.js';
import { initVGTStatusPanel } from './vgt_code_status.js';
import { toggleSecurityMode, refreshSecurityMode } from './vgt_code_security.js';
import { setDiffMode, navigateDiff, askCoderAboutDiff, handleCoderShortcut } from './vgt_code_diff.js';
import { renderChanges } from './vgt_code_render.js';

export function initVGTCode() {
    if (codeState.initialized) return;
    codeState.initialized = true;
    element('vgt-code-refresh')?.addEventListener('click', refreshVGTCode);
    element('vgt-code-save')?.addEventListener('click', saveActiveFile);
    element('vgt-code-run')?.addEventListener('click', startCodeRun);
    element('vgt-code-stop')?.addEventListener('click', stopCodeRun);
    element('vgt-code-exit-focus')?.addEventListener('click', () => window.switchMode?.('core'));
    element('vgt-code-open-runs')?.addEventListener('click', () => window.switchMode?.('tasks'));
    element('vgt-code-open-project')?.addEventListener('click', openCodeProject);
    element('vgt-code-empty-open')?.addEventListener('click', openCodeProject);
    element('vgt-code-close-project')?.addEventListener('click', closeCodeProject);
    element('vgt-code-new-conversation')?.addEventListener('click', startNewCodeConversation);
    element('vgt-code-mode-toggle')?.addEventListener('click', toggleSecurityMode);
    element('vgt-code-tabs')?.addEventListener('click', event => {
        const button = event.target.closest('[data-code-tab]');
        if (button) switchCodeTab(button.dataset.codeTab);
    });
    element('vgt-code-scope')?.addEventListener('click', event => {
        const button = event.target.closest('[data-scope]');
        if (!button) return;
        codeState.scope = button.dataset.scope;
        document.querySelectorAll('#vgt-code-scope [data-scope]').forEach(item => item.classList.toggle('active', item === button));
        renderChanges(codeState.currentSession);
    });
    element('vgt-code-worker-model')?.addEventListener('change', event => localStorage.setItem('aethel_coder_worker_model', event.target.value));
    element('vgt-code-orchestrator-model')?.addEventListener('change', event => localStorage.setItem('aethel_coder_orchestrator_model', event.target.value));
    element('vgt-code-diff-unified')?.addEventListener('click', () => setDiffMode('unified'));
    element('vgt-code-diff-split')?.addEventListener('click', () => setDiffMode('split'));
    element('vgt-code-diff-prev')?.addEventListener('click', () => navigateDiff(-1));
    element('vgt-code-diff-next')?.addEventListener('click', () => navigateDiff(1));
    element('vgt-code-diff-open')?.addEventListener('click', () => openCodeFile(codeState.activeDiffPath));
    element('vgt-code-diff-ask')?.addEventListener('click', askCoderAboutDiff);
    const editor = element('vgt-code-content');
    editor?.addEventListener('input', () => { syncEditorMetrics(); updateDirtyState(); });
    editor?.addEventListener('scroll', () => { if (element('vgt-code-lines')) element('vgt-code-lines').scrollTop = editor.scrollTop; });
    editor?.addEventListener('click', syncEditorMetrics);
    editor?.addEventListener('keyup', syncEditorMetrics);
    editor?.addEventListener('keydown', event => {
        if (event.key === 'Tab') {
            event.preventDefault();
            editor.setRangeText('    ', editor.selectionStart, editor.selectionEnd, 'end');
            editor.dispatchEvent(new Event('input'));
        }
        if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
            event.preventDefault();
            saveActiveFile();
        }
    });
    element('vgt-code-objective')?.addEventListener('keydown', event => {
        if ((event.ctrlKey || event.metaKey) && event.key === 'Enter') {
            event.preventDefault();
            startCodeRun();
        }
    });
    document.addEventListener('keydown', handleCoderShortcut);
    integrateAgentTeam();
    initVGTStatusPanel();
    setProjectUI(false);
    hydrateCoderModels();
    loadCoderSessions();
    void refreshSecurityMode();
}

function integrateAgentTeam() {
    const team = element('view-agent');
    const main = document.querySelector('#view-code .vgt-code-main');
    if (!team || !main || team.parentElement === main) return;
    team.classList.add('vgt-code-team-pane', 'hidden');
    main.appendChild(team);
}

export function openVGTCodeTeam() {
    switchCodeTab('team');
}
