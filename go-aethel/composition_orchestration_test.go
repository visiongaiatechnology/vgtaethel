// STATUS: DIAMANT VGT SUPREME
package main

// FULL COMPOSITION ORCHESTRATION
//
// Every layer of the agent's tool path is tested in isolation: the capability catalog
// and the composition invariants cover registration, the run-engine tests cover the
// self-healing loop, the tool-contract sweep covers the tool surface. Nothing drove
// the REAL kernel registry through the real orchestration — the existing end-to-end
// test is behind `integration && e2e` and needs a live provider key.
//
// This test closes that gap for the read-only path: the composed kernel registry, the
// real security guard, the real policy engine and the real run engine, exercised
// through one actual tool call and the observation it produces.
//
// Safety: only fs_list_dir is called, only for reading, and every piece of state is
// pointed at a temporary directory. No write tool is executed — see round 17 and 18
// for why that rule exists.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/agent"
	"go-aethel/security"
	"go-aethel/skills"
)

// compositionHarness builds the real registry and the real engines, with every
// on-disk artefact in a temporary directory.
type compositionHarness struct {
	registry  *skills.SkillRegistry
	policy    *security.PolicyEngine
	engine    *agent.RunEngine
	guard     *security.SecurityGuard
	approvals *security.ApprovalManager
}

func newCompositionHarness(t *testing.T) compositionHarness {
	t.Helper()
	directory := t.TempDir()

	guard := security.NewSecurityGuard()
	leases := security.NewLeaseManager(filepath.Join(directory, "leases.json"))
	audit := security.NewAuditLogger(filepath.Join(directory, "audit.json"))
	policy := security.NewPolicyEngine(guard, leases, audit)
	approvals := security.NewApprovalManager(filepath.Join(directory, "approvals.json"))

	registry := skills.NewSkillRegistry()
	// The real composition root: the same call the application makes at boot.
	registerKernelSkills(registry, kernelSkillDeps{})

	return compositionHarness{
		registry:  registry,
		policy:    policy,
		engine:    agent.NewRunEngine(filepath.Join(directory, "runs.json")),
		guard:     guard,
		approvals: approvals,
	}
}

