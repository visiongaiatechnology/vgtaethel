package agent

// Waiting-plan flow in the run engine.
//
// These tests are the contract for the gap that existed before: a plan_propose step
// stored a plan, but the run continued as if the plan review did not exist. Here a
// run must park in RunWaitingPlan, the plan step must stay unverified, no subsequent
// step may run, and only the operator's decision (ResumePlan / RejectPlan) may end
// the wait — exactly once, across restarts and concurrent approvals.

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go-aethel/security"
	"go-aethel/skills"
)

type planWaitHarness struct {
	engine   *RunEngine
	store    *PlanStore
	policy   *security.PolicyEngine
	registry *skills.SkillRegistry
	runPath  string
}

func newPlanWaitHarness(t *testing.T) *planWaitHarness {
	t.Helper()
	root := t.TempDir()
	store := NewPlanStore(filepath.Join(root, "agent_plans.json"))
	if err := store.Fault(); err != nil {
		t.Fatalf("fresh plan store fault: %v", err)
	}
	engine := NewRunEngine(filepath.Join(root, "runs.json"))
	policy := security.NewPolicyEngine(
		security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(root, "leases.json")),
		security.NewAuditLogger(filepath.Join(root, "audit.json")),
	)
	// Plan review is the decision under test; the tool policy gate is a separate,
	// already-tested approval. Full access lets the proposition itself execute.
	policy.SetMode(security.PermissionModeFullAccess)
	registry := skills.NewSkillRegistry()
	registry.Register(&PlanProposeSkill{Store: store})
	engine.SetPlanStore(store)
	return &planWaitHarness{engine: engine, store: store, policy: policy, registry: registry, runPath: filepath.Join(root, "runs.json")}
}

