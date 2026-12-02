// Speech output (TTS playback + browser fallback), mic reset and speech-completed
// handling, moved verbatim from ./voice.js (repository 500-line rule).
import { state } from './state.js';
import { updateVoiceSphereUI } from './voice_ui.js';
import { activateWakeSession } from './voice.js';
import { localRecFallbackActive } from './voice_vad.js';
let speechPlaybackToken = 0;

function sanitizeSpeechText(text) {
    return String(text || '')
        .replace(/\[\[TOOL_DELTA\]\].*/g, '')
        .replace(/\[TOOL OUTPUT.*/g, '')
        .replace(/Aktion: navigate.*/g, '')
        .replace(/https?:\/\/\S+/g, 'Link')
        .replace(/[*_`#—–]/g, ' ')
        .replace(/\s+/g, ' ')
        .trim();
}

function splitSpeechChunks(text, maxChars = 260) {
    const clean = sanitizeSpeechText(text);
    if (!clean) return [];
    if (clean.length <= maxChars) return [clean];
    const sentences = clean.split(/(?<=[.!?;:])\s+/);
    const chunks = [];
    let cur = '';
    for (const part of sentences) {
        if (!part) continue;
        if (part.length > maxChars) {
            if (cur) { chunks.push(cur); cur = ''; }
            for (const word of part.split(/\s+/)) {
                if (cur && cur.length + 1 + word.length > maxChars) {
                    chunks.push(cur);
                    cur = word;
                } else {
                    cur = cur ? `${cur} ${word}` : word;
                }
            }
            continue;
        }
        if (cur && cur.length + 1 + part.length > maxChars) {
            chunks.push(cur);
            cur = part;
        } else {
            cur = cur ? `${cur} ${part}` : part;
        }
    }
    if (cur) chunks.push(cur);
    return chunks;
}

async function fetchSpeechChunkBlob(chunkText, voice) {
    const resp = await fetch(`${state.API_BASE}/v1/audio/speech`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ text: chunkText, voice, format: 'wav' })
    });
    if (!resp.ok) throw new Error(`TTS backend HTTP ${resp.status}`);
    return resp.blob();
}

function playAudioBlobOnce(blob, token) {
    return new Promise((resolve, reject) => {
        if (token !== speechPlaybackToken) return resolve('cancelled');
        const blobUrl = URL.createObjectURL(blob);
        const audio = new Audio(blobUrl);
        state.activeAudio = audio;
        const cleanup = () => {
            URL.revokeObjectURL(blobUrl);
            if (state.activeAudio === audio) state.activeAudio = null;
        };
        audio.onended = () => { cleanup(); resolve('ended'); };
        audio.onerror = (e) => { cleanup(); reject(new Error(e?.message || 'Audio playback error')); };
        audio.play().catch((err) => { cleanup(); reject(err); });
    });
}

export function stopSpeaking() {
    speechPlaybackToken += 1;
    if (state.activeAudio) {
        try { state.activeAudio.pause(); } catch(e) {}
        state.activeAudio = null;
    }
    if (state.synth) {
        try { state.synth.cancel(); } catch(e) {}
    }
    state.isAethelSpeaking = false;
    state.currentlySpeakingText = "";
}

export function resetMicButton() {
    const elBtnMic = document.getElementById("btn-mic");
    const elSpeechIndicator = document.getElementById("speech-indicator");
    if (!elBtnMic) return;

    state.isListening = false;
    const isSpeaking = (state.activeAudio && !state.activeAudio.paused) || (state.synth && state.synth.speaking);

    if (state.isVoiceCallActive) {
        if (isSpeaking) {
            elBtnMic.className = "mic-button processing";
            if (elSpeechIndicator) elSpeechIndicator.textContent = "Freisprech-Modus aktiv... Ausgabe aktiv...";
        } else {
            elBtnMic.className = "mic-button listening";
            if (state.isWakeSessionActive) {
                if (elSpeechIndicator) elSpeechIndicator.textContent = "Whisper aktiv... Warte...";
                updateVoiceSphereUI("CORE LISTENING...", "voice-sphere listening");
            } else {
                if (elSpeechIndicator) elSpeechIndicator.textContent = `Wake-Word aktiv: "${state.wakeWord || "Aethel"}"`;
                updateVoiceSphereUI("WAKE STANDBY", "voice-sphere listening");
            }
        }
    } else {
        elBtnMic.className = "mic-button";
        if (elSpeechIndicator) elSpeechIndicator.textContent = "Push-to-Talk inaktiv";
    }
}

export function handleAethelSpeechCompleted() {
    state.isAethelSpeaking = false;
    state.currentlySpeakingText = "";
    
    state.speechCooldownActive = true;
    
    if (state.isVoiceCallActive && state.isWakeSessionActive) {
        updateVoiceSphereUI("CORE LISTENING...", "voice-sphere listening");
    } else if (state.isVoiceCallActive) {
        updateVoiceSphereUI("WAKE STANDBY", "voice-sphere listening");
    } else {
        updateVoiceSphereUI("CORE STANDBY", "voice-sphere");
    }
    
    setTimeout(() => {
        state.speechCooldownActive = false;
        
        if (state.isVoiceCallActive && !state.isWakeSessionActive) {
            try { activateWakeSession(); } catch(e) {}
        } else if (localRecFallbackActive && state.isVoiceCallActive) {
            try { state.recognition.start(); } catch(e) {}
        } else if (state.pendingToolRequest && state.recognition && !state.isVoiceCallActive) {
            try {
                state.recognition.start();
                const elBtnMic = document.getElementById("btn-mic");
                const elSpeechIndicator = document.getElementById("speech-indicator");
                if (elBtnMic) elBtnMic.className = "mic-button listening";
                if (elSpeechIndicator) elSpeechIndicator.textContent = "System hört zu (Warte auf Freigabe)...";
            } catch(e) {
                console.error("Auto-start recognition failed", e);
            }
        }
    }, 1000);
}

export async function speak(text) {
    if (state.isVoiceMuted) return;

    stopSpeaking();
    const token = speechPlaybackToken;

    const cleanedText = sanitizeSpeechText(text);
    const chunks = splitSpeechChunks(cleanedText, 260);
    if (!cleanedText || chunks.length === 0) return;

    state.isAethelSpeaking = true;
    state.currentlySpeakingText = cleanedText;

    if (state.recognition) {
        try { state.recognition.stop(); } catch(e) {}
    }

    const isBrowserVoice = state.currentVoice.startsWith("browser:");
    const isPremiumVoice = ["onyx", "nova", "alloy", "echo", "fable", "shimmer"].includes(state.currentVoice);

    if (isBrowserVoice || (isPremiumVoice && !state.hasOpenAI)) {
        if (!state.synth) {
            handleAethelSpeechCompleted();
            return;
        }

        const utterance = new SpeechSynthesisUtterance(cleanedText);
        utterance.lang = 'de-DE';

        const browserVoices = state.synth.getVoices();
        let targetVoiceName = state.currentVoice.replace("browser:", "");
        let voice = browserVoices.find(v => v.name === targetVoiceName);

        if (!voice) {
            voice = browserVoices.find(v => v.lang.startsWith("de") && (v.name.toLowerCase().includes("online") || v.name.toLowerCase().includes("natural")))
                 || browserVoices.find(v => v.lang.startsWith("de"));
        }

        if (voice) utterance.voice = voice;
        utterance.onend = () => { if (token === speechPlaybackToken) handleAethelSpeechCompleted(); };
        utterance.onerror = (err) => {
            console.error("Browser speech synthesis error:", err);
            if (token === speechPlaybackToken) handleAethelSpeechCompleted();
        };
        state.synth.speak(utterance);
        return;
    }

    if (state.isVoiceCallActive) {
        updateVoiceSphereUI("CORE TRANSMITTING...", "voice-sphere speaking");
    }

    // Stream sentence chunks sequentially with 1-chunk lookahead prefetch so Sherpa-ONNX
    // never drops long replies or times out on a single giant WAV generation.
    try {
        let nextPromise = fetchSpeechChunkBlob(chunks[0], state.currentVoice);
        for (let i = 0; i < chunks.length; i++) {
            if (token !== speechPlaybackToken) return;
            let blob;
            try {
                blob = await nextPromise;
            } catch (chunkErr) {
                if (i === 0) throw chunkErr;
                console.warn(`[Voice] Skipping failed Sherpa chunk ${i + 1}/${chunks.length}:`, chunkErr.message);
                if (i + 1 < chunks.length) {
                    nextPromise = fetchSpeechChunkBlob(chunks[i + 1], state.currentVoice);
                }
                continue;
            }
            if (token !== speechPlaybackToken) return;
            if (i + 1 < chunks.length) {
                nextPromise = fetchSpeechChunkBlob(chunks[i + 1], state.currentVoice);
            }
            const status = await playAudioBlobOnce(blob, token);
            if (status === 'cancelled' || token !== speechPlaybackToken) return;
        }
        if (token === speechPlaybackToken) handleAethelSpeechCompleted();
    } catch (err) {
        if (token !== speechPlaybackToken) return;
        // Sherpa genuinely unavailable on chunk 0 → browser TTS fallback
        console.warn("[Voice] Falling back to browser TTS:", err.message);
        state.activeAudio = null;
        if (state.synth) {
            const utterance = new SpeechSynthesisUtterance(cleanedText);
            utterance.lang = 'de-DE';
            const bVoices = state.synth.getVoices();
            const deVoice = bVoices.find(v => v.lang.startsWith("de") && (v.name.toLowerCase().includes("online") || v.name.toLowerCase().includes("natural")))
                         || bVoices.find(v => v.lang.startsWith("de"));
            if (deVoice) utterance.voice = deVoice;
            utterance.onend = () => { if (token === speechPlaybackToken) handleAethelSpeechCompleted(); };
            utterance.onerror = () => { if (token === speechPlaybackToken) handleAethelSpeechCompleted(); };
            state.synth.speak(utterance);
        } else {
            handleAethelSpeechCompleted();
        }
    }
}
