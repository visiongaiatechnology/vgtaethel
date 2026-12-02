package agent

// Tool-argument validation must reject a call before the skill runs and name the field the
// model has to repair. These tests pin the JSON-Schema subset and the execution boundary.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
	"go-aethel/skills"
)

func stringSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path":      map[string]interface{}{"type": "string", "minLength": 1},
			"recursive": map[string]interface{}{"type": "boolean"},
			"max_bytes": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 1024},
			"mode":      map[string]interface{}{"type": "string", "enum": []string{"read", "stat"}},
			"type":      map[string]interface{}{"type": "string"},
			"tags":      map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "maxItems": 2},
		},
		"required":             []string{"path"},
		"additionalProperties": false,
	}
}

func TestValidateToolArguments(t *testing.T) {
	schema := stringSchema()
	valid := []string{
		`{"path":"a.txt"}`,
		`{"path":"a.txt","recursive":true,"max_bytes":10,"mode":"read","tags":["x"]}`,
		`{"path":"äöü","max_bytes":1024}`,
	}
	for _, payload := range valid {
		if err := ValidateToolArguments(schema, json.RawMessage(payload)); err != nil {
			t.Fatalf("valid payload %s was rejected: %v", payload, err)
		}
	}

	invalid := []struct {
		payload string
		want    string
	}{
		{`{}`, "path is required"},
		{`{"path":7}`, "expected a string"},
		{`{"path":"a","mode":"write"}`, "not one of the allowed values"},
		{`{"path":"a","extra":true}`, "unexpected field"},
		{`{"path":"a","max_bytes":0}`, "at least 1"},
		{`{"path":"a","max_bytes":2048}`, "at most 1024"},
		{`{"path":"a","max_bytes":1.5}`, "expected an integer"},
		{`{"path":"a","tags":["x","y","z"]}`, "at most 2 items"},
		{`{"path":"a","tags":[1]}`, "expected a string"},
		{`{"path":"a","recursive":"yes"}`, "expected a boolean"},
		{`{"path":""}`, "at least 1 characters"},
		{`{"path":"a"} trailing`, "not valid JSON"},
		{`[]`, "expected an object"},
	}
	for _, testCase := range invalid {
		err := ValidateToolArguments(schema, json.RawMessage(testCase.payload))
		if err == nil {
			t.Fatalf("invalid payload %s was accepted", testCase.payload)
		}
		if !strings.Contains(err.Error(), testCase.want) {
			t.Fatalf("payload %s failed with %q, want %q", testCase.payload, err.Error(), testCase.want)
		}
	}
}

func TestValidateToolArgumentsWithoutSchema(t *testing.T) {
	if err := ValidateToolArguments(nil, json.RawMessage(`{"anything":1}`)); err != nil {
		t.Fatalf("a tool without a schema was blocked: %v", err)
	}
	if err := ValidateToolArguments(map[string]interface{}{}, nil); err != nil {
		t.Fatalf("an empty schema blocked empty arguments: %v", err)
	}
	if err := ValidateToolArguments(stringSchema(), json.RawMessage(`   `)); err == nil {
		t.Fatal("empty arguments satisfied a schema with required fields")
	}
}

type schemaCheckingSkill struct {
	schema map[string]interface{}
	calls  int
}

func (skill *schemaCheckingSkill) Name() string                       { return "fs_read_file" }
func (skill *schemaCheckingSkill) Description() string                { return "schema boundary test double" }
func (skill *schemaCheckingSkill) Parameters() map[string]interface{} { return skill.schema }
func (skill *schemaCheckingSkill) RiskLevel() security.RiskLevel      { return security.RiskSafe }
func (skill *schemaCheckingSkill) Execute(json.RawMessage) (string, error) {
	skill.calls++
	return `{"status":"ok"}`, nil
}

func TestInvalidArgumentsNeverReachTheSkill(t *testing.T) {
	root := t.TempDir()
	policy := security.NewPolicyEngine(
		security.NewSecurityGuard(),
		security.NewLeaseManager(filepath.Join(root, "leases.json")),
		security.NewAuditLogger(filepath.Join(root, "audit.json")),
	)
	skill := &schemaCheckingSkill{schema: stringSchema()}
	registry := skills.NewSkillRegistry()
	registry.Register(skill)
	profile := defaultAgentProfiles()["developer"]

	step := RunStep{Kind: RunStepTool, ToolName: "fs_read_file", ToolArgs: json.RawMessage(`{}`), ToolCallID: "call_1"}
	result, waiting, err := executeRunStep(step, AgentRun{}, profile, policy, registry, nil)
	if err == nil || waiting || result != "" {
		t.Fatalf("an invalid call was executed: result=%q waiting=%t err=%v", result, waiting, err)
	}
	fault, ok := asToolFault(err)
	if !ok || fault.class != FaultInvalidArguments {
		t.Fatalf("invalid arguments got fault class %v, want %s", err, FaultInvalidArguments)
	}
	if !fault.recoverable {
		t.Fatal("an agent-issued invalid-argument fault must be recoverable")
	}
	if skill.calls != 0 {
		t.Fatalf("the skill ran %d time(s) despite invalid arguments", skill.calls)
	}
	if hint := recoveryHint(FaultInvalidArguments); !strings.Contains(hint, "NOT executed") {
		t.Fatalf("the recovery hint does not tell the model the tool was not executed: %q", hint)
	}

	// The repaired call reaches the skill.
	repaired := RunStep{Kind: RunStepTool, ToolName: "fs_read_file", ToolArgs: json.RawMessage(`{"path":"a.txt"}`), ToolCallID: "call_2"}
	result, waiting, err = executeRunStep(repaired, AgentRun{}, profile, policy, registry, nil)
	if err != nil || waiting || !strings.Contains(result, "ok") || skill.calls != 1 {
		t.Fatalf("repaired call did not reach the skill: result=%q waiting=%t err=%v calls=%d", result, waiting, err, skill.calls)
	}
}
