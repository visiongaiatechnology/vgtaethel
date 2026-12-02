// STATUS: DIAMANT VGT SUPREME
package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// readSpaceDashboardModules concatenates every split space_dashboard*.js module so the
// structural contract covers the whole dashboard module family.
func readSpaceDashboardModules(t *testing.T) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("frontend", "modules", "space_dashboard*.js"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no space_dashboard*.js modules found")
	}
	sort.Strings(paths)
	var builder strings.Builder
	for _, path := range paths {
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		builder.WriteString("\n// ---- " + filepath.Base(path) + " ----\n")
		builder.Write(content)
	}
	return builder.String()
}

// Structural contract for the Space Dashboard front-end (Solarcommander layout in Aethel style).
func TestSpaceDashboardUIStructure(t *testing.T) {
	htmlBytes, err := os.ReadFile(filepath.Join("frontend", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	js := readSpaceDashboardModules(t)
	css := readFrontendCSSBundle(t, "space-dashboard.css")
	html := string(htmlBytes)

	// Shell + stylesheet linkage
	for _, needle := range []string{
		`id="view-space"`,
		`id="space-dashboard-content"`,
		`href="space-dashboard.css"`,
	} {
		if !strings.Contains(html, needle) {
			t.Errorf("index.html missing %q", needle)
		}
	}

	// Multi-region mission layout builders
	for _, needle := range []string{
		"space-mission-grid",
		"buildImager",
		"buildScales",
		"buildAurora",
		"buildAnalysisConsole",
		"sdoProxyURL",
		"/v1/space/sdo_image?channel=",
		"activeSdoChannel",
		"space-channel-btn",
		"space-img-error",
		"space-img-loader",
		"btn-refresh-space",
		"btn-generate-space-analysis",
		"/v1/space/weather",
		"fetchSpaceWeatherData",
		"generateSpaceAnalysis",
		"STALE_AFTER_MS",
		"forceImages",
		"space-stale-banner",
		"space-data-age",
		"MANUELLER SYNC",
		"buildAuroraMap",
		"buildForecast",
		"buildCharts",
		"buildFlareHistory",
		"buildWindMag",
		"buildDstCard",
		"buildKpCard",
		"aurora_n",
		"space-telemetry-chart",
		"space-chart-tooltip",
		"series_kp",
		"series_dst",
		"fetchSpaceSnapshotWithRetry",
		"INITIAL_UPLINK_RETRIES_MS",
		"ResizeObserver",
		"bindChartInteractions",
		"prob_m_class",
		"SYNC_COOLDOWN_MS",
		"space-analysis-modal",
		"/v1/space/analysis",
		"openAnalysisModal",
		"handleAnalysisEvent",
		"space-analysis-risk-row",
		"space-analysis-steps",
		"space-analysis-final-body",
		"setFinalReport",
		"space-analysis-tabs",
		"space-analysis-orbit",
		"startThinkingSimulation",
		"PACKAGE_VISUALS",
		"switchAnalysisTab",
		"space-step-progress",
		"setStepProgress",
		"space-orbit-pct",
		"overallPipelinePercent",
	} {
		if !strings.Contains(js, needle) {
			t.Errorf("space_dashboard*.js missing contract token %q", needle)
		}
	}

	// Source honesty + multi-source contract.
	for _, needle := range []string{
		"space-source-panel",
		"space-source-row",
		"space-source-summary",
		"buildSourceHealth",
		"btn-retry-failed-sources",
		"retry=failed",
		"snapshot_state",
		"failed_sources",
		"KEINE DATEN",
		"UPLINK N/A",
		"NICHT KONFIGURIERT",
		"fieldInfo",
		"metricText",
		"unavailableText",
		"provenance",
		"STALE",
		"abgeleitet",
	} {
		if !strings.Contains(js, needle) {
			t.Errorf("space_dashboard*.js missing honesty token %q", needle)
		}
	}
	// The UI must never read raw scalar fields, bypassing the availability map.
	for _, forbidden := range []string{
		"data.kp_index", "data.dst_index_nt", "data.solar_wind_speed_km_s",
		"data.bt_total_nt", "data.bz_vector_nt", "data.sunspot_count",
		"data.solar_xray_flux_class",
	} {
		if strings.Contains(js, forbidden) {
			t.Errorf("space_dashboard*.js reads raw field %q; use fieldInfo()/metricText()", forbidden)
		}
	}
	// No invented probability formula in the frontend.
	if strings.Contains(js, "Math.round(Number(undefined)") {
		t.Error("unexpected fabricated probability fallback")
	}

	// Must NOT auto-poll weather/images on a short interval (NASA blacklist risk).
	if strings.Contains(js, "setInterval(fetchSpaceWeatherData") {
		t.Error("must not setInterval(fetchSpaceWeatherData) — images only on manual SYNC")
	}
	if strings.Contains(js, "setInterval(fetchSpaceWeatherData, 30000)") {
		t.Error("30s weather poll removed")
	}

	// Analysis must not primarily redirect to chat.
	if strings.Contains(js, "switchMode('chat')") || strings.Contains(js, "switchMode(\"chat\")") {
		t.Error("space analysis must not navigate to chat as primary path")
	}
	if strings.Contains(js, "sendMessage(") {
		t.Error("space analysis must not use sendMessage chat path as primary")
	}

	// Must use local proxy, not raw GSFC URLs in the browser
	if strings.Contains(js, "sdo.gsfc.nasa.gov") {
		t.Error("dashboard must not load SDO images cross-origin from GSFC; use local proxy")
	}
	// No invented probability formula in the frontend.
	if strings.Contains(js, "Math.round(Number(undefined)") {
		t.Error("unexpected fabricated probability fallback")
	}

	for _, needle := range []string{
		"space-analysis-modal",
		"space-risk-chip",
		"space-analysis-panel-wide",
		"space-analysis-tabs",
		"space-analysis-orbit",
		"space-orbit-spin",
		"space-analysis-think-log",
		"space-source-row",
		"space-source-state",
		"space-value-missing",
		"space-metric-state",
		"space-snapshot-summary",
		"space-stale-chip",
	} {
		if !strings.Contains(css, needle) {
			t.Errorf("space-dashboard.css missing %q", needle)
		}
	}

	// Aethel-token CSS (not a Tailwind/Solarcommander port)
	for _, needle := range []string{
		"#view-space",
		".space-mission-grid",
		".space-imager",
		".space-channel-controls",
		".space-img-error",
		"var(--vgt-cyan)",
		"var(--vgt-orange)",
		"var(--vgt-purple)",
		"var(--font-mono)",
	} {
		if !strings.Contains(css, needle) {
			t.Errorf("space-dashboard.css missing %q", needle)
		}
	}
	if strings.Contains(css, "tailwind") || strings.Contains(css, "#vg-sun-root") {
		t.Error("must not wholesale-copy Solarcommander Tailwind root skin")
	}
}

// Every split module must stay below the repository's 500-line rule.
func TestSpaceDashboardModulesStayBelowLineLimit(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("frontend", "modules", "space_dashboard*.js"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) < 4 {
		t.Fatalf("expected the dashboard to be split into several modules, found %d", len(paths))
	}
	for _, path := range paths {
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if lines := strings.Count(string(content), "\n") + 1; lines > 500 {
			t.Errorf("%s is %d lines, above the 500-line rule", path, lines)
		}
	}
}
