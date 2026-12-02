// STATUS: DIAMANT VGT SUPREME
// VGT AETHEL // APPLICATION EVENT WIRING MODULE (ES6)

import { state } from './state.js';
import { handleSetupSubmit, handleLocalOnlySetup } from './ui.js';
import { sendMessage, startNewSession } from './chat.js';
import { stopSpeaking } from './voice.js';
import { setupWindowControls } from './window_controls.js';

function bindDonationCopyButtons() {
    const copyTargets = Object.freeze({
        'donation-copy-paypal': 'paypal.me/dergoldenelotus',
        'donation-copy-bitcoin': 'bc1q3ue5gq822tddmkdrek79adlkm36fatat3lz0dm',
        'donation-copy-ethereum': '0xD37DEfb09e07bD775EaaE9ccDaFE3a5b2348Fe85',
    });
    for (const [id, value] of Object.entries(copyTargets)) {
        document.getElementById(id)?.addEventListener('click', async () => {
            try {
                await navigator.clipboard.writeText(value);
                window.showAethelToast?.('Adresse kopiert.', 'success');
            } catch (error) {
                console.warn('Clipboard write unavailable', error);
            }
        });
    }
}

function bindMountModalEvents() {
    const elBtnNewChat = document.getElementById("btn-new-chat");
    const newChatBtnBrowse = document.getElementById("new-chat-btn-browse");
    const newChatBtnSkip = document.getElementById("new-chat-btn-skip");
    const newChatBtnConfirm = document.getElementById("new-chat-btn-confirm");
    const newChatMountModal = document.getElementById("new-chat-mount-modal");
    const newChatMountInput = document.getElementById("new-chat-mount-input");

    elBtnNewChat?.addEventListener("click", () => {
        if (newChatMountModal) {
            if (newChatMountInput) newChatMountInput.value = "";
            newChatMountModal.classList.remove("hidden");
        } else {
            startNewSession();
        }
    });

    newChatBtnBrowse?.addEventListener("click", async () => {
        if (window.go?.main?.App?.SelectDirectory) {
            const dir = await window.go.main.App.SelectDirectory();
            if (dir && newChatMountInput) newChatMountInput.value = dir;
        }
    });

    newChatBtnSkip?.addEventListener("click", () => {
        newChatMountModal?.classList.add("hidden");
        startNewSession();
    });

    newChatBtnConfirm?.addEventListener("click", async () => {
        newChatMountModal?.classList.add("hidden");
        const dirPath = newChatMountInput ? newChatMountInput.value.trim() : "";
        startNewSession();
        if (!dirPath) return;
        try {
            const res = await fetch(`${state.API_BASE}/v1/tools/execute`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ name: "fs_mount_folder", args: { path: dirPath } })
            });
            const data = await res.json();
            if (data.status === "success") {
                const elChatOutput = document.getElementById("chat-output");
                if (elChatOutput) {
                    const box = document.createElement("div");
                    box.className = "system-message font-mono";
                    box.style.cssText = "color: var(--vgt-cyan); border-color: var(--vgt-cyan); background: rgba(0, 240, 255, 0.05); margin-top: 10px;";
                    const title = document.createElement("p");
                    title.textContent = "[ORDNER FREIGEGEBEN]";
                    const detail = document.createElement("p");
                    detail.textContent = `Verzeichnis '${dirPath}' wurde erfolgreich gemountet und fuer Aethel freigegeben.`;
                    box.replaceChildren(title, detail);
                    elChatOutput.appendChild(box);
                }
            }
        } catch (e) {
            console.error("Failed to mount folder on new session", e);
        }
    });
}

