// VGT AETHEL // SETTINGS MODULE
// Handles: API Key management (Groq, DeepSeek, OpenAI, Gemini, Claude), setup wizard re-trigger, mounted dirs

import { state } from './state.js';
import * as api from './api.js';
import { t } from './i18n.js';
import { installMailSettingsCard, loadMailConfig } from './settings_mail.js';
import { installLocalProvidersSettingsCard, hydrateLocalProvidersCard } from './settings_local.js';
import { installMCPSettingsCard, loadMCPServersStatus } from './settings_mcp.js';
import { installWorkspaceMenuSettingsCard, refreshSettingsWorkspaceMenuCard, resetWizardToFirstStep } from './onboarding.js';
import { announce } from './a11y.js';
import { showConfirmDialog } from './a11y_dialogs.js';

export async function loadSettingsStatus() {
    try {
        const data = await api.getSettings();
        renderSettingsStatus(data);
        hydrateLocalProvidersCard(data);
        if (data?.preferences) {
            refreshSettingsWorkspaceMenuCard(data.preferences);
        }
        await loadCustomPersonasSettings();
        await loadProviderHealth();
		await loadMailConfig();
        await loadMCPServersStatus();
    } catch (e) {
        console.error('Failed to load settings status', e);
    }
}

function renderSettingsStatus(data) {
    const rows = [
        { indicator: 'settings-groq-status',     label: 'settings-groq-label',     configured: data.groq_configured,     preview: data.groq_key_preview,     onText: t('settings.keyOn', { name: 'GROQ' }),     offText: t('settings.keyOff', { name: 'GROQ' }),     color: 'var(--vgt-cyan)' },
        { indicator: 'settings-deepseek-status', label: 'settings-deepseek-label', configured: data.deepseek_configured, preview: data.deepseek_key_preview, onText: t('settings.keyOn', { name: 'DEEPSEEK' }), offText: t('settings.keyOff', { name: 'DEEPSEEK' }), color: '#00c8ff' },
        { indicator: 'settings-openai-status',   label: 'settings-openai-label',   configured: data.openai_configured,   preview: data.openai_key_preview,   onText: t('settings.keyOn', { name: 'OPENAI' }),   offText: t('settings.keyOff', { name: 'OPENAI' }),   color: 'var(--vgt-purple)' },
        { indicator: 'settings-gemini-status',   label: 'settings-gemini-label',   configured: data.gemini_configured,   preview: data.gemini_key_preview,   onText: t('settings.keyOn', { name: 'GEMINI' }),   offText: t('settings.keyOff', { name: 'GEMINI' }),   color: '#4285f4' },
        { indicator: 'settings-claude-status',   label: 'settings-claude-label',   configured: data.claude_configured,   preview: data.claude_key_preview,   onText: t('settings.keyOn', { name: 'CLAUDE' }),   offText: t('settings.keyOff', { name: 'CLAUDE' }),   color: '#d97757' },
    ];

    for (const row of rows) {
        const indicator = document.getElementById(row.indicator);
        const label     = document.getElementById(row.label);
        if (!indicator || !label) continue;
        if (row.configured) {
            indicator.className = 'pulse-dot green';
            label.textContent = `${row.onText} (${row.preview || '****'})`;
            label.classList.add('is-configured');
        } else {
            indicator.className = 'pulse-dot red';
            label.textContent = row.offText;
            label.classList.remove('is-configured');
        }
    }

    const osLabel = document.getElementById('settings-os-label');
    if (osLabel && data.os) osLabel.textContent = t('settings.osDetected', { os: data.os.toUpperCase() });

    const dirsContainer = document.getElementById('settings-mounted-dirs');
    if (dirsContainer) {
        const dirs = data.mounted_dirs || [];
        dirsContainer.replaceChildren();
        if (dirs.length === 0) {
            const empty = document.createElement('span');
            empty.className = 'settings-empty-state';
            empty.dataset.i18n = 'settings.noDirs';
            empty.textContent = t('settings.noDirs');
            dirsContainer.appendChild(empty);
        } else {
            dirs.forEach(directory => {
                const row = document.createElement('div');
                row.className = 'settings-directory-row';
                const path = document.createElement('span');
                path.textContent = String(directory);
                row.appendChild(path);
                dirsContainer.appendChild(row);
            });
        }
    }

    ['settings-groq-input','settings-deepseek-input','settings-openai-input','settings-gemini-input','settings-claude-input'].forEach(id => {
        const el = document.getElementById(id);
        if (el) el.value = '';
    });

    const feedback = document.getElementById('settings-save-feedback');
    if (feedback) { feedback.textContent = ''; feedback.className = 'hidden'; }
}

