package intelligence

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQueryRegionSecurityGermany24h(t *testing.T) {
	bus := NewEventBus()
	store := NewStore(filepath.Join(t.TempDir(), "intel_query.json"), bus)

	// Prior window baseline event (36h ago)
	store.IngestObservation(Observation{
		ID:         "obs_prior",
		SourceID:   "rss-test",
		RawText:    "Earlier border monitoring report Germany",
		ObservedAt: time.Now().UTC().Add(-36 * time.Hour),
		Latitude:   51.0,
		Longitude:  10.5,
		Domain:     "geo",
	})
	// Current window — security-relevant
	store.IngestObservation(Observation{
		ID:         "obs_now",
		SourceID:   "rss-berlin",
		RawText:    "Major security development reported in Berlin near government district",
		ObservedAt: time.Now().UTC().Add(-2 * time.Hour),
		Latitude:   52.52,
		Longitude:  13.405,
		Domain:     "geo",
	})

	out := store.QueryRegionSecurity("GERMANY", 24)
	if !strings.Contains(out, "GERMANY") {
		t.Error("query must name region")
	}
	if !strings.Contains(out, "RAW OBSERVATIONS") {
		t.Error("must separate raw observations")
	}
	if !strings.Contains(out, "INFERENCE") || !strings.Contains(out, "unverified") {
		t.Error("must mark classified events as inference/unverified")
	}
	if !strings.Contains(out, "Evidence") {
		t.Error("must attach evidence references section")
	}
	if !strings.Contains(out, "Uncertainties") {
		t.Error("must surface uncertainties")
	}
	if !strings.Contains(out, "Change vs prior") {
		t.Error("must report change vs prior window")
	}
	if !strings.Contains(out, "OverallRisk") && !strings.Contains(out, "risk") {
		t.Error("must include region-linked risk")
	}
	// Must reference fixture-like content from ingest, not invent sources
	if !strings.Contains(out, "obs_now") && !strings.Contains(out, "Berlin") && !strings.Contains(out, "security") {
		t.Error("must select relevant ingested events/obs")
	}
}

func TestExplainScoreMissingRegion(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "intel_empty.json"), NewEventBus())
	msg := store.ExplainScore("NO_SUCH_REGION")
	if !strings.Contains(msg, "No risk score") {
		t.Errorf("expected missing region message, got %q", msg)
	}
}

func TestLiveNexusContextUsesStrictEventTimeWindow(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "intel_window.json"), NewEventBus())
	now := time.Now().UTC()
	store.state.Observations = []Observation{
		{ID: "fresh-observation", SourceID: "source", RawText: "fresh signal", ObservedAt: now.Add(-2 * time.Hour)},
		{ID: "stale-observation", SourceID: "source", RawText: "stale signal", ObservedAt: now.Add(-25 * time.Hour)},
		{ID: "undated-observation", SourceID: "source", RawText: "missing timestamp"},
	}
	store.state.Events = []Event{
		{ID: "fresh-event", Title: "fresh classified event", ObservedAt: now.Add(-time.Hour)},
		{ID: "stale-event", Title: "stale classified event", ObservedAt: now.Add(-48 * time.Hour)},
	}

	context := store.LiveNexusContextWithin(20, 24)
	for _, expected := range []string{"fresh-observation", "fresh-event", "Strict event-time window: 24h"} {
		if !strings.Contains(context, expected) {
			t.Fatalf("strict context missing %q: %s", expected, context)
		}
	}
	for _, forbidden := range []string{"stale-observation", "undated-observation", "stale-event"} {
		if strings.Contains(context, forbidden) {
			t.Fatalf("strict context leaked %q: %s", forbidden, context)
		}
	}
}

func TestDefaultRegionsIncludePolandBaltics(t *testing.T) {
	eng := GetDefaultRegionEngine()
	// Warsaw
	m := eng.MatchPoint(52.23, 21.01)
	foundPL := false
	for _, r := range m {
		if r.ID == "POLAND" {
			foundPL = true
		}
	}
	if !foundPL {
		t.Fatalf("Warsaw should match POLAND, got %+v", m)
	}
	// Tallinn-ish
	m2 := eng.MatchPoint(59.4, 24.7)
	foundB := false
	for _, r := range m2 {
		if r.ID == "BALTICS" {
			foundB = true
		}
	}
	if !foundB {
		t.Fatalf("Tallinn should match BALTICS, got %+v", m2)
	}
}

