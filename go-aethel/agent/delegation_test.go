package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"go-aethel/security"
	"go-aethel/skills"
)

func installDelegationState(t *testing.T) {
	t.Helper()
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, skills.NewSkillRegistry())
	// Creating a real child run is an operator-visible external effect. The E2E
	// tests below run in the operator's explicit full-access mode; the
	// approval gate itself is asserted separately.
	state.policy.SetMode(security.PermissionModeFullAccess)
}

func delegationToolCall(id, objective, profile string) string {
	return toolCallStream(id, DelegationToolName,
		mustJSON(map[string]string{"objective": objective, "profile_id": profile, "title": "Teilauftrag"}))
}

func TestDelegationCreatesANarrowerVerifiedChildRun(t *testing.T) {
	installDelegationState(t)
	script := &scriptedChatHandler{answers: []string{
		// Parent turn 0: delegate one self-contained sub-objective.
		delegationToolCall("call_delegate", "Fasse die drei Kernpunkte der Lage zusammen.", "analyst"),
		// Child turn 0: deliver a verified report.
		textStream("Ergebnis: drei Kernpunkte identifiziert. Keine offenen Fehler."),
		// Parent turn 1: deliver the final report.
		textStream("Ergebnis: Der Teilauftrag ist abgeschlossen; die drei Kernpunkte liegen vor."),
	}}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	parent, err := state.runs.Create(CreateRunRequest{
		Objective:           "Koordiniere die Analyse und delegiere Teilaufgaben.",
		ProfileID:           "aethel_runtime",
		ModelID:             "deepseek/deepseek-flash",
		OrchestratorModelID: "deepseek/deepseek-flash",
		Mode:                "chat_agent",
		MaxAgentTurns:       8,
		Steps:               []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.runs.Start(parent.ID); err != nil {
		t.Fatal(err)
	}
	DriveChatAgentRun(parent.ID, false)

	final, _ := state.runs.Get(parent.ID)
	if final.Status != RunCompleted {
		t.Fatalf("parent did not complete: %s (%q)", final.Status, final.FinalReport)
	}
	if len(final.DelegatedRunIDs) != 1 {
		t.Fatalf("parent did not record exactly one delegated run: %+v", final.DelegatedRunIDs)
	}
	childID := final.DelegatedRunIDs[0]
	child, ok := state.runs.Get(childID)
	if !ok {
		t.Fatal("the delegated child run is not durable")
	}
	if child.ParentRunID != parent.ID {
		t.Fatalf("child is not linked to its parent: %q", child.ParentRunID)
	}
	if child.DelegationDepth != 1 {
		t.Fatalf("child delegation depth is %d, want 1", child.DelegationDepth)
	}
	if child.ProfileID != "analyst" {
		t.Fatalf("child did not receive the requested profile: %q", child.ProfileID)
	}
	if child.ProfileID == final.ProfileID {
		t.Fatal("the sub-agent inherited the parent profile instead of the narrower one")
	}
	if child.Status != RunCompleted {
		t.Fatalf("child did not complete: %s", child.Status)
	}
	if child.MaxAgentTurns != maximumDelegatedTurns || child.CostBudgetUSD > delegatedRunBudgetUSD {
		t.Fatalf("child budget is not bounded: turns=%d budget=%.2f", child.MaxAgentTurns, child.CostBudgetUSD)
	}

	var delegationStep *RunStep
	for index := range final.Steps {
		if final.Steps[index].ToolName == DelegationToolName {
			delegationStep = &final.Steps[index]
		}
	}
	if delegationStep == nil || delegationStep.Status != StepVerified || delegationStep.Error != "" {
		t.Fatalf("the delegation step is not verified: %+v", delegationStep)
	}
	for _, marker := range []string{"DELEGATED_RESULT", "status: completed", "verified_tool_effects:", "Kernpunkte identifiziert"} {
		if !strings.Contains(delegationStep.Result, marker) {
			t.Fatalf("delegation result is missing %q: %s", marker, delegationStep.Result)
		}
	}
}

func TestDelegationRejectsPrivilegedProfiles(t *testing.T) {
	installDelegationState(t)
	for _, profile := range []string{"operator", "developer", "browser_operator", "sphere_workspace", "personal_assistant", "aethel_runtime"} {
		engine, _, _ := newHardeningEngine(t)
		run := startAgentRun(t, engine, mustPolicy(t), skills.NewSkillRegistry(), "aethel_runtime", "Koordiniere Teilaufgaben")
		step := RunStep{ID: "step_d", Kind: RunStepTool, ToolName: DelegationToolName, ToolCallID: "call_d",
			ToolArgs: json.RawMessage(mustJSON(map[string]string{"objective": "Fasse die Kernpunkte zusammen.", "profile_id": profile}))}
		if _, err := parseDelegationRequest(step, engine); err == nil {
			t.Fatalf("privileged profile %q was accepted for a sub-agent", profile)
		}
		_ = run
	}
	for profile := range delegatableProfiles {
		engine, _, _ := newHardeningEngine(t)
		step := RunStep{ID: "step_d", Kind: RunStepTool, ToolName: DelegationToolName, ToolCallID: "call_d",
			ToolArgs: json.RawMessage(mustJSON(map[string]string{"objective": "Fasse die Kernpunkte zusammen.", "profile_id": profile}))}
		if _, err := parseDelegationRequest(step, engine); err != nil {
			t.Fatalf("permitted profile %q was rejected: %v", profile, err)
		}
	}
}

func TestDelegationCannotRecurseAndIsBounded(t *testing.T) {
	installDelegationState(t)
	engine, _, _ := newHardeningEngine(t)
	child := startAgentRun(t, engine, mustPolicy(t), skills.NewSkillRegistry(), "aethel_runtime", "Kindlauf")
	child.DelegationDepth = 1
	step := RunStep{ID: "step_r", Kind: RunStepTool, ToolName: DelegationToolName, ToolCallID: "call_r",
		ToolArgs: json.RawMessage(mustJSON(map[string]string{"objective": "Noch ein Teilziel bearbeiten.", "profile_id": "analyst"}))}
	if _, _, err := executeDelegationStep(engine, child, step); err == nil {
		t.Fatal("a delegated sub-agent was allowed to delegate again")
	}

	saturated := startAgentRun(t, engine, mustPolicy(t), skills.NewSkillRegistry(), "aethel_runtime", "Elternlauf")
	saturated.DelegatedRunIDs = make([]string, maximumDelegatedChildren)
	for index := range saturated.DelegatedRunIDs {
		saturated.DelegatedRunIDs[index] = "run_existing"
	}
	if _, _, err := executeDelegationStep(engine, saturated, step); err == nil {
		t.Fatal("the delegation child cap was not enforced")
	}
}

func TestDelegationRequiresACompleteObjective(t *testing.T) {
	installDelegationState(t)
	engine, _, _ := newHardeningEngine(t)
	run := startAgentRun(t, engine, mustPolicy(t), skills.NewSkillRegistry(), "aethel_runtime", "Koordiniere Teilaufgaben")
	for _, args := range []string{
		`{"profile_id":"analyst"}`,
		`{"objective":"kurz","profile_id":"analyst"}`,
		`{"objective":"Fasse die Kernpunkte der Lage zusammen.","profile_id":""}`,
		`{"objective":"Fasse die Kernpunkte der Lage zusammen."}`,
	} {
		step := RunStep{ID: "step_q", Kind: RunStepTool, ToolName: DelegationToolName, ToolCallID: "call_q", ToolArgs: json.RawMessage(args)}
		if _, err := parseDelegationRequest(step, engine); err == nil {
			t.Fatalf("incomplete delegation request was accepted: %s", args)
		}
	}
	_ = run
}

func TestParkedDelegationIsNeverReportedAsSuccess(t *testing.T) {
	installDelegationState(t)
	// The child answers with an interim statement only, so it exhausts its
	// correction budget and parks itself for operator review.
	script := &scriptedChatHandler{answers: []string{
		delegationToolCall("call_delegate", "Fasse die drei Kernpunkte der Lage zusammen.", "analyst"),
		textStream("Ich werde jetzt die Kernpunkte zusammenfassen."),
	}}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	parent, err := state.runs.Create(CreateRunRequest{
		Objective:           "Koordiniere die Analyse und delegiere Teilaufgaben.",
		ProfileID:           "aethel_runtime",
		ModelID:             "deepseek/deepseek-flash",
		OrchestratorModelID: "deepseek/deepseek-flash",
		Mode:                "chat_agent",
		MaxAgentTurns:       6,
		Steps:               []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.runs.Start(parent.ID); err != nil {
		t.Fatal(err)
	}
	DriveChatAgentRun(parent.ID, false)

	final, _ := state.runs.Get(parent.ID)
	if len(final.DelegatedRunIDs) != 1 {
		t.Fatalf("expected one delegated run: %+v", final.DelegatedRunIDs)
	}
	child, _ := state.runs.Get(final.DelegatedRunIDs[0])
	if child.Status != RunPaused {
		t.Fatalf("an interim-only sub-agent did not park itself: %s", child.Status)
	}
	var delegationStep *RunStep
	for index := range final.Steps {
		if final.Steps[index].ToolName == DelegationToolName {
			delegationStep = &final.Steps[index]
		}
	}
	if delegationStep == nil {
		t.Fatal("the delegation step is missing")
	}
	if !strings.Contains(delegationStep.Result, "TOOL_ERROR") {
		t.Fatalf("a parked sub-agent was reported as a result: %s", delegationStep.Result)
	}
	if !strings.Contains(delegationStep.Result, "parked for operator review") {
		t.Fatalf("the parked state is not explained: %s", delegationStep.Result)
	}
	if !strings.Contains(delegationStep.Result, "child_run_id:") {
		t.Fatalf("the parked sub-run is not identifiable: %s", delegationStep.Result)
	}
}

func TestDelegationToolFailsClosedOutsideTheEngine(t *testing.T) {
	if _, err := (&DelegateObjectiveSkill{}).Execute(json.RawMessage(`{}`)); err == nil {
		t.Fatal("the delegation skill executed outside the run engine")
	}
}

func TestDelegationToolIsApprovalGatedAndProfileChecked(t *testing.T) {
	guard := security.NewSecurityGuard()
	report := guard.Scan(DelegationToolName, `{"objective":"x","profile_id":"analyst"}`)
	if report.Capability != security.CapCodexHandoff {
		t.Fatalf("delegation uses an unexpected capability: %s", report.Capability)
	}
	if report.RiskLevel != security.RiskModerate {
		t.Fatalf("delegation is not approval-gated: %s", report.RiskLevel)
	}
	escalation := guard.Scan(DelegationToolName, `{"objective":"x","profile_id":"operator"}`)
	if escalation.RiskLevel != security.RiskHigh || len(escalation.Threats) == 0 {
		t.Fatalf("a privileged delegation target was not flagged: %+v", escalation)
	}
}

func TestDelegationReachableOnlyFromOrchestratorProfiles(t *testing.T) {
	for _, profileID := range []string{"aethel_runtime", "developer"} {
		tools := toolAllowlistForRun(AgentRun{ProfileID: profileID, Objective: "Koordiniere Teilaufgaben"})
		if !containsString(tools, DelegationToolName) {
			t.Errorf("%s cannot reach delegation", profileID)
		}
		allowed := false
		for _, capability := range ProfileCapabilities(profileID) {
			allowed = allowed || capability == security.CapCodexHandoff
		}
		if !allowed {
			t.Errorf("%s advertises delegation but does not hold the capability", profileID)
		}
	}
	for _, profileID := range []string{"sphere_workspace", "researcher", "analyst", "collector", "global_watch_operator", "browser_operator", "operator"} {
		tools := toolAllowlistForRun(AgentRun{ProfileID: profileID, Objective: "Koordiniere Teilaufgaben"})
		if containsString(tools, DelegationToolName) {
			t.Errorf("%s must not delegate", profileID)
		}
		for _, capability := range ProfileCapabilities(profileID) {
			if capability == security.CapCodexHandoff {
				t.Errorf("%s must not hold the delegation capability", profileID)
			}
		}
	}
}

func TestDelegationBoundsAreDocumentedConstants(t *testing.T) {
	if maximumDelegatedChildren < 1 || maximumDelegatedChildren > 8 {
		t.Fatalf("delegation fan-out is outside the safety boundary: %d", maximumDelegatedChildren)
	}
	if maximumDelegatedTurns < 4 || maximumDelegatedTurns > 32 {
		t.Fatalf("delegated turn budget is outside the safety boundary: %d", maximumDelegatedTurns)
	}
	if delegatedRunBudgetUSD <= 0 || delegatedRunBudgetUSD > 2 {
		t.Fatalf("delegated cost budget is outside the safety boundary: %.2f", delegatedRunBudgetUSD)
	}
	if delegatedRunTimeout <= 0 {
		t.Fatal("delegated wall-clock budget must be positive")
	}
}