export function setupSettingsUIEvents() {
    consolidateProviderSettings();
	installMailSettingsCard();
    installLocalProvidersSettingsCard();
    installMCPSettingsCard();
    installWorkspaceMenuSettingsCard(forceSetupWizard);
    const btnSave = document.getElementById('settings-btn-save');
    if (btnSave) btnSave.addEventListener('click', saveSettingsKeys);

    const btnForceSetup = document.getElementById('settings-btn-force-setup');
    if (btnForceSetup) btnForceSetup.addEventListener('click', forceSetupWizard);

    const btnReset = document.getElementById('settings-btn-reset');
    if (btnReset) btnReset.addEventListener('click', resetConfig);

    // Custom Persona Event Listeners
    const btnSavePersona = document.getElementById('settings-persona-btn-save');
    if (btnSavePersona) btnSavePersona.addEventListener('click', saveCustomPersona);

    const btnClearPersona = document.getElementById('settings-persona-btn-clear');
    if (btnClearPersona) btnClearPersona.addEventListener('click', clearPersonaForm);

    if (!window.__aethelSettingsLangBound) {
        window.__aethelSettingsLangBound = true;
        window.addEventListener('aethel:language-changed', () => {
            if (!document.getElementById('view-settings')?.classList.contains('hidden')) void loadSettingsStatus();
            else if (!document.getElementById('view-personas')?.classList.contains('hidden')) void loadCustomPersonasSettings();
        });
    }
}

function consolidateProviderSettings() {
    if (document.getElementById('settings-provider-operations')) return;
    const credentials = document.getElementById('settings-credentials-card');
    const health = document.getElementById('settings-health-card');
    const keys = document.getElementById('settings-keys-card');
    const hostColumn = credentials?.parentElement;
    if (!credentials || !health || !keys || !hostColumn) return;

    const card = document.createElement('section');
    card.id = 'settings-provider-operations';
    card.className = 'settings-card settings-provider-operations glass-card';
    card.setAttribute('aria-labelledby', 'settings-provider-operations-title');
    const header = document.createElement('header');
    header.className = 'settings-provider-operations-header';
    const heading = document.createElement('div');
    const kicker = document.createElement('span');
    kicker.className = 'vgt-eyebrow';
    kicker.dataset.i18n = 'settings.fabricKicker';
    kicker.textContent = t('settings.fabricKicker');
    const title = document.createElement('h3');
    title.id = 'settings-provider-operations-title';
    title.dataset.i18n = 'settings.fabricTitle';
    title.textContent = t('settings.fabricTitle');
    const intro = document.createElement('p');
    intro.className = 'settings-hint';
    intro.dataset.i18n = 'settings.fabricIntro';
    intro.textContent = t('settings.fabricIntro');
    heading.append(kicker, title, intro);
    const refresh = document.createElement('button');
    refresh.type = 'button';
    refresh.className = 'gw-tool-btn';
    refresh.dataset.i18n = 'settings.checkLive';
    refresh.textContent = t('settings.checkLive');
    refresh.addEventListener('click', () => loadProviderHealth());
    header.append(heading, refresh);

    const matrix = document.createElement('div');
    matrix.className = 'settings-provider-matrix';
    const makePane = (key, child) => {
        const pane = document.createElement('div');
        pane.className = 'settings-provider-pane';
        const label = document.createElement('h4');
        label.dataset.i18n = key;
        label.textContent = t(key);
        pane.append(label);
        if (child) pane.append(child);
        return pane;
    };
    matrix.append(
        makePane('settings.accessStatus', credentials.querySelector('.settings-status-list')),
        makePane('settings.reachRouting', document.getElementById('settings-provider-health-list'))
    );

    const keyGrid = document.createElement('div');
    keyGrid.className = 'settings-provider-key-grid';
    keys.querySelectorAll('.settings-field').forEach(field => keyGrid.append(field));
    const keyHint = keys.querySelector('.settings-hint');
    const feedback = document.getElementById('settings-save-feedback');
    const save = document.getElementById('settings-btn-save');
    card.append(header, matrix);
    if (keyHint) card.append(keyHint);
    card.append(keyGrid);
    if (feedback) card.append(feedback);
    if (save) card.append(save);
    hostColumn.insertBefore(card, credentials);
    credentials.remove();
    health.remove();
    keys.remove();
}