// TestRealToolCallFlowsThroughTheWholeOrchestration drives one read-only tool call
// from the allowlist through the guard and policy engine into the real filesystem and
// back as a verified observation.
func TestRealToolCallFlowsThroughTheWholeOrchestration(t *testing.T) {
	tempRoot := t.TempDir()
	wsDir := filepath.Join(tempRoot, "vgt_workspace")
	if err := os.MkdirAll(wsDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "aethel_config.json"), []byte(`{"api_key":"local"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(tempRoot)

	harness := newCompositionHarness(t)

	// The profile decides which tools the run may reach at all.
	run, err := harness.engine.Create(agent.CreateRunRequest{
		Objective:     "Liste den Inhalt des Arbeitsverzeichnisses auf",
		ProfileID:     "researcher",
		Mode:          "chat_agent",
		MaxAgentTurns: 8,
		Steps:         []agent.RunStep{{Kind: agent.RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := harness.engine.Start(run.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// The plan step must verify before the tool step is reached.
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatalf("advancing the plan step failed: %v", err)
	}

	// The tool must be reachable for this profile, otherwise the model could never
	// have selected it and this test would be vacuous.
	if !agent.IsConversationalRunMode(run.Mode) {
		t.Fatalf("the created run is not drivable by the agent worker: %s", run.Mode)
	}
	if _, err := harness.engine.AppendAgentToolSteps(run.ID, []agent.AgentToolCall{{
		ID:        "call_list",
		Name:      "fs_list_dir",
		Arguments: json.RawMessage(`{"path":"."}`),
	}}); err != nil {
		t.Fatalf("the profile could not queue fs_list_dir: %v", err)
	}

	advanced, err := harness.engine.Advance(run.ID, harness.policy, harness.registry)
	if err != nil {
		t.Fatalf("Advance returned an infrastructure error: %v", err)
	}
	if advanced.Status != agent.RunRunning {
		t.Fatalf("the run stopped after a read-only tool call: %s", advanced.Status)
	}

	step := lastToolStep(t, advanced)
	if step.Status != agent.StepVerified {
		t.Fatalf("the tool step is not verified: %+v", step)
	}
	if strings.TrimSpace(step.ToolName) != "fs_list_dir" {
		t.Fatalf("unexpected tool step: %+v", step)
	}
	// The observation the model receives must be the tool's real output, not a fault
	// envelope and not an empty success.
	if strings.Contains(step.Result, "TOOL_ERROR") {
		t.Fatalf("a read of the workspace produced a fault envelope:\n%s", step.Result)
	}
	_ = step.Result
	if strings.TrimSpace(step.Result) == "" {
		t.Fatal("the observation is empty, so the model learns nothing from the call")
	}
	if step.Error != "" {
		t.Fatalf("the step carries an error: %s", step.Error)
	}
	// A real listing must name real entries: the operator's workspace holds the config,
	// the intelligence store and the task list.
	named := 0
	for _, expected := range []string{"aethel_config.json", "intel_shared.json", "tasks.json"} {
		if strings.Contains(step.Result, expected) {
			named++
		}
	}
	if named == 0 {
		t.Fatalf("the observation names no known workspace entry, so the tool did not read it:\n%s", step.Result)
	}

	// A verified read must not poison the run's own bookkeeping.
	if advanced.ConsecutiveToolFailures != 0 {
		t.Fatalf("a verified read counted as a fault: %d", advanced.ConsecutiveToolFailures)
	}
	if len(advanced.DeadLetters) != 0 {
		t.Fatalf("a verified read produced a dead letter: %+v", advanced.DeadLetters)
	}
}

// TestProfileAllowlistMatchesWhatTheGuardPermits is the composition contract between
// three layers that are each tested alone: the profile's tool allowlist, the guard's
// capability mapping, and the policy engine's decision.
func TestProfileAllowlistMatchesWhatTheGuardPermits(t *testing.T) {
	harness := newCompositionHarness(t)

	for _, profileID := range []string{"researcher", "analyst", "developer", "sphere_workspace"} {
		capabilities := agent.ProfileCapabilities(profileID)
		if len(capabilities) == 0 {
			t.Errorf("profile %s declares no capabilities", profileID)
			continue
		}
		allowed := map[string]bool{}
		for _, capability := range capabilities {
			allowed[string(capability)] = true
		}
		// Every tool the profile advertises must map to a capability it holds, which
		// the composition invariant also asserts; here it is checked through the real
		// guard rather than the catalog.
		for _, tool := range agent.ProfileToolBaseline(profileID) {
			report := harness.guard.Scan(tool, `{}`)
			if report.Capability == "" {
				continue
			}
			if !allowed[string(report.Capability)] {
				t.Errorf("profile %s advertises %q but does not hold %s", profileID, tool, report.Capability)
			}
		}
	}
}

// TestReadOnlyToolIsReachableForEveryProfileThatShouldHaveIt asserts the allowlist is
// not accidentally empty for the profiles an operator would expect to inspect a
// workspace with.
func TestReadOnlyToolIsReachableForEveryProfileThatShouldHaveIt(t *testing.T) {
	harness := newCompositionHarness(t)
	report := harness.guard.Scan("fs_list_dir", `{"path":"."}`)
	if report.Capability != security.CapFsRead {
		t.Fatalf("fs_list_dir maps to %q, so the read path is misclassified", report.Capability)
	}
	// Profiles whose description implies filesystem work must hold fs.read. analyst and
	// case_worker deliberately do not: they work on canonical intelligence records, and
	// the composition invariant already proves they advertise no filesystem tool.
	for _, profileID := range []string{"researcher", "developer", "sphere_workspace", "global_watch_operator"} {
		holds := false
		for _, capability := range agent.ProfileCapabilities(profileID) {
			if capability == security.CapFsRead {
				holds = true
				break
			}
		}
		if !holds {
			t.Errorf("profile %s cannot read the workspace, so it cannot inspect evidence", profileID)
		}
	}
}

// lastToolStep returns the newest tool step of a run.
func lastToolStep(t *testing.T, run agent.AgentRun) agent.RunStep {
	t.Helper()
	for index := len(run.Steps) - 1; index >= 0; index-- {
		if run.Steps[index].Kind == agent.RunStepTool {
			return run.Steps[index]
		}
	}
	t.Fatalf("the run has no tool step: %+v", run.Steps)
	return agent.RunStep{}
}

// TestRealToolFaultDoesNotAbortTheRun is the operator's original complaint, verified
// through the real composition instead of a stub skill.
//
// The operator reported that a failing read or write aborted the task mid-way. This
// drives a real, registered, real-filesystem tool into a genuine failure and asserts
// that the run survives it: the fault becomes a classified observation with a recovery
// path, the streak is counted, and no dead letter is produced.
func TestRealToolFaultDoesNotAbortTheRun(t *testing.T) {
	harness := newCompositionHarness(t)

	run, err := harness.engine.Create(agent.CreateRunRequest{
		Objective:     "Prüfe ein Verzeichnis, das nicht existiert",
		ProfileID:     "researcher",
		Mode:          "chat_agent",
		MaxAgentTurns: 8,
		Steps:         []agent.RunStep{{Kind: agent.RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := harness.engine.Start(run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatal(err)
	}

	// A real path that genuinely does not exist, so the tool fails for real.
	if _, err := harness.engine.AppendAgentToolSteps(run.ID, []agent.AgentToolCall{{
		ID:        "call_missing",
		Name:      "fs_list_dir",
		Arguments: json.RawMessage(`{"path":"dieses-verzeichnis-gibt-es-nicht"}`),
	}}); err != nil {
		t.Fatalf("queueing the read failed: %v", err)
	}

	advanced, err := harness.engine.Advance(run.ID, harness.policy, harness.registry)
	if err != nil {
		t.Fatalf("a failing read returned an infrastructure error instead of an observation: %v", err)
	}
	if advanced.Status != agent.RunRunning {
		t.Fatalf("a single failing read stopped the run: %s", advanced.Status)
	}
	step := lastToolStep(t, advanced)
	if step.Status != agent.StepVerified {
		t.Fatalf("the fault is not a durable observation: %+v", step)
	}
	for _, marker := range []string{"TOOL_ERROR", "fault_class:", "recovery:", "fs_list_dir"} {
		if !strings.Contains(step.Result, marker) {
			t.Errorf("the fault envelope is missing %q:\n%s", marker, step.Result)
		}
	}
	if advanced.ConsecutiveToolFailures != 1 {
		t.Errorf("the fault was not counted: %d", advanced.ConsecutiveToolFailures)
	}
	if len(advanced.DeadLetters) != 0 || advanced.FailureReason != "" {
		t.Errorf("a recoverable read fault was treated as terminal: dead=%d reason=%q",
			len(advanced.DeadLetters), advanced.FailureReason)
	}
}

// TestRealToolFaultStreakPausesInsteadOfFailing drives the same real tool into the
// streak bound and asserts the run parks for review rather than dying — the difference
// between "the task was not completed" and "the task was destroyed".
func TestRealToolFaultStreakPausesInsteadOfFailing(t *testing.T) {
	harness := newCompositionHarness(t)

	run, err := harness.engine.Create(agent.CreateRunRequest{
		Objective:     "Wiederhole einen fehlschlagenden Leseversuch",
		ProfileID:     "researcher",
		Mode:          "chat_agent",
		MaxAgentTurns: 16,
		Steps:         []agent.RunStep{{Kind: agent.RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := harness.engine.Start(run.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatal(err)
	}

	previousFailures := 0
	var final agent.AgentRun
	for attempt := 0; attempt < 12; attempt++ {
		if _, err := harness.engine.AppendAgentToolSteps(run.ID, []agent.AgentToolCall{{
			ID:        "call_streak_" + strings.Repeat("x", attempt+1),
			Name:      "fs_list_dir",
			Arguments: json.RawMessage(`{"path":"fehlt-` + strings.Repeat("y", attempt+1) + `"}`),
		}}); err != nil {
			t.Fatalf("queueing attempt %d failed: %v", attempt, err)
		}
		current, advanceErr := harness.engine.Advance(run.ID, harness.policy, harness.registry)
		if advanceErr != nil {
			t.Fatalf("attempt %d returned an infrastructure error: %v", attempt, advanceErr)
		}
		final = current
		if current.Status == agent.RunPaused {
			break
		}
		if current.Status != agent.RunRunning {
			t.Fatalf("attempt %d left the run in %s; a fault streak must pause, never fail", attempt, current.Status)
		}
		// A verified read would reset the streak, which would make the bound unreachable.
		if current.ConsecutiveToolFailures < previousFailures {
			t.Fatalf("the fault streak reset without a verified success: %d then %d",
				previousFailures, current.ConsecutiveToolFailures)
		}
		previousFailures = current.ConsecutiveToolFailures
	}
	if final.Status != agent.RunPaused {
		t.Fatalf("the fault streak never paused the run; it ended in %s with %d faults",
			final.Status, final.ConsecutiveToolFailures)
	}
	if len(final.DeadLetters) != 0 {
		t.Fatalf("pausing a fault streak produced dead letters: %+v", final.DeadLetters)
	}
	// A paused run must still be resumable, so nothing the agent achieved is lost.
	if _, err := harness.engine.Start(run.ID); err != nil {
		t.Fatalf("the paused run could not be resumed: %v", err)
	}
}