function bindHudAndVoiceEvents() {
    const elBtnMic = document.getElementById("btn-mic");
    const elBtnToggleVoice = document.getElementById("btn-toggle-voice");
    const elBtnVoiceLink = document.getElementById("btn-voice-link");
    const iconVoiceOn = document.getElementById("icon-voice-on");
    const iconVoiceOff = document.getElementById("icon-voice-off");
    const elBtnTabBrowser = document.getElementById("btn-tab-browser");
    const elBtnTabCore = document.getElementById("btn-tab-core");
    const elBtnTabLogs = document.getElementById("btn-tab-logs");
    const elBrowserHudView = document.getElementById("browser-hud-view");
    const elCoreHudView = document.getElementById("core-hud-view");
    const elKernelHudView = document.getElementById("kernel-hud-view");

    const activateHudTab = (tab) => {
        elBtnTabBrowser?.classList.toggle("active", tab === "browser");
        elBtnTabCore?.classList.toggle("active", tab === "core");
        elBtnTabLogs?.classList.toggle("active", tab === "logs");
        elBrowserHudView?.classList.toggle("hidden", tab !== "browser");
        elCoreHudView?.classList.toggle("hidden", tab !== "core");
        elKernelHudView?.classList.toggle("hidden", tab !== "logs");
    };

    elBtnMic?.addEventListener("click", () => {
        if (!state.recognition) return;
        if (state.isListening) {
            state.recognition.stop();
        } else {
            if (state.synth) {
                try { state.synth.cancel(); } catch (_) {}
            }
            state.recognition.start();
        }
    });

    elBtnVoiceLink?.addEventListener("click", async () => {
        state.isVoiceCallActive = !state.isVoiceCallActive;
        stopSpeaking();
        const voiceModule = await import('./voice.js');
        if (state.isVoiceCallActive) {
            elBtnVoiceLink.classList.add("active");
            try { state.wakeWordRecognizer?.stop(); } catch (_) {}
            try { state.recognition?.stop(); } catch (_) {}
            activateHudTab("core");
            voiceModule.updateVoiceSphereUI("CORE INITIALIZING...", "voice-sphere processing");
            voiceModule.speak("Wake-Modus aktiv.");
            setTimeout(() => {
                if (state.isVoiceCallActive && !state.isWakeSessionActive) {
                    voiceModule.startWakeWordListener();
                }
            }, 800);
        } else {
            elBtnVoiceLink.classList.remove("active");
            if (state.activeAudio) state.activeAudio.pause();
            if (state.synth) state.synth.cancel();
            voiceModule.stopWakeWordListener();
            voiceModule.endWakeSession();
            activateHudTab("browser");
            voiceModule.updateVoiceSphereUI("CORE STANDBY", "voice-sphere");
            voiceModule.speak("Sprachverbindung getrennt.");
            try { state.recognition?.stop(); } catch (_) {}
        }
    });

    if (elBtnTabBrowser && elBtnTabCore) {
        elBtnTabBrowser.addEventListener("click", () => activateHudTab("browser"));
        elBtnTabCore.addEventListener("click", () => activateHudTab("core"));
        elBtnTabLogs?.addEventListener("click", () => {
            activateHudTab("logs");
            import('./security.js').then(m => m.fetchKernelLogs());
        });
    }

    elBtnToggleVoice?.addEventListener("click", () => {
        state.isVoiceMuted = !state.isVoiceMuted;
        elBtnToggleVoice.classList.toggle("active", !state.isVoiceMuted);
        iconVoiceOn?.classList.toggle("hidden", state.isVoiceMuted);
        iconVoiceOff?.classList.toggle("hidden", !state.isVoiceMuted);
        if (state.isVoiceMuted) stopSpeaking();
    });
}

