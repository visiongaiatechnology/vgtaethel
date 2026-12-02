// STATUS: DIAMANT VGT SUPREME
// Local-only UI language registry. No remote translation service or dynamic code execution.

import { DE } from './i18n_de.js';
import { EN } from './i18n_en.js';
import { RU } from './i18n_ru.js';
import { ES } from './i18n_es.js';
import { FR } from './i18n_fr.js';

const STORAGE_KEY = 'aethel_ui_language';
const SUPPORTED = Object.freeze(['de', 'en', 'ru', 'es', 'fr']);

const messages = Object.freeze({
    de: Object.freeze({ ...DE }),
    en: Object.freeze({ ...EN }),
    ru: Object.freeze({ ...RU }),
    es: Object.freeze({ ...ES }),
    fr: Object.freeze({ ...FR }),
});

export function currentLanguage() {
    const stored = localStorage.getItem(STORAGE_KEY);
    return SUPPORTED.includes(stored) ? stored : 'de';
}

export function t(key, languageOrVars = currentLanguage(), maybeVars = null) {
    const hasVarsAsSecond = languageOrVars && typeof languageOrVars === 'object';
    const language = hasVarsAsSecond ? currentLanguage() : (languageOrVars || currentLanguage());
    const vars = hasVarsAsSecond ? languageOrVars : maybeVars;
    let value = messages[language]?.[key] || messages.de[key] || key;
    if (vars && typeof vars === 'object') {
        for (const [k, v] of Object.entries(vars)) {
            value = value.replaceAll(`{${k}}`, String(v ?? ''));
        }
    }
    return value;
}

export function updateDisclosureModalText(language = currentLanguage()) {
    const titleEl = document.querySelector('#startup-warning-modal [data-i18n="disclosure.title"]');
    const bodyEl = document.getElementById('startup-disclosure-body');
    const btnEl = document.getElementById('startup-warning-btn-accept');

    if (titleEl) titleEl.textContent = t('disclosure.title', language);
    if (bodyEl) bodyEl.textContent = t('disclosure.body', language);
    if (btnEl) btnEl.textContent = t('disclosure.accept', language);
}

export function applyTranslations(root = document) {
    const language = currentLanguage();
    document.documentElement.lang = language;
    root.querySelectorAll('[data-i18n]').forEach(element => {
        element.textContent = t(element.dataset.i18n, language);
    });
    root.querySelectorAll('[data-i18n-placeholder]').forEach(element => {
        element.setAttribute('placeholder', t(element.dataset.i18nPlaceholder, language));
    });
    root.querySelectorAll('[data-i18n-title]').forEach(element => {
        element.setAttribute('title', t(element.dataset.i18nTitle, language));
    });
    document.querySelectorAll('.aethel-language-select').forEach(select => { select.value = language; });
    updateDisclosureModalText(language);
}

function translateElement(element, language) {
    if (!(element instanceof Element)) return;
    if (element.dataset.i18n) element.textContent = t(element.dataset.i18n, language);
    if (element.dataset.i18nPlaceholder) element.setAttribute('placeholder', t(element.dataset.i18nPlaceholder, language));
    if (element.dataset.i18nTitle) element.setAttribute('title', t(element.dataset.i18nTitle, language));
    element.querySelectorAll('[data-i18n], [data-i18n-placeholder], [data-i18n-title]').forEach(child => {
        if (child.dataset.i18n) child.textContent = t(child.dataset.i18n, language);
        if (child.dataset.i18nPlaceholder) child.setAttribute('placeholder', t(child.dataset.i18nPlaceholder, language));
        if (child.dataset.i18nTitle) child.setAttribute('title', t(child.dataset.i18nTitle, language));
    });
}

export function setLanguage(language) {
    if (!SUPPORTED.includes(language)) return false;
    localStorage.setItem(STORAGE_KEY, language);
    applyTranslations();
    window.dispatchEvent(new CustomEvent('aethel:language-changed', { detail: { language } }));
    return true;
}

export function setupI18n() {
    document.querySelectorAll('.aethel-language-select').forEach(select => {
        if (select.dataset.i18nBound === 'true') return;
        select.dataset.i18nBound = 'true';
        select.addEventListener('change', () => setLanguage(select.value));
    });
    applyTranslations();
    if (!window.__aethelI18nObserver) {
        window.__aethelI18nObserver = new MutationObserver(records => {
            const language = currentLanguage();
            for (const record of records) {
                record.addedNodes.forEach(node => translateElement(node, language));
            }
        });
        window.__aethelI18nObserver.observe(document.body, { childList: true, subtree: true });
    }
}