func planWaitArgs(t *testing.T) json.RawMessage {
	t.Helper()
	args, err := json.Marshal(PlanProposeArgs{
		Objective:    "Plan gesteuert und nach Freigabe umsetzen",
		PlanMarkdown: validTestPlanMarkdown("WaitingPlan"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return args
}

// newWaitingRun creates a run whose middle step proposes a plan and whose last step
// must only run after the operator approved it.
func (h *planWaitHarness) newWaitingRun(t *testing.T) AgentRun {
	t.Helper()
	run, err := h.engine.Create(CreateRunRequest{
		Objective: "Plan gesteuert und nach Freigabe umsetzen",
		ProfileID: "developer",
		Steps: []RunStep{
			{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"},
			{Kind: RunStepTool, Title: "Plan vorschlagen", ToolName: planProposeToolName, ToolArgs: planWaitArgs(t)},
			{Kind: RunStepReport, Title: "Ergebnis berichten"},
		},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := h.engine.Start(run.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	return run
}

// parkRun advances the run until the plan_propose step has parked it.
func (h *planWaitHarness) parkRun(t *testing.T) (AgentRun, Plan) {
	t.Helper()
	run := h.newWaitingRun(t)
	first, err := h.engine.Advance(run.ID, h.policy, h.registry)
	if err != nil || first.Status != RunRunning {
		t.Fatalf("plan-step advance failed: status=%s err=%v", first.Status, err)
	}
	parked, err := h.engine.Advance(run.ID, h.policy, h.registry)
	if err != nil {
		t.Fatalf("proposal advance failed: %v", err)
	}
	if parked.Status != RunWaitingPlan {
		t.Fatalf("plan proposal did not park the run: %s", parked.Status)
	}
	plans, err := h.store.List(10)
	if err != nil || len(plans) != 1 {
		t.Fatalf("expected one stored plan: %v (err=%v)", plans, err)
	}
	return parked, plans[0]
}

func planStepByID(run AgentRun, id string) *RunStep {
	for index := range run.Steps {
		if run.Steps[index].ID == id {
			return &run.Steps[index]
		}
	}
	return nil
}

func traceCount(run AgentRun, event string) int {
	count := 0
	for _, trace := range run.Trace {
		if trace.Event == event {
			count++
		}
	}
	return count
}

func TestPlanProposalParksRunWithoutAdvancingOrVerifying(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)

	if parked.WaitingPlanID != plan.ID || parked.WaitingPlanStepID == "" {
		t.Fatalf("parked run carries no plan link: id=%q step=%q plan=%q", parked.WaitingPlanID, parked.WaitingPlanStepID, plan.ID)
	}
	proposalStep := planStepByID(parked, parked.WaitingPlanStepID)
	if proposalStep == nil || proposalStep.Status != StepWaitingPlan {
		t.Fatalf("plan step is not waiting: %+v", proposalStep)
	}
	if proposalStep.CheckpointHash != "" {
		t.Fatal("a waiting plan step must not be marked verified with a checkpoint")
	}
	if !json.Valid([]byte(proposalStep.Result)) || traceCount(parked, "waiting_plan") != 1 {
		t.Fatalf("plan observation or trace missing: result=%q trace=%+v", proposalStep.Result, parked.Trace)
	}
	// The subsequent step exists and was not executed.
	if parked.Steps[2].Status != StepPending {
		t.Fatalf("a step after the plan ran before review: %s", parked.Steps[2].Status)
	}
	if parked.ToolCalls != 1 {
		t.Fatalf("tool call accounting = %d, want 1", parked.ToolCalls)
	}
	if plan.Status != PlanStatusPending || plan.RunID != parked.ID || plan.StepID != proposalStep.ID {
		t.Fatalf("plan store link = %+v, want run %s step %s", plan, parked.ID, proposalStep.ID)
	}

	// Nothing may advance the run past the wait, and generic resume must not bypass
	// the review decision either.
	if _, err := harness.engine.Advance(parked.ID, harness.policy, harness.registry); err == nil {
		t.Fatal("a waiting-plan run advanced past the plan review")
	}
	if _, err := harness.engine.Start(parked.ID); err == nil {
		t.Fatal("a waiting-plan run was resumed without a plan approval")
	}
	if _, err := harness.engine.Pause(parked.ID); err == nil {
		t.Fatal("a waiting-plan run was paused; the plan review is the decision")
	}

	// The wait and its link survive a restart.
	reloaded := NewRunEngine(harness.runPath)
	persisted, ok := reloaded.Get(parked.ID)
	if !ok || persisted.Status != RunWaitingPlan || persisted.WaitingPlanID != plan.ID {
		t.Fatalf("waiting-plan state did not survive restart: %+v", persisted)
	}
}

func TestPlanApprovalResumesRunAndContinuesToNextStep(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)

	if _, err := harness.store.Approve(plan.ID); err != nil {
		t.Fatalf("approve plan: %v", err)
	}
	resumed, err := harness.engine.ResumePlan(parked.ID, plan.ID)
	if err != nil {
		t.Fatalf("ResumePlan failed: %v", err)
	}
	if resumed.Status != RunRunning || resumed.WaitingPlanID != "" || resumed.WaitingPlanStepID != "" {
		t.Fatalf("resume left the run in %+v", resumed)
	}
	step := planStepByID(resumed, plan.StepID)
	if step == nil || step.Status != StepVerified || len(step.CheckpointHash) != 64 {
		t.Fatalf("parked step was not verified exactly once: %+v", step)
	}
	if traceCount(resumed, "plan_resumed") != 1 {
		t.Fatalf("resume trace missing or duplicated: %+v", resumed.Trace)
	}
	if resumed.ToolCalls != 1 {
		t.Fatalf("resume must not count a second tool call: %d", resumed.ToolCalls)
	}

	// The next step is now reachable and the run can finish.
	advanced, err := harness.engine.Advance(parked.ID, harness.policy, harness.registry)
	if err != nil || advanced.Steps[2].Status != StepVerified || advanced.Status != RunRunning {
		t.Fatalf("next step did not run after resume: %+v err=%v", advanced, err)
	}
	final, err := harness.engine.Advance(parked.ID, harness.policy, harness.registry)
	if err != nil || final.Status != RunCompleted {
		t.Fatalf("run did not complete after resume: %s err=%v", final.Status, err)
	}

	// A duplicate resume is a clear error, never a second verification.
	if _, err := harness.engine.ResumePlan(parked.ID, plan.ID); !errors.Is(err, ErrRunNotWaitingPlan) {
		t.Fatalf("duplicate resume = %v, want ErrRunNotWaitingPlan", err)
	}
}

func TestPlanRejectionFailsRunWithoutFurtherTools(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)

	reason := "Bitte die Schritte kleiner schneiden."
	if _, err := harness.store.Reject(plan.ID, reason); err != nil {
		t.Fatalf("reject plan: %v", err)
	}
	failed, err := harness.engine.RejectPlan(parked.ID, plan.ID, reason)
	if err != nil {
		t.Fatalf("RejectPlan failed: %v", err)
	}
	if failed.Status != RunFailed || failed.CompletedAt == nil {
		t.Fatalf("rejected plan did not fail the run: %+v", failed)
	}
	if !containsText(failed.FailureReason, reason) {
		t.Fatalf("failure reason does not carry the operator's reason: %q", failed.FailureReason)
	}
	if step := planStepByID(failed, plan.StepID); step == nil || step.Status != StepFailed {
		t.Fatalf("parked step was not closed as failed: %+v", step)
	}
	if _, err := harness.engine.Advance(parked.ID, harness.policy, harness.registry); err == nil {
		t.Fatal("a rejected-plan run advanced")
	}
	reloaded := NewRunEngine(harness.runPath)
	persisted, _ := reloaded.Get(parked.ID)
	if persisted.Status != RunFailed || persisted.WaitingPlanID != "" {
		t.Fatalf("rejection did not survive restart: %+v", persisted)
	}
}

func TestResumePlanRejectsWrongPlanRunAndIds(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)
	other := createTestPlan(t, harness.store, "Anderer Plan")

	if _, err := harness.engine.ResumePlan(parked.ID, other.ID); !errors.Is(err, ErrRunPlanMismatch) {
		t.Fatalf("resume with wrong plan = %v, want ErrRunPlanMismatch", err)
	}
	if _, err := harness.engine.RejectPlan(parked.ID, other.ID, "falsch"); !errors.Is(err, ErrRunPlanMismatch) {
		t.Fatalf("reject with wrong plan = %v, want ErrRunPlanMismatch", err)
	}
	if _, err := harness.engine.ResumePlan("run_doesnotexist", plan.ID); err == nil {
		t.Fatal("resume of a missing run succeeded")
	}
	if _, err := harness.engine.ResumePlan("../escape", plan.ID); !errors.Is(err, ErrRunInvalidID) {
		t.Fatalf("resume with malformed run id = %v, want ErrRunInvalidID", err)
	}
	if _, err := harness.engine.ResumePlan(parked.ID, "../escape"); !errors.Is(err, ErrPlanInvalidID) {
		t.Fatalf("resume with malformed plan id = %v, want ErrPlanInvalidID", err)
	}
	// The failed attempts must not have touched the wait.
	current, ok := harness.engine.Get(parked.ID)
	if !ok || current.Status != RunWaitingPlan || current.WaitingPlanID != plan.ID {
		t.Fatalf("failed resume attempts changed the wait: %+v", current)
	}
	if step := planStepByID(current, plan.StepID); step == nil || step.Status != StepWaitingPlan {
		t.Fatalf("failed resume attempts verified the parked step: %+v", step)
	}
}

func TestResumePlanIsExactlyOnceUnderConcurrency(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)
	if _, err := harness.store.Approve(plan.ID); err != nil {
		t.Fatalf("approve plan: %v", err)
	}

	const callers = 8
	var waitGroup sync.WaitGroup
	results := make(chan error, callers)
	for index := 0; index < callers; index++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			_, err := harness.engine.ResumePlan(parked.ID, plan.ID)
			results <- err
		}()
	}
	waitGroup.Wait()
	close(results)
	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
			continue
		}
		if !errors.Is(err, ErrRunNotWaitingPlan) {
			t.Fatalf("concurrent resume returned an unexpected error: %v", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("%d concurrent resumes succeeded, want exactly 1", succeeded)
	}
	final, _ := harness.engine.Get(parked.ID)
	if final.Status != RunRunning || traceCount(final, "plan_resumed") != 1 {
		t.Fatalf("concurrent resume left %d resume traces and status %s", traceCount(final, "plan_resumed"), final.Status)
	}
	reloaded := NewRunEngine(harness.runPath)
	persisted, _ := reloaded.Get(parked.ID)
	// A run persisted as running is recovered as paused after a restart (the engine
	// cannot prove the in-flight work is still alive); the verified step is durable.
	if persisted.Status != RunPaused || len(persisted.Steps) < 2 || persisted.Steps[1].Status != StepVerified {
		t.Fatalf("concurrent resume did not persist exactly one verified step: %+v", persisted.Steps)
	}
}

