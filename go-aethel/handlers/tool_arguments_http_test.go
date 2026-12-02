package handlers

// /v1/tools/execute is the client tool-loop path (the UI executes the tool call the model
// streamed). It must validate arguments with the same subset as the run engine, before a
// policy approval is issued for a call that could never run.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/agent"
	"go-aethel/security"
	"go-aethel/skills"
)

type schemaBoundHTTPTool struct {
	calls int
}

func (*schemaBoundHTTPTool) Name() string        { return "fs_read_file" }
func (*schemaBoundHTTPTool) Description() string { return "schema boundary double" }
func (*schemaBoundHTTPTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{"type": "string", "minLength": 1},
		},
		"required":             []string{"path"},
		"additionalProperties": false,
	}
}
func (*schemaBoundHTTPTool) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (tool *schemaBoundHTTPTool) Execute(json.RawMessage) (string, error) {
	tool.calls++
	return `{"status":"ok"}`, nil
}

func TestToolExecuteValidatesArgumentsBeforeApprovalAndExecution(t *testing.T) {
	previous := state
	root := t.TempDir()
	registry := skills.NewSkillRegistry()
	tool := &schemaBoundHTTPTool{}
	registry.Register(tool)
	state = &appState{
		skills: registry,
		policy: security.NewPolicyEngine(
			security.NewSecurityGuard(),
			security.NewLeaseManager(filepath.Join(root, "leases.json")),
			security.NewAuditLogger(filepath.Join(root, "audit.json")),
		),
	}
	t.Cleanup(func() { state = previous })

	invalid := postJSON(t, handleToolExecute, "/v1/tools/execute", `{"name":"fs_read_file","args":{}}`)
	status := decodeToolStatus(t, invalid)
	if got, _ := status["status"].(string); got != "error" {
		t.Fatalf("invalid arguments returned status %q: %s", got, invalid.Body.String())
	}
	if message, _ := status["error"].(string); !strings.Contains(message, "path is required") {
		t.Fatalf("the failing field is not named: %s", invalid.Body.String())
	}
	if fault, _ := status["fault_class"].(string); fault != string(agent.FaultInvalidArguments) {
		t.Fatalf("fault class = %q, want invalid_arguments", fault)
	}
	if tool.calls != 0 {
		t.Fatalf("the skill ran %d time(s) despite invalid arguments", tool.calls)
	}
	if _, hasApproval := status["approval_token"]; hasApproval {
		t.Fatal("an invalid call created an approval request")
	}

	valid := postJSON(t, handleToolExecute, "/v1/tools/execute", `{"name":"fs_read_file","args":{"path":"a.txt"}}`)
	validStatus := decodeToolStatus(t, valid)
	if got, _ := validStatus["status"].(string); got != "success" {
		t.Fatalf("valid arguments returned %q: %s", got, valid.Body.String())
	}
	if tool.calls != 1 {
		t.Fatalf("valid call reached the skill %d time(s), want 1", tool.calls)
	}
}

// The handler must keep refusing non-object argument payloads before this validator runs.
func TestToolExecuteStillRefusesNonObjectArguments(t *testing.T) {
	previous := state
	registry := skills.NewSkillRegistry()
	registry.Register(&schemaBoundHTTPTool{})
	state = &appState{skills: registry, policy: security.NewPolicyEngine(
		security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(t.TempDir(), "leases.json")),
		security.NewAuditLogger(filepath.Join(t.TempDir(), "audit.json")),
	)}
	t.Cleanup(func() { state = previous })

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/tools/execute", strings.NewReader(`{"name":"fs_read_file","args":[]}`))
	request.Header.Set("Content-Type", "application/json")
	handleToolExecute(recorder, request)
	status := decodeToolStatus(t, recorder)
	if got, _ := status["status"].(string); got != "error" {
		t.Fatalf("array arguments returned %q: %s", got, recorder.Body.String())
	}
	if message, _ := status["error"].(string); !strings.Contains(message, "JSON object") {
		t.Fatalf("the non-object refusal changed: %s", recorder.Body.String())
	}
}
