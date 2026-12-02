// STATUS: DIAMANT VGT SUPREME
// VGT AETHEL V5 // 5-Language First-Run Onboarding & Workspace Menu Customizer.

import { state } from './state.js';
import { currentLanguage, setLanguage, applyTranslations } from './i18n.js';
import { obT } from './i18n_onboarding.js';
import {
    loadLocalPreferences,
    normalizePreferences,
    presetToVisibleViews,
    applyMenuVisibility,
    persistPreferences,
    renderMenuCustomizer,
} from './menu_visibility.js';

const LANGUAGES = Object.freeze([
    { code: 'de', name: 'Deutsch', native: 'DE · Standardsprache' },
    { code: 'en', name: 'English', native: 'EN · International' },
    { code: 'es', name: 'Español', native: 'ES · Castellano' },
    { code: 'fr', name: 'Français', native: 'FR · Français' },
    { code: 'ru', name: 'Русский', native: 'RU · Русский язык' },
]);

const PRESETS = Object.freeze(['allround', 'coding', 'osint', 'personal', 'minimal']);

let wizardPrefs = loadLocalPreferences();
let currentStep = 1;

export function getWizardPreferencesPayload() {
    return normalizePreferences({
        ...wizardPrefs,
        language: currentLanguage(),
        onboarding_done: true,
    });
}

export function getWizardLocalEndpointsPayload() {
    return {
        ollama_base_url: document.getElementById('setup-ollama-url')?.value.trim() || '',
        local_openai_base_url: document.getElementById('setup-local-openai-url')?.value.trim() || '',
        local_openai_api_key: document.getElementById('setup-local-openai-key')?.value.trim() || '',
    };
}

function goToStep(step) {
    currentStep = Math.max(1, Math.min(4, Number(step) || 1));
    const root = document.getElementById('setup-wizard');
    if (!root) return;

    root.querySelectorAll('.v5-step-pill').forEach(btn => {
        const s = Number(btn.dataset.stepTarget);
        btn.classList.toggle('active', s === currentStep);
        btn.setAttribute('aria-current', s === currentStep ? 'step' : 'false');
    });

    root.querySelectorAll('.v5-wizard-pane').forEach(pane => {
        const s = Number(pane.dataset.wizardStep);
        pane.classList.toggle('hidden', s !== currentStep);
    });

    const backBtn = document.getElementById('v5-wizard-prev');
    const nextBtn = document.getElementById('v5-wizard-next');
    if (backBtn) backBtn.classList.toggle('hidden', currentStep === 1);
    if (nextBtn) nextBtn.classList.toggle('hidden', currentStep === 4);

    if (currentStep === 3) {
        const matrixHost = document.getElementById('v5-wizard-menu-customizer');
        renderMenuCustomizer(matrixHost, wizardPrefs, updated => {
            wizardPrefs = updated;
            applyMenuVisibility(wizardPrefs);
            refreshPresetCards();
        });
    }
}

function refreshWizardCopy() {
    const setText = (id, key) => {
        const el = document.getElementById(id);
        if (el) el.textContent = obT(key);
    };
    for (let i = 1; i <= 4; i++) {
        setText(`v5-step-pill-${i}`, `step.${i}`);
        setText(`v5-step-title-${i}`, `title.${i}`);
        setText(`v5-step-desc-${i}`, `desc.${i}`);
    }
    setText('v5-wizard-prev', 'btn.back');
    setText('v5-wizard-next', 'btn.next');
    setText('v5-local-section-title', 'local.heading');
    setText('v5-setup-ollama-label', 'local.ollamaLabel');
    setText('v5-setup-local-openai-url-label', 'local.openaiUrlLabel');
    setText('v5-setup-local-openai-key-label', 'local.openaiKeyLabel');
    const skipBtn = document.getElementById('btn-skip-cloud-setup');
    if (skipBtn) skipBtn.textContent = obT('btn.skipLocal');

    refreshLanguageCards();
    refreshPresetCards();
    if (currentStep === 3) {
        const matrixHost = document.getElementById('v5-wizard-menu-customizer');
        renderMenuCustomizer(matrixHost, wizardPrefs, updated => {
            wizardPrefs = updated;
            applyMenuVisibility(wizardPrefs);
            refreshPresetCards();
        });
    }
}

function refreshLanguageCards() {
    const grid = document.getElementById('v5-lang-grid');
    if (!grid) return;
    const activeLang = currentLanguage();
    grid.replaceChildren();
    for (const lang of LANGUAGES) {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'v5-choice-card' + (activeLang === lang.code ? ' selected' : '');
        btn.dataset.lang = lang.code;
        const title = document.createElement('strong');
        title.textContent = lang.name;
        const sub = document.createElement('span');
        sub.textContent = lang.native;
        btn.append(title, sub);
        btn.addEventListener('click', () => {
            wizardPrefs = normalizePreferences({ ...wizardPrefs, language: lang.code });
            setLanguage(lang.code);
            refreshWizardCopy();
        });
        grid.appendChild(btn);
    }
}

