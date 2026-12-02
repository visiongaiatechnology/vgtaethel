// STATUS: DIAMANT VGT SUPREME
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBetaV4OperationalLayoutRegressions(t *testing.T) {
	htmlBytes, err := os.ReadFile(filepath.Join("frontend", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	globalCSSBytes, err := os.ReadFile(filepath.Join("frontend", "styles", "global-watch.css"))
	if err != nil {
		t.Fatal(err)
	}
	operationsBytes, err := os.ReadFile(filepath.Join("frontend", "styles", "operations.css"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	globalCSS := string(globalCSSBytes)
	operationsCSS := string(operationsBytes)
	for _, marker := range []string{`id="gw-hazard-panel"`, `id="gw-hazard-list"`, `class="splash-stars far"`, `class="splash-stars near"`, "V5.0"} {
		if !strings.Contains(html, marker) {
			t.Errorf("V4 operational surface is missing %q", marker)
		}
	}
	if strings.Contains(html, `class="splash-grid"`) || strings.Contains(html, `class="splash-scanline"`) {
		t.Error("V4 boot screen must not restore the legacy box-grid or scanline layers")
	}
	if !strings.Contains(globalCSS, ".gw-news-panel") || !strings.Contains(globalCSS, ".gw-hazard-panel") || !strings.Contains(globalCSS, "gw-news-collapsed") || !strings.Contains(globalCSS, "gw-hazard-collapsed") {
		t.Error("Global Watch must render news and natural hazards as two independent collapsible panels")
	}
	if !strings.Contains(operationsCSS, "position:absolute !important") || !strings.Contains(operationsCSS, ".vgt-code-conversations,.vgt-code-tree") {
		t.Error("Sphere absolute composition or VGT Code sidebar clipping guard is missing")
	}
}

func TestGlobalWatchChromeAndSphereAndNeuralCoreStructure(t *testing.T) {
	htmlBytes, err := os.ReadFile(filepath.Join("frontend", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	for _, needle := range []string{
		`id="gw-time-window"`,
		`id="gw-settings-modal"`,
		`id="gw-ai-command"`,
		`id="gw-report-reader"`,
		`id="gw-feed-panel"`,
		`data-focus="germany"`,
		`id="neural-core-greeting"`,
		`id="neural-core-first-run"`,
		`id="editor-btn-export-html"`,
		`id="editor-btn-export-md"`,
		`sphere-window-editor`,
		`id="sphere-window-editor"`,
		`id="sphere-window-browser"`,
		`class="sphere-window glass-card hidden vgt-inline-`,
		`id="gw-risk-hud-collapse"`,
		`id="gw-risk-hud-body"`,
		`gw-float-drag-handle`,
		// UI overhaul: settings hosts Data Configuration + Alerts; feed right-docked; research reader
		`id="gw-intel-detail"`,
		`id="gw-alerts-center"`,
		`id="gw-reader-date"`,
		`id="gw-reader-time"`,
		`id="gw-reader-source"`,
		`data-layer="earthquakes"`,
		`data-layer="volcanoes"`,
		`gw-feed-dock`,
		`id="startup-splash-screen"`,
	} {
		if !strings.Contains(html, needle) {
			t.Errorf("index.html missing structure: %s", needle)
		}
	}
	// Data Configuration + Alerts must live under settings modal (not main right rail clutter)
	settingsIdx := strings.Index(html, `id="gw-settings-modal"`)
	intelIdx := strings.Index(html, `id="gw-intel-detail"`)
	alertsIdx := strings.Index(html, `id="gw-alerts-center"`)
	if settingsIdx < 0 || intelIdx < settingsIdx || alertsIdx < settingsIdx {
		t.Error("Data Configuration and Alerts must be nested after gw-settings-modal open")
	}
	// Sphere must not force full-desktop editor geometry with !important
	css := readFrontendCSSBundle(t, "style.css")
	if strings.Contains(css, "#sphere-window-editor { left:clamp") || strings.Contains(css, "height:calc(100% - 56px) !important") {
		t.Error("sphere window must not force full-desktop !important layout")
	}
	if !strings.Contains(css, "gw-feed-dock") || !strings.Contains(css, "neural-core-hero") {
		t.Error("GW right-docked feed / neural core styles missing")
	}
	// Design system tokens (app-wide, not GW-only hacks)
	for _, tok := range []string{"--radius-md", "--space-4", "--ds-panel", "--hz-green", "--hz-orange", "--hz-red"} {
		if !strings.Contains(css, tok) {
			t.Errorf("design system token missing: %s", tok)
		}
	}
	// Full-scale reader (not tiny popup footprint)
	if !strings.Contains(css, "gw-report-reader-shell") || !strings.Contains(css, "min(920px") {
		t.Error("full-scale article reader styles missing")
	}
	// Splash identity preserved
	if !strings.Contains(css, ".startup-splash {") {
		t.Error("startup splash CSS must remain")
	}
	sphereBytes, err := os.ReadFile(filepath.Join("frontend", "modules", "sphere.js"))
	if err != nil {
		t.Fatal(err)
	}
	sphere := string(sphereBytes)
	if !strings.Contains(sphere, "exportSphereDocument") || !strings.Contains(sphere, "buildSphereDocumentExport") {
		t.Error("sphere document export helpers missing")
	}
	// The second, unreachable notes renderer was removed. Notes are owned by
	// modules/sphere/apps/notes.js and persisted through /v1/sphere/notes.
	if strings.Contains(sphere, "populateNotesApp") {
		t.Error("duplicate notes renderer must not exist in sphere.js")
	}
	personalBytes, err := os.ReadFile(filepath.Join("frontend", "modules", "personal_mode.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(personalBytes), "refreshNeuralCoreHome") || !strings.Contains(string(personalBytes), "Willkommen zurück") {
		t.Error("neural core welcome-back path missing")
	}
	startupGreetingBytes, err := os.ReadFile(filepath.Join("frontend", "modules", "startup_greeting.js"))
	if err != nil {
		t.Fatal(err)
	}
	startupGreeting := string(startupGreetingBytes)
	if !strings.Contains(startupGreeting, "api.getPersonalStatus()") || !strings.Contains(startupGreeting, "profile?.display_name") {
		t.Error("spoken startup greeting must resolve the saved Personal Core display name")
	}
	if !strings.Contains(startupGreeting, "greetingSpoken") || !strings.Contains(startupGreeting, "greeting.fallback") {
		t.Error("spoken startup greeting must be idempotent and retain an offline fallback")
	}
	appBytes, err := os.ReadFile(filepath.Join("frontend", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	appSource := string(appBytes)
	if !strings.Contains(appSource, "speakPersonalizedStartupGreeting") {
		t.Error("startup disclosure acceptance must trigger the personalized greeting")
	}
	if strings.Contains(appSource, "Core initialisiert. Willkommen bei Äthel.") {
		t.Error("legacy hard-coded spoken startup greeting must not remain in app.js")
	}
}
