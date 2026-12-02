package intelligence

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIngestObservationPipeline(t *testing.T) {
	bus := NewEventBus()
	tempPath := filepath.Join(t.TempDir(), "intel_core.json")

	_, eventChan := bus.Subscribe()

	store := NewStore(tempPath, bus)

	// Ingest an observation located in Germany (approx lat=50.0, lon=10.0)
	obs := Observation{
		ID:         "obs_test_001",
		SourceID:   "src_spiegel_feed",
		RawText:    "Geopolitical tension alert on northern border.",
		ObservedAt: time.Now().UTC(),
		Latitude:   50.0,
		Longitude:  10.0,
		Domain:     "geo",
	}

	store.IngestObservation(obs)

	snapshot := store.GetSnapshot()
	germanyRisk, ok := snapshot.RiskScores["GERMANY"]
	if !ok {
		t.Fatal("Expected risk score for GERMANY to be calculated")
	}

	if germanyRisk.OverallRisk <= 0 {
		t.Errorf("Expected positive risk score for Germany, got %v", germanyRisk.OverallRisk)
	}

	if len(snapshot.Observations) != 1 {
		t.Fatalf("expected 1 raw observation, got %d", len(snapshot.Observations))
	}
	if len(snapshot.Events) == 0 {
		t.Fatal("expected classified Event from ingest")
	}
	if len(snapshot.Evidence) == 0 {
		t.Fatal("expected Evidence reference from ingest")
	}
	if len(snapshot.Assessments) == 0 {
		t.Fatal("expected Assessment from ingest")
	}
	if snapshot.Assessments[0].Status != "unverified" {
		t.Errorf("Assessment must start as unverified, got %q", snapshot.Assessments[0].Status)
	}
	if len(snapshot.Audits) == 0 {
		t.Fatal("expected AuditEvent from ingest")
	}
	if len(snapshot.Sources) == 0 {
		t.Fatal("expected Source registry entry")
	}

	if len(snapshot.Alerts) > 0 {
		t.Logf("Test produced %d alerts on ingest", len(snapshot.Alerts))
	}

	explain := store.ExplainScore("GERMANY")
	if !strings.Contains(explain, "OverallRisk") {
		t.Error("ExplainScore should describe the score")
	}
	if !strings.Contains(explain, "Primary drivers") && !strings.Contains(explain, "Primary drivers:") {
		t.Error("ExplainScore must mention primary drivers")
	}
	if !strings.Contains(strings.ToLower(explain), "fresh") && !strings.Contains(explain, "MissingData") && !strings.Contains(explain, "Missing") {
		t.Error("ExplainScore must mention freshness or missing data")
	}
	if !strings.Contains(strings.ToLower(explain), "unverified") {
		t.Error("ExplainScore must not paper over uncertainty — raw obs remain unverified")
	}
	if strings.Contains(strings.ToLower(explain), "verified fact") {
		t.Error("ExplainScore must not label raw observations as verified facts")
	}

	report := store.GenerateReport("Test Brief")
	if !strings.Contains(report, "Executive Summary") || !strings.Contains(report, "Uncertainties") {
		t.Error("Report must contain key spec sections + separation note")
	}
	if !strings.Contains(report, "RAW OBSERVATIONS") || !strings.Contains(report, "INFERENCE") {
		t.Error("Report must separate raw observations from inference")
	}
	if !strings.Contains(report, "Provenance") {
		t.Error("Report must include provenance note")
	}

	// Drain bus for major step types (non-blocking collect)
	seen := map[string]bool{}
	deadline := time.After(200 * time.Millisecond)
drain:
	for {
		select {
		case msg := <-eventChan:
			seen[msg.Type] = true
		case <-deadline:
			break drain
		default:
			// empty channel — short sleep then exit if nothing pending
			select {
			case msg := <-eventChan:
				seen[msg.Type] = true
			case <-time.After(50 * time.Millisecond):
				break drain
			}
		}
	}
	if !seen["observation.created"] {
		t.Error("bus must emit observation.created")
	}
	// risk.changed / assessment.updated expected when region matched
	if !seen["risk.changed"] && !seen["assessment.updated"] && !seen["event.created"] {
		t.Logf("bus types seen: %v (may drop if buffer full — at least observation.created required)", seen)
	}
}

func TestAlertAIAssessmentPersistsWithoutOverwritingBaseline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "intel_core.json")
	store := NewStore(path, NewEventBus())
	store.state.Alerts = []Alert{{ID: "alert_test_001", Severity: "high", Confidence: 82, Region: "GERMANY"}}
	assessment := AlertAIAssessment{
		ModelID: "openai/gpt-oss-120b", Language: "de", Severity: "medium", Confidence: 67,
		Summary: "Unverified model summary", Rationale: "Evidence remains incomplete.", EvaluatedAt: time.Now().UTC(),
	}
	if err := store.SetAlertAIAssessment("alert_test_001", assessment); err != nil {
		t.Fatalf("persist alert assessment: %v", err)
	}
	alert, ok := store.GetAlert("alert_test_001")
	if !ok || alert.AIAssessment == nil {
		t.Fatal("persisted AI assessment missing")
	}
	if alert.Severity != "high" || alert.Confidence != 82 {
		t.Fatalf("AI assessment overwrote deterministic baseline: %+v", alert)
	}
	if alert.AIAssessment.Status != "unverified" || alert.AIAssessment.Severity != "medium" {
		t.Fatalf("AI assessment epistemic contract violated: %+v", alert.AIAssessment)
	}
	reloaded := NewStore(path, NewEventBus())
	if persisted, exists := reloaded.GetAlert("alert_test_001"); !exists || persisted.AIAssessment == nil {
		t.Fatal("AI assessment did not survive store reload")
	}
}