async function saveSettingsKeys() {
    const groqKey   = (document.getElementById('settings-groq-input')    ?.value.trim()) || '';
    const dsKey     = (document.getElementById('settings-deepseek-input') ?.value.trim()) || '';
    const openaiKey = (document.getElementById('settings-openai-input')   ?.value.trim()) || '';
    const geminiKey = (document.getElementById('settings-gemini-input')   ?.value.trim()) || '';
    const claudeKey = (document.getElementById('settings-claude-input')   ?.value.trim()) || '';
    const btnSave   = document.getElementById('settings-btn-save');

    if (!groqKey && !dsKey && !openaiKey && !geminiKey && !claudeKey) {
        showSettingsFeedback('Mindestens ein Key erforderlich (Groq, DeepSeek, OpenAI, Gemini oder Claude).', 'error');
        return;
    }
    if (groqKey   && !groqKey.startsWith('gsk_'))     { showSettingsFeedback('Ungültiges Groq Key Format. Muss mit "gsk_" beginnen.', 'error');       return; }
    if (dsKey     && !dsKey.startsWith('sk-'))         { showSettingsFeedback('Ungültiges DeepSeek Key Format. Muss mit "sk-" beginnen.', 'error');     return; }
    if (openaiKey && !openaiKey.startsWith('sk-'))     { showSettingsFeedback('Ungültiges OpenAI Key Format. Muss mit "sk-" beginnen.', 'error');       return; }
    if (geminiKey && !geminiKey.startsWith('AIza'))    { showSettingsFeedback('Ungültiges Gemini Key Format. Muss mit "AIza" beginnen.', 'error');      return; }
    if (claudeKey && !claudeKey.startsWith('sk-ant-')) { showSettingsFeedback('Ungültiges Claude Key Format. Muss mit "sk-ant-" beginnen.', 'error'); return; }

    if (btnSave) { btnSave.disabled = true; btnSave.textContent = 'SPEICHERT...'; }

    try {
        const data = await api.submitSetup(groqKey, openaiKey, dsKey, geminiKey, claudeKey);
        if (data.status === 'success') {
            showSettingsFeedback('✅ Keys gespeichert & AES-256 verschlüsselt!', 'success');
            await loadSettingsStatus();
        } else {
            showSettingsFeedback('❌ Fehler: ' + (data.message || 'Unbekannter Fehler'), 'error');
        }
    } catch (e) {
        showSettingsFeedback('❌ Verbindung zum Core fehlgeschlagen.', 'error');
    } finally {
        if (btnSave) { btnSave.disabled = false; btnSave.textContent = 'KEYS SPEICHERN'; }
    }
}

function forceSetupWizard() {
    const wizard = document.getElementById('setup-wizard');
    const appContainer = document.getElementById('app-container');
    if (wizard && appContainer) {
        ['api-key','deepseek-api-key','openai-api-key','gemini-api-key','claude-api-key'].forEach(id => {
            const el = document.getElementById(id);
            if (el) el.value = '';
        });
        resetWizardToFirstStep();
        wizard.classList.remove('hidden');
        appContainer.classList.add('hidden');
    }
}

async function resetConfig() {
    const confirmed = await showConfirmDialog({
        title: 'Konfiguration zurücksetzen',
        message: 'Wirklich alle Keys löschen und neu konfigurieren? Die App wird in den Setup-Modus versetzt.',
        confirmLabel: 'Zurücksetzen',
        cancelLabel: 'Abbrechen',
        danger: true,
    });
    if (!confirmed) return;
    try {
        await api.resetSettings();
        forceSetupWizard();
    } catch (e) {
        showSettingsFeedback('❌ Reset fehlgeschlagen: ' + e.message, 'error');
    }
}

