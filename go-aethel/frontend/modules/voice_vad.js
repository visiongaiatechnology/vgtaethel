// Whisper VAD capture pipeline and browser SpeechRecognition fallback, moved
// verbatim from ./voice.js (repository 500-line rule).
import { state } from './state.js';
import { updateVoiceSphereUI } from './voice_ui.js';
import { handleWhisperTranscript } from './voice.js';
let mediaStream = null;
let vadRecorder = null;
let audioContext = null;
let analyserNode = null;
let isRecordingVad = false;
let vadChunks = [];
let silenceTimer = null;
let lastSpeechTime = 0;
let localRecFallbackActive = false;
const SPEAKING_THRESHOLD = 0.012;
const SILENCE_DELAY = 1200;

export async function startWhisperVad() {
    if (audioContext) return;
    
    try {
        mediaStream = await navigator.mediaDevices.getUserMedia({ audio: true });
        
        const elSpeechIndicator = document.getElementById("speech-indicator");

        // Create a fresh MediaRecorder for each utterance — reusing the same
        // instance after stop() is unreliable in Chromium/WebView2.
        function createFreshRecorder() {
            const rec = new MediaRecorder(mediaStream, { mimeType: 'audio/webm' });
            let chunks = [];

            rec.ondataavailable = (e) => {
                if (e.data && e.data.size > 0) chunks.push(e.data);
            };

            rec.onstop = async () => {
                const blob = new Blob(chunks, { type: 'audio/webm' });
                chunks = [];

                if (blob.size < 1000) return;

                try {
                    if (elSpeechIndicator) {
                        elSpeechIndicator.textContent = "Analysiere Sprache mit Whisper...";
                    }
                    updateVoiceSphereUI("CORE PROCESSING...", "voice-sphere processing");

                    const formData = new FormData();
                    formData.append("audio", blob, "speech.webm");

                    const res = await fetch(`${state.API_BASE}/v1/audio/transcribe`, {
                        method: 'POST',
                        body: formData
                    });

                    if (res.status === 401 || res.status === 500) {
                        console.warn(`Whisper transcription endpoint returned status ${res.status}, falling back to local SpeechRecognition...`);
                        stopWhisperVad();
                        startLocalSpeechRecognitionFallback();
                        return;
                    }

                    const data = await res.json();
                    const transcript = (data.text || "").trim();

                    if (transcript) {
                        handleWhisperTranscript(transcript);
                    } else {
                        if (state.isVoiceCallActive) updateVoiceSphereUI("CORE LISTENING...", "voice-sphere listening");
                    }
                } catch(e) {
                    console.error("Whisper transcription failed, falling back to local SpeechRecognition...", e);
                    stopWhisperVad();
                    startLocalSpeechRecognitionFallback();
                }
            };

            return rec;
        }

        // Replace global vadRecorder with the factory approach
        vadRecorder = createFreshRecorder();
        
        const AudioContextClass = window.AudioContext || window.webkitAudioContext;
        audioContext = new AudioContextClass();
        if (audioContext.state === 'suspended') {
            audioContext.resume().catch(err => console.warn("Failed to resume AudioContext", err));
        }
        const source = audioContext.createMediaStreamSource(mediaStream);
        analyserNode = audioContext.createAnalyser();
        analyserNode.fftSize = 512;
        source.connect(analyserNode);
        
        const bufferLength = analyserNode.frequencyBinCount;
        const dataArray = new Float32Array(bufferLength);
        
        isRecordingVad = false;
        
        function checkVolume() {
            if (!audioContext || audioContext.state === 'closed') return;
            
            analyserNode.getFloatTimeDomainData(dataArray);
            
            let sumSquares = 0.0;
            for (let i = 0; i < dataArray.length; i++) {
                sumSquares += dataArray[i] * dataArray[i];
            }
            const rms = Math.sqrt(sumSquares / dataArray.length);
            
            if (state.isAethelSpeaking || state.speechCooldownActive) {
                if (isRecordingVad) {
                    try { vadRecorder.stop(); } catch(e) {}
                    isRecordingVad = false;
                    clearTimeout(silenceTimer);
                    silenceTimer = null;
                    // Prepare a fresh recorder for next utterance
                    vadRecorder = createFreshRecorder();
                }
                requestAnimationFrame(checkVolume);
                return;
            }
            
            if (rms > SPEAKING_THRESHOLD) {
                lastSpeechTime = Date.now();
                if (!isRecordingVad) {
                    console.log("Speech detected, starting fresh recording...");
                    isRecordingVad = true;
                    // Always use a known-inactive recorder
                    if (vadRecorder.state !== 'inactive') {
                        vadRecorder = createFreshRecorder();
                    }
                    try { vadRecorder.start(250); } catch(e) {
                        console.error("MediaRecorder start failed, retrying with fresh instance:", e);
                        vadRecorder = createFreshRecorder();
                        try { vadRecorder.start(250); } catch(e2) {
                            console.error("MediaRecorder double-start failed:", e2);
                            isRecordingVad = false;
                        }
                    }
                    updateVoiceSphereUI("CORE SPEAKING...", "voice-sphere listening active-speech");
                }
                
                clearTimeout(silenceTimer);
                silenceTimer = null;
            } else {
                if (isRecordingVad && !silenceTimer) {
                    silenceTimer = setTimeout(() => {
                        console.log("Silence duration met, stopping recorder...");
                        if (isRecordingVad) {
                            const oldRecorder = vadRecorder;
                            // Prepare fresh recorder BEFORE stopping so next utterance is ready
                            vadRecorder = createFreshRecorder();
                            isRecordingVad = false;
                            try { oldRecorder.stop(); } catch(e) {}
                        }
                        silenceTimer = null;
                    }, SILENCE_DELAY);
                }
            }
            
            requestAnimationFrame(checkVolume);
        }
        
        checkVolume();
        
    } catch(e) {
        console.error("Failed to start Whisper VAD stream, falling back to local SpeechRecognition", e);
        const elSpeechIndicator = document.getElementById("speech-indicator");
        if (elSpeechIndicator) elSpeechIndicator.textContent = "Mikrofon Zugriff für VAD verweigert.";
        startLocalSpeechRecognitionFallback();
    }
}


