// STATUS: DIAMANT VGT SUPREME
package coder

// VERIFICATION OBSERVATION TEST
//
// The coder session transports the deterministic verification observation to the
// operator surface. These tests prove the projection: a verified go test after the
// last write is PASSED, an edit without a following verification is UNVERIFIED,
// a failed verification is FAILED, read-only sessions are NOT_REQUIRED, and the
// command text transported to the UI is redacted.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/agent"
)

func verificationArgs(t *testing.T, executable string, args ...string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]interface{}{"command": executable, "args": args})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func verificationSteps(t *testing.T, verification *agent.RunStep) []agent.RunStep {
	t.Helper()
	writeArgs, err := json.Marshal(map[string]string{"path": "main.go", "content": "package main"})
	if err != nil {
		t.Fatal(err)
	}
	steps := []agent.RunStep{
		{ID: "step_read", Kind: agent.RunStepTool, ToolName: "fs_read_file", Status: agent.StepVerified, Result: "package main"},
		{ID: "step_write", Kind: agent.RunStepTool, ToolName: "fs_write_file", Status: agent.StepVerified, Result: "main.go written", ToolArgs: writeArgs},
	}
	if verification != nil {
		steps = append(steps, *verification)
	}
	return steps
}

func TestVerificationFromRunClassifiesTheGate(t *testing.T) {
	passed := agent.RunStep{ID: "step_verify", Kind: agent.RunStepTool, ToolName: "sys_exec_cmd", Status: agent.StepVerified, Result: "ok go-aethel/coder", ToolArgs: verificationArgs(t, "go", "test", "./coder")}
	cases := []struct {
		name     string
		steps    []agent.RunStep
		status   string
		required bool
		command  string
	}{
		{"passed", verificationSteps(t, &passed), agent.VerificationPassed, true, "go test ./coder"},
		{"missing", verificationSteps(t, nil), agent.VerificationUnverified, true, ""},
	}
	for _, test := range cases {
		verification := verificationFromRun(agent.AgentRun{Mode: "vgt_code", Steps: test.steps})
		if verification.Status != test.status || verification.Required != test.required {
			t.Errorf("%s: status=%q required=%t, want %q/%t", test.name, verification.Status, verification.Required, test.status, test.required)
		}
		if test.command != "" && verification.Command != test.command {
			t.Errorf("%s: command=%q, want %q", test.name, verification.Command, test.command)
		}
	}

	failed := agent.RunStep{ID: "step_verify", Kind: agent.RunStepTool, ToolName: "sys_exec_cmd", Status: agent.StepFailed, Error: "exit status 1: FAIL", ToolArgs: verificationArgs(t, "go", "test", "./...")}
	verification := verificationFromRun(agent.AgentRun{Mode: "vgt_code", Steps: verificationSteps(t, &failed)})
	if verification.Status != agent.VerificationFailed || !verification.Required {
		t.Fatalf("failed verification projected as %+v", verification)
	}

	readOnly := verificationFromRun(agent.AgentRun{Mode: "vgt_code", Steps: []agent.RunStep{{ID: "step_read", Kind: agent.RunStepTool, ToolName: "fs_read_file", Status: agent.StepVerified, Result: "package main"}}})
	if readOnly.Status != agent.VerificationNotRequired || readOnly.Required {
		t.Fatalf("read-only session must not require verification: %+v", readOnly)
	}

	// Non-coding runs never require verification, even when they write.
	chat := verificationFromRun(agent.AgentRun{Mode: "chat_agent", Steps: verificationSteps(t, nil)})
	if chat.Status != agent.VerificationNotRequired || chat.Required {
		t.Fatalf("non-coding run projected a verification requirement: %+v", chat)
	}
}

func TestVerificationFromRunRedactsCommandArguments(t *testing.T) {
	step := agent.RunStep{ID: "step_verify", Kind: agent.RunStepTool, ToolName: "sys_exec_cmd", Status: agent.StepVerified, Result: "ok", ToolArgs: verificationArgs(t, "go", "test", "-run", "token=super-secret-value")}
	verification := verificationFromRun(agent.AgentRun{Mode: "vgt_code", Steps: verificationSteps(t, &step)})
	if verification.Status != agent.VerificationPassed {
		t.Fatalf("verification status = %q", verification.Status)
	}
	for _, forbidden := range []string{"super-secret-value"} {
		if strings.Contains(verification.Command, forbidden) || strings.Contains(verification.Output, forbidden) {
			t.Fatalf("verification projection leaked %q: command=%q output=%q", forbidden, verification.Command, verification.Output)
		}
	}
}

func TestManagerSyncRecordsTheVerificationObservation(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(filepath.Join(t.TempDir(), "coder_sessions.sealed"))
	session, err := manager.Create(root, "Implement a verified change", "worker-model", "orchestrator-model")
	if err != nil {
		t.Fatal(err)
	}
	run := agent.AgentRun{
		ID: "run_verification", Mode: "vgt_code", Status: agent.RunRunning, AgentTurn: 1,
		Steps: verificationSteps(t, &agent.RunStep{ID: "step_verify", Kind: agent.RunStepTool, ToolName: "sys_exec_cmd", Status: agent.StepVerified, Result: "ok", ToolArgs: verificationArgs(t, "go", "build", "./...")}),
	}
	synced, err := manager.Sync(session.SessionID, run)
	if err != nil {
		t.Fatal(err)
	}
	if synced.Verification.Status != agent.VerificationPassed || !synced.Verification.Required {
		t.Fatalf("session did not record the verification observation: %+v", synced.Verification)
	}
	if synced.Verification.Command != "go build ./..." {
		t.Fatalf("session verification command = %q", synced.Verification.Command)
	}
	public := PublicSession(synced)
	if public.Verification.Status != agent.VerificationPassed {
		t.Fatalf("the public session view lost the verification observation: %+v", public.Verification)
	}
}
