// STATUS: DIAMANT VGT SUPREME
package agent

// VGT CODE VERIFICATION CONTRACT TESTS
//
// The verification gate is deterministic over the durable RunStep records. These
// tests cover the satisfied and unsatisfied shapes, the "verification before the
// last edit does not count" ordering rule, non-verification commands (a git status
// is not a build) and the requirement that ordinary chat runs are unaffected.

import (
	"encoding/json"
	"strings"
	"testing"
)

func verificationCommandStep(t *testing.T, status RunStepStatus, result string, executable string, args ...string) RunStep {
	t.Helper()
	raw, err := json.Marshal(map[string]interface{}{"command": executable, "args": args})
	if err != nil {
		t.Fatal(err)
	}
	return RunStep{ID: "step_" + executable + "_" + strings.Join(args, "_"), Kind: RunStepTool, ToolName: "sys_exec_cmd", Status: status, Result: result, ToolArgs: raw}
}

func vgtCodeStepFixtures(t *testing.T) (read, write RunStep) {
	t.Helper()
	writeArgs, err := json.Marshal(map[string]string{"path": "main.go", "content": "package main"})
	if err != nil {
		t.Fatal(err)
	}
	read = RunStep{ID: "step_read", Kind: RunStepTool, ToolName: "fs_list_dir", Status: StepVerified, Result: "main.go\nreadme.md", ToolArgs: json.RawMessage(`{"path":"."}`)}
	write = RunStep{ID: "step_write", Kind: RunStepTool, ToolName: "fs_write_file", Status: StepVerified, Result: "main.go written", ToolArgs: writeArgs}
	return read, write
}

func TestVGTCodeVerificationSatisfiedAfterLastWrite(t *testing.T) {
	read, write := vgtCodeStepFixtures(t)
	run := AgentRun{Mode: "vgt_code", Objective: "Repariere den Parser", ProfileID: "developer", Steps: []RunStep{
		read,
		write,
		verificationCommandStep(t, StepVerified, "ok  go-aethel/demo", "go", "test", "./..."),
	}}
	reason := agentCompletionRejection(run, "main.go geändert. Verifikation: go test ./... exit 0 — alle Tests bestanden.")
	if reason != "" {
		t.Fatalf("a verified build/test observation was rejected: %s", reason)
	}
	observation := ObserveRunVerification(run)
	if !observation.Required || !observation.Observed || !observation.Satisfied || observation.Status != VerificationPassed {
		t.Fatalf("verification observation mismatch: %+v", observation)
	}
	if !strings.Contains(observation.Command, "go test") {
		t.Fatalf("observation command = %q", observation.Command)
	}
}

func TestVGTCodeVerificationMissingAfterLastWriteIsRejected(t *testing.T) {
	read, write := vgtCodeStepFixtures(t)
	run := AgentRun{Mode: "vgt_code", Objective: "Repariere den Parser", ProfileID: "developer", Steps: []RunStep{
		read,
		write,
	}}
	reason := agentCompletionRejection(run, "main.go geändert. Alle Tests bestanden.")
	if reason == "" {
		t.Fatal("an unverified coding completion was accepted")
	}
	for _, marker := range []string{"build/test", "exit status"} {
		if !strings.Contains(reason, marker) {
			t.Errorf("rejection must instruct %q, got: %s", marker, reason)
		}
	}
	if observation := ObserveRunVerification(run); !observation.Required || observation.Status != VerificationUnverified {
		t.Fatalf("observation mismatch: %+v", observation)
	}
}

func TestVGTCodeVerificationBeforeTheLastWriteDoesNotCount(t *testing.T) {
	read, write := vgtCodeStepFixtures(t)
	run := AgentRun{Mode: "vgt_code", Objective: "Repariere den Parser", ProfileID: "developer", Steps: []RunStep{
		read,
		verificationCommandStep(t, StepVerified, "ok", "go", "build", "./..."),
		write,
	}}
	if reason := agentCompletionRejection(run, "main.go geändert. Build war vorher grün (exit 0)."); reason == "" {
		t.Fatal("a verification step from before the last edit satisfied the gate")
	}
}

