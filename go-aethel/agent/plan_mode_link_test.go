package agent

// Tests for the durable plan→run→step link. The link is what lets an operator plan
// approval wake the run that proposed the plan; these tests cover its persistence,
// its idempotency, its conflict rules and the schema upgrade from the pre-link
// document version.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPlanStoreBindRunPersistsLinkAndIsIdempotent(t *testing.T) {
	store, path := newTestPlanStore(t)
	plan := createTestPlan(t, store, "Verknuepfung")

	bound, err := store.BindRun(plan.ID, "run_abc123", "step_02")
	if err != nil {
		t.Fatalf("BindRun failed: %v", err)
	}
	if bound.RunID != "run_abc123" || bound.StepID != "step_02" {
		t.Fatalf("bound plan = %+v", bound)
	}

	// The link survives a restart.
	reloaded := NewPlanStore(path)
	persisted, found, err := reloaded.Get(plan.ID)
	if err != nil || !found {
		t.Fatalf("reloaded get: found=%v err=%v", found, err)
	}
	if persisted.RunID != "run_abc123" || persisted.StepID != "step_02" {
		t.Fatalf("link did not survive reload: %+v", persisted)
	}

	// The same link is a retry, not a change.
	again, err := reloaded.BindRun(plan.ID, "run_abc123", "step_02")
	if err != nil {
		t.Fatalf("idempotent BindRun failed: %v", err)
	}
	if !again.UpdatedAt.Equal(persisted.UpdatedAt) {
		t.Fatalf("idempotent BindRun changed the timestamp: %v then %v", persisted.UpdatedAt, again.UpdatedAt)
	}

	// A second run must not steal the plan.
	if _, err := reloaded.BindRun(plan.ID, "run_other1", "step_01"); !errors.Is(err, ErrPlanRunLinkConflict) {
		t.Fatalf("conflicting BindRun = %v, want ErrPlanRunLinkConflict", err)
	}
}

func TestPlanStoreBindRunAllowsRepairAfterReview(t *testing.T) {
	store, _ := newTestPlanStore(t)
	plan := createTestPlan(t, store, "Reparatur")
	approved, err := store.Approve(plan.ID)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if approved.RunID != "" {
		t.Fatal("an unlinked plan gained a run link before BindRun")
	}
	// The approval was persisted before the run-side link write; binding it
	// afterwards must not undo the decision.
	if _, err := store.BindRun(plan.ID, "run_repair1", "step_01"); err != nil {
		t.Fatalf("BindRun after review failed: %v", err)
	}
	got, found, err := store.Get(plan.ID)
	if err != nil || !found {
		t.Fatalf("get: found=%v err=%v", found, err)
	}
	if got.Status != PlanStatusApproved || got.RunID != "run_repair1" || got.StepID != "step_01" {
		t.Fatalf("repair changed the decision or lost the link: %+v", got)
	}
}

func TestPlanStoreBindRunRejectsMalformedLink(t *testing.T) {
	store, _ := newTestPlanStore(t)
	plan := createTestPlan(t, store, "Ungueltig")
	cases := []struct{ runID, stepID string }{
		{"", "step_01"},
		{"run_abc123", ""},
		{"../escape", "step_01"},
		{"run_abc123", "step/../x"},
	}
	for _, testCase := range cases {
		if _, err := store.BindRun(plan.ID, testCase.runID, testCase.stepID); !errors.Is(err, ErrPlanInvalidRunLink) {
			t.Fatalf("BindRun(%q, %q) = %v, want ErrPlanInvalidRunLink", testCase.runID, testCase.stepID, err)
		}
	}
	if _, err := store.BindRun("plan-unknown", "run_abc123", "step_01"); !errors.Is(err, ErrPlanNotFound) {
		t.Fatalf("BindRun on unknown plan = %v, want ErrPlanNotFound", err)
	}
	if _, err := store.BindRun("../escape", "run_abc123", "step_01"); !errors.Is(err, ErrPlanInvalidID) {
		t.Fatalf("BindRun with malformed plan id = %v, want ErrPlanInvalidID", err)
	}
}

