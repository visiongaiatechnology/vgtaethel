package personal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
)

type PersonalConfig struct {
	Enabled          bool      `json:"enabled"`
	LearningEnabled  bool      `json:"learning_enabled"`
	HumorLevel       int       `json:"humor_level"`
	HonestyLevel     int       `json:"honesty_level"`
	InitiativeLevel  int       `json:"initiative_level"`
	PrimaryModel     string    `json:"primary_model"`
	FallbackModel    string    `json:"fallback_model"`
	WakeWord         string    `json:"wake_word"`
	StartupBriefing  bool      `json:"startup_briefing"`
	StartupReadAloud bool      `json:"startup_read_aloud"`
	AlarmEnabled     bool      `json:"alarm_enabled"`
	AlarmTime        string    `json:"alarm_time"`
	AlarmReadAloud   bool      `json:"alarm_read_aloud"`
	DailyPlanEnabled bool      `json:"daily_plan_enabled"`
	WeatherUpdates   bool      `json:"weather_updates"`
	QuietHoursStart  string    `json:"quiet_hours_start"`
	QuietHoursEnd    string    `json:"quiet_hours_end"`
	ForbiddenTopics  []string  `json:"forbidden_topics,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type PersonalProfile struct {
	DisplayName     string    `json:"display_name"`
	PreferredTone   string    `json:"preferred_tone"`
	AssistantStyle  string    `json:"assistant_style"`
	Interests       []string  `json:"interests"`
	Goals           []string  `json:"goals"`
	Notes           string    `json:"notes"`
	LocationCity    string    `json:"location_city"`
	LocationCountry string    `json:"location_country"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type PersonalMemory struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Content    string    `json:"content"`
	Confidence float64   `json:"confidence"`
	Source     string    `json:"source"`
	CreatedAt  time.Time `json:"created_at"`
	ConsentAt  time.Time `json:"consent_at"`
}

type PersonalSetupQuestion struct {
	ID       string `json:"id"`
	Target   string `json:"target"`
	Question string `json:"question"`
}

type PersonalStore struct {
	mu          sync.RWMutex
	baseDir     string
	configPath  string
	profilePath string
	memoryPath  string
}

func NewPersonalStore(baseDir string) *PersonalStore {
	return &PersonalStore{
		baseDir:     baseDir,
		configPath:  filepath.Join(baseDir, "config.json"),
		profilePath: filepath.Join(baseDir, "profile.json"),
		memoryPath:  filepath.Join(baseDir, "memories.jsonl"),
	}
}

func (ps *PersonalStore) ensureDir() error {
	return os.MkdirAll(ps.baseDir, 0700)
}

func defaultPersonalConfig() PersonalConfig {
	return PersonalConfig{
		Enabled:         false,
		LearningEnabled: false,
		HumorLevel:      35,
		HonestyLevel:    90,
		InitiativeLevel: 60,
		WakeWord:        "aethel",
		AlarmTime:       "07:00",
		AlarmReadAloud:  true,
		QuietHoursStart: "22:30",
		QuietHoursEnd:   "07:00",
		UpdatedAt:       time.Now().UTC(),
	}
}

func (ps *PersonalStore) LoadConfig() (PersonalConfig, error) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	cfg := defaultPersonalConfig()
	data, _, err := security.ReadSealedFile(ps.configPath)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (ps *PersonalStore) SaveConfig(cfg PersonalConfig) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if err := ps.ensureDir(); err != nil {
		return err
	}
	cfg.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return security.WriteSealedFile(ps.configPath, data)
}

func (ps *PersonalStore) LoadProfile() (PersonalProfile, error) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	profile := PersonalProfile{}
	data, _, err := security.ReadSealedFile(ps.profilePath)
	if errors.Is(err, os.ErrNotExist) {
		return profile, nil
	}
	if err != nil {
		return profile, err
	}
	if err := json.Unmarshal(data, &profile); err != nil {
		return profile, err
	}
	return profile, nil
}

func (ps *PersonalStore) SaveProfile(profile PersonalProfile) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if err := ps.ensureDir(); err != nil {
		return err
	}
	now := time.Now().UTC()
	if profile.CreatedAt.IsZero() {
		profile.CreatedAt = now
	}
	profile.UpdatedAt = now
	data, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return err
	}
	return security.WriteSealedFile(ps.profilePath, data)
}

func newPersonalMemoryID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "pmem_" + hex.EncodeToString(b[:]), nil
}