export function stopWhisperVad() {
    localRecFallbackActive = false;
    if (audioContext) {
        try { audioContext.close(); } catch(e) {}
        audioContext = null;
    }
    if (mediaStream) {
        mediaStream.getTracks().forEach(t => t.stop());
        mediaStream = null;
    }
    if (vadRecorder && vadRecorder.state !== 'inactive') {
        try { vadRecorder.stop(); } catch(e) {}
    }
    vadRecorder = null;
    isRecordingVad = false;
    clearTimeout(silenceTimer);
    silenceTimer = null;
}

export function startLocalSpeechRecognitionFallback() {
    if (localRecFallbackActive) return;
    
    const SpeechRec = window.SpeechRecognition || window.webkitSpeechRecognition;
    if (!SpeechRec) {
        console.error("Local browser SpeechRecognition API not supported on this client.");
        return;
    }
    
    localRecFallbackActive = true;
    console.log("[Voice] Starting browser-native SpeechRecognition fallback...");
    
    if (!state.recognition) {
        state.recognition = new SpeechRec();
        state.recognition.continuous = false;
        state.recognition.lang = 'de-DE';
        state.recognition.interimResults = false;
        
        state.recognition.onstart = () => {
            updateVoiceSphereUI("CORE LISTENING...", "voice-sphere listening");
        };
        
        state.recognition.onresult = async (event) => {
            const transcript = event.results[event.results.length - 1][0].transcript;
            if (transcript.trim()) {
                console.log("[Voice fallback] Transcribed:", transcript);
                handleWhisperTranscript(transcript);
            }
        };
        
        state.recognition.onerror = (e) => {
            if (e.error !== "no-speech" && e.error !== "aborted") {
                console.error("Local SpeechRecognition fallback error:", e.error);
            }
        };
        
        state.recognition.onend = () => {
            if (state.isVoiceCallActive && localRecFallbackActive) {
                setTimeout(() => {
                    if (state.isVoiceCallActive && !state.isAethelSpeaking && localRecFallbackActive) {
                        try { state.recognition.start(); } catch(err) {}
                    }
                }, 300);
            }
        };
    }
    
    try {
        state.recognition.start();
    } catch(e) {
        console.warn("SpeechRecognition already active or failed to start:", e.message);
    }
}


export { localRecFallbackActive };