// TestPlanStoreLoadsLegacySchemaAndUpgradesOnWrite is the backward-compatibility
// contract: a document written before the plan→run link existed must load, be
// reviewable, and be rewritten as the current schema without losing the decision.
func TestPlanStoreLoadsLegacySchemaAndUpgradesOnWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent_plans.json")
	created := time.Now().UTC().Add(-time.Minute)
	legacy := planStoreDocument{
		SchemaVersion: planStoreLegacySchemaVersion,
		Plans: []Plan{{
			ID:           "plan-legacy0001",
			Objective:    "Ziel des alten Plans",
			PlanMarkdown: validTestPlanMarkdown("Legacy"),
			Status:       PlanStatusPending,
			CreatedAt:    created,
			UpdatedAt:    created,
		}},
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, planStoreFileMode); err != nil {
		t.Fatal(err)
	}

	store := NewPlanStore(path)
	if err := store.Fault(); err != nil {
		t.Fatalf("legacy document was refused: %v", err)
	}
	plan, found, err := store.Get("plan-legacy0001")
	if err != nil || !found {
		t.Fatalf("legacy plan not found: found=%v err=%v", found, err)
	}
	if plan.Status != PlanStatusPending || plan.RunID != "" || plan.StepID != "" {
		t.Fatalf("legacy plan loaded as %+v", plan)
	}
	if _, err := store.Approve(plan.ID); err != nil {
		t.Fatalf("legacy plan could not be approved: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rewritten planStoreDocument
	if err := json.Unmarshal(raw, &rewritten); err != nil {
		t.Fatal(err)
	}
	if rewritten.SchemaVersion != PlanStoreSchemaVersion {
		t.Fatalf("rewritten schema version = %d, want %d", rewritten.SchemaVersion, PlanStoreSchemaVersion)
	}
}

func TestPlanStoreRejectsIncompleteRunLink(t *testing.T) {
	cases := map[string]Plan{
		"run id only":  {RunID: "run_abc123"},
		"step id only": {StepID: "step_01"},
	}
	for name, broken := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "agent_plans.json")
			broken.ID = "plan-broken0001"
			broken.Objective = "Ziel"
			broken.PlanMarkdown = validTestPlanMarkdown("Halb")
			broken.Status = PlanStatusPending
			broken.CreatedAt = time.Now().UTC()
			broken.UpdatedAt = broken.CreatedAt
			data, err := json.Marshal(planStoreDocument{SchemaVersion: PlanStoreSchemaVersion, Plans: []Plan{broken}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, planStoreFileMode); err != nil {
				t.Fatal(err)
			}
			store := NewPlanStore(path)
			if err := store.Fault(); !errors.Is(err, ErrPlanStoreCorrupt) {
				t.Fatalf("incomplete link fault = %v, want ErrPlanStoreCorrupt", err)
			}
		})
	}
}

// TestPlanAndRunJSONKeepOptionalLinkFieldsOut pins that an ordinary plan and an
// ordinary run stay byte-compatible in shape: the link fields exist only when they
// are set, so old readers that ignore unknown fields and old documents that lack
// them both keep working.
func TestPlanAndRunJSONKeepOptionalLinkFieldsOut(t *testing.T) {
	plan := Plan{ID: "plan-json000001", Status: PlanStatusPending, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	encoded, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"run_id", "step_id"} {
		if json.Valid(encoded) && string(encoded) != "" && jsonKeyPresent(encoded, forbidden) {
			t.Fatalf("unlinked plan JSON carries %q: %s", forbidden, encoded)
		}
	}
	run := AgentRun{ID: "run_abc123", Objective: "Ziel", ProfileID: "developer", Status: RunRunning}
	encodedRun, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"waiting_plan_id", "waiting_plan_step_id"} {
		if jsonKeyPresent(encodedRun, forbidden) {
			t.Fatalf("running run JSON carries %q: %s", forbidden, encodedRun)
		}
	}
}

// jsonKeyPresent reports whether a JSON object contains the exact top-level key.
func jsonKeyPresent(data []byte, key string) bool {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return false
	}
	_, present := object[key]
	return present
}