function showSettingsFeedback(msg, type) {
    const feedback = document.getElementById('settings-save-feedback');
    if (!feedback) return;
    feedback.textContent = msg;
    feedback.className = type === 'error' ? 'settings-feedback error' : 'settings-feedback success';
    feedback.classList.remove('hidden');
    setTimeout(() => { feedback.textContent = ''; feedback.classList.add('hidden'); }, 5000);
    announce(msg, type === 'error');
}

export async function loadCustomPersonasSettings() {
    try {
        const personas = await api.getPersonas();
        window.customPersonasList = personas; // Cache globally on window
        renderCustomPersonasList(personas);
        if (window.refreshPersonasDropdowns) {
            window.refreshPersonasDropdowns();
        }
    } catch (e) {
        console.error('Failed to load custom personas', e);
    }
}

function renderCustomPersonasList(personas) {
    const listContainer = document.getElementById('settings-personas-list');
    if (!listContainer) return;
    listContainer.replaceChildren();

    if (personas.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'persona-registry-empty';
        empty.dataset.i18n = 'personas.empty';
        empty.textContent = t('personas.empty');
        listContainer.appendChild(empty);
        return;
    }

    for (const persona of personas) {
        const card = document.createElement('article');
        card.className = 'persona-registry-item';
        const identity = document.createElement('div');
        identity.className = 'persona-registry-identity';
        const name = document.createElement('strong');
        name.textContent = String(persona.name || 'PERSONA').toUpperCase();
        const prompt = document.createElement('span');
        prompt.textContent = String(persona.system_prompt || '—');
        prompt.title = prompt.textContent;
        identity.append(name, prompt);

        const actions = document.createElement('div');
        actions.className = 'persona-registry-actions';
        const edit = document.createElement('button');
        edit.type = 'button';
        edit.className = 'cyber-button font-mono persona-registry-edit';
        edit.dataset.i18n = 'personas.edit';
        edit.textContent = t('personas.edit');
        edit.addEventListener('click', () => editCustomPersona(persona.id));
        const remove = document.createElement('button');
        remove.type = 'button';
        remove.className = 'cyber-button font-mono persona-registry-delete';
        remove.dataset.i18n = 'personas.delete';
        remove.textContent = t('personas.delete');
        remove.addEventListener('click', () => deleteCustomPersona(persona.id));
        actions.append(edit, remove);
        card.append(identity, actions);
        listContainer.appendChild(card);
    }
}

async function saveCustomPersona() {
    const idInput = document.getElementById('settings-persona-id');
    const nameInput = document.getElementById('settings-persona-name');
    const promptInput = document.getElementById('settings-persona-prompt');
    if (!nameInput || !promptInput) return;

    const name = nameInput.value.trim();
    const prompt = promptInput.value.trim();

    if (!name || !prompt) {
        showPersonaFeedback('Bitte Name und System-Prompt ausfüllen.', 'error');
        (name ? promptInput : nameInput).focus();
        return;
    }
    if (name.length > 120 || prompt.length > 12000) {
        showPersonaFeedback('Persona überschreitet die zulässige Länge.', 'error');
        return;
    }

    const payload = {
        id: idInput ? idInput.value : '',
        name,
        system_prompt: prompt
    };

    const saveButton = document.getElementById('settings-persona-btn-save');
    if (saveButton) saveButton.disabled = true;
    try {
        const res = await api.savePersona(payload);
        if (res.status === 'success') {
            clearPersonaForm();
            await loadCustomPersonasSettings();
            showPersonaFeedback('Persona gespeichert und systemweit synchronisiert.', 'success');
        } else {
            throw new Error(res.message || 'Server hat die Persona nicht bestätigt.');
        }
    } catch(e) {
        console.error('Failed to save persona', e);
        showPersonaFeedback(`Serverfehler beim Speichern: ${e.message}`, 'error');
    } finally {
        if (saveButton) saveButton.disabled = false;
    }
}

