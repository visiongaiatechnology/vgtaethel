// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/travel/travel_engine_test.go

package travel

import (
	"testing"

	"go-aethel/sphere"
)

func TestTravelEngineCreateAndCorrelate(t *testing.T) {
	dir := t.TempDir()
	store, err := sphere.NewObjectStore(dir)
	if err != nil {
		t.Fatalf("NewObjectStore failed: %v", err)
	}

	engine := NewEngine(store)

	trip := &sphere.TripObject{
		Title:          "Japan Entdeckungsreise 2027",
		Destination:    "Tokyo, Japan",
		Destinations:   []string{"Kyoto", "Osaka"},
		StartDate:      "2027-10-10",
		EndDate:        "2027-10-22",
		BudgetTotalEUR: 3500,
	}

	created, err := engine.CreateTrip(trip)
	if err != nil {
		t.Fatalf("CreateTrip failed: %v", err)
	}
	if created.DurationDays != 13 {
		t.Fatalf("expected 13 days, got %d", created.DurationDays)
	}

	// Correlate with Global Watch Risk in Tokyo
	impact, err := engine.CorrelateGlobalWatchIntelligence(created.ID, "Tokyo", "Schwere Unwetterwarnung / Taifunlage", "CRITICAL", "HIGH")
	if err != nil {
		t.Fatalf("Correlate failed: %v", err)
	}
	if impact == nil || impact.Region != "Tokyo" {
		t.Fatalf("expected impact in Tokyo, got %+v", impact)
	}
	// Only the caller's inputs may appear as findings. The engine used to add a fixed
	// "possible flight delays" sentence, a source count of 3 and a millisecond alert id.
	if impact.Confidence != "HIGH" || impact.Severity != "CRITICAL" {
		t.Fatalf("caller-supplied assessment was altered: %+v", impact)
	}
	if impact.PotentialImpact != "" {
		t.Fatalf("engine invented an impact assessment: %q", impact.PotentialImpact)
	}
	if impact.SourceCount != 0 {
		t.Fatalf("engine claimed %d sources without counting any", impact.SourceCount)
	}
	if impact.AffectedDates != "2027-10-10 – 2027-10-22" {
		t.Fatalf("affected dates = %q, want the trip's factual range", impact.AffectedDates)
	}
	if len(impact.AlertID) < 7 || impact.AlertID[:6] != "ALERT-" {
		t.Fatalf("alert id %q does not use the collision-safe generator", impact.AlertID)
	}

	// Verify trip was updated with risk
	updated, err := engine.GetTrip(created.ID)
	if err != nil {
		t.Fatalf("GetTrip failed: %v", err)
	}
	if len(updated.GlobalWatchRisks) != 1 {
		t.Fatalf("expected 1 risk, got %d", len(updated.GlobalWatchRisks))
	}
}

func TestTravelCorrelationRefusesToInventAnAssessment(t *testing.T) {
	engine := NewEngine(mustStore(t))
	created, err := engine.CreateTrip(&sphere.TripObject{
		Title:       "Lissabon",
		Destination: "Lissabon, Portugal",
	})
	if err != nil {
		t.Fatalf("CreateTrip: %v", err)
	}

	// An empty region used to match every destination through strings.Contains.
	if _, err := engine.CorrelateGlobalWatchIntelligence(created.ID, "  ", "Signal", "WATCH", "HIGH"); err == nil {
		t.Fatal("empty region was accepted and would have matched every trip")
	}
	if _, err := engine.CorrelateGlobalWatchIntelligence(created.ID, "Lissabon", " ", "WATCH", "HIGH"); err == nil {
		t.Fatal("empty signal was accepted")
	}

	impact, err := engine.CorrelateGlobalWatchIntelligence(created.ID, "Lissabon", "Streik im Nahverkehr", "", "")
	if err != nil {
		t.Fatalf("valid correlation failed: %v", err)
	}
	if impact.Confidence != sphere.ConfidenceUnassessed {
		t.Fatalf("missing confidence became %q; nothing assessed it", impact.Confidence)
	}
	if impact.Severity != "" {
		t.Fatalf("missing severity became %q", impact.Severity)
	}
	if impact.AffectedDates != "" {
		t.Fatalf("a trip without dates claims the period %q", impact.AffectedDates)
	}

	unmatched, err := engine.CorrelateGlobalWatchIntelligence(created.ID, "Tokyo", "Signal", "WATCH", "HIGH")
	if err != nil {
		t.Fatalf("unmatched correlation: %v", err)
	}
	if unmatched != nil {
		t.Fatalf("unrelated region produced an impact: %+v", unmatched)
	}
}

func mustStore(t *testing.T) *sphere.ObjectStore {
	t.Helper()
	store, err := sphere.NewObjectStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewObjectStore: %v", err)
	}
	return store
}
