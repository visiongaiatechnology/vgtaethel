package personal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/provider"
	"net/http"
	"strings"
	"time"

	"go-aethel/intelligence"
)

func generatePersonalProfileWithModels(cfg PersonalConfig, answers map[string]string) (PersonalProfile, error) {
	models := []string{strings.TrimSpace(cfg.PrimaryModel), strings.TrimSpace(cfg.FallbackModel)}
	var lastErr error
	for _, modelID := range models {
		if modelID == "" {
			continue
		}
		profile, err := generatePersonalProfileWithModel(modelID, answers)
		if err == nil {
			return profile, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no personal setup model configured")
	}
	return PersonalProfile{}, lastErr
}

func generatePersonalProfileWithModel(modelID string, answers map[string]string) (PersonalProfile, error) {
	setupPayload, err := json.Marshal(map[string]string{
		"display_name":    ClampPersonalText(answers["display_name"], 160),
		"preferred_tone":  ClampPersonalText(answers["preferred_tone"], 240),
		"assistant_style": ClampPersonalText(answers["assistant_style"], 800),
		"interests":       ClampPersonalText(answers["interests"], 1000),
		"goals":           ClampPersonalText(answers["goals"], 1000),
		"notes":           ClampPersonalText(answers["notes"], 2000),
	})
	if err != nil {
		return PersonalProfile{}, err
	}
	prompt := `Du bist Aethels Personal Setup Agent.
Erzeuge aus den Setup-Antworten ein stabiles Anfangsprofil.
Speichere KEINE Secrets, API Keys, Passwörter, Tokens oder privaten Schlüssel.
Antworte ausschließlich als JSON-Objekt. Kein Markdown.
Schema:
{"display_name":"Name oder leer","preferred_tone":"kurze Tonbeschreibung","assistant_style":"kurze Assistenzbeschreibung","interests":["max 12 stabile Interessen"],"goals":["max 12 stabile Ziele"],"notes":"wichtige Grenzen, No-Gos oder Beziehungshinweise"}

Setup-Antworten:
` + string(setupPayload)

	raw, err := personalModelCompletion(modelID, prompt)
	if err != nil {
		return PersonalProfile{}, err
	}
	var decoded struct {
		DisplayName    string   `json:"display_name"`
		PreferredTone  string   `json:"preferred_tone"`
		AssistantStyle string   `json:"assistant_style"`
		Interests      []string `json:"interests"`
		Goals          []string `json:"goals"`
		Notes          string   `json:"notes"`
	}
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &decoded); err != nil {
		return PersonalProfile{}, err
	}
	base := fallbackPersonalProfileFromSetup(answers)
	displayName := clampPersonalProfileField(decoded.DisplayName, base.DisplayName, 80)
	preferredTone := clampPersonalProfileField(decoded.PreferredTone, base.PreferredTone, 120)
	assistantStyle := clampPersonalProfileField(decoded.AssistantStyle, base.AssistantStyle, 300)
	notes := clampPersonalProfileField(decoded.Notes, base.Notes, 4000)
	interests := clampPersonalStringList(decoded.Interests, 12, 120)
	if len(interests) == 0 {
		interests = base.Interests
	}
	goals := clampPersonalStringList(decoded.Goals, 12, 120)
	if len(goals) == 0 {
		goals = base.Goals
	}
	now := time.Now().UTC()
	return PersonalProfile{
		DisplayName:     displayName,
		PreferredTone:   preferredTone,
		AssistantStyle:  assistantStyle,
		Interests:       interests,
		Goals:           goals,
		Notes:           notes,
		LocationCity:    base.LocationCity,
		LocationCountry: base.LocationCountry,
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}

// ExtractPersonalLearningCandidatesWithModels proposes memories via models when available.
func ExtractPersonalLearningCandidatesWithModels(cfg PersonalConfig, text string) ([]PersonalMemory, error) {
	models := []string{strings.TrimSpace(cfg.PrimaryModel), strings.TrimSpace(cfg.FallbackModel)}
	var lastErr error
	for _, modelID := range models {
		if modelID == "" {
			continue
		}
		candidates, err := extractPersonalLearningWithModel(modelID, text)
		if err == nil {
			return candidates, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no personal learning model configured")
	}
	return nil, lastErr
}

func extractPersonalLearningWithModel(modelID string, text string) ([]PersonalMemory, error) {
	prompt := `Du bist Aethels Personal Learning Agent.
Extrahiere ausschließlich stabile persönliche Informationen über den Nutzer.
Speichere KEINE Secrets, API Keys, Passwörter, Tokens, privaten Schlüssel oder einmalige Stimmungen.
Speichere KEINE Projekt-/Code-Fakten; dafür gibt es Nexus.
Antworte ausschließlich als JSON-Array. Kein Markdown.
Schema:
[{"type":"identity|preference|routine|goal|relationship|boundary","content":"kurzer stabiler Fakt auf Deutsch","confidence":0.0}]

Gesprächstext:
` + text

	raw, err := personalModelCompletion(modelID, prompt)
	if err != nil {
		return nil, err
	}
	var decoded []struct {
		Type       string  `json:"type"`
		Content    string  `json:"content"`
		Confidence float64 `json:"confidence"`
	}
	if err := json.Unmarshal([]byte(extractJSONArray(raw)), &decoded); err != nil {
		return nil, err
	}
	out := make([]PersonalMemory, 0, len(decoded))
	for _, item := range decoded {
		memType := ClampPersonalText(item.Type, 60)
		content := ClampPersonalText(item.Content, 2000)
		if memType == "" || content == "" || LooksSecretLike(content) {
			continue
		}
		if item.Confidence <= 0 || item.Confidence > 1 {
			item.Confidence = 0.7
		}
		out = append(out, PersonalMemory{
			Type:       memType,
			Content:    content,
			Confidence: item.Confidence,
			Source:     "model:" + modelID,
		})
		if len(out) >= 8 {
			break
		}
	}
	return out, nil
}

func extractJSONArray(raw string) string {
	raw = strings.TrimSpace(raw)
	start := strings.Index(raw, "[")
	end := strings.LastIndex(raw, "]")
	if start >= 0 && end >= start {
		return raw[start : end+1]
	}
	return raw
}

func extractJSONObject(raw string) string {
	raw = strings.TrimSpace(raw)
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start >= 0 && end >= start {
		return raw[start : end+1]
	}
	return raw
}

func LooksSecretLike(value string) bool {
	lower := strings.ToLower(value)
	secretTerms := []string{"password", "passwort", "token", "api key", "secret", "private key", "bearer ", "sk-", "gsk_", "AIza"}
	for _, term := range secretTerms {
		if strings.Contains(lower, strings.ToLower(term)) {
			return true
		}
	}
	return false
}

func personalModelCompletion(modelID string, prompt string) (string, error) {
	actualModelID, targetURL, targetKey, useClaude, err := resolvePersonalModelTarget(modelID)
	if err != nil {
		return "", err
	}

	var payload map[string]interface{}
	if useClaude {
		payload = map[string]interface{}{
			"model":      actualModelID,
			"max_tokens": 1200,
			"messages": []map[string]interface{}{
				{"role": "user", "content": prompt},
			},
		}
	} else {
		payload = map[string]interface{}{
			"model":       actualModelID,
			"messages":    []map[string]interface{}{{"role": "user", "content": prompt}},
			"temperature": 0.1,
			"stream":      false,
		}
		if strings.Contains(strings.ToLower(actualModelID), "deepseek") {
			payload["thinking"] = map[string]interface{}{"type": "disabled"}
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 90 * time.Second}
	req, err := http.NewRequest(http.MethodPost, targetURL, bytes.NewBuffer(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if useClaude {
		req.Header.Set("x-api-key", targetKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else if targetKey != "ollama" {
		req.Header.Set("Authorization", "Bearer "+targetKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var decoded map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("personal model %s failed with HTTP %d", modelID, resp.StatusCode)
	}
	if useClaude {
		if blocks, ok := decoded["content"].([]interface{}); ok {
			var parts []string
			for _, block := range blocks {
				if m, ok := block.(map[string]interface{}); ok {
					if text, ok := m["text"].(string); ok {
						parts = append(parts, text)
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n"), nil
			}
		}
		return "", errors.New("claude response missing text content")
	}
	choices, ok := decoded["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		return "", errors.New("model response missing choices")
	}
	first, ok := choices[0].(map[string]interface{})
	if !ok {
		return "", errors.New("invalid model choice")
	}
	msg, ok := first["message"].(map[string]interface{})
	if !ok {
		return "", errors.New("model choice missing message")
	}
	if content, ok := msg["content"].(string); ok {
		return content, nil
	}
	return "", errors.New("model message missing content")
}

func resolvePersonalModelTarget(modelID string) (actualModelID string, targetURL string, targetKey string, useClaude bool, err error) {
	actualModelID = strings.TrimSpace(modelID)
	targetURL = provider.GroqURL
	targetKey = state.getAPIKey()

	switch {
	case strings.HasPrefix(modelID, "deepseek/"):
		actualModelID = strings.TrimPrefix(modelID, "deepseek/")
		targetURL = provider.DeepSeekURL
		targetKey = state.getDeepSeekKey()
	case strings.HasPrefix(modelID, "ollama/"):
		actualModelID = strings.TrimPrefix(modelID, "ollama/")
		targetURL = "http://localhost:11434/v1/chat/completions"
		targetKey = "ollama"
	case strings.HasPrefix(modelID, "gemini/"):
		actualModelID = strings.TrimPrefix(modelID, "gemini/")
		targetURL = provider.GeminiURL
		targetKey = state.getGeminiKey()
	case strings.HasPrefix(modelID, "claude/"):
		actualModelID = strings.TrimPrefix(modelID, "claude/")
		targetURL = provider.ClaudeURL
		targetKey = state.getClaudeKey()
		useClaude = true
	case strings.HasPrefix(modelID, "openai-native/"):
		actualModelID = strings.TrimPrefix(modelID, "openai-native/")
		targetURL = provider.OpenAIURL
		targetKey = state.getOpenAIKey()
	}
	if actualModelID == "" {
		err = errors.New("empty personal model id")
		return
	}
	if targetKey == "" && targetKey != "ollama" {
		err = fmt.Errorf("missing API key for personal model %s", modelID)
		return
	}
	return
}

// ExtractPersonalLearningCandidates is the heuristic fallback memory extractor.
func ExtractPersonalLearningCandidates(text string) []PersonalMemory {
	lines := strings.FieldsFunc(text, func(r rune) bool {
		return r == '\n' || r == '.' || r == '!' || r == '?'
	})
	out := []PersonalMemory{}
	for _, raw := range lines {
		line := ClampPersonalText(raw, 300)
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "ich heiße") || strings.Contains(lower, "nenn mich") || strings.Contains(lower, "mein name ist"):
			out = append(out, PersonalMemory{Type: "identity", Content: line, Confidence: 0.82, Source: "learning_agent"})
		case strings.Contains(lower, "ich mag") || strings.Contains(lower, "ich liebe") || strings.Contains(lower, "ich schaue gerne"):
			out = append(out, PersonalMemory{Type: "preference", Content: line, Confidence: 0.72, Source: "learning_agent"})
		case strings.Contains(lower, "ich möchte") || strings.Contains(lower, "mein ziel") || strings.Contains(lower, "ich will"):
			out = append(out, PersonalMemory{Type: "goal", Content: line, Confidence: 0.68, Source: "learning_agent"})
		case strings.Contains(lower, "sprich mit mir") || strings.Contains(lower, "sei bitte") || strings.Contains(lower, "du sollst"):
			out = append(out, PersonalMemory{Type: "relationship", Content: line, Confidence: 0.65, Source: "learning_agent"})
		}
		if len(out) >= 6 {
			break
		}
	}
	return out
}

func splitPersonalList(value string, limit int) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	})
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		item := ClampPersonalText(part, 120)
		if item != "" {
			out = append(out, item)
		}
		if len(out) >= limit {
			break
		}
	}
	return out
}

func clampPersonalStringList(values []string, limit int, maxRunes int) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		item := ClampPersonalText(value, maxRunes)
		if item != "" && !LooksSecretLike(item) {
			out = append(out, item)
		}
		if len(out) >= limit {
			break
		}
	}
	return out
}

func clampPersonalProfileField(value string, fallback string, maxRunes int) string {
	clean := ClampPersonalText(value, maxRunes)
	if clean == "" || LooksSecretLike(clean) {
		return ClampPersonalText(fallback, maxRunes)
	}
	return clean
}

// BuildSharedPersonalContext maps PersonalStore profile fields into the intelligence PersonalContext
// trust class for opt-in World State correlation (never auto-mixes into cases or nexus memory).
func BuildSharedPersonalContext(store *PersonalStore) intelligence.PersonalContext {
	pc := intelligence.PersonalContext{
		Interests:        []string{},
		Goals:            []string{},
		Projects:         []string{},
		PreferredRegions: []string{},
		WatchlistIDs:     []string{},
		RiskTolerance:    "medium",
		LastUpdated:      time.Now().UTC(),
	}
	if store == nil {
		return pc
	}
	cfg, err := store.LoadConfig()
	if err != nil || !cfg.Enabled {
		return pc
	}
	profile, _ := store.LoadProfile()
	pc.OperatorID = ClampPersonalText(profile.DisplayName, 80)
	if pc.OperatorID == "" {
		pc.OperatorID = "operator"
	}
	pc.Interests = clampPersonalStringList(profile.Interests, 24, 80)
	pc.Goals = clampPersonalStringList(profile.Goals, 16, 120)
	pc.CommunicationStyle = clampPersonalProfileField(profile.AssistantStyle, profile.PreferredTone, 80)
	pc.LocationCity = ClampPersonalText(profile.LocationCity, 120)
	pc.LocationCountry = ClampPersonalText(profile.LocationCountry, 120)
	if pc.LocationCountry != "" {
		pc.PreferredRegions = append(pc.PreferredRegions, pc.LocationCountry)
	}
	// Notes may mention regions/projects; treat as project tags when short tokens (no secret scrape)
	if notes := ClampPersonalText(profile.Notes, 400); notes != "" {
		for _, part := range strings.FieldsFunc(notes, func(r rune) bool {
			return r == ',' || r == ';' || r == '\n'
		}) {
			t := strings.TrimSpace(part)
			if len(t) < 2 || len(t) > 48 {
				continue
			}
			upper := strings.ToUpper(t)
			// Known region tokens → PreferredRegions; else soft project label
			switch upper {
			case "GERMANY", "DE", "FRANCE", "UKRAINE", "USA", "UK", "POLAND", "BALTICS", "ISRAEL", "TAIWAN", "CHINA", "RUSSIA":
				pc.PreferredRegions = append(pc.PreferredRegions, upper)
			default:
				if len(pc.Projects) < 12 {
					pc.Projects = append(pc.Projects, t)
				}
			}
		}
	}
	// Risk tolerance from honesty/initiative is not world-risk; keep medium unless notes say otherwise
	pc.LastUpdated = time.Now().UTC()
	return pc
}

// SyncPersonalToSharedIntel performs the explicit U3 bridge (callable from skill/API).
func SyncPersonalToSharedIntel(store *PersonalStore) (intelligence.PersonalContext, error) {
	if intelligence.SharedIntelStore == nil {
		return intelligence.PersonalContext{}, errors.New("intelligence.SharedIntelStore unavailable")
	}
	pc := BuildSharedPersonalContext(store)
	intelligence.SharedIntelStore.SetPersonalContext(pc)
	return intelligence.SharedIntelStore.GetPersonalContext(), nil
}
