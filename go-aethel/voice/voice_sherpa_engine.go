//go:build cgo && (windows || sherpa)

// Sherpa-ONNX runtime: model loading and WAV synthesis for the cgo-gated build.

package voice

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// verifyLoadAssets applies the provenance rules from model_provenance.go to the
// assets a load is about to consume. A documented hash that does not match, an
// unusable expectation or an unreadable asset refuses the load; absence of any
// documented hash keeps the historical load behaviour and records UNVERIFIED.
func (e *SherpaVoiceEngine) verifyLoadAssets(modelPath, tokensPath, dataDir string, isKokoro bool) error {
	assets := []string{modelPath, tokensPath}
	if isKokoro {
		assets = append(assets, filepath.Join(dataDir, "voices.bin"))
	}
	for _, asset := range assets {
		if strings.TrimSpace(asset) == "" {
			continue
		}
		provenance := VerifyArtifact(asset)
		RecordArtifactProvenance(provenance)
		logArtifactProvenance(provenance)
		switch provenance.Status {
		case ProvenanceVerified, ProvenanceUnverified:
			continue
		case ProvenanceMismatch:
			return fmt.Errorf(
				"SHERPA_MODEL_PROVENANCE_MISMATCH: %s has sha256 %s, documented %s (source %s)",
				filepath.Base(asset), provenance.SHA256, provenance.ExpectedSHA256, provenance.ExpectedSource)
		case ProvenanceInvalid:
			return fmt.Errorf("SHERPA_MODEL_PROVENANCE_INVALID: %s: %s", filepath.Base(asset), provenance.Detail)
		default:
			return fmt.Errorf("SHERPA_MODEL_PROVENANCE_UNREADABLE: %s: %s", filepath.Base(asset), provenance.Detail)
		}
	}
	return nil
}

// loadModelUnsafe loads a Sherpa-ONNX model (caller must hold lock)
func (e *SherpaVoiceEngine) loadModelUnsafe(voiceID, modelPath, tokensPath, dataDir string, isPiper bool, isKokoro bool) (*sherpa.OfflineTts, error) {
	if err := e.verifyLoadAssets(modelPath, tokensPath, dataDir, isKokoro); err != nil {
		return nil, err
	}

	// Sherpa-ONNX erwartet den VOLLEN Pfad zur espeak-ng-data Directory,
	// nicht den übergeordneten Model-Ordner. Piper-Stimmen (z.B. Thorsten)
	// schlagen fehl, wenn DataDir auf den falschen Ordner zeigt.
	espeakDir := filepath.Join(dataDir, "espeak-ng-data")
	effectiveDataDir := ""
	if dirExists(espeakDir) {
		effectiveDataDir = espeakDir
	}

	config := sherpa.OfflineTtsConfig{
		Model: sherpa.OfflineTtsModelConfig{
			NumThreads: 2,
			Debug:      0,
			Provider:   "cpu",
		},
		MaxNumSentences: 2,
	}

	if isKokoro {
		// Find lexicon files in dataDir
		lexiconFiles := []string{}
		entries, _ := os.ReadDir(dataDir)
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasPrefix(strings.ToLower(entry.Name()), "lexicon-") && strings.HasSuffix(strings.ToLower(entry.Name()), ".txt") {
				lexiconFiles = append(lexiconFiles, filepath.Join(dataDir, entry.Name()))
			}
		}
		lexiconsJoined := strings.Join(lexiconFiles, ",")

		config.Model.Kokoro = sherpa.OfflineTtsKokoroModelConfig{
			Model:   modelPath,
			Voices:  filepath.Join(dataDir, "voices.bin"),
			Tokens:  tokensPath,
			DataDir: effectiveDataDir,
			Lexicon: lexiconsJoined,
		}
	} else {
		config.Model.Vits = sherpa.OfflineTtsVitsModelConfig{
			Model:   modelPath,
			Tokens:  tokensPath,
			DataDir: effectiveDataDir,
		}
	}

	tts := sherpa.NewOfflineTts(&config)
	if tts == nil {
		return nil, fmt.Errorf("sherpa.NewOfflineTts returned nil (DLLs/Missing?)")
	}

	return tts, nil
}

