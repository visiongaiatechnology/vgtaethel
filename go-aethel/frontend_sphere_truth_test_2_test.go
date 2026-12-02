// STATUS: DIAMANT VGT SUPREME
package main

import (
	"strings"
	"testing"
)

func TestDashboardUsesTheAggregatedViewModel(t *testing.T) {
	dashboard := readFrontendModule(t, "modules/sphere/apps/dashboard.js")
	if !strings.Contains(dashboard, "/v1/sphere/dashboard") {
		t.Fatal("dashboard app does not use the aggregated dashboard endpoint")
	}
	// The browser must not fan out to the individual sources any more; that reassembly was
	// the frontend half of SPH-052.
	for _, retired := range []string{"/v1/sphere/trips", "/v1/sphere/plans", "/v1/sphere/research", "/v1/runs", "/v1/markets"} {
		if strings.Contains(dashboard, `'${retired}`) {
			t.Fatalf("dashboard still calls %s directly", retired)
		}
	}
	if !strings.Contains(dashboard, "registerWindowCleanup") || !strings.Contains(dashboard, "clearInterval(refreshTimer)") {
		t.Fatal("dashboard refresh timer has no teardown")
	}
	// Near-live refresh follows the kernel event bus cursor and additionally delegates a real
	// SSE stream to dashboard_live.js; polling remains the documented fallback. Batch 51/52
	// added the stream, so the old "no EventSource anywhere" ban is gone — but the app module
	// must not own the EventSource lifecycle itself.
	if !strings.Contains(dashboard, "/v1/sphere/events") || !strings.Contains(dashboard, "since=${lastEventSeq}") {
		t.Fatal("dashboard does not follow the kernel event bus")
	}
	if !strings.Contains(dashboard, "EVENT_POLL_MS") || !strings.Contains(dashboard, "clearInterval(eventTimer)") {
		t.Fatal("dashboard event poll has no teardown")
	}
	if !strings.Contains(dashboard, "createDashboardLiveStream") || !strings.Contains(dashboard, "dashboard_live.js") {
		t.Fatal("dashboard does not delegate the SSE lifecycle to dashboard_live.js")
	}
	if strings.Contains(dashboard, "EventSource") {
		t.Fatal("dashboard.js owns the EventSource lifecycle instead of delegating it")
	}
	// The fabricated literals from the pre-batch-4 version must never return.
	for _, invented := range []string{"BTC/USD: $94.200", "Brent Öl: $78.40", "Reise Japan 2027", "60% ERREICHT"} {
		if strings.Contains(dashboard, invented) {
			t.Fatalf("dashboard contains an invented literal again: %q", invented)
		}
	}
	if !strings.Contains(dashboard, "error") && !strings.Contains(dashboard, "NICHT ERREICHBAR") {
		t.Fatal("dashboard does not render backend error widgets")
	}
}

func TestConfidenceUnitsAreNormalizedAtTheFeedBoundary(t *testing.T) {
	feed := readFrontendModule(t, "modules/osint/feed_and_risks.js")
	if !strings.Contains(feed, "confidence: percentFromFraction(ev.confidence)") {
		t.Fatal("OSINT feed (0..1) confidence is not normalized at the fetch boundary")
	}
	if !strings.Contains(feed, "confidence: percentFromInteger(e.confidence)") {
		t.Fatal("intelligence-core (0..100) confidence is not normalized at the fetch boundary")
	}

	// One shared spelling instead of a local guess per panel.
	for module, importPath := range map[string]string{
		"modules/geo_renderer/geo_entity_renderer.js":      "../osint/confidence.js",
		"modules/geo_renderer/enhanced_cesium_renderer.js": "../osint/confidence.js",
		"modules/osint/feed_and_risks.js":                  "./confidence.js",
		"modules/intelligence.js":                          "./osint/confidence.js",
		"modules/intelligence_alert_monitor.js":            "./osint/confidence.js",
		"modules/case_workspace.js":                        "./osint/confidence.js",
	} {
		if source := readFrontendModule(t, module); !strings.Contains(source, importPath) {
			t.Fatalf("%s does not use the shared confidence helper (%s)", module, importPath)
		}
	}

	helper := readFrontendModule(t, "modules/osint/confidence.js")
	if !strings.Contains(helper, "NICHT BEWERTET") || !strings.Contains(helper, "percentFromFraction") || !strings.Contains(helper, "percentFromInteger") {
		t.Fatal("confidence helper does not implement the honest unassessed label and unit conversion")
	}
}
