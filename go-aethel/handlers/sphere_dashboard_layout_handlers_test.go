// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_dashboard_layout_handlers_test.go
// Purpose: HTTP contract for per-desktop dashboard layouts: defaults, save/load, validation and
// a visible failure when the store cannot be opened.

package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/sphere"
	"go-aethel/sphere/dashboard"
)

// resetDashboardLayoutStoreForTest points the process-wide store at a temp file and restores
// the previous wiring afterwards.
func resetDashboardLayoutStoreForTest(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sphere", "dashboard_layouts.json")
	dashboardLayoutStoreMu.Lock()
	previousStore := dashboardLayoutStore
	previousPath := dashboardLayoutStorePath
	dashboardLayoutStore = nil
	dashboardLayoutStorePath = path
	dashboardLayoutStoreMu.Unlock()
	t.Cleanup(func() {
		dashboardLayoutStoreMu.Lock()
		dashboardLayoutStore = previousStore
		dashboardLayoutStorePath = previousPath
		dashboardLayoutStoreMu.Unlock()
	})
	return path
}

// forgetDashboardLayoutStore drops the in-memory store while keeping the path, simulating a
// process restart over the same file.
func forgetDashboardLayoutStore(t *testing.T) {
	t.Helper()
	dashboardLayoutStoreMu.Lock()
	dashboardLayoutStore = nil
	dashboardLayoutStoreMu.Unlock()
}

func requestDashboardLayout(t *testing.T, method, target string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		reader = bytes.NewReader(nil)
	}
	request := httptest.NewRequest(method, target, reader)
	recorder := httptest.NewRecorder()
	HandleSphereDashboardLayout(recorder, request)
	return recorder
}

func TestDashboardLayoutDefaultsSaveAndReload(t *testing.T) {
	path := resetDashboardLayoutStoreForTest(t)

	defaultRecorder := requestDashboardLayout(t, http.MethodGet, "/v1/sphere/dashboard/layout?desktop=PERSONAL", nil)
	if defaultRecorder.Code != http.StatusOK {
		t.Fatalf("GET default layout answered %d: %s", defaultRecorder.Code, defaultRecorder.Body.String())
	}
	var defaultLayout dashboard.DesktopLayout
	if err := json.Unmarshal(defaultRecorder.Body.Bytes(), &defaultLayout); err != nil {
		t.Fatalf("decode default layout: %v", err)
	}
	if defaultLayout.Desktop != sphere.DesktopPersonal || len(defaultLayout.Cards) != len(dashboard.WidgetIDs()) {
		t.Fatalf("default layout = %+v", defaultLayout)
	}
	if !defaultLayout.UpdatedAt.IsZero() {
		t.Fatalf("unsaved default layout claims a save time: %v", defaultLayout.UpdatedAt)
	}

	saveBody, err := json.Marshal(dashboard.DesktopLayout{
		Desktop: sphere.DesktopPersonal,
		Cards: []dashboard.LayoutCard{
			{ID: "weather", Order: 0, Visible: true},
			{ID: "travel", Order: 1, Visible: false},
		},
	})
	if err != nil {
		t.Fatalf("encode save body: %v", err)
	}
	saveRecorder := requestDashboardLayout(t, http.MethodPost, "/v1/sphere/dashboard/layout", saveBody)
	if saveRecorder.Code != http.StatusOK {
		t.Fatalf("POST layout answered %d: %s", saveRecorder.Code, saveRecorder.Body.String())
	}
	var saved dashboard.DesktopLayout
	if err := json.Unmarshal(saveRecorder.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode saved layout: %v", err)
	}
	if len(saved.Cards) != 2 || saved.UpdatedAt.IsZero() || saved.SchemaVersion != dashboard.LayoutSchemaVersion {
		t.Fatalf("saved layout = %+v", saved)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("layout was not persisted to %s: %v", path, err)
	}

	// A new process (new store over the same file) must see the same layout.
	forgetDashboardLayoutStore(t)
	reloadRecorder := requestDashboardLayout(t, http.MethodGet, "/v1/sphere/dashboard/layout?desktop=PERSONAL", nil)
	if reloadRecorder.Code != http.StatusOK {
		t.Fatalf("GET after reload answered %d: %s", reloadRecorder.Code, reloadRecorder.Body.String())
	}
	var reloaded dashboard.DesktopLayout
	if err := json.Unmarshal(reloadRecorder.Body.Bytes(), &reloaded); err != nil {
		t.Fatalf("decode reloaded layout: %v", err)
	}
	if len(reloaded.Cards) != 2 || reloaded.Cards[0].ID != "weather" || reloaded.Cards[1].Visible {
		t.Fatalf("reloaded layout = %+v", reloaded.Cards)
	}
}

