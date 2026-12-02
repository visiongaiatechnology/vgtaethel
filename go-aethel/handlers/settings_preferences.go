// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"encoding/json"
	"go-aethel/provider"
	"net/http"
	"net/url"
	"strings"
)

// UIPreferences stores the operator's selected interface language, workspace preset,
// sidebar view visibility, and first-run onboarding state.
type UIPreferences struct {
	Language       string          `json:"language,omitempty"`
	UseCaseProfile string          `json:"use_case_profile,omitempty"`
	VisibleViews   map[string]bool `json:"visible_views,omitempty"`
	OnboardingDone bool            `json:"onboarding_done,omitempty"`
}

// LocalProviderConfig stores operator-configured local inference endpoints.
// LocalOpenAIAPIKey is stored AES-256-GCM encrypted in workspace config and
// never returned in plaintext from GET endpoints.
type LocalProviderConfig struct {
	OllamaBaseURL      string `json:"ollama_base_url,omitempty"`
	LocalOpenAIBaseURL string `json:"local_openai_base_url,omitempty"`
	LocalOpenAIAPIKey  string `json:"local_openai_api_key,omitempty"`
}

var (
	getPreferencesFn     func() UIPreferences
	savePreferencesFn    func(UIPreferences) error
	getLocalProvidersFn  func() LocalProviderConfig
	saveLocalProvidersFn func(LocalProviderConfig) error
)

// InitWorkspacePreferences wires main-package persistence callbacks for UI
// preferences and local LLM endpoints without altering InitState signatures.
func InitWorkspacePreferences(
	getPrefs func() UIPreferences,
	savePrefs func(UIPreferences) error,
	getLocal func() LocalProviderConfig,
	saveLocal func(LocalProviderConfig) error,
) {
	getPreferencesFn = getPrefs
	savePreferencesFn = savePrefs
	getLocalProvidersFn = getLocal
	saveLocalProvidersFn = saveLocal
}

var knownViewIDs = []string{
	"core", "chat", "personas", "control", "mail",
	"code", "sphere", "memory", "personal",
	"globalWatch", "shadow", "space", "tasks",
	"case", "workbench", "security", "archive", "settings",
}

// NormalizeUIPreferences enforces valid language codes, known view keys, and
// guarantees that Neural Core and Settings always remain reachable.
func NormalizeUIPreferences(in UIPreferences) UIPreferences {
	lang := strings.ToLower(strings.TrimSpace(in.Language))
	switch lang {
	case "de", "en", "es", "fr", "ru":
	default:
		lang = "de"
	}
	profile := strings.ToLower(strings.TrimSpace(in.UseCaseProfile))
	switch profile {
	case "allround", "coding", "osint", "personal", "minimal", "custom":
	default:
		profile = "allround"
	}
	views := make(map[string]bool, len(knownViewIDs))
	allowed := make(map[string]bool, len(knownViewIDs))
	for _, id := range knownViewIDs {
		allowed[id] = true
		views[id] = true
	}
	if len(in.VisibleViews) > 0 {
		for k, v := range in.VisibleViews {
			if allowed[k] {
				views[k] = v
			}
		}
	}
	views["core"] = true
	views["settings"] = true
	return UIPreferences{
		Language:       lang,
		UseCaseProfile: profile,
		VisibleViews:   views,
		OnboardingDone: in.OnboardingDone,
	}
}

// ValidateLocalEndpointURL verifies an operator-supplied HTTP(S) inference endpoint.
func ValidateLocalEndpointURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", true
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), true
}

func currentPreferences() UIPreferences {
	if getPreferencesFn != nil {
		return NormalizeUIPreferences(getPreferencesFn())
	}
	return NormalizeUIPreferences(UIPreferences{})
}

func currentLocalProviders() LocalProviderConfig {
	if getLocalProvidersFn != nil {
		return getLocalProvidersFn()
	}
	return LocalProviderConfig{}
}

// HandleSettingsPreferences serves GET/POST /v1/settings/preferences.
func HandleSettingsPreferences(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":      "success",
			"preferences": currentPreferences(),
		})
	case http.MethodPost:
		var req UIPreferences
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}
		norm := NormalizeUIPreferences(req)
		if savePreferencesFn != nil {
			if err := savePreferencesFn(norm); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":      "success",
			"preferences": norm,
		})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandleLocalProviderSettings serves GET/POST /v1/settings/local-providers.
func HandleLocalProviderSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		cfg := currentLocalProviders()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":                  "success",
			"ollama_base_url":         cfg.OllamaBaseURL,
			"local_openai_base_url":   cfg.LocalOpenAIBaseURL,
			"local_openai_configured": strings.TrimSpace(cfg.LocalOpenAIBaseURL) != "",
			"local_openai_has_key":    strings.TrimSpace(cfg.LocalOpenAIAPIKey) != "",
		})
	case http.MethodPost:
		var req LocalProviderConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Invalid JSON payload", http.StatusBadRequest)
			return
		}
		ollamaURL, ok := ValidateLocalEndpointURL(req.OllamaBaseURL)
		if !ok {
			http.Error(w, "Ungültige Ollama URL (nur http:// oder https:// mit Host erlaubt).", http.StatusBadRequest)
			return
		}
		openaiURL, ok := ValidateLocalEndpointURL(req.LocalOpenAIBaseURL)
		if !ok {
			http.Error(w, "Ungültige lokale OpenAI-kompatible URL (nur http:// oder https:// mit Host erlaubt).", http.StatusBadRequest)
			return
		}
		existing := currentLocalProviders()
		key := strings.TrimSpace(req.LocalOpenAIAPIKey)
		if key == "" && openaiURL != "" {
			key = existing.LocalOpenAIAPIKey
		}
		updated := LocalProviderConfig{
			OllamaBaseURL:      ollamaURL,
			LocalOpenAIBaseURL: openaiURL,
			LocalOpenAIAPIKey:  key,
		}
		if saveLocalProvidersFn != nil {
			if err := saveLocalProvidersFn(updated); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		} else {
			provider.ConfigureLocalEndpoints(updated.OllamaBaseURL, updated.LocalOpenAIBaseURL, updated.LocalOpenAIAPIKey)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"status":                  "success",
			"ollama_base_url":         updated.OllamaBaseURL,
			"local_openai_base_url":   updated.LocalOpenAIBaseURL,
			"local_openai_configured": updated.LocalOpenAIBaseURL != "",
			"local_openai_has_key":    updated.LocalOpenAIAPIKey != "",
		})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}
