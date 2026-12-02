package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
	"go-aethel/skills"
)

// ────────────────────────────────────────────────────────────────────
// Test doubles
// ────────────────────────────────────────────────────────────────────

type alwaysFailReadSkill struct{ calls int }

func (*alwaysFailReadSkill) Name() string                       { return "fs_list_dir" }
func (*alwaysFailReadSkill) Description() string                { return "always failing read" }
func (*alwaysFailReadSkill) Parameters() map[string]interface{} { return map[string]interface{}{} }
func (*alwaysFailReadSkill) RiskLevel() security.RiskLevel      { return security.RiskLow }
func (skill *alwaysFailReadSkill) Execute(json.RawMessage) (string, error) {
	skill.calls++
	return "", errors.New("directory handle could not be opened")
}

// inertToolDouble stands in for a tool that reaches the operating system.
//
// A test must never register the real thing. The policy engine classifies a tool from
// its name and arguments, so a double with the same name is blocked or permitted
// identically — while the double only counts the call.
//
// This is not hypothetical. An earlier version of this file registered the real
// GUIControlSkill and asked it to press "alt+f4". On Windows that reaches
// SendKeys::SendWait, so the test pressed Alt+F4 on whatever window the operator had
// focused, and the skill's unconditional deferred screen capture then wrote a
// screenshot of their desktop into the repository. The run still ended as failed, so
// the test passed while doing all of it.
type inertToolDouble struct {
	name  string
	risk  security.RiskLevel
	calls int
}

func (double *inertToolDouble) Name() string                  { return double.name }
func (*inertToolDouble) Description() string                  { return "inert test double; must never be executed" }
func (*inertToolDouble) Parameters() map[string]interface{}   { return map[string]interface{}{} }
func (double *inertToolDouble) RiskLevel() security.RiskLevel { return double.risk }
func (double *inertToolDouble) Execute(json.RawMessage) (string, error) {
	double.calls++
	return "", errors.New("an inert test double must never be executed")
}

func newHardeningEngine(t *testing.T) (*RunEngine, *security.PolicyEngine, *skills.SkillRegistry) {
	t.Helper()
	root := t.TempDir()
	engine := NewRunEngine(filepath.Join(root, "runs.json"))
	policy := security.NewPolicyEngine(
		security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(root, "leases.json")),
		security.NewAuditLogger(filepath.Join(root, "audit.json")),
	)
	return engine, policy, skills.NewSkillRegistry()
}