func TestLiveNexusContextLayerLabels(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "nexus.json"), NewEventBus())
	store.IngestObservation(Observation{
		ID: "obs_nx", SourceID: "src1",
		RawText:    "Major security development reported in Berlin government area",
		ObservedAt: time.Now().UTC(), Latitude: 52.52, Longitude: 13.405, Domain: "geo",
	})
	ctx := store.LiveNexusContext(10)
	for _, need := range []string{"RAW OBSERVATIONS", "INFERENCE", "VERIFIED", "UNIFIED", "obs_nx"} {
		if !strings.Contains(ctx, need) {
			t.Errorf("LiveNexusContext missing %q in:\n%s", need, ctx)
		}
	}
	if strings.Contains(ctx, "verified fact") {
		t.Error("must not claim verified facts for raw ingest")
	}
	// ExplainScore excerpt for verification artifacts
	ex := store.ExplainScore("GERMANY")
	if !strings.Contains(ex, "OverallRisk") || !strings.Contains(strings.ToLower(ex), "unverified") {
		t.Errorf("ExplainScore incomplete: %s", ex)
	}
	t.Logf("EXPLAIN_SCORE_EXCERPT:\n%s", ex)
	t.Logf("NEXUS_CONTEXT_EXCERPT:\n%s", ctx[:min(len(ctx), 800)])
}

func TestNewsAndNaturalHazardsContextsAreIsolated(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "isolated-contexts.json"), NewEventBus())
	now := time.Now().UTC()
	store.state.Observations = []Observation{
		{ID: "news-observation", SourceID: "reuters-world", RawText: "Government announces election date", ObservedAt: now},
		{ID: "quake-observation", SourceID: "usgs-earthquakes", RawText: "[earthquake] M 4.8 near coast", ObservedAt: now},
		{ID: "volcano-observation", SourceID: "nasa-eonet-volcano", RawText: "[volcano erupting] active event", ObservedAt: now},
	}
	store.state.Events = []Event{
		{ID: "news-event", SourceID: "reuters-world", Title: "Election update", ObservedAt: now},
		{ID: "quake-event", SourceID: "usgs-earthquakes", Title: "[earthquake] M 4.8", ObservedAt: now},
	}

	news := store.LiveNexusContextWithin(20, 24)
	for _, expected := range []string{"news-observation", "news-event", "natural hazards excluded"} {
		if !strings.Contains(news, expected) {
			t.Fatalf("news context missing %q: %s", expected, news)
		}
	}
	for _, forbidden := range []string{"quake-observation", "volcano-observation", "quake-event"} {
		if strings.Contains(news, forbidden) {
			t.Fatalf("natural hazard leaked into news context: %q", forbidden)
		}
	}

	hazards := store.LiveNaturalHazardsContextWithin(20, 24)
	for _, expected := range []string{"quake-observation", "volcano-observation", "quake-event", "explicit operator request"} {
		if !strings.Contains(hazards, expected) {
			t.Fatalf("hazards context missing %q: %s", expected, hazards)
		}
	}
	for _, forbidden := range []string{"news-observation", "news-event"} {
		if strings.Contains(hazards, forbidden) {
			t.Fatalf("news leaked into natural hazards context: %q", forbidden)
		}
	}

	report := store.GenerateReport("Daily Global Brief")
	for _, forbidden := range []string{"quake-observation", "volcano-observation", "quake-event"} {
		if strings.Contains(report, forbidden) {
			t.Fatalf("natural hazard leaked into ordinary generated report: %q", forbidden)
		}
	}
}

func TestDetectNaturalHazardUsesCollectorMarkers(t *testing.T) {
	if got := DetectNaturalHazard("usgs-earthquakes", "M 5.1", ""); got != HazardEarthquake {
		t.Fatalf("USGS earthquake classified as %q", got)
	}
	if got := DetectNaturalHazard("nasa-eonet-volcano", "Etna", ""); got != HazardVolcano {
		t.Fatalf("EONET volcano classified as %q", got)
	}
	if got := DetectNaturalHazard("reuters-world", "Government responds to earthquake damage", ""); got != "" {
		t.Fatalf("ordinary news article was incorrectly removed from news: %q", got)
	}
}
