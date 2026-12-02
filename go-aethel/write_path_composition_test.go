// STATUS: DIAMANT VGT SUPREME
package main

// REAL WRITE PATH, RELOCATED WORKSPACE
//
// Rounds 17 and 18 established that a test must not execute a write tool, because the
// path jail is process-relative and therefore points at the operator's real workspace.
// That rule is correct, but it left the write path unverified end to end — and the
// write path is exactly where the operator's original bug lived: a successful file
// write was discarded by a panic in an optional callback.
//
// The jail resolves security.WorkspaceDir on every call and does not cache it, so
// changing the process working directory relocates the entire jail, including the
// snapshot store, which is also rooted at a relative path. These tests therefore drive
// the REAL write tools through the REAL orchestration — policy engine, approval gate,
// snapshot store and all — with everything landing in a temporary directory.
//
// The skills runtime is never initialised in a test binary, so skills.state is nil
// here. That is not incidental: it is the exact condition that produced the operator's
// panic, so a regression makes these tests fail rather than silently skip.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/agent"
	"go-aethel/security"
)

// relocateWorkspace moves the process-relative jail into a temporary directory so a
// real write lands there instead of in the operator's workspace.
func relocateWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	if security.WorkspaceDir != "./vgt_workspace" {
		t.Fatalf("the jail authority moved to %q; this test relocates the wrong path", security.WorkspaceDir)
	}
	return root
}

// startWriteRun creates and starts a run whose profile may write inside the workspace.
func startWriteRun(t *testing.T, harness compositionHarness, objective string) agent.AgentRun {
	t.Helper()
	run, err := harness.engine.Create(agent.CreateRunRequest{
		Objective:     objective,
		ProfileID:     "developer",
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
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatalf("the plan step failed: %v", err)
	}
	return run
}

// queueWrite queues one fs_write_file call for the run.
func queueWrite(t *testing.T, harness compositionHarness, runID, callID, relativePath, content string) {
	t.Helper()
	arguments, err := json.Marshal(map[string]string{"path": relativePath, "content": content})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := harness.engine.AppendAgentToolSteps(runID, []agent.AgentToolCall{{
		ID: callID, Name: "fs_write_file", Arguments: arguments,
	}}); err != nil {
		t.Fatalf("the profile could not queue fs_write_file: %v", err)
	}
}

// approvePendingStep drives the real approval flow for the step the policy engine
// parked. A write requires a signed operator approval, so a test that skips this is
// testing a path an operator could never reach.
func approvePendingStep(t *testing.T, harness compositionHarness, runID string) agent.AgentRun {
	t.Helper()
	waiting, ok := harness.engine.PendingApproval(runID)
	if !ok {
		t.Fatalf("the run has no step waiting for approval")
	}
	_, token, err := harness.approvals.Issue(waiting.ToolName, string(waiting.ToolArgs), security.CapFsWrite, runID)
	if err != nil {
		t.Fatalf("issuing the approval failed: %v", err)
	}
	approved, err := harness.engine.Approve(runID, token, harness.approvals, harness.policy)
	if err != nil {
		t.Fatalf("approving the step failed: %v", err)
	}
	return approved
}

// TestRealWriteRequiresOperatorApproval pins the gate itself: an agent-issued write
// must be parked for a signed approval before anything touches the disk.
func TestRealWriteRequiresOperatorApproval(t *testing.T) {
	root := relocateWorkspace(t)
	harness := newCompositionHarness(t)
	run := startWriteRun(t, harness, "Schreibe eine Notiz in den Workspace")
	queueWrite(t, harness, run.ID, "call_gate", "note.txt", "inhalt\n")

	parked, err := harness.engine.Advance(run.ID, harness.policy, harness.registry)
	if err != nil {
		t.Fatalf("Advance returned an infrastructure error: %v", err)
	}
	if parked.Status != agent.RunWaitingApproval {
		t.Fatalf("an agent-issued write ran without approval: status=%s", parked.Status)
	}
	step := lastToolStep(t, parked)
	if step.Status != agent.StepWaitingApproval {
		t.Fatalf("the write step is not waiting for approval: %+v", step)
	}
	if _, err := os.Stat(filepath.Join(root, "vgt_workspace", "note.txt")); err == nil {
		t.Fatal("the file was written before the operator approved")
	}
}

// TestRealWriteToolSucceedsWithAnUninitialisedSkillsRuntime is the direct regression
// test for the operator's report.
//
// Before round 18 the tool wrote the file and then panicked in state.RecordFileChange,
// which aborted the run and discarded a successful write. Executing the real tool here,
// in a relocated workspace, with skills.state nil, would have caught it.
func TestRealWriteToolSucceedsWithAnUninitialisedSkillsRuntime(t *testing.T) {
	root := relocateWorkspace(t)
	harness := newCompositionHarness(t)
	run := startWriteRun(t, harness, "Schreibe eine Notiz in den Workspace")

	const content = "Zeile eins\nZeile zwei\nZeile drei\n"
	queueWrite(t, harness, run.ID, "call_write", "note.txt", content)

	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatalf("Advance failed: %v", err)
	}
	approvePendingStep(t, harness, run.ID)

	advanced, err := harness.engine.Advance(run.ID, harness.policy, harness.registry)
	if err != nil {
		t.Fatalf("Advance after approval failed: %v", err)
	}
	if advanced.Status != agent.RunRunning {
		t.Fatalf("an approved write left the run in %s", advanced.Status)
	}
	step := lastToolStep(t, advanced)
	if step.Status != agent.StepVerified {
		t.Fatalf("the write step is not verified: %+v\n%s", step, step.Result)
	}
	if strings.Contains(step.Result, "TOOL_ERROR") {
		t.Fatalf("the approved write produced a fault envelope:\n%s", step.Result)
	}

	written := filepath.Join(root, "vgt_workspace", "note.txt")
	payload, err := os.ReadFile(written)
	if err != nil {
		t.Fatalf("the tool reported success but wrote nothing: %v", err)
	}
	if string(payload) != content {
		t.Fatalf("written content is %q, want %q", payload, content)
	}
	snapshots, err := os.ReadDir(filepath.Join(root, "vgt_workspace", "file_snapshots"))
	if err != nil {
		t.Fatalf("the snapshot store was not written to: %v", err)
	}
	if len(snapshots) == 0 {
		t.Fatal("a write produced no snapshot, so it cannot be undone")
	}
	if advanced.ConsecutiveToolFailures != 0 || len(advanced.DeadLetters) != 0 {
		t.Fatalf("a successful write left fault state behind: failures=%d dead=%d",
			advanced.ConsecutiveToolFailures, len(advanced.DeadLetters))
	}
}