func (ps *PersonalStore) AppendMemory(mem PersonalMemory) (PersonalMemory, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if err := ps.ensureDir(); err != nil {
		return mem, err
	}
	if mem.ID == "" {
		id, err := newPersonalMemoryID()
		if err != nil {
			return mem, err
		}
		mem.ID = id
	}
	if mem.CreatedAt.IsZero() {
		mem.CreatedAt = time.Now().UTC()
	}
	if mem.ConsentAt.IsZero() {
		mem.ConsentAt = time.Now().UTC()
	}
	if mem.Confidence <= 0 || mem.Confidence > 1 {
		mem.Confidence = 0.75
	}
	memories, err := ps.listMemoriesUnlocked()
	if err != nil {
		return mem, err
	}
	memories = append(memories, mem)
	if err := ps.saveMemoriesUnlocked(memories); err != nil {
		return mem, err
	}
	return mem, nil
}

func (ps *PersonalStore) ListMemories() ([]PersonalMemory, error) {
	ps.mu.RLock()
	defer ps.mu.RUnlock()
	return ps.listMemoriesUnlocked()
}

func (ps *PersonalStore) DeleteMemory(id string) error {
	if err := security.ValidateResourceID(id); err != nil {
		return err
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	memories, err := ps.listMemoriesUnlocked()
	if err != nil {
		return err
	}
	updated := make([]PersonalMemory, 0, len(memories))
	for _, mem := range memories {
		if mem.ID != id {
			updated = append(updated, mem)
		}
	}
	return ps.saveMemoriesUnlocked(updated)
}

func (ps *PersonalStore) UpdateMemory(mem PersonalMemory) (PersonalMemory, error) {
	if err := security.ValidateResourceID(mem.ID); err != nil {
		return mem, err
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	memories, err := ps.listMemoriesUnlocked()
	if err != nil {
		return mem, err
	}
	found := false
	for i, existing := range memories {
		if existing.ID != mem.ID {
			continue
		}
		found = true
		mem.CreatedAt = existing.CreatedAt
		if mem.Source == "" {
			mem.Source = existing.Source
		}
		if mem.Confidence <= 0 || mem.Confidence > 1 {
			mem.Confidence = existing.Confidence
		}
		memories[i] = mem
		break
	}
	if !found {
		return mem, os.ErrNotExist
	}
	if err := ps.saveMemoriesUnlocked(memories); err != nil {
		return mem, err
	}
	return mem, nil
}

func (ps *PersonalStore) listMemoriesUnlocked() ([]PersonalMemory, error) {
	data, sealed, err := security.ReadSealedFile(ps.memoryPath)
	if errors.Is(err, os.ErrNotExist) {
		return []PersonalMemory{}, nil
	}
	if err != nil {
		return nil, err
	}
	var memories []PersonalMemory
	if sealed {
		if err := json.Unmarshal(data, &memories); err != nil {
			return nil, err
		}
		return memories, nil
	}
	// Legacy JSONL migration path: legacy data is only read here and becomes
	// sealed on the next append/update/delete operation.
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var mem PersonalMemory
		if err := json.Unmarshal([]byte(line), &mem); err == nil {
			memories = append(memories, mem)
		}
	}
	return memories, nil
}

func (ps *PersonalStore) saveMemoriesUnlocked(memories []PersonalMemory) error {
	if err := ps.ensureDir(); err != nil {
		return err
	}
	data, err := json.Marshal(memories)
	if err != nil {
		return err
	}
	return security.WriteSealedFile(ps.memoryPath, data)
}

func ClampPersonalText(value string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) > maxRunes {
		runes = runes[:maxRunes]
	}
	return string(runes)
}

