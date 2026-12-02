// STATUS: DIAMANT VGT SUPREME
// Local Inference Endpoint Settings Card (Ollama URL + OpenAI-compatible LM Studio / vLLM / llama.cpp).

import { state } from './state.js';
import { t } from './i18n.js';

export function installLocalProvidersSettingsCard() {
    if (document.getElementById('settings-local-ai-card')) return;
    const layout = document.querySelector('#view-settings .settings-layout .settings-col:last-child');
    if (!layout) return;

    const card = document.createElement('section');
    card.id = 'settings-local-ai-card';
    card.className = 'settings-card glass-card';

    const title = document.createElement('h4');
    title.className = 'ds-section-title';
    title.dataset.i18n = 'settings.localTitle';
    title.textContent = t('settings.localTitle');

    const hint = document.createElement('p');
    hint.className = 'settings-hint';
    hint.dataset.i18n = 'settings.localHint';
    hint.textContent = t('settings.localHint');

    const grid = document.createElement('div');
    grid.className = 'settings-provider-key-grid';

    const addField = (id, labelText, type, placeholder) => {
        const wrap = document.createElement('label');
        wrap.className = 'settings-field ds-field';
        const lbl = document.createElement('span');
        lbl.className = 'ds-label';
        lbl.textContent = labelText;
        const input = document.createElement('input');
        input.id = id;
        input.type = type;
        input.className = 'settings-input';
        input.placeholder = placeholder;
        input.autocomplete = 'off';
        wrap.append(lbl, input);
        grid.appendChild(wrap);
        return input;
    };

    const ollamaInput = addField('settings-ollama-url', 'Ollama Base URL', 'url', 'http://127.0.0.1:11434');
    const openaiUrlInput = addField('settings-local-openai-url', 'Lokale OpenAI-kompatible URL', 'url', 'http://127.0.0.1:1234/v1');
    const openaiKeyInput = addField('settings-local-openai-key', 'Lokaler API-Key (optional)', 'password', 'leer = unverändert');

    const feedback = document.createElement('div');
    feedback.id = 'settings-local-ai-feedback';
    feedback.className = 'settings-feedback hidden';

    const saveBtn = document.createElement('button');
    saveBtn.id = 'settings-local-ai-save';
    saveBtn.type = 'button';
    saveBtn.className = 'cyber-button font-mono settings-btn-primary';
    saveBtn.dataset.i18n = 'settings.localSave';
    saveBtn.textContent = t('settings.localSave');
    saveBtn.addEventListener('click', async () => {
        saveBtn.disabled = true;
        try {
            const res = await fetch(`${state.API_BASE}/v1/settings/local-providers`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    ollama_base_url: ollamaInput.value.trim(),
                    local_openai_base_url: openaiUrlInput.value.trim(),
                    local_openai_api_key: openaiKeyInput.value.trim(),
                }),
            });
            if (!res.ok) throw new Error(await res.text());
            feedback.textContent = 'Lokale Endpunkte gespeichert & Modell-Registry aktualisiert.';
            feedback.className = 'settings-feedback success';
            openaiKeyInput.value = '';
            const uiMod = await import('./ui.js');
            await uiMod.loadModels(0);
        } catch (err) {
            feedback.textContent = String(err?.message || err);
            feedback.className = 'settings-feedback error';
        } finally {
            saveBtn.disabled = false;
        }
    });

    card.append(title, hint, grid, feedback, saveBtn);
    layout.appendChild(card);
}

export function hydrateLocalProvidersCard(data) {
    if (!data) return;
    const ollamaInput = document.getElementById('settings-ollama-url');
    const openaiUrlInput = document.getElementById('settings-local-openai-url');
    if (ollamaInput) ollamaInput.value = data.ollama_base_url || '';
    if (openaiUrlInput) openaiUrlInput.value = data.local_openai_base_url || '';
}