// getModel returns a cached TTS model or loads it
func (e *SherpaVoiceEngine) getModel(voiceID string) (*sherpa.OfflineTts, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	// Extract base model name for caching (split by colon)
	baseModelID := strings.Split(voiceID, ":")[0]

	if tts, ok := e.modelCache[baseModelID]; ok {
		return tts, nil
	}

	var voice *VoiceInfo
	for i := range e.voices {
		if e.voices[i].ID == voiceID {
			voice = &e.voices[i]
			break
		}
	}
	if voice == nil {
		// Fallback: search by baseModelID if exact voiceID is not found
		for i := range e.voices {
			if strings.HasPrefix(e.voices[i].ID, baseModelID) {
				voice = &e.voices[i]
				break
			}
		}
	}
	if voice == nil {
		return nil, fmt.Errorf("SHERPA_VOICE_UNKNOWN: Stimme '%s' nicht gefunden", voiceID)
	}
	if !voice.Configured {
		msg := fmt.Sprintf("SHERPA_MODEL_MISSING: Fehlende Dateien: %s in %s/",
			strings.Join(voice.MissingFiles, ", "), voice.DataDir)
		return nil, errors.New(msg)
	}

	tts, err := e.loadModelUnsafe(baseModelID, voice.ModelPath, voice.TokensPath, voice.DataDir, voice.IsPiper, voice.IsKokoro)
	if err != nil {
		return nil, fmt.Errorf("SHERPA_MODEL_LOAD_FAILED: %w", err)
	}

	e.modelCache[voiceID] = tts
	return tts, nil
}

// float32ToWav converts float32 audio samples to WAV byte buffer (16-bit PCM)
func float32ToWav(samples []float32, sampleRate int) ([]byte, error) {
	if len(samples) == 0 {
		return nil, fmt.Errorf("no audio samples to convert")
	}
	if sampleRate < 8000 || sampleRate > 384000 {
		return nil, fmt.Errorf("sample rate outside supported WAV boundary")
	}
	const maxWAVDataBytes = 256 << 20
	dataSize64 := uint64(len(samples)) * 2
	if dataSize64 > maxWAVDataBytes {
		return nil, fmt.Errorf("audio sample buffer exceeds WAV memory boundary")
	}
	dataSize := uint32(dataSize64)     // #nosec G115 -- bounded to 256 MiB above.
	sampleRate32 := uint32(sampleRate) // #nosec G115 -- validated to 8,000..384,000 above.
	wav := make([]byte, 44+int(dataSize))
	copy(wav[0:4], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:8], 36+dataSize)
	copy(wav[8:12], "WAVE")
	copy(wav[12:16], "fmt ")
	binary.LittleEndian.PutUint32(wav[16:20], 16)
	binary.LittleEndian.PutUint16(wav[20:22], 1)
	binary.LittleEndian.PutUint16(wav[22:24], 1)
	binary.LittleEndian.PutUint32(wav[24:28], sampleRate32)
	binary.LittleEndian.PutUint32(wav[28:32], sampleRate32*2)
	binary.LittleEndian.PutUint16(wav[32:34], 2)
	binary.LittleEndian.PutUint16(wav[34:36], 16)
	copy(wav[36:40], "data")
	binary.LittleEndian.PutUint32(wav[40:44], dataSize)

	// Convert float32 -> int16 PCM with clamping
	for index, s := range samples {
		if s > 1.0 {
			s = 1.0
		} else if s < -1.0 {
			s = -1.0
		}
		pcm := int16(s * 32767)
		binary.LittleEndian.PutUint16(wav[44+index*2:46+index*2], uint16(pcm)) // #nosec G115 -- preserves the signed PCM bit pattern.
	}

	return wav, nil
}