// ClampPersonalLevel bounds a personal preference level to 0..100.
func ClampPersonalLevel(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

// BuildPersonalSetupQuestions returns setup questions (model or heuristic fallback).
func BuildPersonalSetupQuestions(cfg PersonalConfig) ([]PersonalSetupQuestion, string) {
	if questions, err := generatePersonalSetupQuestionsWithModels(cfg); err == nil && len(questions) > 0 {
		return questions, "model"
	}
	return defaultPersonalSetupQuestions(), "heuristic_fallback"
}

func defaultPersonalSetupQuestions() []PersonalSetupQuestion {
	return []PersonalSetupQuestion{
		{ID: "display_name", Target: "personal-display-name", Question: "Wie soll Aethel dich nennen?"},
		{ID: "preferred_tone", Target: "personal-tone", Question: "Wie soll Aethel mit dir sprechen? Beispiel: locker, direkt, ruhig, motivierend."},
		{ID: "assistant_style", Target: "personal-style", Question: "Was macht einen guten persoenlichen Assistenten fuer dich aus?"},
		{ID: "interests", Target: "personal-interests", Question: "Welche Interessen, Themen oder Medien soll Aethel ueber dich kennen?"},
		{ID: "goals", Target: "personal-goals", Question: "Welche Ziele oder Projekte soll Aethel langfristig im Blick behalten?"},
		{ID: "notes", Target: "personal-notes", Question: "Gibt es Grenzen, No-Gos oder wichtige persoenliche Hinweise?"},
		{ID: "wake_word", Target: "personal-wake-word", Question: "Welches Wake-Word moechtest du nutzen?"},
	}
}

func generatePersonalSetupQuestionsWithModels(cfg PersonalConfig) ([]PersonalSetupQuestion, error) {
	models := []string{strings.TrimSpace(cfg.PrimaryModel), strings.TrimSpace(cfg.FallbackModel)}
	var lastErr error
	for _, modelID := range models {
		if modelID == "" {
			continue
		}
		questions, err := generatePersonalSetupQuestionsWithModel(modelID)
		if err == nil && len(questions) > 0 {
			return questions, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no personal setup question model configured")
	}
	return nil, lastErr
}

func generatePersonalSetupQuestionsWithModel(modelID string) ([]PersonalSetupQuestion, error) {
	prompt := `Du bist Aethels Personal Setup Interview Agent.
Erzeuge ein kurzes deutschsprachiges Setup-Gespraech mit genau 7 Fragen.
Die Fragen muessen stabil persoenliche Profilfelder abdecken, keine Secrets erfragen und nicht nach Passwoertern, Tokens, API Keys oder privaten Schluesseln fragen.
Antworte ausschliesslich als JSON-Array. Kein Markdown.
Erlaubte IDs und Targets:
display_name -> personal-display-name
preferred_tone -> personal-tone
assistant_style -> personal-style
interests -> personal-interests
goals -> personal-goals
notes -> personal-notes
wake_word -> personal-wake-word
Schema:
[{"id":"display_name","target":"personal-display-name","question":"kurze konkrete Frage"}]`

	raw, err := personalModelCompletion(modelID, prompt)
	if err != nil {
		return nil, err
	}
	var decoded []PersonalSetupQuestion
	if err := json.Unmarshal([]byte(extractJSONArray(raw)), &decoded); err != nil {
		return nil, err
	}
	return normalizePersonalSetupQuestions(decoded), nil
}

func normalizePersonalSetupQuestions(input []PersonalSetupQuestion) []PersonalSetupQuestion {
	allowed := map[string]string{
		"display_name":    "personal-display-name",
		"preferred_tone":  "personal-tone",
		"assistant_style": "personal-style",
		"interests":       "personal-interests",
		"goals":           "personal-goals",
		"notes":           "personal-notes",
		"wake_word":       "personal-wake-word",
	}
	seen := make(map[string]bool, len(input))
	out := make([]PersonalSetupQuestion, 0, 7)
	for _, q := range input {
		id := ClampPersonalText(q.ID, 40)
		target, ok := allowed[id]
		question := ClampPersonalText(q.Question, 220)
		if !ok || seen[id] || question == "" || LooksSecretLike(question) {
			continue
		}
		out = append(out, PersonalSetupQuestion{ID: id, Target: target, Question: question})
		seen[id] = true
	}
	for _, fallback := range defaultPersonalSetupQuestions() {
		if seen[fallback.ID] {
			continue
		}
		out = append(out, fallback)
		seen[fallback.ID] = true
		if len(out) >= 7 {
			break
		}
	}
	return out
}

// BuildPersonalProfileFromSetup builds a profile from onboarding answers.
func BuildPersonalProfileFromSetup(cfg PersonalConfig, answers map[string]string) (PersonalProfile, string) {
	if profile, err := generatePersonalProfileWithModels(cfg, answers); err == nil {
		return profile, "model"
	}
	return fallbackPersonalProfileFromSetup(answers), "heuristic_fallback"
}

func fallbackPersonalProfileFromSetup(answers map[string]string) PersonalProfile {
	now := time.Now().UTC()
	return PersonalProfile{
		DisplayName:     ClampPersonalText(answers["display_name"], 80),
		PreferredTone:   ClampPersonalText(answers["preferred_tone"], 120),
		AssistantStyle:  ClampPersonalText(answers["assistant_style"], 300),
		Interests:       splitPersonalList(answers["interests"], 12),
		Goals:           splitPersonalList(answers["goals"], 12),
		Notes:           ClampPersonalText(answers["notes"], 4000),
		LocationCity:    ClampPersonalText(answers["location_city"], 120),
		LocationCountry: ClampPersonalText(answers["location_country"], 120),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
}
