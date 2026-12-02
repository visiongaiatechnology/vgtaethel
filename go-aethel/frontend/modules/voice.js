import { state } from './state.js';
import * as api from './api.js';
import { rejectTool, executeApprovedTool } from './chat.js';
import { updateVoiceSphereUI } from './voice_ui.js';
import { speak, stopSpeaking, resetMicButton, handleAethelSpeechCompleted } from './voice_speech.js';
import { startWhisperVad, stopWhisperVad, startLocalSpeechRecognitionFallback } from './voice_vad.js';
export { updateVoiceSphereUI, speak, stopSpeaking, resetMicButton, handleAethelSpeechCompleted, startWhisperVad, stopWhisperVad, startLocalSpeechRecognitionFallback };

export function handlePendingToolResponse(text) {
    if (!state.pendingToolRequest) return false;
    
    const textClean = text.toLowerCase().trim().replace(/[.,\/#!$%\^&\*;:{}=\-_`~()!?]/g, "");
    
    const rejectRoots = ["nein", "nee", "ne", "no", "n", "nicht", "ablehn", "block", "brech", "weiger", "stop", "stopp", "halt"];
    if (rejectRoots.some(root => textClean.includes(root))) {
        const req = state.pendingToolRequest;
        state.pendingToolRequest = null;
        rejectTool(req.msgIndex);
        return true;
    }
    
    const isHighRisk = state.pendingToolRequest.riskLevel === "High" || state.pendingToolRequest.riskLevel === "Critical" || state.pendingToolRequest.riskLevel === "Forbidden";
    
    if (isHighRisk) {
        const secureConfirmRoots = ["bestätig", "bestaetig", "freigeb", "confirm"];
        if (secureConfirmRoots.some(root => textClean.includes(root))) {
            const req = state.pendingToolRequest;
            state.pendingToolRequest = null;
            executeApprovedTool(req.msgIndex, req.name, req.args, req.approvalToken || "");
            return true;
        }
        
        const simpleApproveRoots = ["ja", "jo", "jep", "ok", "yes", "y", "mach", "go"];
        if (simpleApproveRoots.some(root => textClean.includes(root))) {
            speak("Sicherheitsfreigabe verweigert. Sagen Sie: 'Aethel, bestätige Ausführung'.");
            return true;
        }
    } else {
        const approveRoots = ["ja", "jo", "jep", "ok", "yes", "y", "geb", "gib", "frei", "laub", "führ", "fuehr", "stät", "staet", "genehm", "mach", "go", "feuer", "freigeb", "freigab", "erlaub", "bestätig", "bestaetig"];
        if (approveRoots.some(root => textClean.includes(root))) {
            const req = state.pendingToolRequest;
            state.pendingToolRequest = null;
            executeApprovedTool(req.msgIndex, req.name, req.args, req.approvalToken || "");
            return true;
        }
    }
    
    return false;
}

export function setupSpeechRecognition() {
    const SpeechRec = window.SpeechRecognition || window.webkitSpeechRecognition;
    const elSpeechIndicator = document.getElementById("speech-indicator");
    const elBtnMic = document.getElementById("btn-mic");

    if (!SpeechRec) {
        if (elSpeechIndicator) elSpeechIndicator.textContent = "Sprachsteuerung im Browser nicht unterstützt.";
        if (elBtnMic) elBtnMic.disabled = true;
        return;
    }

    state.recognition = new SpeechRec();
    state.recognition.continuous = false;
    state.recognition.lang = 'de-DE';
    state.recognition.interimResults = true;
    state.recognition.maxAlternatives = 1;

    state.recognition.onstart = () => {
        state.isListening = true;
        if (elBtnMic) elBtnMic.className = "mic-button listening";

        if (state.isVoiceCallActive) {
            if (elSpeechIndicator) elSpeechIndicator.textContent = "Freisprech-Modus aktiv... Bitte sprechen.";
            updateVoiceSphereUI("CORE LISTENING...", "voice-sphere listening");
        } else {
            if (elSpeechIndicator) elSpeechIndicator.textContent = "System hört zu... Sprechen Sie jetzt.";
        }
    };

    state.recognition.onresult = async (event) => {
        const result = event.results[event.results.length - 1];
        const isFinal = result.isFinal;
        const transcript = result[0].transcript.toLowerCase().trim();
        
        if (!isFinal) {
            if (state.isAethelSpeaking && transcript.length > 1) {
                const cleanSpeakingText = state.currentlySpeakingText.toLowerCase();
                if (!cleanSpeakingText.includes(transcript)) {
                    console.log("Barge-in detected via interim result:", transcript);
                    stopSpeaking();
                    updateVoiceSphereUI("CORE LISTENING...", "voice-sphere listening");
                    
                    if (elSpeechIndicator) elSpeechIndicator.textContent = `Interrupted: "${transcript}"`;
                    try { state.recognition.stop(); } catch(e) {}
                    return;
                }
            }
            return;
        }
        
        if (state.speechCooldownActive) {
            console.log("Ignored result due to speech cooldown (echo prevention)");
            return;
        }
        
        if (state.currentlySpeakingText) {
            const cleanTranscript = transcript.replace(/[^a-zA-Z0-9 ]/g, "").toLowerCase();
            const cleanAethelText = state.currentlySpeakingText.replace(/[^a-zA-Z0-9 ]/g, "").toLowerCase();
            
            if (cleanAethelText.includes(cleanTranscript) || cleanTranscript.includes(cleanAethelText)) {
                console.log("Discarded final result (echo match):", transcript);
                return;
            }
        }
        
        if (state.pendingToolRequest) {
            if (elSpeechIndicator) elSpeechIndicator.textContent = `Erkannt: "${transcript}" (Sprachfreigabe)`;
            if (handlePendingToolResponse(transcript)) {
                return;
            }
        }
        
        const isAgentActive = state.views.agent && !state.views.agent.classList.contains("hidden");
        const inputId = isAgentActive ? "agent-user-input" : "user-input";
        const elUserInput = document.getElementById(inputId);
        if (elUserInput) {
            elUserInput.value = result[0].transcript;
            if (elSpeechIndicator) elSpeechIndicator.textContent = `Erkannt: "${result[0].transcript}"`;
            if (isAgentActive) {
                const { sendOperatorFeedback } = await import('./agent_builder.js');
                sendOperatorFeedback();
            } else {
                const { sendMessage } = await import('./chat.js');
                sendMessage();
            }
        }
    };

    state.recognition.onerror = (event) => {
        console.error("Speech recognition error", event.error);
        if (event.error !== "no-speech") {
            if (elSpeechIndicator) elSpeechIndicator.textContent = `Sprachfehler: ${event.error}`;
        }
        resetMicButton();
    };

    state.recognition.onend = () => {
        resetMicButton();
    };
}

export async function refreshVoiceHealthHUD() {
    try {
        const status = await api.getVoiceHealth();

        const healthStatus = document.getElementById("voice-health-status");
        const healthOpenai = document.getElementById("voice-health-openai");
        const healthSapi5 = document.getElementById("voice-health-sapi5");
        const healthWhisper = document.getElementById("voice-health-whisper");

        if (healthStatus) {
            healthStatus.textContent = status.status;
            if (status.status.startsWith("ONLINE")) {
                healthStatus.className = "cyan-text";
            } else {
                healthStatus.className = "yellow-text";
            }
        }

        const setHealthBadge = (el, available) => {
            if (!el) return;
            if (available) {
                el.textContent = "ACTIVE";
                el.className = "green-text";
            } else {
                el.textContent = "UNAVAILABLE";
                el.className = "red-text";
            }
        };

        setHealthBadge(healthOpenai, status.openai_tts_available);
        setHealthBadge(healthSapi5, status.local_sapi5_available);
        setHealthBadge(healthWhisper, status.groq_whisper_available);

    } catch(e) {
        console.error("Failed to load voice subsystem health logs", e);
        const healthStatus = document.getElementById("voice-health-status");
        if (healthStatus) { healthStatus.textContent = "CORE UNREACHABLE"; healthStatus.className = "red-text"; }
    }
}

const WAKE_SESSION_MS = 45000;

function normalizeWakeText(value) {
    return String(value || "")
        .toLowerCase()
        .normalize("NFD")
        .replace(/[\u0300-\u036f]/g, "")
        .replace(/[^a-z0-9äöüß ]/gi, " ")
        .replace(/\s+/g, " ")
        .trim();
}

function configuredWakeWords() {
    const base = normalizeWakeText(state.wakeWord || "aethel");
    const words = new Set([base, "aethel", "athel", "ethel", "äthel"]);
    return [...words].filter(Boolean);
}

export function startWakeWordListener() {
    if (state.isSphereActive) {
        if (state.isVoiceCallActive && !state.isWakeSessionActive) {
            activateWakeSession();
        }
        return;
    }
    const SpeechRec = window.SpeechRecognition || window.webkitSpeechRecognition;
    const elSpeechIndicator = document.getElementById("speech-indicator");
    if (!SpeechRec || state.isWakeWordArmed) return;

    if (!state.wakeWordRecognizer) {
        state.wakeWordRecognizer = new SpeechRec();
        state.wakeWordRecognizer.continuous = false;
        state.wakeWordRecognizer.lang = 'de-DE';
        state.wakeWordRecognizer.interimResults = false;
        state.wakeWordRecognizer.maxAlternatives = 1;

        state.wakeWordRecognizer.onstart = () => {
            state.isWakeWordArmed = true;
            if (!state.isWakeSessionActive) {
                updateVoiceSphereUI("WAKE STANDBY", "voice-sphere listening");
                if (elSpeechIndicator) elSpeechIndicator.textContent = `Wake-Word aktiv: "${state.wakeWord || "Aethel"}"`;
            }
        };

        state.wakeWordRecognizer.onresult = (event) => {
            const result = event.results[event.results.length - 1];
            const transcript = normalizeWakeText(result?.[0]?.transcript || "");
            const matched = configuredWakeWords().some(word => transcript.includes(word));
            if (matched && state.isVoiceCallActive && !state.isWakeSessionActive) {
                activateWakeSession();
            }
        };

        state.wakeWordRecognizer.onerror = (event) => {
            if (event.error !== "no-speech" && event.error !== "aborted") {
                console.warn("Wake recognition error", event.error);
            }
        };

        state.wakeWordRecognizer.onend = () => {
            state.isWakeWordArmed = false;
            if (state.isVoiceCallActive && !state.isWakeSessionActive) {
                setTimeout(() => {
                    try { startWakeWordListener(); } catch(e) {}
                }, 500);
            }
        };
    }

    try {
        state.wakeWordRecognizer.start();
    } catch(e) {
        state.isWakeWordArmed = false;
    }
}

export function stopWakeWordListener() {
    state.isWakeWordArmed = false;
    if (state.wakeWordRecognizer) {
        try { state.wakeWordRecognizer.stop(); } catch(e) {}
    }
}

export function endWakeSession() {
    state.isWakeSessionActive = false;
    if (state.wakeSessionTimer) {
        clearTimeout(state.wakeSessionTimer);
        state.wakeSessionTimer = null;
    }
    stopWhisperVad();
    if (state.isVoiceCallActive) {
        updateVoiceSphereUI("WAKE STANDBY", "voice-sphere listening");
        startWakeWordListener();
    } else {
        updateVoiceSphereUI("CORE STANDBY", "voice-sphere");
    }
}

export function extendWakeSession() {
    if (!state.isWakeSessionActive) return;
    if (state.wakeSessionTimer) clearTimeout(state.wakeSessionTimer);
    state.wakeSessionTimer = setTimeout(() => {
        if (!state.isAethelSpeaking && !state.pendingToolRequest) {
            endWakeSession();
        } else {
            extendWakeSession();
        }
    }, WAKE_SESSION_MS);
}

export function activateWakeSession() {
    if (!state.isVoiceCallActive || state.isWakeSessionActive) return;
    stopWakeWordListener();
    state.isWakeSessionActive = true;
    updateVoiceSphereUI("AETHEL AKTIV", "voice-sphere processing");
    const elSpeechIndicator = document.getElementById("speech-indicator");
    if (elSpeechIndicator) elSpeechIndicator.textContent = "Aethel aktiv. Whisper wird aktiviert...";
    if (!localRecFallbackActive) {
        speak("Ja, ich höre.");
    }
    setTimeout(() => {
        if (state.isVoiceCallActive && state.isWakeSessionActive) {
            startWhisperVad();
            extendWakeSession();
        }
    }, 900);
}

export async function handleWhisperTranscript(transcript) {
    if (!transcript) return;
    extendWakeSession();
    const textLower = transcript.toLowerCase().trim();
    const textClean = textLower.replace(/[.,\/#!$%\^&\*;:{}=\-_`~()!?]/g, "");

    const hallucinations = [
        "vielen dank", "vielen dank fürs zuschauen", "vielen dank fur das zuschauen",
        "thank you", "thank you for watching", "untertitel", "untertitel von amara.org",
        "untertitel im auftrag der zdfredaktion", "untertitelung", "untertitelung des zdf",
        "untertitelung des zdf 2020", "untertitelung zdf 2020", "zdf untertitel",
        "zdf", "zdf 2020", "musik", "music", "lachen", "laughter", "gerausche",
        "rauschen", "husten", "applause", "applaus"
    ];

    if (hallucinations.includes(textClean) || textClean === "") {
        console.log("Discarded Whisper VAD hallucination:", transcript);
        if (state.isVoiceCallActive) {
            updateVoiceSphereUI("CORE LISTENING...", "voice-sphere listening");
        }
        return;
    }
    
    if (state.pendingToolRequest) {
        const elSpeechIndicator = document.getElementById("speech-indicator");
        if (elSpeechIndicator) elSpeechIndicator.textContent = `Erkannt: "${transcript}" (Sprachfreigabe)`;
        if (handlePendingToolResponse(transcript)) {
            return;
        }
    }
    
    const isAgentActive = state.views.agent && !state.views.agent.classList.contains("hidden");
    const inputId = isAgentActive ? "agent-user-input" : "user-input";
    const elUserInput = document.getElementById(inputId);
    const elSpeechIndicator = document.getElementById("speech-indicator");
    if (elUserInput) {
        elUserInput.value = transcript;
        if (elSpeechIndicator) elSpeechIndicator.textContent = `Erkannt: "${transcript}"`;
        if (isAgentActive) {
            const { sendOperatorFeedback } = await import('./agent_builder.js');
            sendOperatorFeedback();
        } else {
            const { sendMessage } = await import('./chat.js');
            sendMessage();
        }
    }
}

/**
 * Toggle Aethel voice listening / active wake session on and off
 */
export function toggleVoiceListening() {
    state.isVoiceCallActive = !state.isVoiceCallActive;
    stopSpeaking();

    const btnVoiceLink = document.getElementById("btn-voice-link");
    const aethelCore = document.getElementById("sphere-aethel-core");
    const aethelCoreStatus = document.getElementById("sphere-aethel-core-status");

    if (state.isVoiceCallActive) {
        if (btnVoiceLink) btnVoiceLink.classList.add("active");
        if (aethelCore) aethelCore.dataset.state = "listening";
        if (aethelCoreStatus) aethelCoreStatus.textContent = "HÖRT ZU";
        
        updateVoiceSphereUI("CORE INITIALIZING...", "voice-sphere processing");
        speak("Aethel Sprachdienst aktiviert.");
        setTimeout(() => {
            if (state.isVoiceCallActive) {
                activateWakeSession();
            }
        }, 800);
    } else {
        if (btnVoiceLink) btnVoiceLink.classList.remove("active");
        if (aethelCore) aethelCore.dataset.state = "muted";
        if (aethelCoreStatus) aethelCoreStatus.textContent = "STUMM";

        stopWakeWordListener();
        endWakeSession();
        stopWhisperVad();
        if (state.recognition) {
            try { state.recognition.stop(); } catch(e) {}
        }
        updateVoiceSphereUI("VOICE DEAKTIVIERT", "voice-sphere");
        window.dispatchEvent(new CustomEvent('aethel:toast', {
            detail: { message: 'Aethel Sprachdienst stummgeschaltet / deaktiviert.', type: 'info' }
        }));
    }
}

// Global hook & click event on Sphere central core orb
window.toggleVoiceListening = toggleVoiceListening;

if (typeof document !== 'undefined') {
    const bindCoreClick = () => {
        const core = document.getElementById('sphere-aethel-core');
        if (core && core.dataset.vgtVoiceBound !== 'true') {
            core.dataset.vgtVoiceBound = 'true';
            core.addEventListener('click', (e) => {
                e.preventDefault();
                e.stopPropagation();
                toggleVoiceListening();
            });
        }
    };
    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', bindCoreClick);
    } else {
        bindCoreClick();
    }
}