// cleanOldAudio removes old files, keeping max 50
func (e *SherpaVoiceEngine) cleanOldAudio() {
	files, err := os.ReadDir(e.audioRoot)
	if err != nil {
		return
	}
	now := time.Now()
	maxAge := 10 * time.Minute
	maxFiles := 50

	type fe struct {
		name    string
		modTime time.Time
	}
	var entries []fe
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		entries = append(entries, fe{name: f.Name(), modTime: info.ModTime()})
	}
	// bubble sort oldest first
	for i := 0; i < len(entries); i++ {
		for j := i + 1; j < len(entries); j++ {
			if entries[i].modTime.After(entries[j].modTime) {
				entries[i], entries[j] = entries[j], entries[i]
			}
		}
	}
	removed := 0
	for i, entry := range entries {
		shouldRemove := false
		if now.Sub(entry.modTime) > maxAge {
			shouldRemove = true
		}
		if len(entries)-removed > maxFiles && i < len(entries)-maxFiles {
			shouldRemove = true
		}
		if shouldRemove {
			os.Remove(filepath.Join(e.audioRoot, entry.name))
			removed++
		}
	}
}

// splitSpeechChunks breaks long texts into bounded sentence chunks so Sherpa-ONNX's
// VITS/Piper phonemizer and ONNX graph never hit single-utterance memory/length limits.
func splitSpeechChunks(text string, maxRunes int) []string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if text == "" {
		return nil
	}
	if len([]rune(text)) <= maxRunes {
		return []string{text}
	}
	var chunks []string
	var cur strings.Builder
	curRunes := 0
	for _, word := range strings.Fields(text) {
		wRunes := len([]rune(word))
		if curRunes > 0 && curRunes+1+wRunes > maxRunes {
			chunks = append(chunks, strings.TrimSpace(cur.String()))
			cur.Reset()
			curRunes = 0
		}
		if curRunes > 0 {
			cur.WriteByte(' ')
			curRunes++
		}
		cur.WriteString(word)
		curRunes += wRunes
		if last := word[len(word)-1]; (last == '.' || last == '!' || last == '?' || last == ';') && curRunes >= maxRunes/2 {
			chunks = append(chunks, strings.TrimSpace(cur.String()))
			cur.Reset()
			curRunes = 0
		}
	}
	if cur.Len() > 0 {
		chunks = append(chunks, strings.TrimSpace(cur.String()))
	}
	return chunks
}

// Synthesize runs TTS across bounded sentence chunks and returns concatenated WAV bytes.
func (e *SherpaVoiceEngine) Synthesize(text string, voiceID string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, fmt.Errorf("text is empty")
	}
	if chars := []rune(text); len(chars) > 8000 {
		text = string(chars[:8000])
	}

	// Extract speaker ID from voiceID suffix
	speakerID := 0
	parts := strings.Split(voiceID, ":")
	if len(parts) > 1 {
		fmt.Sscanf(parts[1], "%d", &speakerID)
	}

	tts, err := e.getModel(voiceID)
	if err != nil {
		return nil, err
	}

	chunks := splitSpeechChunks(text, 280)
	if len(chunks) == 0 {
		return nil, fmt.Errorf("text is empty")
	}

	var allSamples []float32
	sampleRate := 0
	for idx, chunk := range chunks {
		generated := tts.Generate(chunk, speakerID, 1.0)
		if generated == nil || len(generated.Samples) == 0 {
			continue
		}
		if sampleRate == 0 {
			sampleRate = generated.SampleRate
		}
		if idx > 0 && len(allSamples) > 0 && sampleRate > 0 {
			pauseLen := sampleRate / 12 // ~83ms pause between chunks
			allSamples = append(allSamples, make([]float32, pauseLen)...)
		}
		allSamples = append(allSamples, generated.Samples...)
	}
	if len(allSamples) == 0 || sampleRate <= 0 {
		return nil, fmt.Errorf("generated zero audio samples")
	}

	wavBytes, err := float32ToWav(allSamples, sampleRate)
	if err != nil {
		return nil, fmt.Errorf("WAV conversion failed: %w", err)
	}

	timestamp := time.Now().UnixNano()
	filename := fmt.Sprintf("aethel_tts_%d.wav", timestamp)
	if safePath, err := cleanPath(e.audioRoot, filename); err == nil {
		_ = os.WriteFile(safePath, wavBytes, 0600)
	}

	return wavBytes, nil
}

