package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go-aethel/security"
	"go-aethel/skills"
)

func TestHeartbeatKeepsRunLiveWithoutChangingDurableState(t *testing.T) {
	engine, _, _ := newHardeningEngine(t)
	run, err := engine.Create(CreateRunRequest{Objective: "Heartbeat testen", ProfileID: "researcher", Mode: "chat_agent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Start(run.ID); err != nil {
		t.Fatal(err)
	}
	before, _ := engine.Get(run.ID)
	time.Sleep(15 * time.Millisecond)
	stop := engine.StartHeartbeat(run.ID)
	engine.Touch(run.ID)
	stop()
	stop() // the join function must be idempotent
	after, _ := engine.Get(run.ID)
	if !after.HeartbeatAt.After(before.HeartbeatAt) {
		t.Fatalf("heartbeat did not advance the liveness marker: before=%s after=%s", before.HeartbeatAt, after.HeartbeatAt)
	}
	if after.Status != RunRunning || after.AgentTurn != before.AgentTurn {
		t.Fatalf("heartbeat mutated durable run state: %+v", after)
	}
	if !engine.Liveness(run.ID).Equal(after.HeartbeatAt) {
		t.Fatalf("Liveness returned %s instead of the newest signal %s", engine.Liveness(run.ID), after.HeartbeatAt)
	}
	if after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatal("heartbeat must not fabricate a durable state transition")
	}
}

func TestPauseWithReasonPreservesDurableContext(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	run := startChatRun(t, engine, policy, registry)
	appendAgentCall(t, engine, run.ID, "fs_list_dir", `{"path":"keep"}`)
	paused, err := engine.PauseWithReason(run.ID, "provider_unavailable", "Provider unreachable after retries.")
	if err != nil {
		t.Fatal(err)
	}
	if paused.Status != RunPaused {
		t.Fatalf("run was not paused: %s", paused.Status)
	}
	if len(paused.Steps) != 2 || paused.Steps[0].Status != StepVerified || paused.Steps[1].Status != StepPending {
		t.Fatalf("paused run lost its durable progress: %+v", paused.Steps)
	}
	if paused.Trace[len(paused.Trace)-1].Event != "provider_unavailable" {
		t.Fatalf("pause reason was not traced: %+v", paused.Trace[len(paused.Trace)-1])
	}
	if _, err := engine.Start(run.ID); err != nil {
		t.Fatalf("paused run could not be resumed: %v", err)
	}
}

// ────────────────────────────────────────────────────────────────────
// Completion contract
// ────────────────────────────────────────────────────────────────────

func TestCompletionContractRejectsInterimAndUnverifiedAnswers(t *testing.T) {
	plain := AgentRun{Objective: "Ordner pruefen", ProfileID: "researcher", Mode: "chat_agent"}
	cases := []struct {
		name string
		run  AgentRun
		text string
		want bool // true = must be rejected
	}{
		{"empty answer", plain, "   ", true},
		{"promise of future work", plain, "Ich werde jetzt die Datei pruefen.", true},
		{"english promise", plain, "I will now inspect the repository and report back.", true},
		{"trailing colon announcement", plain, "Ich pruefe jetzt die folgenden Dateien:", true},
		{"abandoned tool markup", plain, "<tool_console><tool_call><invoke name=\"fs_list_dir\"></invoke></tool_call></tool_console>", true},
		{"bare success claim", plain, "Die geplante Sequenz wurde vollständig ausgeführt.", true},
		{"concrete result", plain, "Der Ordner enthält 3 Dateien: main.go, app.go, README.md. Ergebnis: keine Auffälligkeiten.", false},
		{"long structured report closing with a next step", plain, strings.Repeat("Analyse der Komponenten und ihrer Abhängigkeiten.\n", 40) + "Als nächstes empfehle ich die Aufteilung.", false},
	}
	for _, test := range cases {
		rejected := agentCompletionRejection(test.run, test.text) != ""
		if rejected != test.want {
			t.Errorf("%s: rejected=%t want=%t (reason: %s)", test.name, rejected, test.want, agentCompletionRejection(test.run, test.text))
		}
	}
}