func startAgentRun(t *testing.T, engine *RunEngine, policy *security.PolicyEngine, registry *skills.SkillRegistry, profile, objective string) AgentRun {
	t.Helper()
	run, err := engine.Create(CreateRunRequest{
		Objective: objective, ProfileID: profile, Mode: "chat_agent", MaxAgentTurns: 64,
		Steps: []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := engine.Start(run.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	// Consume the mandatory plan step so every later Advance targets the
	// agent-issued tool step under test.
	consumed, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatalf("plan step advance failed: %v", err)
	}
	if consumed.Steps[0].Status != StepVerified {
		t.Fatalf("plan step was not verified: %+v", consumed.Steps[0])
	}
	return consumed
}

func startChatRun(t *testing.T, engine *RunEngine, policy *security.PolicyEngine, registry *skills.SkillRegistry) AgentRun {
	t.Helper()
	return startAgentRun(t, engine, policy, registry, "researcher", "Ordner pruefen und Ergebnis berichten")
}

// lastToolStep returns the newest agent-issued tool step of a run.
func lastToolStep(t *testing.T, run AgentRun) RunStep {
	t.Helper()
	for index := len(run.Steps) - 1; index >= 0; index-- {
		if run.Steps[index].Kind == RunStepTool {
			return run.Steps[index]
		}
	}
	t.Fatalf("run has no tool step: %+v", run.Steps)
	return RunStep{}
}

var agentCallCounter int

func appendAgentCall(t *testing.T, engine *RunEngine, runID, tool, args string) {
	t.Helper()
	agentCallCounter++
	if _, err := engine.AppendAgentToolSteps(runID, []AgentToolCall{{
		ID:        fmt.Sprintf("call_%d", agentCallCounter),
		Name:      tool,
		Arguments: json.RawMessage(args),
	}}); err != nil {
		t.Fatalf("AppendAgentToolSteps failed: %v", err)
	}
}

// ────────────────────────────────────────────────────────────────────
// Self-healing tool fault loop
// ────────────────────────────────────────────────────────────────────

// ────────────────────────────────────────────────────────────────────
// Self-healing tool fault loop
// ────────────────────────────────────────────────────────────────────

func TestAgentToolFaultIsReturnedToModelInsteadOfFailingRun(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	skill := &alwaysFailReadSkill{}
	registry.Register(skill)
	run := startChatRun(t, engine, policy, registry)
	appendAgentCall(t, engine, run.ID, "fs_list_dir", `{"path":"C:\\Repo"}`)

	updated, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatalf("Advance returned an infrastructure error: %v", err)
	}
	if updated.Status != RunRunning {
		t.Fatalf("a single tool fault terminated the run: %+v", updated.Status)
	}
	step := lastToolStep(t, updated)
	if step.Status != StepVerified {
		t.Fatalf("fault step is not observable to the model: %+v", step)
	}
	for _, marker := range []string{"TOOL_ERROR", "fault_class: tool_failed", "recovery:", "directory handle could not be opened"} {
		if !strings.Contains(step.Result, marker) {
			t.Fatalf("fault envelope missing %q: %s", marker, step.Result)
		}
	}
	if updated.ConsecutiveToolFailures != 1 {
		t.Fatalf("fault streak was not counted: %d", updated.ConsecutiveToolFailures)
	}
	if len(updated.DeadLetters) != 0 || updated.FailureReason != "" {
		t.Fatalf("a recoverable tool fault produced a dead letter: %+v", updated.DeadLetters)
	}
}

func TestUnknownAgentToolIsRecoverableButDeclarativeStepStaysFailClosed(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	// "does_not_exist" is deliberately NOT registered: a hallucinated tool name
	// is a model error that must be returned as an observation.
	run := startChatRun(t, engine, policy, registry)
	appendAgentCall(t, engine, run.ID, "does_not_exist", `{"path":"."}`)

	updated, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	unknown := lastToolStep(t, updated)
	if updated.Status != RunRunning || unknown.Status != StepVerified {
		t.Fatalf("hallucinated tool name was not returned to the model: %+v", unknown)
	}
	if !strings.Contains(unknown.Result, "fault_class: tool_unknown") {
		t.Fatalf("unexpected fault envelope: %s", unknown.Result)
	}

	declarative, err := engine.Create(CreateRunRequest{
		Objective: "Operator script",
		ProfileID: "researcher",
		Steps:     []RunStep{{Kind: RunStepTool, Title: "Scripted call", ToolName: "does_not_exist", ToolArgs: json.RawMessage(`{"path":"."}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Start(declarative.ID); err != nil {
		t.Fatal(err)
	}
	scripted, err := engine.Advance(declarative.ID, policy, registry)
	if err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	if scripted.Status != RunFailed || len(scripted.DeadLetters) != 1 {
		t.Fatalf("declarative step no longer fails closed: status=%s dead=%d", scripted.Status, len(scripted.DeadLetters))
	}
}

func TestConsecutiveAgentToolFaultsPauseInsteadOfFailingTheRun(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&alwaysFailReadSkill{})

	run := startAgentRun(t, engine, policy, registry, "researcher", "Viele Leseversuche")
	callIndex := 0
	for callIndex < maximumConsecutiveAgentToolFailures {
		callIndex++
		if _, err := engine.AppendAgentToolSteps(run.ID, []AgentToolCall{{
			ID:        "call_" + string(rune('a'+callIndex)),
			Name:      "fs_list_dir",
			Arguments: json.RawMessage(`{"path":"dir-` + string(rune('a'+callIndex)) + `"}`),
		}}); err != nil {
			t.Fatalf("AppendAgentToolSteps failed at %d: %v", callIndex, err)
		}
		current, err := engine.Advance(run.ID, policy, registry)
		if err != nil {
			t.Fatalf("Advance failed at %d: %v", callIndex, err)
		}
		if callIndex < maximumConsecutiveAgentToolFailures && current.Status != RunRunning {
			t.Fatalf("run stopped after %d faults: %s", callIndex, current.Status)
		}
		if callIndex == maximumConsecutiveAgentToolFailures {
			if current.Status != RunPaused {
				t.Fatalf("fault streak did not pause the run: %s", current.Status)
			}
			last := current.Trace[len(current.Trace)-1]
			if last.Event != "tool_fault_budget_paused" {
				t.Fatalf("unexpected terminal trace event: %+v", last)
			}
			if current.Status == RunFailed {
				t.Fatal("fault streak failed the run instead of pausing it")
			}
		}
	}
}

func TestPolicyBlockedAgentToolStillFailsClosed(t *testing.T) {
	// The run engine captures the primary display as audit evidence for any gui_control
	// step, whether or not it executed. The capture writes to a process-relative path,
	// so without this the test deposits a screenshot of the operator's actual desktop
	// inside the repository.
	t.Chdir(t.TempDir())
	engine, policy, registry := newHardeningEngine(t)
	// The real skill reaches the operating system; this double is classified from the
	// same name and arguments and records whether it was executed at all.
	gui := &inertToolDouble{name: "gui_control", risk: security.RiskForbidden}
	registry.Register(gui)
	run := startAgentRun(t, engine, policy, registry, "developer", "Verbotenen Shortcut senden")
	if _, err := engine.AppendAgentToolSteps(run.ID, []AgentToolCall{{
		ID:        "call_gui",
		Name:      "gui_control",
		Arguments: json.RawMessage(`{"action":"press","keys":"alt+f4"}`),
	}}); err != nil {
		t.Fatal(err)
	}
	updated, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != RunFailed {
		t.Fatalf("a forbidden security finding was self-healed: %s", updated.Status)
	}
	if len(updated.DeadLetters) != 1 {
		t.Fatalf("blocked action was not dead-lettered: %+v", updated.DeadLetters)
	}
	if gui.calls != 0 {
		t.Fatalf("the forbidden tool was executed %d times", gui.calls)
	}
}

func TestProfileCapabilityViolationIsNeverSelfHealed(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	shell := &inertToolDouble{name: "sys_exec_cmd", risk: security.RiskForbidden}
	registry.Register(shell)
	run := startAgentRun(t, engine, policy, registry, "researcher", "Befehl ausfuehren")
	if _, err := engine.AppendAgentToolSteps(run.ID, []AgentToolCall{{
		ID:        "call_exec",
		Name:      "sys_exec_cmd",
		Arguments: json.RawMessage(`{"command":"whoami","args":[]}`),
	}}); err != nil {
		t.Fatal(err)
	}
	updated, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != RunFailed {
		t.Fatalf("least-privilege violation was self-healed: %s", updated.Status)
	}
	if shell.calls != 0 {
		t.Fatalf("the least-privilege violation executed the command %d times", shell.calls)
	}
}

func TestFaultStreakResetOnVerifiedSuccess(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	failing := &alwaysFailReadSkill{}
	registry.Register(failing)
	run := startChatRun(t, engine, policy, registry)
	appendAgentCall(t, engine, run.ID, "fs_list_dir", `{"path":"one"}`)
	if updated, err := engine.Advance(run.ID, policy, registry); err != nil || updated.ConsecutiveToolFailures != 1 {
		t.Fatalf("fault was not counted: %+v err=%v", updated.ConsecutiveToolFailures, err)
	}
	// Replace the failing implementation with a healthy one under the same name.
	registry.Register(&retryTestSkill{})
	appendAgentCall(t, engine, run.ID, "fs_list_dir", `{"path":"two"}`)
	updated, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ConsecutiveToolFailures != 0 {
		t.Fatalf("verified success did not reset the fault streak: %d", updated.ConsecutiveToolFailures)
	}
	if updated.Status != RunRunning {
		t.Fatalf("healthy step changed run status: %s", updated.Status)
	}
}

func TestStepBudgetExhaustionPausesInsteadOfFailing(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	// The personal_assistant profile allows the fewest steps, so the budget is
	// reached with a small, deterministic call sequence.
	run := startAgentRun(t, engine, policy, registry, "personal_assistant", "Viele Schritte")
	for index := 0; index < 30; index++ {
		if _, err := engine.AppendAgentToolSteps(run.ID, []AgentToolCall{{
			ID:        fmt.Sprintf("call_budget_%d", index),
			Name:      "fs_list_dir",
			Arguments: json.RawMessage(fmt.Sprintf(`{"path":"dir-%d"}`, index)),
		}}); err != nil {
			updated, _ := engine.Get(run.ID)
			if updated.Status != RunPaused {
				t.Fatalf("step budget exhaustion did not pause the run: %s", updated.Status)
			}
			if updated.Trace[len(updated.Trace)-1].Event != "step_budget_paused" {
				t.Fatalf("step budget pause was not traced: %+v", updated.Trace[len(updated.Trace)-1])
			}
			return
		}
	}
	t.Fatal("step budget was never enforced")
}

func TestOperatorResumeExtendsAnExhaustedTurnBudget(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	run, err := engine.Create(CreateRunRequest{
		Objective: "Turn-Budget testen", ProfileID: "researcher", Mode: "chat_agent", MaxAgentTurns: 4,
		Steps: []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Start(run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Advance(run.ID, policy, registry); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.UpdateAgentProgress(run.ID, nil, 4, ""); err != nil {
		t.Fatal(err)
	}
	engine.PauseOnTurnLimit(run.ID, 4)
	resumed, err := engine.Start(run.ID)
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if resumed.MaxAgentTurns <= 4 {
		t.Fatalf("operator resume did not extend the turn budget: %d", resumed.MaxAgentTurns)
	}
	if resumed.TurnBudgetExtensions != 1 {
		t.Fatalf("extension was not recorded: %d", resumed.TurnBudgetExtensions)
	}
	if resumed.MaxAgentTurns > maximumAgentTurns {
		t.Fatalf("turn budget exceeded the safety boundary: %d", resumed.MaxAgentTurns)
	}
	if resumed.ConsecutiveToolFailures != 0 {
		t.Fatal("operator resume did not reset the fault streak")
	}
}

func TestRepeatedIdenticalCallIsReturnedToTheModelInsteadOfPausing(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&retryTestSkill{})
	run := startChatRun(t, engine, policy, registry)

	const repeatedArgs = `{"path":"same"}`
	for attempt := 1; attempt <= 3; attempt++ {
		if _, err := engine.AppendAgentToolSteps(run.ID, []AgentToolCall{{
			ID:        fmt.Sprintf("rep_%d", attempt),
			Name:      "fs_list_dir",
			Arguments: json.RawMessage(repeatedArgs),
		}}); err != nil {
			t.Fatalf("append %d failed: %v", attempt, err)
		}
	}
	updated, err := engine.Advance(run.ID, policy, registry)
	if err != nil {
		t.Fatal(err)
	}
	duplicate := updated.Steps[len(updated.Steps)-1]
	if duplicate.Status != StepVerified || !strings.Contains(duplicate.Result, "fault_class: repeated_action") {
		t.Fatalf("repeated call was not returned as an observation: %+v", duplicate)
	}
	if updated.Status != RunRunning {
		t.Fatalf("a repeated call terminated the run: %s", updated.Status)
	}
	if updated.ConsecutiveToolFailures != 1 {
		t.Fatalf("repeated call was not counted as a fault: %d", updated.ConsecutiveToolFailures)
	}
	if strings.Contains(duplicate.Result, "recovery: Re-evaluate") {
		t.Fatalf("duplicate call used the generic recovery text: %s", duplicate.Result)
	}
}

// ────────────────────────────────────────────────────────────────────
// Inference resilience
// ────────────────────────────────────────────────────────────────────

func TestInferenceFailureClassification(t *testing.T) {
	cases := []struct {
		message string
		want    inferenceFailureClass
	}{
		{"[DEEPSEEK API ERROR 500]: upstream overloaded", inferenceFailureTransient},
		{"[GROQ API ERROR 429]: rate limited", inferenceFailureTransient},
		{"[OPENAI API ERROR 400]: invalid request payload", inferenceFailureFatal},
		{"[SYSTEM ERROR]: DeepSeek API Key nicht konfiguriert.", inferenceFailureFatal},
		{"data: [SYSTEM ERROR]: Invalid JSON body.", inferenceFailureFatal},
		{"provider emitted an invalid tool call", inferenceFailureTransient},
		{"[SYSTEM ERROR]: Stream break: unexpected EOF", inferenceFailureTransient},
		{"Connection failed after 3 attempts: dial tcp: timeout", inferenceFailureTransient},
	}
	for _, test := range cases {
		if got := classifyInferenceFailure(errors.New(test.message)); got != test.want {
			t.Errorf("classifyInferenceFailure(%q) = %v, want %v", test.message, got, test.want)
		}
	}
	if got := classifyInferenceFailure(nil); got != inferenceFailureNone {
		t.Errorf("nil error classified as %v", got)
	}
}