func TestVGTCodeNonVerificationCommandDoesNotSatisfyTheGate(t *testing.T) {
	read, write := vgtCodeStepFixtures(t)
	run := AgentRun{Mode: "vgt_code", Objective: "Repariere den Parser", ProfileID: "developer", Steps: []RunStep{
		read,
		write,
		verificationCommandStep(t, StepVerified, " M main.go", "git", "status", "--porcelain"),
	}}
	if reason := agentCompletionRejection(run, "main.go geändert. git status zeigt die Änderung."); reason == "" {
		t.Fatal("git status was accepted as build/test verification")
	}
	observation := ObserveRunVerification(run)
	if observation.Observed {
		t.Fatalf("read-only command recorded as verification: %+v", observation)
	}
}

func TestVGTCodeFailedVerificationIsRecorded(t *testing.T) {
	read, write := vgtCodeStepFixtures(t)
	failed := verificationCommandStep(t, StepFailed, "", "go", "test", "./...")
	failed.Error = "exit status 1: FAIL go-aethel/demo"
	run := AgentRun{Mode: "vgt_code", Objective: "Repariere den Parser", ProfileID: "developer", Steps: []RunStep{read, write, failed}}
	observation := ObserveRunVerification(run)
	if !observation.Observed || observation.Satisfied || observation.Status != VerificationFailed {
		t.Fatalf("failed verification was not recorded as observed+failed: %+v", observation)
	}
	if !strings.Contains(observation.Output, "exit status 1") {
		t.Fatalf("failure output missing: %q", observation.Output)
	}
	// The existing unresolved-fault contract still demands that the failure is
	// named; the verification observation itself does not hide it.
	reason := agentCompletionRejection(run, "main.go geändert. go test ./... ist mit exit status 1 fehlgeschlagen (sys_exec_cmd).")
	if reason != "" {
		t.Fatalf("an explicitly reported failing verification was rejected: %s", reason)
	}
}

func TestVGTCodeVerificationClassification(t *testing.T) {
	cases := []struct {
		command     string
		args        []string
		verifies    bool
		description string
	}{
		{"go", []string{"build", "./..."}, true, "go build"},
		{"go", []string{"test", "./coder"}, true, "go test"},
		{"go", []string{"vet", "./..."}, true, "go vet"},
		{"go", []string{"run", "."}, false, "go run"},
		{"go", []string{"fmt", "./..."}, false, "go fmt mutates files"},
		{"git", []string{"diff"}, false, "git diff"},
		{"npm", []string{"run", "build"}, true, "npm run build"},
		{"npm", []string{"test"}, true, "npm test"},
		{"python", []string{"-m", "pytest"}, true, "python -m pytest"},
		{"cargo", []string{"test"}, true, "cargo test"},
		{"dotnet", []string{"build"}, true, "dotnet build"},
		{"make", []string{"verify"}, true, "make verify"},
		{"rg", []string{"TODO", "."}, false, "rg search"},
	}
	for _, test := range cases {
		raw, err := json.Marshal(map[string]interface{}{"command": test.command, "args": test.args})
		if err != nil {
			t.Fatal(err)
		}
		if _, verifies := classifyVerificationCommand(raw); verifies != test.verifies {
			t.Errorf("%s: verification=%t, want %t", test.description, verifies, test.verifies)
		}
	}
	if _, verifies := classifyVerificationCommand(nil); verifies {
		t.Fatal("empty arguments were classified as verification")
	}
}

func TestNormalRunsAreUnaffectedByTheVerificationGate(t *testing.T) {
	read, write := vgtCodeStepFixtures(t)
	chat := AgentRun{Mode: "chat_agent", Objective: "Prüfe die Datei", ProfileID: "aethel_runtime", Steps: []RunStep{read, write}}
	if reason := agentCompletionRejection(chat, "main.go wurde geschrieben."); reason != "" {
		t.Fatalf("a non-coding run was subjected to the coding verification gate: %s", reason)
	}
	if observation := ObserveRunVerification(chat); observation.Required {
		t.Fatalf("classification is mode-blind: %+v", observation)
	}
}

func TestReadOnlyVGTCodeRunDoesNotRequireVerification(t *testing.T) {
	read, _ := vgtCodeStepFixtures(t)
	run := AgentRun{Mode: "vgt_code", Objective: "Analysiere die Struktur", ProfileID: "developer", Steps: []RunStep{read}}
	if reason := agentCompletionRejection(run, "Die Struktur wurde gelesen: main.go enthält Paket main."); reason != "" {
		t.Fatalf("a read-only coding run was rejected for missing verification: %s", reason)
	}
	if observation := ObserveRunVerification(run); observation.Required || observation.Status != VerificationNotRequired {
		t.Fatalf("read-only observation mismatch: %+v", observation)
	}
}