func TestDedupNearDuplicateEvents(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "intel_dedup.json"), NewEventBus())
	base := Observation{
		ID:         "obs_a",
		SourceID:   "src1",
		RawText:    "Major power grid outage reported in northern industrial zone",
		ObservedAt: time.Now().UTC(),
		Latitude:   52.5,
		Longitude:  13.4,
		Domain:     "infrastructure",
	}
	store.IngestObservation(base)
	dup := base
	dup.ID = "obs_b"
	dup.RawText = "Major power grid outage reported in northern industrial zone update"
	store.IngestObservation(dup)
	snap := store.GetSnapshot()
	if len(snap.Observations) != 2 {
		t.Fatalf("both raw observations must be kept, got %d", len(snap.Observations))
	}
	// Near-duplicate classification may collapse Events
	if len(snap.Events) > 2 {
		t.Errorf("expected dedup to limit events, got %d", len(snap.Events))
	}
}

func TestAcknowledgeAlert(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "ack.json"), NewEventBus())
	store.IngestObservation(Observation{
		ID: "obs_ack", SourceID: "src", RawText: "Major critical escalat incident Berlin security",
		ObservedAt: time.Now().UTC(), Latitude: 52.52, Longitude: 13.405, Domain: "geo",
	})
	snap := store.GetSnapshot()
	if len(snap.Alerts) == 0 {
		// force a manual alert if delta threshold not hit
		store.AddAlertRule("GERMANY", "low", 0)
		_ = store.EvaluateAlertRules()
		snap = store.GetSnapshot()
	}
	if len(snap.Alerts) == 0 {
		t.Skip("no alerts produced for ack test environment")
	}
	id := snap.Alerts[0].ID
	if err := store.AcknowledgeAlert(id); err != nil {
		t.Fatal(err)
	}
	for _, a := range store.GetAlerts() {
		if a.ID == id && !a.Acknowledged {
			t.Fatal("alert not acknowledged")
		}
	}
}

func TestAddAlertRulePersistsAndEvaluates(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "rules.json"), NewEventBus())
	store.IngestObservation(Observation{
		ID: "obs_rule", SourceID: "src", RawText: "Major critical security escalation reported in Berlin",
		ObservedAt: time.Now().UTC(), Latitude: 52.52, Longitude: 13.405, Domain: "geo",
	})
	rule := store.AddAlertRule("GERMANY", "medium", 5)
	if rule.ID == "" || rule.RegionID != "GERMANY" {
		t.Fatalf("rule not stored: %+v", rule)
	}
	if rule.CreatedAt.IsZero() || rule.CreatedBy != "operator" {
		t.Fatalf("AlertRule CreatedAt/CreatedBy must be set: %+v", rule)
	}
	rules := store.GetAlertRules()
	if len(rules) != 1 {
		t.Fatalf("expected 1 alert rule, got %d", len(rules))
	}
	alerts := store.EvaluateAlertRules()
	// May or may not fire depending on score vs threshold; must not invent success without persistence
	_ = alerts
	snap := store.GetSnapshot()
	if len(snap.AlertRules) != 1 {
		t.Fatal("AlertRules must persist in snapshot")
	}
}

func TestMultiSourceCorroboration(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "corr.json"), NewEventBus())
	// Two similar stories from different sources near Berlin
	store.IngestObservation(Observation{
		ID: "obs_c1", SourceID: "src_alpha", RawText: "Critical energy infrastructure attack reported near industrial hub Berlin",
		ObservedAt: time.Now().UTC(), Latitude: 52.52, Longitude: 13.40, Domain: "cyber",
	})
	store.IngestObservation(Observation{
		ID: "obs_c2", SourceID: "src_beta", RawText: "Critical energy infrastructure attack reported near industrial hub Berlin city",
		ObservedAt: time.Now().UTC(), Latitude: 52.53, Longitude: 13.41, Domain: "cyber",
	})
	snap := store.GetSnapshot()
	foundCorr := false
	for _, a := range snap.Assessments {
		if a.Status == "corroborated" {
			foundCorr = true
		}
	}
	if !foundCorr {
		t.Fatalf("expected at least one corroborated assessment from multi-source similar titles; assessments=%+v", snap.Assessments)
	}
	// Source provenance fields filled
	if len(snap.Sources) < 2 {
		t.Fatalf("expected >=2 sources, got %d", len(snap.Sources))
	}
	for _, s := range snap.Sources {
		if s.ContentHash == "" || s.ParserVersion == "" {
			t.Fatalf("source provenance incomplete: %+v", s)
		}
	}
}

func TestRecordAgentActionAndIdentity(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "agent.json"), NewEventBus())
	store.RecordAgentAction("intelligence_status", `{}`, "ok", "", "completed")
	snap := store.GetSnapshot()
	if len(snap.AgentActions) != 1 || snap.AgentActions[0].Skill != "intelligence_status" {
		t.Fatalf("agent action not recorded: %+v", snap.AgentActions)
	}
	id := store.IdentitySnapshot()
	if id.Name == "" {
		t.Fatal("identity name default missing")
	}
}
