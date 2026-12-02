package handlers

// The plan-review endpoints must decide the run, not only the document.
//
// These tests drive the real handlers with a real run engine and a real plan store:
// a run parked on a plan_propose step is resumed by the approve endpoint (exactly
// once, including the crash-repair case) and failed by the reject endpoint, with no
// path that bypasses the existing operator auth gate — the handlers are the same
// endpoints, wired behind the same API gate.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go-aethel/agent"
	"go-aethel/provider"
	"go-aethel/security"
	"go-aethel/skills"
)

type handlerPlanKeys struct{}

func (handlerPlanKeys) GetAPIKey() string      { return "" }
func (handlerPlanKeys) GetOpenAIKey() string   { return "" }
func (handlerPlanKeys) GetDeepSeekKey() string { return "sk-plan-test" }
func (handlerPlanKeys) GetGeminiKey() string   { return "" }
func (handlerPlanKeys) GetClaudeKey() string   { return "" }

// handlerOKWeatherSkill is an inert double for a follow-up tool call after resume.
type handlerOKWeatherSkill struct{}

func (*handlerOKWeatherSkill) Name() string                       { return "weather_lookup" }
func (*handlerOKWeatherSkill) Description() string                { return "inert plan-resume weather double" }
func (*handlerOKWeatherSkill) Parameters() map[string]interface{} { return map[string]interface{}{} }
func (*handlerOKWeatherSkill) RiskLevel() security.RiskLevel      { return security.RiskLow }
func (*handlerOKWeatherSkill) Execute(json.RawMessage) (string, error) {
	return `{"city":"Koeln","temperature":21}`, nil
}

type planRunHandlerHarness struct {
	engine   *agent.RunEngine
	store    *agent.PlanStore
	planPath string
	policy   *security.PolicyEngine
	registry *skills.SkillRegistry
}

func newPlanRunHandlerHarness(t *testing.T) *planRunHandlerHarness {
	t.Helper()
	root := t.TempDir()
	engine := agent.NewRunEngine(filepath.Join(root, "runs.json"))
	planPath := filepath.Join(root, "agent_plans.json")
	store := agent.NewPlanStore(planPath)
	if err := store.Fault(); err != nil {
		t.Fatalf("plan store fault: %v", err)
	}
	policy := security.NewPolicyEngine(
		security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(root, "leases.json")),
		security.NewAuditLogger(filepath.Join(root, "audit.json")),
	)
	policy.SetMode(security.PermissionModeFullAccess)
	registry := skills.NewSkillRegistry()
	registry.Register(&agent.PlanProposeSkill{Store: store})
	registry.Register(&handlerOKWeatherSkill{})

	previousState := state
	previousStore := currentPlanStore()
	state = &appState{
		runs:      engine,
		policy:    policy,
		skills:    registry,
		approvals: security.NewApprovalManager(filepath.Join(root, "approvals.json")),
	}
	InitPlanMode(store)
	t.Cleanup(func() {
		for _, run := range engine.List() {
			if run.Status == agent.RunRunning || run.Status == agent.RunQueued {
				_, _ = engine.Cancel(run.ID)
			}
		}
		waitForWorkersToStop(t, engine)
		state = previousState
		InitPlanMode(previousStore)
		agent.InitState(nil, nil, nil, nil, nil, nil)
	})
	return &planRunHandlerHarness{engine: engine, store: store, planPath: planPath, policy: policy, registry: registry}
}

