package agent

// End-to-end waiting-plan flow through the real chat driver.
//
// This is the behaviour the operator asked for: the run proposes a plan, parks, the
// operator approves it, and the conversation continues from the point where it
// stopped â€” with the plan observation delivered to the model as the tool result it
// was owed. The rejection path must stop the conversation instead.

import (
	"path/filepath"
	"testing"

	"go-aethel/security"
	"go-aethel/skills"
)

// planChatHarness drives a real chat run with a scripted provider.
type planChatHarness struct {
	store  *PlanStore
	script *scriptedChatHandler
	run    AgentRun
}

func newPlanChatHarness(t *testing.T, answers []string) *planChatHarness {
	t.Helper()
	store := NewPlanStore(filepath.Join(t.TempDir(), "agent_plans.json"))
	if err := store.Fault(); err != nil {
		t.Fatalf("plan store fault: %v", err)
	}
	registry := skills.NewSkillRegistry()
	registry.Register(&PlanProposeSkill{Store: store})
	registry.Register(&okWeatherSkill{})
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, registry)
	state.runs.SetPlanStore(store)
	// The tool policy gate is not under test; plan review is.
	state.policy.SetMode(security.PermissionModeFullAccess)
	script := &scriptedChatHandler{answers: answers}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	objective := "PrÃ¼fe den Ordner, schlage einen Plan vor und berichte das Ergebnis."
	run, err := state.runs.Create(CreateRunRequest{
		Objective:           objective,
		ProfileID:           "developer",
		ModelID:             "deepseek/deepseek-flash",
		OrchestratorModelID: "deepseek/deepseek-flash",
		Mode:                "chat_agent",
		MaxAgentTurns:       12,
		Steps:               []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestÃ¤tigen"}},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := state.runs.Start(run.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	return &planChatHarness{store: store, script: script, run: run}
}

// driveToPlanWait runs the chat driver until the run has parked for plan review.
func (harness *planChatHarness) driveToPlanWait(t *testing.T) AgentRun {
	t.Helper()
	DriveChatAgentRun(harness.run.ID, false)
	parked, ok := state.runs.Get(harness.run.ID)
	if !ok {
		t.Fatal("run disappeared")
	}
	if parked.Status != RunWaitingPlan {
		t.Fatalf("chat run did not park for plan review: %s (report=%q)", parked.Status, parked.FinalReport)
	}
	if ActiveChatAgentWorkers() != 0 {
		t.Fatal("the worker kept running while the run waits for plan review")
	}
	return parked
}

func (harness *planChatHarness) singlePlan(t *testing.T) Plan {
	t.Helper()
	plans, err := harness.store.List(10)
	if err != nil {
		t.Fatalf("list plans: %v", err)
	}
	if len(plans) != 1 {
		t.Fatalf("%d plans stored, want 1", len(plans))
	}
	return plans[0]
}

func TestChatRunWaitsForPlanReviewThenApprovalContinuesConversation(t *testing.T) {
	harness := newPlanChatHarness(t, []string{
		// Turn 0 stage A: domain draft (tools disabled).
		textStream("Entwurf: Ordner prÃ¼fen, Plan vorschlagen, Ergebnis berichten."),
		// Turn 0 stage B: the model proposes the plan and must then stop.
		toolCallStream("call_plan", planProposeToolName, string(planWaitArgs(t))),
		// Turn 1, after the operator approval: the model continues the objective.
		toolCallStream("call_weather", "weather_lookup", `{"city":"Koeln"}`),
		// Turn 2: the verified final report.
		textStream("Ergebnis: Der Ordner wurde geprÃ¼ft und der Plan ist freigegeben. weather_lookup lieferte 21 Grad fuer Koeln."),
	})
	parked := harness.driveToPlanWait(t)
	plan := harness.singlePlan(t)
	if plan.Status != PlanStatusPending || plan.RunID != parked.ID || plan.StepID != parked.WaitingPlanStepID {
		t.Fatalf("plan review link = %+v", plan)
	}
	if len(parked.Steps) != 2 || parked.Steps[1].Status != StepWaitingPlan {
		t.Fatalf("plan step is not waiting: %+v", parked.Steps)
	}
	if prompt := harness.script.joinedPrompts(); containsText(prompt, "plan_pending_approval") {
		t.Fatal("the plan observation reached the model before the operator reviewed the plan")
	}

	// Operator approves the plan. The approval resumes the run; because no worker is
	// active, the wake helper starts exactly one.
	if _, err := harness.store.Approve(plan.ID); err != nil {
		t.Fatalf("approve plan: %v", err)
	}
	if _, err := state.runs.ResumePlan(parked.ID, plan.ID); err != nil {
		t.Fatalf("ResumePlan failed: %v", err)
	}
	if RequestChatAgentWake(parked.ID) {
		t.Fatal("a worker was active after the run parked")
	}
	DriveChatAgentRun(parked.ID, false)

	final, ok := state.runs.Get(parked.ID)
	if !ok {
		t.Fatal("run disappeared after resume")
	}
	if final.Status != RunCompleted {
		t.Fatalf("resumed chat run did not complete: %s (reason=%q report=%q)", final.Status, final.FailureReason, final.FinalReport)
	}
	if traceCount(final, "plan_resumed") != 1 {
		t.Fatalf("resume trace = %+v", final.Trace)
	}
	// The plan observation must have reached the model, otherwise the next provider
	// request would carry an unanswered tool call.
	if prompt := harness.script.joinedPrompts(); !containsText(prompt, "plan_pending_approval") {
		t.Fatal("the plan observation never reached the model after the approval")
	}
	var planStep, weatherStep *RunStep
	for index := range final.Steps {
		switch final.Steps[index].ToolName {
		case planProposeToolName:
			planStep = &final.Steps[index]
		case "weather_lookup":
			weatherStep = &final.Steps[index]
		}
	}
	if planStep == nil || planStep.Status != StepVerified {
		t.Fatalf("plan step after approval = %+v", planStep)
	}
	if weatherStep == nil || weatherStep.Status != StepVerified {
		t.Fatalf("follow-up tool step = %+v", weatherStep)
	}
	if final.ToolCalls != 2 {
		t.Fatalf("tool call accounting = %d, want 2", final.ToolCalls)
	}
}

func TestChatRunRejectedPlanStopsConversationWithoutFurtherModelCalls(t *testing.T) {
	harness := newPlanChatHarness(t, []string{
		textStream("Entwurf: Ordner prÃ¼fen, Plan vorschlagen, Ergebnis berichten."),
		toolCallStream("call_plan", planProposeToolName, string(planWaitArgs(t))),
	})
	parked := harness.driveToPlanWait(t)
	plan := harness.singlePlan(t)
	callsBefore := harness.script.callCount()

	reason := "Der Plan ist zu grob; bitte kleiner schneiden."
	if _, err := harness.store.Reject(plan.ID, reason); err != nil {
		t.Fatalf("reject plan: %v", err)
	}
	if _, err := state.runs.RejectPlan(parked.ID, plan.ID, reason); err != nil {
		t.Fatalf("RejectPlan failed: %v", err)
	}
	// A failed run is not driven again: no model call, no tool call.
	DriveChatAgentRun(parked.ID, false)

	final, _ := state.runs.Get(parked.ID)
	if final.Status != RunFailed || !containsText(final.FailureReason, reason) {
		t.Fatalf("rejected chat run = %s (%q)", final.Status, final.FailureReason)
	}
	if got := harness.script.callCount(); got != callsBefore {
		t.Fatalf("a rejected plan still triggered %d model call(s)", got-callsBefore)
	}
	if final.ToolCalls != 1 {
		t.Fatalf("a rejected plan still ran tools: %d tool calls", final.ToolCalls)
	}
}

func TestRequestChatAgentWakeTargetsOnlyAnActiveWorker(t *testing.T) {
	id := "run_wakeprimitive1"
	t.Cleanup(func() {
		chatAgentWorkers.Lock()
		delete(chatAgentWorkers.active, id)
		delete(chatAgentWorkers.pending, id)
		chatAgentWorkers.Unlock()
	})
	if RequestChatAgentWake("") {
		t.Fatal("an empty run id was reported as a wakeable worker")
	}
	if RequestChatAgentWake(id) {
		t.Fatal("a wake was reported for a run with no worker")
	}

	// A worker registers itself before it drives; the wake is then recorded.
	chatAgentWorkers.Lock()
	chatAgentWorkers.active[id] = true
	chatAgentWorkers.Unlock()
	if !RequestChatAgentWake(id) {
		t.Fatal("an active worker did not accept the wake")
	}
	if !consumeChatAgentWake(id) {
		t.Fatal("the worker did not consume its wake")
	}
	// The next pass has no wake: the worker unregisters and stops.
	if consumeChatAgentWake(id) {
		t.Fatal("an unrequested extra pass was granted")
	}
	if RequestChatAgentWake(id) {
		t.Fatal("the stopped worker is still reported as active")
	}
	if ActiveChatAgentWorkers() != 0 {
		t.Fatalf("worker registry leaked: %d active", ActiveChatAgentWorkers())
	}
}