// autoDecidedPlanSkill approves or rejects the plan inside the tool call, which
// simulates an operator decision that lands in the window between the proposal and
// the durable parked state. The engine must reconcile that decision instead of
// parking a run whose plan is already reviewed.
type autoDecidedPlanSkill struct {
	store  *PlanStore
	reject string
}

func (skill *autoDecidedPlanSkill) Name() string { return planProposeToolName }
func (*autoDecidedPlanSkill) Description() string {
	return "wraps plan_propose and decides the plan immediately"
}
func (*autoDecidedPlanSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (*autoDecidedPlanSkill) Parameters() map[string]interface{} {
	return (&PlanProposeSkill{}).Parameters()
}
func (skill *autoDecidedPlanSkill) Execute(args json.RawMessage) (string, error) {
	result, err := (&PlanProposeSkill{Store: skill.store}).Execute(args)
	if err != nil {
		return "", err
	}
	var observation struct {
		PlanID string `json:"plan_id"`
	}
	if err := json.Unmarshal([]byte(result), &observation); err != nil {
		return "", err
	}
	if skill.reject != "" {
		if _, err := skill.store.Reject(observation.PlanID, skill.reject); err != nil {
			return "", err
		}
		return result, nil
	}
	if _, err := skill.store.Approve(observation.PlanID); err != nil {
		return "", err
	}
	return result, nil
}

func TestPlanDecisionArrivingBeforeParkedStateIsReconciled(t *testing.T) {
	harness := newPlanWaitHarness(t)
	harness.registry.Register(&autoDecidedPlanSkill{store: harness.store})
	run := harness.newWaitingRun(t)
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatal(err)
	}
	parked, err := harness.engine.Advance(run.ID, harness.policy, harness.registry)
	if err != nil {
		t.Fatalf("advance failed: %v", err)
	}
	// The plan was already approved when the run parked: the engine resumes it.
	if parked.Status != RunRunning {
		t.Fatalf("approved-before-park run is %s, want running", parked.Status)
	}
	step := parked.Steps[1]
	if step.Status != StepVerified {
		t.Fatalf("reconciled plan step = %s, want verified", step.Status)
	}
	if traceCount(parked, "plan_resumed") != 1 {
		t.Fatalf("reconciliation did not record the resume: %+v", parked.Trace)
	}
	// The operator decision happened once and the link is durable.
	plans, _ := harness.store.List(5)
	if len(plans) != 1 || plans[0].Status != PlanStatusApproved || plans[0].RunID != run.ID {
		t.Fatalf("reconciled plan = %+v", plans)
	}
}