func TestDashboardLayoutRejectsInvalidRequests(t *testing.T) {
	resetDashboardLayoutStoreForTest(t)

	validCards := `[{"id":"travel","order":0,"visible":true}]`
	cases := []struct {
		name   string
		method string
		target string
		body   string
		status int
	}{
		{"missing desktop", http.MethodGet, "/v1/sphere/dashboard/layout", "", http.StatusBadRequest},
		{"unknown desktop", http.MethodGet, "/v1/sphere/dashboard/layout?desktop=MOBILE", "", http.StatusBadRequest},
		{"unknown card", http.MethodPost, "/v1/sphere/dashboard/layout", `{"desktop":"PERSONAL","cards":[{"id":"invented","order":0,"visible":true}]}`, http.StatusBadRequest},
		{"unknown field", http.MethodPost, "/v1/sphere/dashboard/layout", `{"desktop":"PERSONAL","cards":` + validCards + `,"extra":true}`, http.StatusBadRequest},
		{"malformed json", http.MethodPost, "/v1/sphere/dashboard/layout", `{"desktop":`, http.StatusBadRequest},
		{"trailing json", http.MethodPost, "/v1/sphere/dashboard/layout", `{"desktop":"PERSONAL","cards":` + validCards + `}{"desktop":"WORK"}`, http.StatusBadRequest},
		{"wrong method", http.MethodPut, "/v1/sphere/dashboard/layout", "", http.StatusMethodNotAllowed},
	}
	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			recorder := requestDashboardLayout(t, testCase.method, testCase.target, []byte(testCase.body))
			if recorder.Code != testCase.status {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, testCase.status, recorder.Body.String())
			}
			if testCase.status != http.StatusMethodNotAllowed {
				var payload map[string]interface{}
				if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
					t.Fatalf("error response is not JSON: %v", err)
				}
			}
		})
	}
}

func TestDashboardLayoutRejectsOversizedBody(t *testing.T) {
	resetDashboardLayoutStoreForTest(t)
	body := `{"desktop":"PERSONAL","cards":[]}` + strings.Repeat(" ", dashboardLayoutBodyLimit+1024)
	recorder := requestDashboardLayout(t, http.MethodPost, "/v1/sphere/dashboard/layout", []byte(body))
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, want 413: %s", recorder.Code, recorder.Body.String())
	}
}

func TestDashboardLayoutStoreFailureIsReported(t *testing.T) {
	blockingFile := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dashboardLayoutStoreMu.Lock()
	previousStore := dashboardLayoutStore
	previousPath := dashboardLayoutStorePath
	dashboardLayoutStore = nil
	dashboardLayoutStorePath = filepath.Join(blockingFile, "dashboard_layouts.json")
	dashboardLayoutStoreMu.Unlock()
	t.Cleanup(func() {
		dashboardLayoutStoreMu.Lock()
		dashboardLayoutStore = previousStore
		dashboardLayoutStorePath = previousPath
		dashboardLayoutStoreMu.Unlock()
	})

	getRecorder := requestDashboardLayout(t, http.MethodGet, "/v1/sphere/dashboard/layout?desktop=PERSONAL", nil)
	if getRecorder.Code != http.StatusInternalServerError {
		t.Fatalf("unavailable store GET status = %d, want 500: %s", getRecorder.Code, getRecorder.Body.String())
	}
	if !strings.Contains(getRecorder.Body.String(), "layout_store_unavailable") {
		t.Fatalf("store failure is not named in the response: %s", getRecorder.Body.String())
	}
}
