//go:build cgo && (windows || sherpa)

package voice

import (
	"fmt"
	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// VoiceInfo represents a Sherpa-ONNX voice configuration
type VoiceInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Language   string `json:"language"`
	Gender     string `json:"gender,omitempty"`
	Provider   string `json:"provider"`
	Offline    bool   `json:"offline"`
	Configured bool   `json:"configured"`
	ModelPath  string `json:"-"`
	TokensPath string `json:"-"`
	DataDir    string `json:"-"`
	SpeakerID  int    `json:"speaker_id"`
	SampleRate int    `json:"sample_rate"`
	IsPiper    bool   `json:"-"`
	IsKokoro   bool   `json:"-"`
	ModelFile  string `json:"-"`
	// MissingFiles lists what's needed to make the voice usable
	MissingFiles []string `json:"-"`
}

// requiredVoiceFiles scans a voice data directory and returns:
//   - modelFile: the first .onnx file found (or "" if none)
//   - isPiper: true if it's a Piper model (requires voices.bin & espeak-ng-data)
//   - required: list of files/dirs that MUST exist for the voice to be usable
//   - optional: list of files that are nice-to-have
func requiredVoiceFiles(dataDir string) (modelFile string, isPiper bool, isKokoro bool, required []string, optional []string) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return "", false, false, nil, nil
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".onnx") {
			modelFile = e.Name()
			break
		}
	}
	if modelFile == "" {
		return "", false, false, nil, nil
	}

	baseName := strings.ToLower(filepath.Base(dataDir))
	hasVoices := fileExists(filepath.Join(dataDir, "voices.bin"))
	hasEspeak := dirExists(filepath.Join(dataDir, "espeak-ng-data"))

	isKokoro = strings.Contains(baseName, "kokoro")
	isPiper = false

	if isKokoro {
		required = []string{modelFile, "tokens.txt", "voices.bin", "espeak-ng-data"}
		optional = nil
	} else {
		// Strongest signal: voices.bin or espeak-ng-data exist -> definitely Piper
		if hasVoices || hasEspeak {
			isPiper = true
		}

		// Heuristic: folder name contains "piper" but NOT "vits"
		if strings.Contains(baseName, "piper") && !strings.Contains(baseName, "vits") {
			isPiper = true
		}

		// If folder name contains "vits", treat as VITS regardless of name heuristics
		if strings.Contains(baseName, "vits-piper") || strings.Contains(baseName, "thorsten") {
			return modelFile, true, false, []string{modelFile, "tokens.txt", "espeak-ng-data"}, nil
		}

		if isPiper {
			required = []string{modelFile, "tokens.txt", "voices.bin", "espeak-ng-data"}
			optional = nil
		} else {
			// VITS / Piper-VITS braucht tokens.txt für Sherpa zuverlässig
			required = []string{modelFile, "tokens.txt"}
			optional = nil
		}
	}

	return
}

// SherpaVoiceEngine manages local offline TTS via Sherpa-ONNX
type SherpaVoiceEngine struct {
	modelRoot  string
	audioRoot  string
	voices     []VoiceInfo
	mu         sync.Mutex
	modelCache map[string]*sherpa.OfflineTts
}

// NewSherpaVoiceEngine creates a new Sherpa-ONNX voice engine
func NewSherpaVoiceEngine(modelRoot, audioRoot string) *SherpaVoiceEngine {
	if modelRoot == "" {
		modelRoot = "./vgt_workspace/models/sherpa"
	}
	if audioRoot == "" {
		audioRoot = "./vgt_workspace/audio"
	}

	return &SherpaVoiceEngine{
		modelRoot:  modelRoot,
		audioRoot:  audioRoot,
		voices:     make([]VoiceInfo, 0),
		modelCache: make(map[string]*sherpa.OfflineTts),
	}
}

// fileExists checks if a file exists and is readable
func fileExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !info.IsDir()
}

// dirExists checks if a directory exists
func dirExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

// cleanPath prevents path traversal attacks
func cleanPath(base, sub string) (string, error) {
	absBase, err := filepath.Abs(base)
	if err != nil {
		return "", fmt.Errorf("invalid base path: %w", err)
	}
	joined := filepath.Join(absBase, sub)
	canon := filepath.Clean(joined)
	rel, err := filepath.Rel(absBase, canon)
	if err != nil || strings.HasPrefix(rel, "..") || strings.HasPrefix(rel, "\\..") {
		return "", fmt.Errorf("path traversal detected: %s", sub)
	}
	return canon, nil
}