function bindModalsAndNeuralEvaluation(onStartupWarningAccepted) {
    const btnHandoffCopy = document.getElementById("handoff-btn-copy");
    const btnHandoffClose = document.getElementById("handoff-btn-close");
    const handoffModal = document.getElementById("handoff-modal");

    btnHandoffCopy?.addEventListener("click", () => {
        const body = document.getElementById("handoff-modal-content");
        if (body) {
            navigator.clipboard.writeText(body.textContent);
            btnHandoffCopy.textContent = "KOPIERT!";
            setTimeout(() => { btnHandoffCopy.textContent = "PROMPT KOPIEREN"; }, 1500);
        }
    });
    btnHandoffClose?.addEventListener("click", () => handoffModal?.classList.add("hidden"));

    const elFullMachineRow = document.getElementById("sidebar-full-machine-row");
    const elFullMachineStatus = document.getElementById("full-machine-status");
    const elFullMachineModal = document.getElementById("full-machine-modal");
    const btnFullMachineConfirm = document.getElementById("full-machine-btn-confirm");
    const btnFullMachineCancel = document.getElementById("full-machine-btn-cancel");

    elFullMachineRow?.addEventListener("click", () => {
        if (!state.isFullAutonomy) {
            elFullMachineModal?.classList.remove("hidden");
        } else {
            state.isFullAutonomy = false;
            if (elFullMachineStatus) {
                elFullMachineStatus.textContent = "DISABLED";
                elFullMachineStatus.style.color = "var(--vgt-red)";
            }
            import('./voice.js').then(m => m.speak("Vollautonomer Modus deaktiviert. Sicherheitsüberwachung aktiv."));
        }
    });

    btnFullMachineConfirm?.addEventListener("click", () => {
        state.isFullAutonomy = true;
        if (elFullMachineStatus) {
            elFullMachineStatus.textContent = "ENABLED";
            elFullMachineStatus.style.color = "var(--vgt-green)";
        }
        elFullMachineModal?.classList.add("hidden");
        import('./voice.js').then(m => m.speak("Vollautonomer Modus aktiv. Der Kernel unterliegt direkter KI-Initiative."));
    });

    btnFullMachineCancel?.addEventListener("click", () => elFullMachineModal?.classList.add("hidden"));

    const btnWarningAccept = document.getElementById("startup-warning-btn-accept");
    const warningModal = document.getElementById("startup-warning-modal");
    btnWarningAccept?.addEventListener("click", async () => {
        warningModal?.classList.add("hidden");
        if (typeof onStartupWarningAccepted === "function") {
            await onStartupWarningAccepted();
        }
    });

    const btnDonation = document.getElementById("btn-donation");
    const modalDonation = document.getElementById("donation-modal");
    const btnDonationClose = document.getElementById("donation-btn-close");
    btnDonation?.addEventListener("click", () => modalDonation?.classList.remove("hidden"));
    btnDonationClose?.addEventListener("click", () => modalDonation?.classList.add("hidden"));

    const ncWorldText = document.getElementById("nc-eval-world-text");
    const ncLocalText = document.getElementById("nc-eval-local-text");
    const ncTimestamp = document.getElementById("nc-eval-timestamp");
    const ncTriggerBtn = document.getElementById("nc-eval-trigger-btn");

    async function loadNeuralCoreEvaluation(forceUpdate = false) {
        if (!ncWorldText || !ncLocalText) return;
        try {
            if (forceUpdate) {
                ncWorldText.textContent = "GENERATING SITUATION MATRIX...";
                ncLocalText.textContent = "COMPUTING PERSONAL CORRELATIONS...";
                if (ncTriggerBtn) {
                    ncTriggerBtn.disabled = true;
                    ncTriggerBtn.textContent = "GENERATING...";
                }
            }
            const method = forceUpdate ? 'POST' : 'GET';
            const res = await fetch(`${state.API_BASE}/v1/intelligence/evaluation`, { method });
            if (!res.ok) {
                const bodyText = await res.text();
                if (res.status === 503 && bodyText.includes("evaluation_unavailable")) {
                    ncWorldText.textContent = "Automatische KI-Lagebewertung inaktiv (kein Modell konfiguriert).";
                    ncLocalText.textContent = "Aktiviere ein Modell in den Einstellungen, um lokale Korrelationen zu berechnen.";
                    if (ncTimestamp) ncTimestamp.textContent = "STATUS: NICHT KONFIGURIERT";
                    return;
                }
                throw new Error(bodyText);
            }
            const data = await res.json();
            ncWorldText.textContent = data.world_state || "Keine globalen Daten verzeichnet.";
            ncLocalText.textContent = data.local_state || "Keine lokalen Auswirkungen berechnet.";
            const dateStr = data.last_updated && !data.last_updated.startsWith("0001-")
                ? new Date(data.last_updated).toLocaleTimeString()
                : "INITIALIZING";
            if (ncTimestamp) ncTimestamp.textContent = `LAST EVALUATED: ${dateStr}`;
            if (forceUpdate) {
                window.showAethelToast?.("Neural Core Lage-Analyse erfolgreich aktualisiert!", "success");
            }
        } catch (err) {
            console.error("Failed to load situation report:", err);
            if (forceUpdate) {
                window.showAethelToast?.("Lage-Analyse fehlgeschlagen: " + err.message, "error");
            }
        } finally {
            if (ncTriggerBtn) {
                ncTriggerBtn.disabled = false;
                ncTriggerBtn.textContent = "LAGE-ANALYSE AKTUALISIEREN (PUSH)";
            }
        }
    }

    ncTriggerBtn?.addEventListener("click", () => loadNeuralCoreEvaluation(true));
    loadNeuralCoreEvaluation(false);
}

export function setupEventListeners({ onStartupWarningAccepted } = {}) {
    bindDonationCopyButtons();

    const elBtnInitiate = document.getElementById("btn-initiate");
    const elApiKey = document.getElementById("api-key");
    const elBtnUseLocal = document.getElementById("btn-use-local");
    const elBtnSend = document.getElementById("btn-send");
    const elUserInput = document.getElementById("user-input");
    const elBtnCodeCartography = document.getElementById("btn-code-cartography");

    elBtnInitiate?.addEventListener("click", handleSetupSubmit);
    elBtnUseLocal?.addEventListener("click", handleLocalOnlySetup);
    elApiKey?.addEventListener("keypress", (e) => {
        if (e.key === "Enter") handleSetupSubmit();
    });

    elBtnSend?.addEventListener("click", sendMessage);
    if (elUserInput) {
        elUserInput.addEventListener("keydown", (e) => {
            if (e.key === "Enter" && !e.shiftKey) {
                e.preventDefault();
                sendMessage();
                elUserInput.style.height = "52px";
            }
        });
        elUserInput.addEventListener("input", () => {
            elUserInput.style.height = "52px";
            const scrollHeight = elUserInput.scrollHeight;
            if (scrollHeight > 52) {
                elUserInput.style.height = Math.min(scrollHeight, 180) + "px";
            }
        });
    }

    elBtnCodeCartography?.addEventListener("click", () => {
        if (!elUserInput) return;
        const prefix = "Erstelle eine Code Kartografie für den Ordner ";
        if (!elUserInput.value.trim()) elUserInput.value = prefix;
        elUserInput.focus();
        elUserInput.setSelectionRange(elUserInput.value.length, elUserInput.value.length);
    });

    bindMountModalEvents();
    bindHudAndVoiceEvents();
    bindModalsAndNeuralEvaluation(onStartupWarningAccepted);
    setupWindowControls();
}
