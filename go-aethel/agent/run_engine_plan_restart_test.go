package agent

// Restart and crash-recovery tests for the waiting-plan flow. The plan review can
// outlive the process: the operator approves in the UI, the application stops before
// the run resumes, or the two stores are written out of order. RestorePlanLinks is
// the reconciliation that makes those situations recoverable instead of dead ends.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-aethel/security"
)

func TestRestartWithApprovedPlanPausesRunForExplicitResume(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)
	if _, err := harness.store.Approve(plan.ID); err != nil {
		t.Fatalf("approve: %v", err)
	}

	reloaded := NewRunEngine(harness.runPath)
	if err := reloaded.RestorePlanLinks(harness.store); err != nil {
		t.Fatalf("RestorePlanLinks failed: %v", err)
	}
	recovered, ok := reloaded.Get(parked.ID)
	if !ok || recovered.Status != RunPaused {
		t.Fatalf("approved-at-restart run = %+v, want paused", recovered)
	}
	if step := planStepByID(recovered, plan.StepID); step == nil || step.Status != StepVerified {
		t.Fatalf("plan step was not verified during recovery: %+v", step)
	}
	if recovered.WaitingPlanID != "" || traceCount(recovered, "plan_approved_after_restart") != 1 {
		t.Fatalf("recovery did not clear the wait or trace it: %+v", recovered.Trace)
	}

	// The operator resumes through the existing resume path and the run continues.
	if _, err := reloaded.Start(recovered.ID); err != nil {
		t.Fatalf("resume recovered run: %v", err)
	}
	current, err := reloaded.Advance(recovered.ID, harness.policy, harness.registry)
	if err != nil || current.Steps[2].Status != StepVerified {
		t.Fatalf("run did not continue after recovery resume: %+v err=%v", current, err)
	}
	current, err = reloaded.Advance(recovered.ID, harness.policy, harness.registry)
	if err != nil || current.Status != RunCompleted {
		t.Fatalf("recovered run did not complete: %s err=%v", current.Status, err)
	}

	// A second reconciliation pass must be harmless.
	if err := reloaded.RestorePlanLinks(harness.store); err != nil {
		t.Fatalf("idempotent RestorePlanLinks failed: %v", err)
	}
}

func TestRestartWithRejectedPlanFailsRunWithReason(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)
	reason := "Der Plan verletzt die Vorgaben."
	if _, err := harness.store.Reject(plan.ID, reason); err != nil {
		t.Fatalf("reject: %v", err)
	}
	reloaded := NewRunEngine(harness.runPath)
	if err := reloaded.RestorePlanLinks(harness.store); err != nil {
		t.Fatalf("RestorePlanLinks failed: %v", err)
	}
	recovered, _ := reloaded.Get(parked.ID)
	if recovered.Status != RunFailed || !strings.Contains(recovered.FailureReason, reason) {
		t.Fatalf("rejected-at-restart run = %s (%q)", recovered.Status, recovered.FailureReason)
	}
	if recovered.WaitingPlanID != "" {
		t.Fatal("a failed recovered run still claims to wait for a plan")
	}
	if step := planStepByID(recovered, plan.StepID); step == nil || step.Status != StepFailed {
		t.Fatalf("rejected plan step = %+v", step)
	}
}