func TestCompletionContractRequiresVerifiedEffectsAndRepositoryEvidence(t *testing.T) {
	sphere := AgentRun{Objective: "Schreibe im Writer ein Gedicht", SphereActive: true, Mode: "chat_agent"}
	if agentCompletionRejection(sphere, "Hier ist dein Gedicht.") == "" {
		t.Fatal("missing verified writer effect was accepted")
	}
	sphere.Steps = []RunStep{{Kind: RunStepTool, ToolName: "sphere_write_document", Status: StepVerified, Result: "Writer updated"}}
	if reason := agentCompletionRejection(sphere, "Das Gedicht steht im Writer."); reason != "" {
		t.Fatalf("verified writer effect was rejected: %s", reason)
	}

	code := AgentRun{Objective: "Refactore das Modul", Mode: "vgt_code", ProfileID: "developer"}
	if agentCompletionRejection(code, "Ich habe den Code analysiert und werde ihn gleich anpassen.") == "" {
		t.Fatal("coding run without repository evidence was accepted")
	}
	code.Steps = []RunStep{{Kind: RunStepTool, ToolName: "fs_read_file", Status: StepVerified, Result: "package main"}}
	if reason := agentCompletionRejection(code, "Geprueft: main.go enthaelt nur das Paket main. Keine Aenderung erforderlich."); reason != "" {
		t.Fatalf("coding run with repository evidence was rejected: %s", reason)
	}
}

func TestCompletionContractRequiresUnresolvedFaultsToBeNamed(t *testing.T) {
	run := AgentRun{
		Objective: "Ordner pruefen", ProfileID: "researcher", Mode: "chat_agent",
		Steps: []RunStep{
			{Kind: RunStepTool, ToolName: "fs_list_dir", Status: StepVerified, Result: "TOOL_ERROR", Error: "access denied"},
			{Kind: RunStepTool, ToolName: "fs_read_file", Status: StepVerified, Result: "package main"},
		},
	}
	if agentCompletionRejection(run, "Der Ordner wurde gelesen; main.go enthaelt Paket main.") == "" {
		t.Fatal("unresolved tool fault was silently dropped from the report")
	}
	ok := "Der Ordner wurde gelesen. fs_list_dir ist mit 'access denied' fehlgeschlagen; main.go enthaelt Paket main."
	if reason := agentCompletionRejection(run, ok); reason != "" {
		t.Fatalf("explicitly reported fault was rejected: %s", reason)
	}
}

func TestCompletionRejectionBudgetIsBoundedAndDurable(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	run := startChatRun(t, engine, policy, registry)
	for attempt := 1; attempt <= maximumCompletionRejections; attempt++ {
		if granted := engine.RegisterCompletionRejection(run.ID, "interim answer"); !granted {
			t.Fatalf("correction %d/%d was not granted", attempt, maximumCompletionRejections)
		}
	}
	if granted := engine.RegisterCompletionRejection(run.ID, "interim answer"); granted {
		t.Fatal("correction budget was not bounded")
	}
	persisted, _ := engine.Get(run.ID)
	if persisted.Continuity.CompletionRejections != maximumCompletionRejections+1 {
		t.Fatalf("rejection counter is not durable: %d", persisted.Continuity.CompletionRejections)
	}
	reloaded := NewRunEngine(engine.filePath)
	restored, ok := reloaded.Get(run.ID)
	if !ok || restored.Continuity.CompletionRejections != maximumCompletionRejections+1 {
		t.Fatalf("rejection counter did not survive restart: %+v", restored.Continuity.CompletionRejections)
	}
}

func TestInvalidCompletionTextKeepsHistoricalContract(t *testing.T) {
	if !invalidCompletionText("") {
		t.Fatal("empty answer accepted")
	}
	if !invalidCompletionText("Die geplante Sequenz wurde vollständig ausgeführt.") {
		t.Fatal("generic claim accepted")
	}
	if !invalidCompletionText("<tool_console><tool_call></tool_call></tool_console>") {
		t.Fatal("tool markup accepted")
	}
	if invalidCompletionText("Der Ordner enthält 3 Dateien.") {
		t.Fatal("concrete result rejected")
	}
}

// ────────────────────────────────────────────────────────────────────
// Unsafe fallbacks
// ────────────────────────────────────────────────────────────────────

func TestRawAssistantTextIsNeverPromotedToAFileWrite(t *testing.T) {
	result := agentInferenceResult{Text: "Die Datei \"app.go\" enthält die Hauptlogik und sollte aufgeteilt werden."}
	promoteJSONTextToolCallsFallback(&result)
	if len(result.ToolCalls) != 0 {
		t.Fatalf("ordinary prose was promoted to a tool call: %+v", result.ToolCalls)
	}
	if !strings.Contains(result.Text, "app.go") {
		t.Fatal("assistant text was destroyed by the promotion attempt")
	}

	quoted := agentInferenceResult{Text: "\"main.go\" package main\n\nfunc main() {}"}
	promoteJSONTextToolCallsFallback(&quoted)
	if len(quoted.ToolCalls) != 0 {
		t.Fatalf("quoted path plus prose was promoted to a file write: %+v", quoted.ToolCalls)
	}
}