func TestPlanRejectionArrivingBeforeParkedStateFailsRun(t *testing.T) {
	harness := newPlanWaitHarness(t)
	harness.registry.Register(&autoDecidedPlanSkill{store: harness.store, reject: "Nicht freigegeben."})
	run := harness.newWaitingRun(t)
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatal(err)
	}
	failed, err := harness.engine.Advance(run.ID, harness.policy, harness.registry)
	if err != nil {
		t.Fatalf("advance failed: %v", err)
	}
	if failed.Status != RunFailed || !containsText(failed.FailureReason, "Nicht freigegeben.") {
		t.Fatalf("rejected-before-park run = %s (%q)", failed.Status, failed.FailureReason)
	}
	if traceCount(failed, "plan_rejected") != 1 {
		t.Fatalf("rejection reconciliation trace missing: %+v", failed.Trace)
	}
}

func TestPlanCancelFromWaitingPlanIsAllowed(t *testing.T) {
	harness := newPlanWaitHarness(t)
	parked, plan := harness.parkRun(t)
	cancelled, err := harness.engine.Cancel(parked.ID)
	if err != nil {
		t.Fatalf("cancel waiting-plan run: %v", err)
	}
	if cancelled.Status != RunCancelled || cancelled.WaitingPlanID != "" {
		t.Fatalf("cancelled run = %+v", cancelled)
	}
	if _, err := harness.engine.ResumePlan(parked.ID, plan.ID); !errors.Is(err, ErrRunNotWaitingPlan) {
		t.Fatalf("resume after cancel = %v, want ErrRunNotWaitingPlan", err)
	}
}

// containsText is a tiny local helper so the tests do not depend on the exact
// punctuation of a message while still proving the operator's words are present.
func containsText(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}
