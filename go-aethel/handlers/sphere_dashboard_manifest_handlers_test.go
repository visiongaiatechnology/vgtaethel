// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_dashboard_manifest_handlers_test.go
// Purpose: HTTP contract for the served widget manifest, including the fail-closed path when
// the registered app manifests do not back a card.

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go-aethel/sphere"
	"go-aethel/sphere/dashboard"
)

func TestDashboardManifestServesTheWidgetContract(t *testing.T) {
	initTestSphereEnv(t)

	recorder := httptest.NewRecorder()
	HandleSphereDashboardManifest(recorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/dashboard/manifest", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET manifest answered %d: %s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.Contains(contentType, "application/json") {
		t.Fatalf("manifest content type = %q", contentType)
	}
	var manifest dashboard.Manifest
	if err := json.Unmarshal(recorder.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if manifest.SchemaVersion != dashboard.ManifestSchemaVersion {
		t.Fatalf("manifest schema version = %d", manifest.SchemaVersion)
	}
	if manifest.Count != len(manifest.Widgets) || manifest.Count != len(dashboard.WidgetIDs()) {
		t.Fatalf("manifest count = %d, widgets = %d, want %d", manifest.Count, len(manifest.Widgets), len(dashboard.WidgetIDs()))
	}
	for index, widget := range manifest.Widgets {
		if widget.Order != index {
			t.Fatalf("widget %q order = %d, want %d", widget.ID, widget.Order, index)
		}
		if strings.TrimSpace(widget.Title) == "" || strings.TrimSpace(widget.Capability) == "" || strings.TrimSpace(widget.DeepLinkApp) == "" {
			t.Fatalf("widget %q is not a complete contract: %+v", widget.ID, widget)
		}
	}
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}

	postRecorder := httptest.NewRecorder()
	HandleSphereDashboardManifest(postRecorder, httptest.NewRequest(http.MethodPost, "/v1/sphere/dashboard/manifest", nil))
	if postRecorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST manifest answered %d, want 405", postRecorder.Code)
	}
}

func TestDashboardManifestFailsClosedWithoutAppManifests(t *testing.T) {
	// A kernel with no registered app manifests cannot back any card. The endpoint must say
	// so instead of serving a list the frontend would then render unbacked.
	service, err := sphere.NewService(t.TempDir())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	sphereSvcMu.Lock()
	previous := globalSphereSvc
	globalSphereSvc = service
	sphereSvcMu.Unlock()
	t.Cleanup(func() {
		sphereSvcMu.Lock()
		globalSphereSvc = previous
		sphereSvcMu.Unlock()
	})

	recorder := httptest.NewRecorder()
	HandleSphereDashboardManifest(recorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/dashboard/manifest", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("manifest without apps answered %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "manifest_unavailable") {
		t.Fatalf("failure does not name the unavailable contract: %s", body)
	}
	// The validation reason belongs in the log, not in the client response.
	if strings.Contains(body, "weather") || strings.Contains(body, "capability") {
		t.Fatalf("client response leaks manifest validation details: %s", body)
	}
}
