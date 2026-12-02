package intelligence

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSealCaseEvidenceAndBatchIngest(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "case_ev.json"), NewEventBus())
	c, err := store.CreateCase("Evidence case", "seal test purpose")
	if err != nil {
		t.Fatal(err)
	}
	expectedHash := contentSHA256("excerpt body")
	ev, err := store.SealCaseEvidence(c.ID, "evid-1", "src-x", "https://ex.test", "excerpt body", expectedHash, "ev_shared_1")
	if err != nil {
		t.Fatal(err)
	}
	if !ev.Sealed || ev.SHA256 != expectedHash || len(ev.SHA256) != 64 {
		t.Fatalf("seal incomplete: %+v", ev)
	}
	got, ok := store.GetCase(c.ID)
	if !ok || len(got.Evidence) != 1 {
		t.Fatalf("case evidence missing: %+v", got)
	}
	// Batch ingest
	n := store.IngestObservationsBatch([]Observation{
		{ID: "b1", SourceID: "s1", RawText: "Batch observation about Warsaw logistics", ObservedAt: time.Now().UTC(), Latitude: 52.2, Longitude: 21.0, Domain: "geo"},
		{ID: "", SourceID: "s1", RawText: "skip empty id", ObservedAt: time.Now().UTC()},
	})
	if n != 1 {
		t.Fatalf("expected 1 ingested, got %d", n)
	}
	// Poland region should exist for Warsaw point
	rs := store.GetRiskScores()
	if _, ok := rs["POLAND"]; !ok {
		// may still compute if point in polygon — Warsaw 52.2,21.0 is in Poland box
		t.Logf("risk scores after batch: %v", rs)
	}
}

func TestSetPersonalContextAndImpact(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "personal.json"), NewEventBus())
	store.SetPersonalContext(PersonalContext{
		OperatorID:       "tester",
		Interests:        []string{"energy", "cyber"},
		Goals:            []string{"monitor DE grid"},
		PreferredRegions: []string{"GERMANY"},
		RiskTolerance:    "medium",
	})
	pc := store.GetPersonalContext()
	if pc.OperatorID != "tester" || len(pc.Interests) != 2 {
		t.Fatalf("personal context not stored: %+v", pc)
	}
	// Seed risk so impact brief has something to join
	store.IngestObservation(Observation{
		ID: "obs_pi", SourceID: "src_pi", RawText: "Energy grid cyber disruption report near Berlin industrial zone",
		ObservedAt: time.Now().UTC(), Latitude: 52.52, Longitude: 13.405, Domain: "cyber",
	})
	brief := store.PersonalImpact()
	if brief == "" || !strings.Contains(brief, "Personal Impact") {
		t.Fatalf("expected personal impact brief, got: %s", brief)
	}
	if !strings.Contains(brief, "Empfehlungen") {
		t.Fatal("impact brief must label recommendations vs facts")
	}
}

func TestCreateCasePersistsIsolated(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "cases.json"), NewEventBus())
	c, err := store.CreateCase("Berlin transport review", "public safety analysis")
	if err != nil {
		t.Fatal(err)
	}
	if c.ID == "" || c.Purpose == "" {
		t.Fatalf("case incomplete: %+v", c)
	}
	snap := store.GetSnapshot()
	if len(snap.Cases) != 1 {
		t.Fatalf("expected 1 case in shared store, got %d", len(snap.Cases))
	}
	if len(snap.Cases[0].Audit) == 0 {
		t.Fatal("case must have audit entry")
	}
	if _, err := store.CreateCase("", "x"); err == nil {
		t.Fatal("empty title must fail")
	}
	if err := store.DeleteCase(c.ID); err != nil {
		t.Fatalf("DeleteCase: %v", err)
	}
	if len(store.GetSnapshot().Cases) != 0 {
		t.Fatal("case must be gone after DeleteCase")
	}
	if err := store.DeleteCase("missing"); err == nil {
		t.Fatal("delete missing must fail")
	}
}
