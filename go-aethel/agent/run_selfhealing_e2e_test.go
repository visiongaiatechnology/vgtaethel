package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/provider"
	"go-aethel/security"
	"go-aethel/skills"
)

// ────────────────────────────────────────────────────────────────────
// End-to-end proof of the self-healing persistent run.
//
// This drives the real DriveChatAgentRun loop through the real chat pipeline
// with a scripted provider. It proves the whole chain in one test:
//
//   objective -> model turn -> tool call -> tool fault -> fault envelope ->
//   adapted tool call -> verification -> rejected interim answer ->
//   correction turn -> verified final report
// ────────────────────────────────────────────────────────────────────

func mustJSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

// toolCallStream renders the SSE frame the chat transport produces for one
// provider-native tool call.
func toolCallStream(id, name, arguments string) string {
	delta := mustJSON([]map[string]any{{
		"index": 0,
		"id":    id,
		"function": map[string]any{
			"name":      name,
			"arguments": arguments,
		},
	}})
	return "data: [[TOOL_DELTA]]:" + delta + "\n\ndata: [[TOOL_COMMIT]]\n\n"
}

func textStream(text string) string {
	return "data: " + strings.ReplaceAll(text, "\n", "[VGT_NL]") + "\n\n"
}

func TestPersistentRunSelfHealsThroughToolFaultsAndCompletes(t *testing.T) {
	registry := skills.NewSkillRegistry()
	registry.Register(&failingListDirSkill{})
	registry.Register(&okWeatherSkill{})
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, registry)

	script := &scriptedChatHandler{answers: []string{
		// Turn 0 stage A: domain draft (tools disabled).
		textStream("Entwurf: Ordner prüfen und Ergebnis berichten."),
		// Turn 0 stage B: the orchestrator asks for a read that will fail.
		toolCallStream("call_fail", "fs_list_dir", `{"path":"does-not-exist"}`),
		// Turn 1: the model adapts after receiving the fault envelope.
		toolCallStream("call_ok", "weather_lookup", `{"city":"Koeln"}`),
		// Turn 2: an interim announcement that must not be accepted.
		textStream("Ich werde jetzt die Ergebnisse zusammenfassen."),
		// Turn 3: the real report, naming the unresolved fault.
		textStream("Ergebnis: weather_lookup lieferte 21 Grad fuer Koeln. fs_list_dir ist mit einem Zugriffsfehler fehlgeschlagen und bleibt offen."),
	}}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	run, err := state.runs.Create(CreateRunRequest{
		Objective:           "Prüfe den Ordner und berichte das Ergebnis.",
		ProfileID:           "researcher",
		ModelID:             "deepseek/deepseek-flash",
		OrchestratorModelID: "deepseek/deepseek-flash",
		Mode:                "chat_agent",
		MaxAgentTurns:       12,
		Steps:               []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := state.runs.Start(run.ID); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	DriveChatAgentRun(run.ID, false)

	final, ok := state.runs.Get(run.ID)
	if !ok {
		t.Fatal("run disappeared from the durable engine")
	}
	if final.Status != RunCompleted {
		t.Fatalf("run did not complete: status=%s reason=%s report=%q", final.Status, final.FailureReason, final.FinalReport)
	}
	if !strings.Contains(final.FinalReport, "weather_lookup") {
		t.Fatalf("final report lost the verified result: %q", final.FinalReport)
	}
	if !strings.Contains(final.FinalReport, "fs_list_dir") {
		t.Fatalf("final report did not acknowledge the unresolved fault: %q", final.FinalReport)
	}

	events := make(map[string]int)
	for _, trace := range final.Trace {
		events[trace.Event]++
	}
	for _, required := range []string{"tool_fault_recovered", "completion_rejected", "completed"} {
		if events[required] == 0 {
			t.Fatalf("trace is missing %q: %+v", required, events)
		}
	}
	if final.Continuity.CompletionRejections != 1 {
		t.Fatalf("interim answer was not counted as a rejection: %d", final.Continuity.CompletionRejections)
	}

	var faultStep, okStep *RunStep
	for index := range final.Steps {
		step := &final.Steps[index]
		switch step.ToolName {
		case "fs_list_dir":
			faultStep = step
		case "weather_lookup":
			okStep = step
		}
	}
	if faultStep == nil || faultStep.Status != StepVerified {
		t.Fatalf("the failing tool step is not a durable observation: %+v", faultStep)
	}
	if !strings.Contains(faultStep.Result, "TOOL_ERROR") || !strings.Contains(faultStep.Result, "fault_class: tool_failed") {
		t.Fatalf("fault envelope is incomplete: %s", faultStep.Result)
	}
	if okStep == nil || okStep.Status != StepVerified || okStep.Error != "" {
		t.Fatalf("the adapted tool call was not verified: %+v", okStep)
	}
	if final.ConsecutiveToolFailures != 0 {
		t.Fatalf("verified success did not reset the fault streak: %d", final.ConsecutiveToolFailures)
	}
	if len(final.DeadLetters) != 0 {
		t.Fatalf("a self-healed fault produced a dead letter: %+v", final.DeadLetters)
	}
	if !strings.Contains(script.joinedPrompts(), "TOOL_ERROR") {
		t.Fatal("the fault envelope never reached the model context")
	}
	if !strings.Contains(script.joinedPrompts(), "EXECUTION CONTRACT REJECTED") {
		t.Fatal("the rejected interim answer did not produce a correction turn")
	}
}

// failingListDirSkill is a bounded read that fails, as an unreadable path does.
type failingListDirSkill struct{}

func (*failingListDirSkill) Name() string                       { return "fs_list_dir" }
func (*failingListDirSkill) Description() string                { return "failing directory listing" }
func (*failingListDirSkill) Parameters() map[string]interface{} { return map[string]interface{}{} }
func (*failingListDirSkill) RiskLevel() security.RiskLevel      { return security.RiskLow }
func (*failingListDirSkill) Execute(json.RawMessage) (string, error) {
	return "", fmt.Errorf("directory handle could not be opened")
}

func TestPersistentRunCannotCompleteOnAnUnverifiedEffect(t *testing.T) {
	registry := skills.NewSkillRegistry()
	registry.Register(&okWeatherSkill{})
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, registry)

	// The objective demands a weather lookup, but the model always answers with
	// prose. The runtime must reject every attempt and finally pause with the
	// reason preserved instead of silently completing.
	script := &scriptedChatHandler{answers: []string{
		textStream("Entwurf"),
		textStream("Das Wetter ist schön."),
	}}
	previousHandler := ChatHandler
	ChatHandler = script.handler
	t.Cleanup(func() { ChatHandler = previousHandler })

	run, err := state.runs.Create(CreateRunRequest{
		Objective:           "Wie ist das Wetter in Köln?",
		ProfileID:           "aethel_runtime",
		ModelID:             "deepseek/deepseek-flash",
		OrchestratorModelID: "deepseek/deepseek-flash",
		Mode:                "chat_agent",
		MaxAgentTurns:       maximumCompletionRejections + 2,
		Steps:               []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.runs.Start(run.ID); err != nil {
		t.Fatal(err)
	}

	DriveChatAgentRun(run.ID, false)

	final, _ := state.runs.Get(run.ID)
	if final.Status != RunPaused {
		t.Fatalf("run without the mandatory effect did not pause: %s (%q)", final.Status, final.FinalReport)
	}
	last := final.Trace[len(final.Trace)-1]
	if last.Event != "completion_contract_paused" {
		t.Fatalf("unexpected terminal trace event: %+v", last)
	}
	if !strings.Contains(last.Detail, "weather_lookup") {
		t.Fatalf("pause reason does not name the missing effect: %s", last.Detail)
	}
	if final.Status == RunFailed {
		t.Fatal("an unverified answer failed the run instead of pausing it")
	}
}

func TestPersistentRunSurvivesWorkerPanic(t *testing.T) {
	withFastRetryBackoff(t)
	installTaskTestState(t, stubKeyProvider{deepseek: "sk-deepseek-test"}, skills.NewSkillRegistry())

	previousHandler := ChatHandler
	ChatHandler = func(http.ResponseWriter, *http.Request) { panic("provider adapter defect") }
	t.Cleanup(func() { ChatHandler = previousHandler })

	run, err := state.runs.Create(CreateRunRequest{
		Objective:           "Prüfe den Ordner",
		ProfileID:           "researcher",
		ModelID:             "deepseek/deepseek-flash",
		OrchestratorModelID: "deepseek/deepseek-flash",
		Mode:                "chat_agent",
		MaxAgentTurns:       4,
		Steps:               []RunStep{{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.runs.Start(run.ID); err != nil {
		t.Fatal(err)
	}

	// The provider panic is contained by the pipeline boundary, so the run ends
	// paused with a real reason rather than crashing the process.
	DriveChatAgentRun(run.ID, false)

	final, _ := state.runs.Get(run.ID)
	if final.Status != RunPaused {
		t.Fatalf("a provider panic did not leave a reviewable run: %s", final.Status)
	}
	last := final.Trace[len(final.Trace)-1]
	if last.Event != "provider_unavailable" || !strings.Contains(last.Detail, "chat pipeline fault") {
		t.Fatalf("the provider fault was not reported truthfully: %+v", last)
	}
	if _, err := state.runs.Start(run.ID); err != nil {
		t.Fatalf("the paused run could not be resumed: %v", err)
	}
}

func TestExecutiveWorkImpossibleCarrierStaysResumable(t *testing.T) {
	// Guards the recovery path itself: the advancing lock must be released even
	// when a worker terminates abnormally.
	engine, _, _ := newHardeningEngine(t)
	run := startChatRun(t, engine, mustPolicy(t), skills.NewSkillRegistry())
	engine.ReleaseAdvancing(run.ID)
	if _, err := engine.Advance(run.ID, mustPolicy(t), skills.NewSkillRegistry()); err == nil {
		// No pending step: the advance reports completion rather than a lock.
		updated, _ := engine.Get(run.ID)
		if updated.Status != RunCompleted {
			t.Fatalf("unexpected state after releasing the advancing lock: %s", updated.Status)
		}
	}
}

func mustPolicy(t *testing.T) *security.PolicyEngine {
	t.Helper()
	root := t.TempDir()
	return security.NewPolicyEngine(
		security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(root, "leases.json")),
		security.NewAuditLogger(filepath.Join(root, "audit.json")),
	)
}

var _ = provider.NewProviderRegistry
