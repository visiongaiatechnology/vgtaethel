// OS protocol context and setup-wizard handling, moved verbatim from ./ui.js
// (repository 500-line rule). ui.js stays the public entry and re-exports the
// same four functions; this module reads checkSystemStatus back from it.
import { state } from './state.js';
import * as api from './api.js';
import { checkSystemStatus } from './ui.js';
import { announce } from './a11y.js';
import { applyMenuVisibility } from './menu_visibility.js';
import { getWizardPreferencesPayload, getWizardLocalEndpointsPayload } from './onboarding.js';
export function updateSystemProtocolWithOS() {
    // Authoritative system prompt & OS context are assembled on the Go backend
    // (handlers/chat_system_prompt.go). Keep only the normalized OS marker here.
    const detectedOS = state.os || "windows";
    state.os = detectedOS;
    console.log(`[OS DETECTED] Host runtime: ${detectedOS.toUpperCase()}`);
}

export async function handleSetupSubmit() {
    const elApiKey = document.getElementById("api-key");
    const elDeepSeekKey = document.getElementById("deepseek-api-key");
    const elOpenAiApiKey = document.getElementById("openai-api-key");
    const elGeminiApiKey = document.getElementById("gemini-api-key");
    const elClaudeApiKey = document.getElementById("claude-api-key");
    const elBtnInitiate = document.getElementById("btn-initiate");

    const key = elApiKey ? elApiKey.value.trim() : "";
    const deepseekKey = elDeepSeekKey ? elDeepSeekKey.value.trim() : "";
    const openaiKey = elOpenAiApiKey ? elOpenAiApiKey.value.trim() : "";
    const geminiKey = elGeminiApiKey ? elGeminiApiKey.value.trim() : "";
    const claudeKey = elClaudeApiKey ? elClaudeApiKey.value.trim() : "";

    // At least one AI key OR configured local endpoint required
    const localEndpoints = getWizardLocalEndpointsPayload();
    const prefsPayload = getWizardPreferencesPayload();
    const hasGroq = key.startsWith('gsk_');
    const hasDeepSeek = deepseekKey.startsWith('sk-');
    const hasOpenAI = openaiKey.startsWith('sk-');
    const hasGemini = geminiKey.startsWith('AIza');
    const hasClaude = claudeKey.startsWith('sk-ant-');
    const hasLocalEndpoint = Boolean(localEndpoints.local_openai_base_url || localEndpoints.ollama_base_url);
    if (!hasGroq && !hasDeepSeek && !hasOpenAI && !hasGemini && !hasClaude && !hasLocalEndpoint) {
        showSetupError("Mindestens einen gültigen Key eingeben (Groq, DeepSeek, OpenAI, Gemini, Claude) oder einen lokalen Endpunkt verbinden.");
        return;
    }

    elBtnInitiate.disabled = true;
    elBtnInitiate.querySelector("span").textContent = "BOOTING CORE...";

    try {
        const data = await api.submitSetup(key, openaiKey, deepseekKey, geminiKey, claudeKey, {
            ...localEndpoints,
            preferences: prefsPayload,
        });

        if (data.status === "success") {
            applyMenuVisibility(prefsPayload);
            document.getElementById("setup-error").classList.add("hidden");
            setTimeout(async () => {
                await checkSystemStatus();
                elBtnInitiate.disabled = false;
                elBtnInitiate.querySelector("span").textContent = "SYSTEM INITIALISIEREN";
            }, 600);
        } else {
            showSetupError(data.message);
            elBtnInitiate.disabled = false;
            elBtnInitiate.querySelector("span").textContent = "SYSTEM INITIALISIEREN";
        }
    } catch (e) {
        showSetupError("Keine Verbindung zum Core-Server.");
        elBtnInitiate.disabled = false;
        elBtnInitiate.querySelector("span").textContent = "SYSTEM INITIALISIEREN";
    }
}

export function showSetupError(msg) {
    const elSetupError = document.getElementById("setup-error");
    const elSetupErrorText = document.getElementById("setup-error-text");
    elSetupErrorText.textContent = msg;
    elSetupError.classList.remove("hidden");
    announce(msg, true);
}

export async function handleLocalOnlySetup() {
    const elBtnUseLocal = document.getElementById("btn-use-local");
    const label = elBtnUseLocal ? elBtnUseLocal.querySelector("span") : null;
    const oldText = label ? label.textContent : "";

    if (elBtnUseLocal && label) {
        elBtnUseLocal.disabled = true;
        label.textContent = "BOOTING LOKAL...";
    }
    
    try {
        const localEndpoints = getWizardLocalEndpointsPayload();
        const prefsPayload = getWizardPreferencesPayload();
        const data = await api.submitSetup("local", "", "", "", "", {
            ...localEndpoints,
            preferences: prefsPayload,
        });
        if (data.status === "success") {
            applyMenuVisibility(prefsPayload);
            const errBox = document.getElementById("setup-error");
            if (errBox) errBox.classList.add("hidden");
            setTimeout(async () => {
                await checkSystemStatus();
                if (elBtnUseLocal && label) {
                    elBtnUseLocal.disabled = false;
                    label.textContent = oldText;
                }
            }, 600);
        } else {
            showSetupError(data.message);
            if (elBtnUseLocal && label) {
                elBtnUseLocal.disabled = false;
                label.textContent = oldText;
            }
        }
    } catch(e) {
        console.error("Local setup request failed", e);
        showSetupError("Keine Verbindung zum Core-Server.");
        if (elBtnUseLocal && label) {
            elBtnUseLocal.disabled = false;
            label.textContent = oldText;
        }
    }
}

export async function handleSovereignSkipSetup() {
    const skipBtn = document.getElementById("btn-skip-cloud-setup");
    if (skipBtn) skipBtn.disabled = true;
    try {
        const localEndpoints = getWizardLocalEndpointsPayload();
        const prefsPayload = getWizardPreferencesPayload();
        const data = await api.submitSetup("local", "", "", "", "", {
            ...localEndpoints,
            preferences: prefsPayload,
        });
        if (data.status === "success") {
            applyMenuVisibility(prefsPayload);
            document.getElementById("setup-error")?.classList.add("hidden");
            await checkSystemStatus();
        } else {
            showSetupError(data.message || "Setup fehlgeschlagen.");
        }
    } catch (e) {
        console.error("Sovereign skip setup failed", e);
        showSetupError("Keine Verbindung zum Core-Server.");
    } finally {
        if (skipBtn) skipBtn.disabled = false;
    }
}
