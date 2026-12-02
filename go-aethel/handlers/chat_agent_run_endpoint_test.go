// STATUS: DIAMANT VGT SUPREME
package handlers

// CHAT AGENT RUN ENDPOINT
//
// HandleChatAgentRuns is the entry point for "control everything from the chat": it is
// what turns a chat request into a durable agent run, choosing the profile, the model,
// the run mode and the workspace directives. Of the 120 handler entry points in this
// package, 97 are referenced by no test at all — this is the one the operator's stated
// goal runs through.
//
// These tests drive the real handler with a real provider registry and a real run
// engine. No provider key is needed: the handler's validation path resolves a
// registered model and never contacts a vendor.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-aethel/agent"
	"go-aethel/provider"
	"go-aethel/security"
	"go-aethel/skills"
)

// chatRunState installs an appState whose engines are real and whose files are
// temporary, and returns it.
func chatRunState(t *testing.T) *appState {
	t.Helper()
	directory := t.TempDir()
	engine := agent.NewRunEngine(filepath.Join(directory, "runs.json"))
	registry := skills.NewSkillRegistry()
	policy := security.NewPolicyEngine(security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(directory, "leases.json")),
		security.NewAuditLogger(filepath.Join(directory, "audit.json")))
	providers := provider.NewProviderRegistry()

	previous := state
	state = &appState{
		runs:      engine,
		providers: providers,
		policy:    policy,
		skills:    registry,
	}
	// The worker the handler starts reads the agent runtime, so it has to exist for
	// the request to be driven rather than dropped. Without it the worker would fault
	// on the first state read — which the recovery path now survives, but the run
	// would never progress.
	agent.InitState(engine, policy, registry, providers,
		security.NewAuditLogger(filepath.Join(directory, "agent-audit.json")),
		func() string { return "test-key" })
	t.Cleanup(func() {
		// The handler starts the worker as a detached goroutine. Cancelling every run
		// and waiting for the worker to observe the terminal state keeps it from
		// writing into the temporary directory while t.TempDir removes it — which
		// showed up as "the directory is not empty" during cleanup.
		for _, run := range engine.List() {
			if run.Status == agent.RunRunning || run.Status == agent.RunQueued {
				_, _ = engine.Cancel(run.ID)
			}
		}
		waitForWorkersToStop(t, engine)
		state = previous
	})
	return state
}

// waitForWorkersToStop blocks until no detached chat-agent worker is running and no run
// is still active, or the deadline passes. The bound keeps a genuinely stuck worker from
// hanging the suite.
//
// Checking the run status alone was not a join: the worker removes itself from
// agent.ActiveChatAgentWorkers only after its durable writes are done, so a run that
// already reported a terminal status could still write into the temp directory while
// t.TempDir was being removed — the intermittent "the directory is not empty" failure.
func waitForWorkersToStop(t *testing.T, engine *agent.RunEngine) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		runsActive := false
		for _, run := range engine.List() {
			if run.Status == agent.RunRunning || run.Status == agent.RunQueued {
				runsActive = true
				break
			}
		}
		if !runsActive && agent.ActiveChatAgentWorkers() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Logf("a worker was still active when the test ended (runs=%d workers=%d); the run was cancelled",
		countActiveRuns(engine), agent.ActiveChatAgentWorkers())
}

func countActiveRuns(engine *agent.RunEngine) int {
	active := 0
	for _, run := range engine.List() {
		if run.Status == agent.RunRunning || run.Status == agent.RunQueued {
			active++
		}
	}
	return active
}

// registeredModelID returns a model the real registry knows, so the handler's
// validation path is exercised rather than short-circuited.
func registeredModelID(t *testing.T) string {
	t.Helper()
	registry := provider.NewProviderRegistry()
	models := registry.PublicModels()
	if len(models) == 0 {
		t.Fatal("the provider registry exposes no models, so this test cannot run")
	}
	for _, model := range models {
		if id, ok := model["id"].(string); ok && id != "" {
			return id
		}
	}
	t.Fatal("no model entry carries an id")
	return ""
}

func postChatRun(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/agent", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	HandleChatAgentRuns(recorder, request)
	return recorder
}

func TestChatRunRejectsNonPostMethods(t *testing.T) {
	chatRunState(t)
	request := httptest.NewRequest(http.MethodGet, "/v1/chat/agent", nil)
	recorder := httptest.NewRecorder()
	HandleChatAgentRuns(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET returned %d, want 405", recorder.Code)
	}
}