// ListVoices returns all discovered voice profiles
func (e *SherpaVoiceEngine) ListVoices() []VoiceInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	result := make([]VoiceInfo, len(e.voices))
	copy(result, e.voices)
	return result
}

// Health returns the health status of the Sherpa engine
func (e *SherpaVoiceEngine) Health() map[string]interface{} {
	e.mu.Lock()
	defer e.mu.Unlock()

	warnings := []string{}
	configuredCount := 0
	totalCount := len(e.voices)

	for _, v := range e.voices {
		if v.Configured {
			configuredCount++
		} else {
			if len(v.MissingFiles) > 0 {
				warnings = append(warnings, fmt.Sprintf(
					"Voice '%s': fehlend %s (in %s/)",
					v.ID, strings.Join(v.MissingFiles, ", "), v.DataDir))
			} else {
				warnings = append(warnings, fmt.Sprintf(
					"Voice '%s': unvollständig (keine .onnx Datei in %s)",
					v.ID, v.DataDir))
			}
		}
	}

	if _, err := os.Stat(e.modelRoot); os.IsNotExist(err) {
		warnings = append(warnings, fmt.Sprintf("Modellverzeichnis fehlt: %s", e.modelRoot))
	}
	if _, err := os.Stat(e.audioRoot); os.IsNotExist(err) {
		warnings = append(warnings, fmt.Sprintf("Audioverzeichnis fehlt: %s", e.audioRoot))
	}
	// Provenance gaps are operator-visible here instead of only in the server log.
	warnings = append(warnings, ArtifactProvenanceWarnings()...)

	return map[string]interface{}{
		"provider":            "sherpa_local",
		"offline":             true,
		"configured":          configuredCount > 0,
		"voices":              totalCount,
		"ready":               configuredCount,
		"model_root":          e.modelRoot,
		"audio_root":          e.audioRoot,
		"artifact_provenance": ArtifactProvenanceRecords(),
		"warnings":            warnings,
	}
}

// SynthesizeResponse wraps synthesis result for API JSON
type SynthesizeResponse struct {
	Provider    string `json:"provider"`
	Offline     bool   `json:"offline"`
	Format      string `json:"format"`
	AudioBase64 string `json:"audio_base64"`
	Voice       string `json:"voice"`
	Size        int    `json:"size"`
	Duration    string `json:"duration,omitempty"`
}

// SynthesizeWithResponse runs TTS and returns a JSON-ready response
func (e *SherpaVoiceEngine) SynthesizeWithResponse(text string, voiceID string) (*SynthesizeResponse, error) {
	wavBytes, err := e.Synthesize(text, voiceID)
	if err != nil {
		return nil, err
	}

	sampleRate := 22050
	for _, v := range e.ListVoices() {
		if v.ID == voiceID {
			if v.SampleRate > 0 {
				sampleRate = v.SampleRate
			}
			break
		}
	}
	// A truncated or unexpectedly short payload must never produce a negative
	// duration in the operator response.
	const wavHeaderBytes = 44
	const bytesPerSample = 2
	numSamples := 0
	if len(wavBytes) > wavHeaderBytes {
		numSamples = (len(wavBytes) - wavHeaderBytes) / bytesPerSample
	}
	durationSec := float64(numSamples) / float64(sampleRate)

	return &SynthesizeResponse{
		Provider:    "sherpa_local",
		Offline:     true,
		Format:      "wav",
		AudioBase64: toBase64(wavBytes),
		Voice:       voiceID,
		Size:        len(wavBytes),
		Duration:    fmt.Sprintf("%.1fs", durationSec),
	}, nil
}

// toBase64 encodes bytes as standard base64 string
func toBase64(data []byte) string {
	var buf bytes.Buffer
	encoder := base64.NewEncoder(base64.StdEncoding, &buf)
	encoder.Write(data)
	encoder.Close()
	return buf.String()
}