func TestExplicitJSONToolCallIsStillPromoted(t *testing.T) {
	result := agentInferenceResult{Text: `{"name":"fs_read_file","arguments":{"path":"app.go"}}`}
	promoteJSONTextToolCallsFallback(&result)
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].Name != "fs_read_file" {
		t.Fatalf("explicit structured tool call was not promoted: %+v", result)
	}
}

// ────────────────────────────────────────────────────────────────────
// Control surface and policy coverage
// ────────────────────────────────────────────────────────────────────

func TestAethelRuntimeProfileCanSteerEveryDomain(t *testing.T) {
	tools := toolAllowlistForRun(AgentRun{ProfileID: "aethel_runtime", Objective: "Was geht ab"})
	for _, required := range []string{
		"navigate_ui",
		"global_watch_nexus_context", "global_watch_focus", "global_watch_focus_region",
		"shadow_osint_read", "shadow_osint_collect", "shadow_osint_analyze",
		"sphere_write_document", "sphere_manage_trip", "sphere_manage_plan", "sphere_research_capture",
		"intelligence_region_status", "intelligence_explain_score",
		"mail_list_messages", "mail_send_message",
		"web_browser", "market_lookup", "weather_lookup", "media_control",
	} {
		if !containsString(tools, required) {
			t.Errorf("aethel_runtime baseline is missing %q", required)
		}
	}
}

func TestSphereWorkspaceControlsSphereGlobalWatchAndShadow(t *testing.T) {
	tools := toolAllowlistForRun(AgentRun{ProfileID: "sphere_workspace", Objective: "Arbeite im Sphere-Workspace", SphereActive: true})
	for _, required := range []string{
		"navigate_ui", "sphere_write_document", "sphere_manage_trip", "sphere_manage_plan",
		"sphere_research_capture", "sphere_send_to",
		"global_watch_nexus_context", "global_watch_focus_region", "global_watch_time_window",
		"shadow_osint_read", "shadow_osint_collect", "intelligence_region_status",
	} {
		if !containsString(tools, required) {
			t.Errorf("sphere workspace baseline is missing %q", required)
		}
	}
	for _, forbidden := range []string{"sys_exec_cmd", "gui_control", "gui_window_control", "fs_mount_folder"} {
		if containsString(tools, forbidden) {
			t.Errorf("sphere workspace baseline leaked %q", forbidden)
		}
	}
}

func TestEveryAgentReachableToolHasAnExplicitRiskMapping(t *testing.T) {
	guard := security.NewSecurityGuard()
	names := make(map[string]bool)
	for _, capability := range runtimeCapabilities {
		names[capability.Tool] = true
	}
	for _, profile := range defaultAgentProfiles() {
		for _, tool := range profileToolBaseline(profile.ID) {
			names[tool] = true
		}
		for _, tool := range []string{"fs_list_dir", "fs_read_file", "fs_write_file", "fs_mount_folder", "code_cartography", "sys_exec_cmd", "task_set_checklist"} {
			names[tool] = true
		}
	}
	if len(names) < 60 {
		t.Fatalf("catalog unexpectedly small: %d tools", len(names))
	}
	for name := range names {
		report := guard.Scan(name, `{}`)
		if report.Capability == "" {
			t.Errorf("tool %q has no explicit capability mapping and would fall through to the default allow path", name)
		}
	}
}

func TestShadowObjectiveRoutesToCrossDomainRuntime(t *testing.T) {
	request := ChatAgentStartRequest{Objective: "Analysiere die Shadow OSINT Lage"}
	if profile := ResolveChatAgentProfile(request); profile != "aethel_runtime" {
		t.Fatalf("SHADOW objective resolved to %q", profile)
	}
	effects := requiredExecutionEffects(AgentRun{Objective: "Lies den Shadow OSINT Status", ProfileID: "aethel_runtime"})
	if !containsString(effects, "shadow_osint_read") {
		t.Fatalf("SHADOW read is not a verified effect: %+v", effects)
	}
	if containsString(effects, "global_watch_nexus_context") {
		t.Fatalf("SHADOW request was mixed into the world-news context: %+v", effects)
	}
}

func TestSphereMutationIsNotForcedByATopicalMention(t *testing.T) {
	question := requiredExecutionEffects(AgentRun{Objective: "Was kostet ein Flug nach Tokio im Sommer?", ProfileID: "sphere_workspace", SphereActive: true})
	if containsString(question, "sphere_manage_trip") {
		t.Fatalf("a topical question was turned into a mandatory trip mutation: %+v", question)
	}
	request := requiredExecutionEffects(AgentRun{Objective: "Erstelle mir eine Reise nach Japan mit Budget", ProfileID: "sphere_workspace", SphereActive: true})
	if !containsString(request, "sphere_manage_trip") {
		t.Fatalf("an explicit trip request lost its verified effect: %+v", request)
	}
}