func TestChatRunRejectsMalformedAndUnknownPayloads(t *testing.T) {
	chatRunState(t)
	cases := []struct {
		name string
		body string
	}{
		{"not json", `{`},
		{"empty body", ``},
		{"unknown field", `{"objective":"x","model_id":"y","unexpected_field":true}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := postChatRun(t, testCase.body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("payload %s returned %d, want 400", testCase.name, recorder.Code)
			}
		})
	}
}

func TestChatRunRejectsAnUnregisteredModel(t *testing.T) {
	chatRunState(t)
	recorder := postChatRun(t, `{"objective":"Test","model_id":"vendor/does-not-exist"}`)
	if recorder.Code == http.StatusOK || recorder.Code == http.StatusCreated {
		t.Fatalf("an unregistered model was accepted: %d %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "registered") {
		t.Logf("rejection message: %s", strings.TrimSpace(recorder.Body.String()))
	}
}

// TestChatRunCreatesADurableRun is the central contract: a chat request becomes a
// durable run with the requested mode, and the operator can then see it.
func TestChatRunCreatesADurableRun(t *testing.T) {
	app := chatRunState(t)
	modelID := registeredModelID(t)

	payload, err := json.Marshal(map[string]interface{}{
		"objective": "Prüfe den Workspace und berichte",
		"model_id":  modelID,
		"messages":  []map[string]string{{"role": "user", "content": "Prüfe den Workspace"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	recorder := postChatRun(t, string(payload))
	if recorder.Code != http.StatusOK && recorder.Code != http.StatusCreated {
		t.Fatalf("a valid chat run was rejected: %d %s", recorder.Code, recorder.Body.String())
	}
	runs := app.runs.List()
	if len(runs) != 1 {
		t.Fatalf("the request created %d runs, want 1", len(runs))
	}
	run := runs[0]
	if run.Objective != "Prüfe den Workspace und berichte" {
		t.Errorf("objective was not preserved: %q", run.Objective)
	}
	if run.Mode != "chat_agent" {
		t.Errorf("default mode is %q, want chat_agent", run.Mode)
	}
	if run.ProfileID == "" {
		t.Error("the run carries no profile, so the agent has no authority boundary")
	}
	if run.ModelID != modelID {
		t.Errorf("model is %q, want %q", run.ModelID, modelID)
	}
	if run.MaxAgentTurns <= 0 {
		t.Error("the run has no turn budget")
	}
	if len(run.Steps) == 0 {
		t.Error("the run has no plan step, so it cannot be advanced")
	}
}

// TestChatRunCarriesTheVGTModeAndDirectives covers the operator's coding path: the
// mode must survive into the durable run and the workspace directives must be attached,
// because they are what tell the model how to work in a repository.
func TestChatRunCarriesTheVGTModeAndDirectives(t *testing.T) {
	app := chatRunState(t)
	modelID := registeredModelID(t)

	payload, err := json.Marshal(map[string]interface{}{
		"objective":       "Repariere den Parser",
		"model_id":        modelID,
		"mode":            "vgt_code",
		"max_agent_turns": 24,
		"messages":        []map[string]string{{"role": "user", "content": "Repariere den Parser"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	recorder := postChatRun(t, string(payload))
	if recorder.Code != http.StatusOK && recorder.Code != http.StatusCreated {
		t.Fatalf("a VGT Code run was rejected: %d %s", recorder.Code, recorder.Body.String())
	}
	runs := app.runs.List()
	if len(runs) != 1 {
		t.Fatalf("the request created %d runs", len(runs))
	}
	run := runs[0]
	if run.Mode != "vgt_code" {
		t.Fatalf("mode is %q; the coding path would run as a plain chat", run.Mode)
	}
	if !agent.IsConversationalRunMode(run.Mode) {
		t.Fatalf("mode %q is not drivable by the agent worker, so the run would never progress", run.Mode)
	}
	if !strings.Contains(run.SystemPrompt, agent.VGTCodeWorkspaceDirectives) {
		t.Error("the VGT Code workspace directives are missing, so the model is not told how to work in a repository")
	}
	if run.MaxAgentTurns != 24 {
		t.Errorf("turn budget is %d, want the requested 24", run.MaxAgentTurns)
	}
}

// TestChatRunWithSphereCarriesTheWorkspaceDirectives covers the second mode the operator
// named: a Sphere-aware run must be told how to use the Sphere workspace.
func TestChatRunWithSphereCarriesTheWorkspaceDirectives(t *testing.T) {
	app := chatRunState(t)
	modelID := registeredModelID(t)

	payload, err := json.Marshal(map[string]interface{}{
		"objective":     "Ordne die Dokumente im Sphere-Workspace",
		"model_id":      modelID,
		"sphere_active": true,
		"messages":      []map[string]string{{"role": "user", "content": "Ordne die Dokumente"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	recorder := postChatRun(t, string(payload))
	if recorder.Code != http.StatusOK && recorder.Code != http.StatusCreated {
		t.Fatalf("a Sphere run was rejected: %d %s", recorder.Code, recorder.Body.String())
	}
	runs := app.runs.List()
	if len(runs) != 1 {
		t.Fatalf("the request created %d runs", len(runs))
	}
	run := runs[0]
	if !run.SphereActive {
		t.Error("the run does not record that Sphere is active")
	}
	if !strings.Contains(run.SystemPrompt, agent.SphereWorkspaceDirectives) {
		t.Error("the Sphere workspace directives are missing, so the model is not told how to steer Sphere")
	}
}

// TestChatRunResolvesAProfileForEveryRequest asserts the operator never gets a run
// without an authority boundary, whatever they ask for.
func TestChatRunResolvesAProfileForEveryRequest(t *testing.T) {
	app := chatRunState(t)
	modelID := registeredModelID(t)

	objectives := []string{
		"Recherchiere eine Quelle",
		"Analysiere die Lage",
		"Schreibe ein Skript",
		"Steuere Global Watch",
		"Prüfe den Fall",
	}
	for index, objective := range objectives {
		payload, err := json.Marshal(map[string]interface{}{
			"objective": objective,
			"model_id":  modelID,
			"messages":  []map[string]string{{"role": "user", "content": objective}},
		})
		if err != nil {
			t.Fatal(err)
		}
		recorder := postChatRun(t, string(payload))
		if recorder.Code != http.StatusOK && recorder.Code != http.StatusCreated {
			t.Fatalf("objective %q was rejected: %d %s", objective, recorder.Code, recorder.Body.String())
		}
		_ = index
	}
	runs := app.runs.List()
	if len(runs) != len(objectives) {
		t.Fatalf("%d runs were created for %d objectives", len(runs), len(objectives))
	}
	for _, run := range runs {
		if strings.TrimSpace(run.ProfileID) == "" {
			t.Errorf("run %q has no profile, so the agent has no authority boundary", run.Objective)
		}
		if len(agent.ProfileCapabilities(run.ProfileID)) == 0 {
			t.Errorf("run %q has profile %q, which grants no capabilities", run.Objective, run.ProfileID)
		}
	}
}
