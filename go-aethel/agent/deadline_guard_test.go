// STATUS: DIAMANT VGT SUPREME
package agent

// THE DEADLINE IS A RUNAWAY GUARD, NOT A CLOCK ON THE OPERATOR
//
// Rounds 29 and 30 closed the pause paths. The deadline is a different kind of stop: it is
// not a pause at all. When it passes, the next Advance sets the run to RunFailed, and a
// failed run cannot be resumed — Start only accepts a queued or paused run.
//
// The deadline was set once at creation and never moved. So the sequence
//
//	the agent asks for approval
//	the operator is away
//	the operator comes back and approves
//	the run advances and dies on the way in
//
// destroyed every run that waited longer than its timeout for the person it was waiting
// for, and took the whole trace out of reach with it. That is the operator's "the task
// stops half-done", caused by the operator being slower than a clock they never agreed to.
//
// These tests use a one-second timeout and a real pause, so the deadline genuinely passes
// while the run waits.

import (
	"path/filepath"
	"testing"
	"time"

	"go-aethel/security"
	"go-aethel/skills"
)

// shortDeadlineRun creates a started run whose deadline expires almost immediately.
func shortDeadlineRun(t *testing.T, engine *RunEngine, policy *security.PolicyEngine, registry *skills.SkillRegistry) AgentRun {
	t.Helper()
	run, err := engine.Create(CreateRunRequest{
		Objective:      "Warte auf eine Freigabe",
		ProfileID:      "researcher",
		Mode:           "chat_agent",
		MaxAgentTurns:  8,
		TimeoutSeconds: 1,
		Steps:          []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := engine.Start(run.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := engine.Advance(run.ID, policy, registry); err != nil {
		t.Fatalf("the plan step failed: %v", err)
	}
	return run
}

// TestResumingAfterTheDeadlineKeepsTheRunAlive is the resume path.
func TestResumingAfterTheDeadlineKeepsTheRunAlive(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&okWeatherSkill{})
	run := shortDeadlineRun(t, engine, policy, registry)

	if _, err := engine.Pause(run.ID); err != nil {
		t.Fatalf("pausing failed: %v", err)
	}
	time.Sleep(1200 * time.Millisecond)

	resumed, err := engine.Start(run.ID)
	if err != nil {
		t.Fatalf("resuming after the deadline failed: %v", err)
	}
	if !resumed.DeadlineAt.After(time.Now().UTC()) {
		t.Fatalf("resuming left the deadline in the past (%s), so the next advance fails the run",
			resumed.DeadlineAt)
	}
	if resumed.DeadlineExtensions == 0 {
		t.Error("the extension was not recorded, so a repeatedly revived run would be invisible")
	}
	// The next advance is what proves the run survived.
	advanced, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatalf("Advance failed after resume: %v", err)
	}
	if advanced.Status == RunFailed {
		t.Fatalf("the run was failed by the deadline it had already outlived: %s", advanced.FailureReason)
	}
}

// TestApprovingAfterTheDeadlineKeepsTheRunAlive is the path that destroyed real work.
//
// The run is parked waiting for an approval, the deadline passes while it waits, and the
// operator then approves. Their approval has to mean something.
func TestApprovingAfterTheDeadlineKeepsTheRunAlive(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(browserApprovalDouble())
	run := shortDeadlineRun(t, engine, policy, registry)

	if _, err := engine.AppendAgentToolSteps(run.ID, []AgentToolCall{{
		ID:        "call_approval",
		Name:      "web_browser",
		Arguments: []byte(`{"url":"https://example.invalid/"}`),
	}}); err != nil {
		t.Fatalf("queueing the step failed: %v", err)
	}
	parked, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if parked.Status != RunWaitingApproval {
		t.Skipf("this profile does not park web_browser for approval (status %s)", parked.Status)
	}

	time.Sleep(1200 * time.Millisecond)

	waiting, ok := engine.PendingApproval(run.ID)
	if !ok {
		t.Fatal("the pending approval disappeared")
	}
	approvals := security.NewApprovalManager(filepath.Join(t.TempDir(), "approvals.json"))
	_, token, err := approvals.Issue(waiting.ToolName, string(waiting.ToolArgs), security.CapBrowserOpen, run.ID)
	if err != nil {
		t.Fatalf("issuing the approval failed: %v", err)
	}
	approved, err := engine.Approve(run.ID, token, approvals, policy)
	if err != nil {
		t.Fatalf("approving after the deadline failed: %v", err)
	}
	if !approved.DeadlineAt.After(time.Now().UTC()) {
		t.Fatalf("approving left the deadline in the past (%s), so the operator's own action "+
			"would kill the run it just unblocked", approved.DeadlineAt)
	}
	after, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatalf("Advance after approval failed: %v", err)
	}
	if after.Status == RunFailed {
		t.Fatalf("the approved run was killed by the deadline it outlived: %s", after.FailureReason)
	}
}

// TestTheRunCannotRenewItsOwnDeadline keeps the guard itself.
//
// Extending on operator action would turn the deadline into decoration if the run could
// also renew it by working. The deadline is a runaway guard: only an operator decision
// moves it, and the run's own activity must leave it exactly where it is.
//
// An earlier version of this test waited for a short deadline to pass, which cannot work:
// starting the run is itself an operator action, so it extends the deadline to a full
// window. That is the intended behaviour, and the test was wrong about it.
func TestTheRunCannotRenewItsOwnDeadline(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&okWeatherSkill{})
	run := shortDeadlineRun(t, engine, policy, registry)

	before, ok := engine.Get(run.ID)
	if !ok {
		t.Fatal("the run disappeared")
	}
	if before.DeadlineAt.IsZero() {
		t.Fatal("the run has no deadline, so the runaway guard is not armed")
	}

	// Everything the run does on its own.
	if _, err := engine.AppendAgentToolSteps(run.ID, []AgentToolCall{{
		ID: "call_work", Name: "weather_lookup", Arguments: []byte(`{"city":"Koeln"}`),
	}}); err != nil {
		t.Logf("the step was refused: %v", err)
	}
	if _, err := engine.Advance(run.ID, policy, registry); err != nil {
		t.Logf("advance reported: %v", err)
	}
	if _, err := engine.RecordInference(run.ID, 10, 10, 0, 0.01); err != nil {
		t.Logf("recording the inference reported: %v", err)
	}

	after, ok := engine.Get(run.ID)
	if !ok {
		t.Fatal("the run disappeared")
	}
	if !after.DeadlineAt.Equal(before.DeadlineAt) {
		t.Fatalf("the run moved its own deadline from %s to %s, so a runaway would never be "+
			"stopped", before.DeadlineAt, after.DeadlineAt)
	}
	if after.DeadlineExtensions != before.DeadlineExtensions {
		t.Fatalf("the run renewed its own deadline %d time(s) without an operator acting",
			after.DeadlineExtensions-before.DeadlineExtensions)
	}
}

// TestTheDeadlineIsArmedAtCreation pins the value the guard starts from.
func TestTheDeadlineIsArmedAtCreation(t *testing.T) {
	engine, _, _ := newHardeningEngine(t)
	run, err := engine.Create(CreateRunRequest{
		Objective:      "Prüfe die Frist",
		ProfileID:      "researcher",
		Mode:           "chat_agent",
		TimeoutSeconds: 1,
		Steps:          []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if run.DeadlineAt.IsZero() {
		t.Fatal("a run was created without a deadline")
	}
	if !run.DeadlineAt.Before(time.Now().UTC().Add(30 * time.Second)) {
		t.Fatalf("the requested one-second timeout produced a deadline at %s", run.DeadlineAt)
	}
}