func handlerPlanArgs(t *testing.T) json.RawMessage {
	t.Helper()
	args, err := json.Marshal(agent.PlanProposeArgs{
		Objective:    "Plan gesteuert umsetzen",
		PlanMarkdown: planHandlerTestMarkdown("Run-Link"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return args
}

// parkDeclarativeRun parks a non-conversational run on its plan_propose step, so the
// handler tests observe only the run-engine decision (no chat worker involved).
func (harness *planRunHandlerHarness) parkDeclarativeRun(t *testing.T) (agent.AgentRun, agent.Plan) {
	t.Helper()
	run, err := harness.engine.Create(agent.CreateRunRequest{
		Objective: "Plan gesteuert umsetzen",
		ProfileID: "developer",
		Mode:      "scheduled_task",
		Steps: []agent.RunStep{
			{Kind: agent.RunStepPlan, Title: "Arbeitsplan bestätigen"},
			{Kind: agent.RunStepTool, Title: "Plan vorschlagen", ToolName: "plan_propose", ToolArgs: handlerPlanArgs(t)},
			{Kind: agent.RunStepReport, Title: "Ergebnis berichten"},
		},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := harness.engine.Start(run.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatalf("first advance failed: %v", err)
	}
	parked, err := harness.engine.Advance(run.ID, harness.policy, harness.registry)
	if err != nil {
		t.Fatalf("park advance failed: %v", err)
	}
	if parked.Status != agent.RunWaitingPlan {
		t.Fatalf("run was not parked: %s", parked.Status)
	}
	plans, err := harness.store.List(10)
	if err != nil || len(plans) != 1 {
		t.Fatalf("stored plans = %v (err=%v)", plans, err)
	}
	return parked, plans[0]
}

func serveApprovePlan(t *testing.T, planID string) *httptest.ResponseRecorder {
	t.Helper()
	return servePlanRequest(HandleAgentPlanApprove, http.MethodPost, "/v1/agent/plan/approve", `{"id":"`+planID+`"}`)
}

func serveRejectPlan(t *testing.T, planID, reason string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]string{"id": planID, "reason": reason})
	if err != nil {
		t.Fatal(err)
	}
	return servePlanRequest(HandleAgentPlanReject, http.MethodPost, "/v1/agent/plan/reject", string(body))
}

func TestPlanApproveEndpointResumesLinkedWaitingRun(t *testing.T) {
	harness := newPlanRunHandlerHarness(t)
	parked, plan := harness.parkDeclarativeRun(t)

	response := serveApprovePlan(t, plan.ID)
	if response.Code != http.StatusOK {
		t.Fatalf("approve status = %d, body=%s", response.Code, response.Body.String())
	}
	payload := decodePlanResponse(t, response)
	if payload["status"] != "success" {
		t.Fatalf("approve payload = %v", payload)
	}
	outcome, ok := payload["run"].(map[string]interface{})
	if !ok || outcome["resumed"] != true {
		t.Fatalf("approve response does not report the resumed run: %v", payload["run"])
	}
	if outcome["run_id"] != parked.ID {
		t.Fatalf("resumed run id = %v, want %s", outcome["run_id"], parked.ID)
	}
	resumed, _ := harness.engine.Get(parked.ID)
	if resumed.Status != agent.RunRunning {
		t.Fatalf("run status after approve = %s", resumed.Status)
	}
	if step := resumed.Steps[1]; step.Status != agent.StepVerified {
		t.Fatalf("plan step after approve = %s", step.Status)
	}
	if resumed.WaitingPlanID != "" {
		t.Fatal("the resumed run still claims to wait for a plan")
	}

	// A duplicate approval remains a conflict; it must not resume again.
	if again := serveApprovePlan(t, plan.ID); again.Code != http.StatusConflict {
		t.Fatalf("duplicate approve status = %d, want 409", again.Code)
	}
}

// TestPlanApproveEndpointRepairsApprovalPersistedBeforeCrash covers the two-store
// crash window: the decision is durable but the run was never resumed.
func TestPlanApproveEndpointRepairsApprovalPersistedBeforeCrash(t *testing.T) {
	harness := newPlanRunHandlerHarness(t)
	parked, plan := harness.parkDeclarativeRun(t)
	if _, err := harness.store.Approve(plan.ID); err != nil {
		t.Fatalf("simulated durable approval: %v", err)
	}

	response := serveApprovePlan(t, plan.ID)
	if response.Code != http.StatusOK {
		t.Fatalf("repair approve status = %d, body=%s", response.Code, response.Body.String())
	}
	outcome, _ := decodePlanResponse(t, response)["run"].(map[string]interface{})
	if outcome["resumed"] != true {
		t.Fatalf("repair approve did not resume the run: %v", outcome)
	}
	current, _ := harness.engine.Get(parked.ID)
	if current.Status != agent.RunRunning || current.Steps[1].Status != agent.StepVerified {
		t.Fatalf("run after repair = %s step=%s", current.Status, current.Steps[1].Status)
	}
	if next := serveApprovePlan(t, plan.ID); next.Code != http.StatusConflict {
		t.Fatalf("approve after repair = %d, want 409", next.Code)
	}
}

func TestPlanRejectEndpointFailsLinkedWaitingRun(t *testing.T) {
	harness := newPlanRunHandlerHarness(t)
	parked, plan := harness.parkDeclarativeRun(t)
	reason := "Der Plan ist nicht freigegeben."

	response := serveRejectPlan(t, plan.ID, reason)
	if response.Code != http.StatusOK {
		t.Fatalf("reject status = %d, body=%s", response.Code, response.Body.String())
	}
	payload := decodePlanResponse(t, response)
	if payload["status"] != "success" {
		t.Fatalf("reject payload = %v", payload)
	}
	outcome, ok := payload["run"].(map[string]interface{})
	if !ok || outcome["status"] != string(agent.RunFailed) {
		t.Fatalf("reject response does not report the failed run: %v", payload["run"])
	}
	failed, _ := harness.engine.Get(parked.ID)
	if failed.Status != agent.RunFailed || !strings.Contains(failed.FailureReason, reason) {
		t.Fatalf("run after reject = %s (%q)", failed.Status, failed.FailureReason)
	}
	if _, err := harness.engine.Advance(parked.ID, harness.policy, harness.registry); err == nil {
		t.Fatal("a rejected run advanced")
	}
}

func TestPlanApproveWithoutLinkedRunKeepsDocumentOnlySemantics(t *testing.T) {
	harness := newPlanRunHandlerHarness(t)
	plan := createPlanForHandlerTest(t, harness.store, "Ohne Lauf")

	response := serveApprovePlan(t, plan.ID)
	if response.Code != http.StatusOK {
		t.Fatalf("approve status = %d, body=%s", response.Code, response.Body.String())
	}
	payload := decodePlanResponse(t, response)
	if payload["status"] != "success" {
		t.Fatalf("approve payload = %v", payload)
	}
	if _, present := payload["run"]; present {
		t.Fatalf("an unlinked plan produced a run outcome: %v", payload["run"])
	}
	if runs := harness.engine.List(); len(runs) != 0 {
		t.Fatalf("an unlinked plan created or changed runs: %v", runs)
	}
}

// TestPlanExpiredEndpointFailsLinkedRunInsteadOfLeavingADeadWait keeps the 72h expiry
// from turning into a run that waits for a decision the endpoint refuses to accept.
func TestPlanExpiredEndpointFailsLinkedRunInsteadOfLeavingADeadWait(t *testing.T) {
	harness := newPlanRunHandlerHarness(t)
	parked, plan := harness.parkDeclarativeRun(t)

	// Rewrite the persisted creation time past the review window, then load that
	// document into the handler's store without restarting the run engine.
	document, err := os.ReadFile(harness.planPath)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(document, &payload); err != nil {
		t.Fatal(err)
	}
	plans := payload["plans"].([]interface{})
	plans[0].(map[string]interface{})["created_at"] = time.Now().UTC().Add(-(agent.PlanMaxAge + time.Hour)).Format(time.RFC3339Nano)
	updated, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(harness.planPath, updated, 0o600); err != nil {
		t.Fatal(err)
	}
	expiredStore := agent.NewPlanStore(harness.planPath)
	if fault := expiredStore.Fault(); fault != nil {
		t.Fatalf("expired store fault: %v", fault)
	}
	planModeMu.Lock()
	planModeStore = expiredStore
	planModeMu.Unlock()

	response := serveApprovePlan(t, plan.ID)
	if response.Code != http.StatusGone {
		t.Fatalf("expired approve status = %d, want 410 (body=%s)", response.Code, response.Body.String())
	}
	failed, _ := harness.engine.Get(parked.ID)
	if failed.Status != agent.RunFailed {
		t.Fatalf("run linked to an expired plan = %s, want failed", failed.Status)
	}
	if !strings.Contains(failed.FailureReason, "expired") {
		t.Fatalf("expired-plan failure reason = %q", failed.FailureReason)
	}
}

// The wake path end to end: the approve endpoint resumes the chat run and the
// detached driver finishes the objective with the plan observation in context.
func TestPlanApproveEndpointWakesChatDriverToCompletion(t *testing.T) {
	harness := newPlanRunHandlerHarness(t)
	agent.InitState(harness.engine, harness.policy, harness.registry, provider.NewProviderRegistry(),
		security.NewAuditLogger(filepath.Join(t.TempDir(), "agent-audit.json")),
		func() string { return "sk-plan-test" }, handlerPlanKeys{})
	script := &planScriptedHandler{answers: []string{
		planTextStream("Entwurf: Ordner prüfen, Plan vorschlagen, Ergebnis berichten."),
		planToolCallStream("call_plan", "plan_propose", string(handlerPlanArgs(t))),
		planToolCallStream("call_weather", "weather_lookup", `{"city":"Koeln"}`),
		planTextStream("Ergebnis: Der Plan ist freigegeben. weather_lookup lieferte 21 Grad fuer Koeln."),
	}}
	previousHandler := agent.ChatHandler
	agent.ChatHandler = script.handler
	t.Cleanup(func() { agent.ChatHandler = previousHandler })

	run, err := harness.engine.Create(agent.CreateRunRequest{
		Objective:           "Prüfe den Ordner, schlage einen Plan vor und berichte das Ergebnis.",
		ProfileID:           "developer",
		ModelID:             "deepseek/deepseek-flash",
		OrchestratorModelID: "deepseek/deepseek-flash",
		Mode:                "chat_agent",
		MaxAgentTurns:       12,
		Steps:               []agent.RunStep{{Kind: agent.RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := harness.engine.Start(run.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	agent.DriveChatAgentRun(run.ID, false)
	parked, _ := harness.engine.Get(run.ID)
	if parked.Status != agent.RunWaitingPlan {
		t.Fatalf("chat run did not park: %s", parked.Status)
	}
	plans, err := harness.store.List(5)
	if err != nil || len(plans) != 1 {
		t.Fatalf("stored plans = %v", plans)
	}
	if response := serveApprovePlan(t, plans[0].ID); response.Code != http.StatusOK {
		t.Fatalf("approve status = %d, body=%s", response.Code, response.Body.String())
	}

	deadline := time.Now().Add(10 * time.Second)
	var final agent.AgentRun
	for time.Now().Before(deadline) {
		current, ok := harness.engine.Get(run.ID)
		if !ok {
			t.Fatal("run disappeared")
		}
		final = current
		if current.Status == agent.RunCompleted || current.Status == agent.RunFailed || current.Status == agent.RunPaused {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if final.Status != agent.RunCompleted {
		t.Fatalf("woken chat run = %s (reason=%q)", final.Status, final.FailureReason)
	}
	if !strings.Contains(strings.Join(script.prompts(), "\n"), "plan_pending_approval") {
		t.Fatal("the woken conversation never received the plan observation as a tool result")
	}
}

// ── scripted SSE provider double ─────────────────────────────────────

type planScriptedHandler struct {
	mu          sync.Mutex
	answers     []string
	calls       int
	promptsSeen []string
}

func (script *planScriptedHandler) handler(w http.ResponseWriter, r *http.Request) {
	script.mu.Lock()
	index := script.calls
	script.calls++
	script.mu.Unlock()
	var payload struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&payload)
	script.mu.Lock()
	for _, message := range payload.Messages {
		script.promptsSeen = append(script.promptsSeen, message.Content)
	}
	answer := ""
	if index < len(script.answers) {
		answer = script.answers[index]
	} else if len(script.answers) > 0 {
		answer = script.answers[len(script.answers)-1]
	}
	script.mu.Unlock()
	_, _ = io.WriteString(w, answer)
}

func (script *planScriptedHandler) prompts() []string {
	script.mu.Lock()
	defer script.mu.Unlock()
	return append([]string(nil), script.promptsSeen...)
}

func planTextStream(text string) string {
	return "data: " + strings.ReplaceAll(text, "\n", "[VGT_NL]") + "\n\n"
}

func planToolCallStream(id, name, arguments string) string {
	delta, err := json.Marshal([]map[string]any{{
		"index": 0,
		"id":    id,
		"function": map[string]any{
			"name":      name,
			"arguments": arguments,
		},
	}})
	if err != nil {
		panic(err)
	}
	return "data: [[TOOL_DELTA]]:" + string(delta) + "\n\ndata: [[TOOL_COMMIT]]\n\n"
}