function showPersonaFeedback(message, type = 'info') {
    const feedback = document.getElementById('settings-persona-feedback');
    if (feedback) {
        feedback.textContent = message;
        feedback.className = `persona-registry-feedback persona-feedback-${type}`;
        feedback.hidden = false;
    }
    window.showAethelToast?.(message, type);
}

function clearPersonaForm() {
    const idInput = document.getElementById('settings-persona-id');
    const nameInput = document.getElementById('settings-persona-name');
    const promptInput = document.getElementById('settings-persona-prompt');
    if (idInput) idInput.value = '';
    if (nameInput) nameInput.value = '';
    if (promptInput) promptInput.value = '';
    const feedback = document.getElementById('settings-persona-feedback');
    if (feedback) {
        feedback.textContent = '';
        feedback.hidden = true;
    }
}

function editCustomPersona(id) {
    if (!window.customPersonasList) return;
    const p = window.customPersonasList.find(x => x.id === id);
    if (!p) return;

    const idInput = document.getElementById('settings-persona-id');
    const nameInput = document.getElementById('settings-persona-name');
    const promptInput = document.getElementById('settings-persona-prompt');
    if (idInput) idInput.value = p.id;
    if (nameInput) nameInput.value = p.name;
    if (promptInput) promptInput.value = p.system_prompt;
    nameInput?.focus();
    showPersonaFeedback(`Persona „${p.name}“ wird bearbeitet.`, 'info');
}

async function deleteCustomPersona(id) {
    const persona = window.customPersonasList?.find(item => item.id === id);
    const confirmed = await showConfirmDialog({
        title: 'Persona löschen',
        message: `Persona „${persona?.name || id}“ wirklich löschen?`,
        confirmLabel: 'Löschen',
        cancelLabel: 'Abbrechen',
        danger: true,
    });
    if (!confirmed) return;
    try {
        const res = await api.deletePersona(id);
        if (res.status === 'success') {
            clearPersonaForm();
            await loadCustomPersonasSettings();
            showPersonaFeedback('Persona gelöscht und Registries aktualisiert.', 'success');
        } else {
            throw new Error(res.message || 'Server hat das Löschen nicht bestätigt.');
        }
    } catch(e) {
        console.error('Failed to delete persona', e);
        showPersonaFeedback(`Persona konnte nicht gelöscht werden: ${e.message}`, 'error');
    }
}

export async function loadProviderHealth() {
    const container = document.getElementById('settings-provider-health-list');
    if (!container) return;
    try {
        const payload = await api.getProviderHealth();
        const providers = Array.isArray(payload.providers) ? payload.providers : [];
        container.replaceChildren();
        if (providers.length === 0) {
            const empty = document.createElement('div');
            empty.className = 'settings-empty-state';
            empty.textContent = 'Keine Provider-Daten verfügbar.';
            container.appendChild(empty);
            return;
        }
        providers.forEach((p, index) => {
            const row = document.createElement('div');
            row.className = `settings-provider-health-row ${p.reachable ? 'is-ready' : p.configured ? 'is-error' : 'is-offline'}`;

            const name = document.createElement('strong');
            name.textContent = p.provider.toUpperCase();
            const priority = document.createElement('small');
            priority.textContent = p.reachable ? `ROUTE ${String(index + 1).padStart(2, '0')}` : t('settings.notRoutable');

            const status = document.createElement('div');
            status.className = 'settings-provider-health-state';

            const dot = document.createElement('span');
            dot.className = p.reachable ? 'pulse-dot green' : p.configured ? 'pulse-dot red' : 'pulse-dot';
            
            const detail = document.createElement('span');
            detail.textContent = p.configured ? (p.reachable ? `${t('settings.provActive')} (${p.detail})` : `ERR (${p.detail})`) : t('settings.provInactive');

            const identity = document.createElement('div');
            identity.className = 'settings-provider-health-identity';
            identity.append(name, priority);
            status.append(dot, detail);
            row.append(identity, status);
            container.appendChild(row);
        });
    } catch(e) {
        console.error('Failed to load provider health', e);
    }
}
