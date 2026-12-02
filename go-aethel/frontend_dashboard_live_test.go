// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/frontend_dashboard_live_test.go
// Purpose: Static contract for the dashboard's SSE/layout/manifest frontend modules.
//
// Rendering cannot be executed in this environment, so this test pins the structure that the
// headless verification would otherwise prove: the dashboard must consume the served manifest,
// persist per-desktop layouts through the API, stream kernel events with bounded exponential
// backoff, keep the polling fallback, and construct DOM without HTML injection.

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const dashboardFrontendDir = "frontend/modules/sphere/apps"

func readDashboardFrontendModule(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(dashboardFrontendDir, name)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

func dashboardFrontendModules(t *testing.T) map[string]string {
	t.Helper()
	modules := make(map[string]string)
	for _, name := range []string{
		"dashboard.js",
		"dashboard_manifest.js",
		"dashboard_cards.js",
		"dashboard_live.js",
	} {
		modules[name] = readDashboardFrontendModule(t, name)
	}
	return modules
}

func TestDashboardFrontendRendersFromManifestAndLayout(t *testing.T) {
	modules := dashboardFrontendModules(t)
	app := modules["dashboard.js"]
	manifest := modules["dashboard_manifest.js"]

	for _, required := range []string{
		"/v1/sphere/dashboard/manifest",
		"/v1/sphere/dashboard/layout",
	} {
		if !strings.Contains(manifest, required) {
			t.Errorf("dashboard_manifest.js does not call %s", required)
		}
	}
	for _, required := range []string{
		"fetchDashboardManifest",
		"fetchDashboardLayout",
		"saveDashboardLayout",
		"for (const manifestWidget of manifest.widgets)",
		"layout.cards.slice().sort",
		"derived",
	} {
		if !strings.Contains(app, required) && !strings.Contains(manifest, required) {
			t.Errorf("manifest-driven rendering lost %q", required)
		}
	}
	// The split must stay wired: the new modules are the implementation, not dead files.
	for _, importPath := range []string{"./dashboard_manifest.js", "./dashboard_cards.js", "./dashboard_live.js"} {
		if !strings.Contains(app, importPath) {
			t.Errorf("dashboard.js does not import %s", importPath)
		}
	}
	for name := range modules {
		if _, err := os.Stat(filepath.Join(dashboardFrontendDir, name)); err != nil {
			t.Errorf("dashboard module %s is missing: %v", name, err)
		}
		// A file on disk is not a file in the shipped executable: main.go embeds frontend/*
		// recursively, so a module added after that embed would be invisible to the app.
		if _, err := fs.Stat(frontendFS, "frontend/modules/sphere/apps/"+name); err != nil {
			t.Errorf("the binary does not embed dashboard module %s: %v", name, err)
		}
	}
	// The card list must not come back as a hardcoded array in the app shell.
	if strings.Contains(app, "WIDGET_STYLE") || strings.Contains(app, "const WIDGETS = [") {
		t.Error("dashboard.js still carries a hardcoded card list")
	}
	// Per-desktop layout: the active desktop is read from the context bus and re-loaded on switch.
	for _, required := range []string{"contextBus.on('context:changed'", "reloadLayout()", "persistLayout("} {
		if !strings.Contains(app, required) {
			t.Errorf("per-desktop layout behaviour lost %q", required)
		}
	}
	// The backend contract is validated, not trusted: bounds are enforced client-side too.
	for _, required := range []string{"MAX_WIDGETS", "MAX_LAYOUT_CARDS", "normalizeManifest", "mergeLayout", "readDashboardError"} {
		if !strings.Contains(manifest, required) {
			t.Errorf("manifest/layout validation lost %q", required)
		}
	}
}

func TestDashboardFrontendStreamsWithBackoffAndPollingFallback(t *testing.T) {
	modules := dashboardFrontendModules(t)
	app := modules["dashboard.js"]
	live := modules["dashboard_live.js"]

	for _, required := range []string{
		"createDashboardLiveStream",
		"/v1/sphere/dashboard/stream",
		"startEventPolling",
		"/v1/sphere/events",
		"since=${lastEventSeq}",
		"EVENT_POLL_MS",
		"clearInterval(eventTimer)",
		"registerWindowCleanup",
		"clearInterval(refreshTimer)",
	} {
		if !strings.Contains(app, required) {
			t.Errorf("dashboard.js lost %q", required)
		}
	}
	for _, required := range []string{
		"EventSource",
		"STREAM_BACKOFF_BASE_MS",
		"STREAM_BACKOFF_MAX_MS",
		"STREAM_MAX_ATTEMPTS",
		"STREAM_RECOVERY_PROBE_MS",
		"Math.pow(2, attempts - 1)",
		"setTimeout",
		"onerror",
		"fallbackActive",
		"close()",
	} {
		if !strings.Contains(live, required) {
			t.Errorf("dashboard_live.js lost %q", required)
		}
	}
	// The fallback must be reachable when the browser has no EventSource and when retries are
	// exhausted: both paths call the polling starter via the status callback in dashboard.js.
	if !strings.Contains(app, "mode === 'polling' || mode === 'unsupported'") {
		t.Error("dashboard.js does not enter the polling fallback on stream failure")
	}
	if !strings.Contains(live, "typeof window.EventSource") {
		t.Error("dashboard_live.js does not feature-detect EventSource")
	}
}

func TestDashboardFrontendBuildsDOMWithoutHTMLInjection(t *testing.T) {
	modules := dashboardFrontendModules(t)
	for name, source := range modules {
		if strings.Contains(source, "innerHTML") {
			t.Errorf("%s assigns innerHTML; dashboard data must go through textContent/DOM construction", name)
		}
		if strings.Contains(source, "outerHTML") || strings.Contains(source, "insertAdjacentHTML") || strings.Contains(source, "document.write") {
			t.Errorf("%s uses an HTML injection sink", name)
		}
		if strings.Contains(source, "cdn.") || strings.Contains(source, "https://") || strings.Contains(source, "http://") {
			t.Errorf("%s references an external resource; dashboard assets must stay local", name)
		}
	}
	for _, name := range []string{"dashboard.js", "dashboard_cards.js"} {
		if !strings.Contains(modules[name], "textContent") {
			t.Errorf("%s renders no text through textContent", name)
		}
	}
}

func TestDashboardFrontendExposesVisibleErrorsAndBoundedFiles(t *testing.T) {
	modules := dashboardFrontendModules(t)
	app := modules["dashboard.js"]

	for _, required := range []string{
		"role', 'alert'",
		"Layout konnte nicht gespeichert werden",
		"nicht geladen",
		"renderDashboardLayoutMessage",
		"NICHT ERREICHBAR",
		"Widget-Manifest nicht verfügbar",
	} {
		if !strings.Contains(app, required) {
			t.Errorf("dashboard.js does not surface %q", required)
		}
	}
	for name, source := range modules {
		if lines := strings.Count(source, "\n") + 1; lines > 500 {
			t.Errorf("%s is %d lines, above the 500-line rule", name, lines)
		}
	}
	// The polling fallback and stream teardown must not be dead code guarded only by a comment.
	if strings.Contains(app, "EventSource") {
		t.Error("dashboard.js should delegate the EventSource lifecycle to dashboard_live.js")
	}
}
