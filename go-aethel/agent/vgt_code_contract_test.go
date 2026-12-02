// STATUS: DIAMANT VGT SUPREME
package agent

// VGT CODE CONTRACT TESTS
//
// These tests pin the two prompt-level contracts this file is responsible for:
//
//  1. the planning discipline (call plan_propose before multi-file/structural
//     work, wait for operator approval, then execute) and
//  2. the verification loop (build/test after the last edit, report the exit
//     status) are part of the vgt_code system contract, and
//  3. the bounded repository context is injected for vgt_code runs only, and an
//     unavailable root/provider is a visible instruction instead of an empty
//     prompt.
//
// Ordinary chat contracts must not inherit the coding rules: the orchestrator
// contract is shared, so a leak would silently turn every chat into a coding run.

import (
	"strings"
	"testing"
)

func TestVGTCodeContractCarriesPlanningAndVerificationDiscipline(t *testing.T) {
	contract := agentSystemContract(AgentRun{Mode: "vgt_code", Objective: "Refaktoriere das Parser-Modul", ProfileID: "developer"})
	for _, marker := range []string{
		"VGT CODE EXECUTION CONTRACT",
		"VGT CODE PLANNING DISCIPLINE",
		"VGT CODE VERIFICATION LOOP",
		"plan_propose",
		"plan_pending_approval",
		"PLAN APPROVED",
		"markdown body that starts with a heading",
		"operator-gated",
		"sys_exec_cmd",
		"go build ./...",
		"go test ./...",
		"exit status",
	} {
		if !strings.Contains(contract, marker) {
			t.Errorf("vgt_code contract misses %q", marker)
		}
	}
	// The pre-existing execution contract stays intact.
	for _, marker := range []string{
		"AUTHORIZED PROJECT ROOT",
		"final report",
		"Use native tool calls only",
	} {
		if !strings.Contains(contract, marker) {
			t.Errorf("vgt_code contract lost the existing rule %q", marker)
		}
	}
}

func TestNormalChatContractDoesNotInheritCodingDiscipline(t *testing.T) {
	chat := agentSystemContract(AgentRun{Mode: "chat_agent", Objective: "Erkläre Go-Interfaces", ProfileID: "aethel_runtime"})
	for _, marker := range []string{
		"VGT CODE PLANNING DISCIPLINE",
		"VGT CODE VERIFICATION LOOP",
		"plan_pending_approval",
		"REPOSITORY CONTEXT (bounded",
	} {
		if strings.Contains(chat, marker) {
			t.Errorf("ordinary chat contract leaked the coding rule %q", marker)
		}
	}
	if !strings.Contains(chat, "AETHEL ORCHESTRATOR KERNEL v1") {
		t.Fatal("the shared orchestrator contract disappeared from ordinary chat")
	}
}

func TestVGTCodeRepositoryContextIsInjectedOnlyForCodeRuns(t *testing.T) {
	SetVGTRepositoryContextBuilder(func(projectRoot string) string {
		return "REPOSITORY CONTEXT: TEST SNAPSHOT FOR " + projectRoot
	})
	t.Cleanup(func() { SetVGTRepositoryContextBuilder(nil) })

	objective := "Implementiere das Feature\n\nAUTHORIZED PROJECT ROOT: C:\\Projects\\demo"
	code := agentSystemContract(AgentRun{Mode: "vgt_code", Objective: objective, ProfileID: "developer"})
	if !strings.Contains(code, "TEST SNAPSHOT FOR C:\\Projects\\demo") {
		t.Fatalf("the registered repository context was not injected:\n%s", code)
	}

	chat := agentSystemContract(AgentRun{Mode: "chat_agent", Objective: objective, ProfileID: "aethel_runtime"})
	if strings.Contains(chat, "TEST SNAPSHOT FOR") {
		t.Fatal("the repository context leaked into an ordinary chat prompt")
	}
}

func TestVGTCodeRepositoryContextFailsVisible(t *testing.T) {
	SetVGTRepositoryContextBuilder(nil)
	t.Cleanup(func() { SetVGTRepositoryContextBuilder(nil) })

	withoutRoot := agentSystemContract(AgentRun{Mode: "vgt_code", Objective: "Repariere den Parser", ProfileID: "developer"})
	for _, marker := range []string{"ACTIVE PROJECT ROOT: UNKNOWN", "CONTEXT UNAVAILABLE", "report the missing authorization"} {
		if !strings.Contains(withoutRoot, marker) {
			t.Errorf("a run without an authorized root must fail visible, missing %q", marker)
		}
	}

	withRoot := agentSystemContract(AgentRun{
		Mode:      "vgt_code",
		Objective: "Repariere den Parser\n\nAUTHORIZED PROJECT ROOT: C:\\Projects\\demo",
		ProfileID: "developer",
	})
	for _, marker := range []string{"ACTIVE PROJECT ROOT: C:\\Projects\\demo", "context provider is not registered"} {
		if !strings.Contains(withRoot, marker) {
			t.Errorf("an unregistered provider must be stated, missing %q", marker)
		}
	}

	SetVGTRepositoryContextBuilder(func(string) string { return "   \n" })
	blank := agentSystemContract(AgentRun{Mode: "vgt_code", Objective: "Repariere den Parser\n\nAUTHORIZED PROJECT ROOT: C:\\Projects\\demo", ProfileID: "developer"})
	if !strings.Contains(blank, "CONTEXT UNAVAILABLE: the repository context provider returned no data") {
		t.Fatalf("a blank provider result must not silently vanish:\n%s", blank)
	}
}

func TestVGTCodeRepositoryContextUsesTheLastAuthorizedRoot(t *testing.T) {
	// A follow-up objective can quote an earlier root in the operator request; the
	// server-appended marker at the end is the authoritative one.
	objective := "Vergleiche mit dem alten Pfad\nAUTHORIZED PROJECT ROOT: C:\\Old\n\nAUTHORIZED PROJECT ROOT: C:\\New"
	if root, ok := vgtCodeAuthorizedProjectRoot(objective); !ok || root != "C:\\New" {
		t.Fatalf("authorized root = %q (ok=%t), want the last marker C:\\New", root, ok)
	}
	if _, ok := vgtCodeAuthorizedProjectRoot("kein Root hier"); ok {
		t.Fatal("an objective without the marker was accepted as authorized")
	}
}