func TestShadowSkillsAreRegisteredAndBounded(t *testing.T) {
	registry := skills.NewSkillRegistry()
	registry.Register(&skills.ShadowReadSkill{})
	registry.Register(&skills.ShadowCollectSkill{})
	registry.Register(&skills.ShadowAnalyzeSkill{})

	present := make(map[string]bool)
	for _, raw := range registry.ToToolDefinitions() {
		tool, _ := raw.(map[string]interface{})
		function, _ := tool["function"].(map[string]interface{})
		name, _ := function["name"].(string)
		present[name] = true
		if name == "" {
			t.Fatalf("shadow tool without a name: %+v", function)
		}
		if function["parameters"] == nil {
			t.Fatalf("shadow tool %q exposes no schema", name)
		}
	}
	for _, name := range []string{"shadow_osint_read", "shadow_osint_collect", "shadow_osint_analyze"} {
		if !present[name] {
			t.Fatalf("shadow tool %q is missing", name)
		}
	}

	guard := security.NewSecurityGuard()
	for _, name := range []string{"shadow_osint_read", "shadow_osint_collect", "shadow_osint_analyze"} {
		report := guard.Scan(name, `{}`)
		if report.Capability == "" {
			t.Fatalf("shadow tool %q has no capability mapping", name)
		}
	}
	if report := guard.Scan("shadow_osint_collect", `{}`); report.Capability != security.CapIntelSources {
		t.Fatalf("shadow collection uses the wrong capability: %s", report.Capability)
	}
	if report := guard.Scan("shadow_osint_analyze", `{}`); report.RiskLevel != security.RiskModerate {
		t.Fatalf("shadow analysis is not approval-gated: %s", report.RiskLevel)
	}
}

func TestShadowReadSkillFailsClosedWithoutService(t *testing.T) {
	if _, err := (&skills.ShadowReadSkill{}).Execute(json.RawMessage(`{"view":"status"}`)); err == nil {
		t.Fatal("shadow read without a service did not fail closed")
	}
	if _, err := (&skills.ShadowCollectSkill{}).Execute(json.RawMessage(`{}`)); err == nil {
		t.Fatal("shadow collection without a service did not fail closed")
	}
	if _, err := (&skills.ShadowAnalyzeSkill{}).Execute(json.RawMessage(`{"model_id":"m"}`)); err == nil {
		t.Fatal("shadow analysis without a wired pipeline did not fail closed")
	}
}

func TestIsConversationalRunModeCoversVGTCode(t *testing.T) {
	for _, mode := range []string{"chat_agent", "agent_team", "vgt_code"} {
		if !IsConversationalRunMode(mode) {
			t.Fatalf("%q must be drivable by the chat agent worker", mode)
		}
	}
	if IsConversationalRunMode("scheduled_task") {
		t.Fatal("scheduled tasks must not be drivable by the chat agent worker")
	}
}

func TestOperationalProfileAuthorityMatchesCatalogTools(t *testing.T) {
	profiles := defaultAgentProfiles()
	for _, profileID := range []string{"aethel_runtime", "sphere_workspace", "developer"} {
		profile := profiles[profileID]
		for _, tool := range profileToolBaseline(profileID) {
			report := security.NewSecurityGuard().Scan(tool, `{}`)
			if report.Capability == "" {
				continue
			}
			if !profileAllows(profile, report.Capability) {
				t.Errorf("profile %s advertises %q but cannot execute capability %s", profileID, tool, report.Capability)
			}
		}
	}
}

func TestHeartbeatIntervalIsBelowEveryWatchdog(t *testing.T) {
	if heartbeatInterval >= 30*time.Second {
		t.Fatalf("heartbeat cadence is too slow for the health thresholds: %s", heartbeatInterval)
	}
	if heartbeatInterval <= 0 {
		t.Fatal("heartbeat cadence must be positive")
	}
}

// browserApprovalDouble stands in for the real web_browser tool in the approval tests.
//
// The subject of those tests is the approval gate, not the browser. Registering the
// real skill meant a change to the policy verdict or the step order would have opened a
// browser window on the operator's desktop — which is exactly how eight ChatGPT windows
// appeared during an earlier round. The double carries the same tool name, so the policy
// classifies it identically, and it cannot reach anything.
func browserApprovalDouble() *inertToolDouble {
	return &inertToolDouble{name: "web_browser", risk: security.RiskModerate}
}
