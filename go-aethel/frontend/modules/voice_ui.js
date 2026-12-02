// Aethel voice sphere / HUD status painting, moved verbatim from ./voice.js
// (repository 500-line rule). The public entry re-exports it unchanged.
import { state } from './state.js';
export function updateVoiceSphereUI(statusText, classState) {
    const mainSphere = document.getElementById("voice-sphere");
    const mainStatus = document.getElementById("sphere-hud-status");
    const miniSphere = document.getElementById("control-voice-sphere");
    const miniStatus = document.getElementById("control-voice-status");

    let miniBg = "var(--vgt-cyan)";
    let miniShadow = "0 0 8px var(--vgt-cyan)";

    if (classState === "voice-sphere listening") {
        miniBg = "var(--vgt-cyan)";
        miniShadow = "0 0 12px var(--vgt-cyan)";
    } else if (classState === "voice-sphere listening active-speech") {
        miniBg = "var(--vgt-green)";
        miniShadow = "0 0 15px var(--vgt-green)";
    } else if (classState === "voice-sphere speaking") {
        miniBg = "var(--vgt-purple)";
        miniShadow = "0 0 15px var(--vgt-purple)";
    } else if (classState === "voice-sphere processing") {
        miniBg = "var(--vgt-orange)";
        miniShadow = "0 0 12px var(--vgt-orange)";
    } else {
        miniBg = "rgba(0, 240, 255, 0.4)";
        miniShadow = "none";
    }

    if (mainSphere) mainSphere.className = classState;
    if (mainStatus) mainStatus.textContent = statusText;
    if (miniSphere) {
        miniSphere.style.background = miniBg;
        miniSphere.style.boxShadow = miniShadow;
    }
    if (miniStatus) miniStatus.textContent = statusText;

    // Support for the Sphere Workspace background canvas
    const workspaceSphere = document.getElementById("workspace-sphere");
    let workState = "idle";
    if (classState.includes("speaking") || classState.includes("active-speech")) workState = "speaking";
    else if (classState.includes("processing")) workState = "processing";
    else if (classState.includes("listening")) workState = "listening";
    if (workspaceSphere) {
        workspaceSphere.className = "sphere-canvas " + workState;
    }
    const aethelCore = document.getElementById('sphere-aethel-core');
    const aethelCoreStatus = document.getElementById('sphere-aethel-core-status');
    if (aethelCore) {
        if (!state.isVoiceCallActive) {
            aethelCore.dataset.state = 'muted';
            if (aethelCoreStatus) aethelCoreStatus.textContent = 'STUMM';
        } else {
            const coreState = workState === 'processing' ? 'working' : workState === 'speaking' ? 'answering' : (state.isWakeSessionActive ? 'listening' : 'standby');
            aethelCore.dataset.state = coreState;
            if (aethelCoreStatus) aethelCoreStatus.textContent = coreState === 'listening' ? 'HÖRT ZU' : coreState === 'working' ? 'ARBEITET' : coreState === 'answering' ? 'ANTWORTET' : 'BEREIT';
        }
    }
}