func TestRestartRepairsMissingPlanSideLink(t *testing.T) {
	harness := newPlanWaitHarness(t)
	// Simulate a process that parked the run but could not write the plan-side link
	// (store not wired, crash, disk fault): the run side is the authority.
	harness.engine.SetPlanStore(nil)
	parked, plan := harness.parkRun(t)
	if plan.RunID != "" || plan.StepID != "" {
		t.Fatalf("test setup wrote a plan link: %+v", plan)
	}

	reloaded := NewRunEngine(harness.runPath)
	reloaded.SetPlanStore(harness.store)
	if err := reloaded.RestorePlanLinks(harness.store); err != nil {
		t.Fatalf("RestorePlanLinks failed: %v", err)
	}
	repaired, found, err := harness.store.Get(plan.ID)
	if err != nil || !found {
		t.Fatalf("get repaired plan: found=%v err=%v", found, err)
	}
	if repaired.RunID != parked.ID || repaired.StepID != parked.WaitingPlanStepID {
		t.Fatalf("plan link was not repaired from the run side: %+v", repaired)
	}
	if current, _ := reloaded.Get(parked.ID); current.Status != RunWaitingPlan {
		t.Fatalf("repair must not change the run state: %s", current.Status)
	}
	if _, err := harness.store.Approve(plan.ID); err != nil {
		t.Fatalf("approve repaired plan: %v", err)
	}
	if _, err := reloaded.ResumePlan(parked.ID, plan.ID); err != nil {
		t.Fatalf("resume repaired run: %v", err)
	}
}

func TestRestartFailsRunWhosePlanDisappeared(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, _ := harness.parkRun(t)
	emptyStore := NewPlanStore(filepath.Join(t.TempDir(), "empty_plans.json"))
	if err := emptyStore.Fault(); err != nil {
		t.Fatalf("empty store fault: %v", err)
	}
	reloaded := NewRunEngine(harness.runPath)
	if err := reloaded.RestorePlanLinks(emptyStore); err != nil {
		t.Fatalf("RestorePlanLinks failed: %v", err)
	}
	recovered, _ := reloaded.Get(parked.ID)
	if recovered.Status != RunFailed {
		t.Fatalf("run whose plan disappeared = %s, want failed", recovered.Status)
	}
	if !strings.Contains(recovered.FailureReason, "no longer exists") {
		t.Fatalf("missing-plan failure reason = %q", recovered.FailureReason)
	}
	if traceCount(recovered, "plan_missing_after_restart") != 1 {
		t.Fatalf("missing-plan trace = %+v", recovered.Trace)
	}
}

func TestRestartLeavesPendingPlanWaitingAndIsIdempotent(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)
	reloaded := NewRunEngine(harness.runPath)
	for pass := 0; pass < 2; pass++ {
		if err := reloaded.RestorePlanLinks(harness.store); err != nil {
			t.Fatalf("RestorePlanLinks pass %d failed: %v", pass, err)
		}
		current, _ := reloaded.Get(parked.ID)
		if current.Status != RunWaitingPlan || current.WaitingPlanID != plan.ID {
			t.Fatalf("pending plan reconciliation pass %d changed the wait: %+v", pass, current)
		}
	}
	if err := reloaded.RestorePlanLinks(nil); err != nil {
		t.Fatalf("RestorePlanLinks(nil) = %v, want nil", err)
	}
}

// TestLegacyRunDocumentLoadsAndDoesNotPretendToWait verifies that a run journal
// written before the waiting-plan flow existed still loads, and that an ordinary
// (legacy) run never acquires the new wait fields.
func TestLegacyRunDocumentLoadsAndDoesNotPretendToWait(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.sealed")
	created := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	legacy := []map[string]interface{}{{
		"id":         "run_legacy0001",
		"objective":  "Ein Lauf aus der Zeit vor dem Plan-Review",
		"profile_id": "developer",
		"status":     "paused",
		"created_at": created,
		"updated_at": created,
		"steps":      []interface{}{},
		"trace":      []interface{}{},
	}}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := security.WriteSealedFile(path, data); err != nil {
		t.Fatalf("write legacy run journal: %v", err)
	}
	engine := NewRunEngine(path)
	recovered, ok := engine.Get("run_legacy0001")
	if !ok {
		t.Fatal("legacy run was not loaded")
	}
	if recovered.Status != RunPaused {
		t.Fatalf("legacy run status = %s, want paused", recovered.Status)
	}
	if recovered.WaitingPlanID != "" || recovered.WaitingPlanStepID != "" {
		t.Fatalf("legacy run acquired waiting-plan fields: %+v", recovered)
	}
}
