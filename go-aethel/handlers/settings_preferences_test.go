// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeUIPreferencesPinsCoreAndSettings(t *testing.T) {
	out := NormalizeUIPreferences(UIPreferences{
		Language:       "fr",
		UseCaseProfile: "coding",
		VisibleViews: map[string]bool{
			"core":     false,
			"settings": false,
			"space":    false,
			"bogus":    true,
		},
		OnboardingDone: true,
	})
	if out.Language != "fr" {
		t.Fatalf("expected fr, got %q", out.Language)
	}
	if !out.VisibleViews["core"] || !out.VisibleViews["settings"] {
		t.Fatalf("core and settings must stay pinned true: %+v", out.VisibleViews)
	}
	if out.VisibleViews["space"] {
		t.Fatal("expected space to remain false when operator hid it")
	}
	if _, exists := out.VisibleViews["bogus"]; exists {
		t.Fatal("unknown view id must be stripped")
	}
}

func TestHandleSettingsPreferencesRoundTrip(t *testing.T) {
	prevGet, prevSave := getPreferencesFn, savePreferencesFn
	t.Cleanup(func() {
		getPreferencesFn = prevGet
		savePreferencesFn = prevSave
	})

	stored := NormalizeUIPreferences(UIPreferences{})
	getPreferencesFn = func() UIPreferences { return stored }
	savePreferencesFn = func(p UIPreferences) error {
		stored = p
		return nil
	}

	payload := `{"language":"es","use_case_profile":"minimal","visible_views":{"core":false,"chat":true,"shadow":false},"onboarding_done":true}`
	req := httptest.NewRequest(http.MethodPost, "/v1/settings/preferences", bytes.NewBufferString(payload))
	rec := httptest.NewRecorder()
	HandleSettingsPreferences(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST status = %d body=%s", rec.Code, rec.Body.String())
	}
	if stored.Language != "es" || stored.UseCaseProfile != "minimal" || !stored.VisibleViews["core"] || stored.VisibleViews["shadow"] {
		t.Fatalf("unexpected persisted preferences: %+v", stored)
	}

	getReq := httptest.NewRequest(http.MethodGet, "/v1/settings/preferences", nil)
	getRec := httptest.NewRecorder()
	HandleSettingsPreferences(getRec, getReq)
	var body struct {
		Preferences UIPreferences `json:"preferences"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Preferences.Language != "es" || !body.Preferences.OnboardingDone {
		t.Fatalf("unexpected GET preferences: %+v", body.Preferences)
	}
}

func TestHandleLocalProviderSettingsRejectsNonHTTPAndPreservesKey(t *testing.T) {
	prevGet, prevSave := getLocalProvidersFn, saveLocalProvidersFn
	t.Cleanup(func() {
		getLocalProvidersFn = prevGet
		saveLocalProvidersFn = prevSave
	})

	stored := LocalProviderConfig{}
	getLocalProvidersFn = func() LocalProviderConfig { return stored }
	saveLocalProvidersFn = func(c LocalProviderConfig) error {
		stored = c
		return nil
	}

	badReq := httptest.NewRequest(http.MethodPost, "/v1/settings/local-providers", bytes.NewBufferString(`{"local_openai_base_url":"file:///etc/passwd"}`))
	badRec := httptest.NewRecorder()
	HandleLocalProviderSettings(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for file:// scheme, got %d", badRec.Code)
	}

	goodReq := httptest.NewRequest(http.MethodPost, "/v1/settings/local-providers", bytes.NewBufferString(`{"ollama_base_url":"http://127.0.0.1:11434/","local_openai_base_url":"http://127.0.0.1:1234/v1","local_openai_api_key":"secret-token"}`))
	goodRec := httptest.NewRecorder()
	HandleLocalProviderSettings(goodRec, goodReq)
	if goodRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", goodRec.Code, goodRec.Body.String())
	}
	if stored.OllamaBaseURL != "http://127.0.0.1:11434" || stored.LocalOpenAIBaseURL != "http://127.0.0.1:1234/v1" {
		t.Fatalf("unexpected stored URLs: %+v", stored)
	}

	// Verify GET never leaks plaintext API key.
	getReq := httptest.NewRequest(http.MethodGet, "/v1/settings/local-providers", nil)
	getRec := httptest.NewRecorder()
	HandleLocalProviderSettings(getRec, getReq)
	if bytes.Contains(getRec.Body.Bytes(), []byte("secret-token")) {
		t.Fatal("GET /v1/settings/local-providers leaked plaintext API key")
	}
}