// Init scans the model directory and discovers available voices
func (e *SherpaVoiceEngine) Init() error {
	// Reaping old audio touches only the immutable audio root and the filesystem,
	// so it needs no lock. Running it under the lock made every voice query wait
	// for a directory listing and a series of file removals.
	e.cleanOldAudio()

	e.mu.Lock()
	defer e.mu.Unlock()

	entries, err := os.ReadDir(e.modelRoot)
	if err != nil {
		_ = os.MkdirAll(e.audioRoot, 0700)
		return nil
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		voiceID := entry.Name()
		dataDir := filepath.Join(e.modelRoot, voiceID)

		modelFile, isPiper, isKokoro, required, optional := requiredVoiceFiles(dataDir)
		if modelFile == "" {
			// Keine .onnx Datei – kein gültiges Modellverzeichnis
			continue
		}

		modelPath := filepath.Join(dataDir, modelFile)
		tokensPath := ""

		// Prüfe required files
		missing := []string{}
		for _, fn := range required {
			fpath := filepath.Join(dataDir, fn)
			if !fileExists(fpath) && !dirExists(fpath) {
				missing = append(missing, fn)
			}
		}

		// Prüfe optional files – tokens.txt ist für VITS optional
		optionalMissing := []string{}
		for _, fn := range optional {
			fpath := filepath.Join(dataDir, fn)
			if !fileExists(fpath) && !dirExists(fpath) {
				optionalMissing = append(optionalMissing, fn)
			}
		}

		configured := len(missing) == 0

		// Setze tokensPath nur, wenn tokens.txt existiert
		if fileExists(filepath.Join(dataDir, "tokens.txt")) {
			tokensPath = filepath.Join(dataDir, "tokens.txt")
		}

		if isKokoro {
			// Register popular Kokoro speakers as individual voice options
			speakers := []struct {
				ID   int
				Name string
				Lang string
			}{
				{0, "Alloy (US Female)", "en"},
				{7, "Nova (US Female)", "en"},
				{11, "Adam (US Male)", "en"},
				{12, "Echo (US Male)", "en"},
				{20, "Alice (GB Female)", "en"},
				{21, "Emma (GB Female)", "en"},
				{24, "Daniel (GB Male)", "en"},
				{28, "Dora (ES Female)", "es"},
				{30, "Alex (ES Male)", "es"},
				{32, "Lacey (FR Female)", "fr"},
				{33, "William (FR Male)", "fr"},
			}
			for _, sp := range speakers {
				vi := VoiceInfo{
					ID:         fmt.Sprintf("%s:%d", voiceID, sp.ID),
					Name:       fmt.Sprintf("%s - %s", voiceID, sp.Name),
					Language:   sp.Lang,
					Provider:   "sherpa_local",
					Offline:    true,
					Configured: configured,
					ModelPath:  modelPath,
					TokensPath: tokensPath,
					DataDir:    dataDir,
					SpeakerID:  sp.ID,
					SampleRate: 24000,
					IsPiper:    false,
					IsKokoro:   true,
					ModelFile:  modelFile,
				}
				if !configured {
					vi.MissingFiles = missing
					vi.Name = fmt.Sprintf("%s (fehlend: %s)", vi.ID, strings.Join(missing, ", "))
				}
				e.voices = append(e.voices, vi)
			}
		} else {
			vi := VoiceInfo{
				ID:         voiceID,
				Name:       voiceID,
				Language:   e.detectLanguage(voiceID),
				Provider:   "sherpa_local",
				Offline:    true,
				Configured: configured,
				ModelPath:  modelPath,
				TokensPath: tokensPath,
				DataDir:    dataDir,
				SpeakerID:  0,
				SampleRate: 22050,
				IsPiper:    isPiper,
				IsKokoro:   false,
				ModelFile:  modelFile,
			}
			if !configured {
				vi.MissingFiles = missing
				vi.Name = fmt.Sprintf("%s (fehlend: %s)", voiceID, strings.Join(missing, ", "))
			} else if len(optionalMissing) > 0 {
				vi.Name = fmt.Sprintf("%s (optional fehlend: %s)", voiceID, strings.Join(optionalMissing, ", "))
			}
			e.voices = append(e.voices, vi)
		}
	}

	return nil
}

// detectLanguage tries to detect language from voice ID
func (e *SherpaVoiceEngine) detectLanguage(voiceID string) string {
	lower := strings.ToLower(voiceID)
	switch {
	case strings.Contains(lower, "de_") || strings.Contains(lower, "de-") || strings.HasPrefix(lower, "de"):
		return "de"
	case strings.Contains(lower, "fr_") || strings.Contains(lower, "fr-"):
		return "fr"
	case strings.Contains(lower, "es_") || strings.Contains(lower, "es-"):
		return "es"
	case strings.Contains(lower, "zh_") || strings.Contains(lower, "zh-") || strings.Contains(lower, "multi-lang"):
		return "multi"
	case strings.Contains(lower, "ja_") || strings.Contains(lower, "ja-"):
		return "ja"
	case strings.Contains(lower, "ko_") || strings.Contains(lower, "ko-"):
		return "ko"
	default:
		return "en"
	}
}