function refreshPresetCards() {
    const grid = document.getElementById('v5-preset-grid');
    if (!grid) return;
    grid.replaceChildren();
    for (const key of PRESETS) {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'v5-choice-card' + (wizardPrefs.use_case_profile === key ? ' selected' : '');
        btn.dataset.preset = key;
        const title = document.createElement('strong');
        title.textContent = obT(`preset.${key}.name`);
        const sub = document.createElement('span');
        sub.textContent = obT(`preset.${key}.desc`);
        btn.append(title, sub);
        btn.addEventListener('click', () => {
            wizardPrefs = normalizePreferences({
                ...wizardPrefs,
                use_case_profile: key,
                visible_views: presetToVisibleViews(key),
            });
            applyMenuVisibility(wizardPrefs);
            refreshPresetCards();
        });
        grid.appendChild(btn);
    }
}

export function resetWizardToFirstStep() {
    wizardPrefs = loadLocalPreferences();
    refreshWizardCopy();
    goToStep(1);
}

export function setupOnboardingWizard(onSkipOffline) {
    wizardPrefs = loadLocalPreferences();
    const root = document.getElementById('setup-wizard');
    if (!root || root.dataset.v5Bound === 'true') return;
    root.dataset.v5Bound = 'true';

    root.querySelectorAll('.v5-step-pill').forEach(btn => {
        btn.addEventListener('click', () => goToStep(Number(btn.dataset.stepTarget)));
    });
    document.getElementById('v5-wizard-prev')?.addEventListener('click', () => goToStep(currentStep - 1));
    document.getElementById('v5-wizard-next')?.addEventListener('click', () => goToStep(currentStep + 1));

    document.getElementById('btn-skip-cloud-setup')?.addEventListener('click', () => {
        onSkipOffline?.();
    });

    window.addEventListener('aethel:language-changed', () => {
        wizardPrefs = normalizePreferences({ ...wizardPrefs, language: currentLanguage() });
        refreshWizardCopy();
        refreshSettingsWorkspaceMenuCard();
    });

    refreshWizardCopy();
    goToStep(1);
    applyTranslations(root);
}

let settingsMenuState = loadLocalPreferences();

export function installWorkspaceMenuSettingsCard(onOpenWizard) {
    if (document.getElementById('settings-workspace-menu-card')) return;
    const targetCol = document.querySelector('#view-settings .settings-layout .settings-col:first-child');
    if (!targetCol) return;

    const card = document.createElement('section');
    card.id = 'settings-workspace-menu-card';
    card.className = 'settings-card glass-card';

    const title = document.createElement('h4');
    title.id = 'settings-workspace-menu-title';
    title.className = 'ds-section-title';

    const hint = document.createElement('p');
    hint.id = 'settings-workspace-menu-hint';
    hint.className = 'settings-hint';

    const host = document.createElement('div');
    host.id = 'settings-menu-customizer-host';

    const feedback = document.createElement('div');
    feedback.id = 'settings-menu-feedback';
    feedback.className = 'settings-feedback hidden';

    const actions = document.createElement('div');
    actions.className = 'v5-settings-menu-actions';

    const saveBtn = document.createElement('button');
    saveBtn.id = 'settings-btn-save-menu';
    saveBtn.type = 'button';
    saveBtn.className = 'cyber-button font-mono settings-btn-primary';
    saveBtn.addEventListener('click', async () => {
        saveBtn.disabled = true;
        try {
            settingsMenuState = await persistPreferences({
                ...settingsMenuState,
                language: currentLanguage(),
                onboarding_done: true,
            });
            feedback.textContent = obT('settings.menuSaved');
            feedback.className = 'settings-feedback success';
        } catch (err) {
            feedback.textContent = String(err?.message || err);
            feedback.className = 'settings-feedback error';
        } finally {
            saveBtn.disabled = false;
        }
    });

    const wizardBtn = document.createElement('button');
    wizardBtn.id = 'settings-btn-reopen-wizard';
    wizardBtn.type = 'button';
    wizardBtn.className = 'cyber-button font-mono ds-btn-purple';
    wizardBtn.addEventListener('click', () => {
        resetWizardToFirstStep();
        onOpenWizard?.();
    });

    actions.append(saveBtn, wizardBtn);
    card.append(title, hint, host, feedback, actions);
    targetCol.appendChild(card);
    refreshSettingsWorkspaceMenuCard();
}

export function refreshSettingsWorkspaceMenuCard(remotePrefs = null) {
    if (remotePrefs) {
        settingsMenuState = applyMenuVisibility(remotePrefs);
    } else {
        settingsMenuState = loadLocalPreferences();
    }
    const title = document.getElementById('settings-workspace-menu-title');
    const hint = document.getElementById('settings-workspace-menu-hint');
    const saveBtn = document.getElementById('settings-btn-save-menu');
    const wizardBtn = document.getElementById('settings-btn-reopen-wizard');
    const host = document.getElementById('settings-menu-customizer-host');
    if (title) title.textContent = obT('settings.cardTitle');
    if (hint) hint.textContent = obT('settings.cardHint');
    if (saveBtn) saveBtn.textContent = obT('settings.saveMenu');
    if (wizardBtn) wizardBtn.textContent = obT('settings.reopenWizard');
    if (host) {
        renderMenuCustomizer(host, settingsMenuState, updated => {
            settingsMenuState = updated;
            applyMenuVisibility(settingsMenuState);
        });
    }
}