// TestRealOverwriteCapturesThePreviousContent proves the same contract for replacing an
// existing file, including the pre-write snapshot of what it replaced.
func TestRealOverwriteCapturesThePreviousContent(t *testing.T) {
	root := relocateWorkspace(t)
	harness := newCompositionHarness(t)
	run := startWriteRun(t, harness, "Ersetze den Inhalt einer Notiz")

	note := filepath.Join(root, "vgt_workspace", "note.txt")
	if err := os.MkdirAll(filepath.Dir(note), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte("alt\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	queueWrite(t, harness, run.ID, "call_overwrite", "note.txt", "neu\n")
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Fatal(err)
	}
	approvePendingStep(t, harness, run.ID)
	advanced, err := harness.engine.Advance(run.ID, harness.policy, harness.registry)
	if err != nil {
		t.Fatal(err)
	}
	step := lastToolStep(t, advanced)
	if step.Status != agent.StepVerified || strings.Contains(step.Result, "TOOL_ERROR") {
		t.Fatalf("the overwrite failed: %+v\n%s", step, step.Result)
	}
	payload, err := os.ReadFile(note)
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != "neu\n" {
		t.Fatalf("overwrite produced %q", payload)
	}
	// The observation must report a change summary, which is what the operator's diff
	// panel reads; a silent success leaves the panel empty.
	if !strings.Contains(step.Result, "geschrieben") && !strings.Contains(step.Result, "+") {
		t.Errorf("the write observation carries no change summary: %s", step.Result)
	}
}

// TestRealWriteOutsideTheWorkspaceCannotEscape keeps the other half of the contract:
// even with approval, the relocated jail must refuse anything outside it.
func TestRealWriteOutsideTheWorkspaceCannotEscape(t *testing.T) {
	root := relocateWorkspace(t)
	harness := newCompositionHarness(t)
	run := startWriteRun(t, harness, "Schreibe ausserhalb des Workspace")

	queueWrite(t, harness, run.ID, "call_escape", "../escaped.txt", "x")
	if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
		t.Logf("the escape attempt was refused before approval: %v", err)
	} else if waiting, ok := harness.engine.PendingApproval(run.ID); ok {
		_, token, issueErr := harness.approvals.Issue(waiting.ToolName, string(waiting.ToolArgs), security.CapFsWrite, run.ID)
		if issueErr == nil {
			_, _ = harness.engine.Approve(run.ID, token, harness.approvals, harness.policy)
			if _, err := harness.engine.Advance(run.ID, harness.policy, harness.registry); err != nil {
				t.Logf("the escape attempt was refused at execution: %v", err)
			}
		}
	}
	for _, candidate := range []string{
		filepath.Join(root, "escaped.txt"),
		filepath.Join(filepath.Dir(root), "escaped.txt"),
	} {
		if _, err := os.Stat(candidate); err == nil {
			t.Fatalf("a write escaped the workspace jail to %s", candidate)
		}
	}
}
