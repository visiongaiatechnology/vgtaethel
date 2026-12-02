// STATUS: DIAMANT VGT SUPREME
package handlers

// BOUNDED REPOSITORY CONTEXT WIRING
//
// The agent package asks for a repository snapshot by root, but it does not know
// which project the operator has open. This file proves the registered provider
// (InitCoderManager -> agent.SetVGTRepositoryContextBuilder) grants that snapshot
// only for the active VGT Code project and refuses every other root visibly.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/coder"
	"go-aethel/security"
)

func repositoryContextHarness(t *testing.T) (string, func()) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# Regeln\n\nNur im Projekt arbeiten.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetCodeWorkspaceRoot(root); err != nil {
		t.Fatal(err)
	}
	previous := coderSessions
	InitCoderManager(coder.NewManager(filepath.Join(t.TempDir(), "coder.json")))
	return root, func() {
		InitCoderManager(previous)
		ClearCodeWorkspaceRoot()
	}
}

func TestCoderRepositoryContextBlockRendersTheActiveProject(t *testing.T) {
	root, restore := repositoryContextHarness(t)
	defer restore()

	block := coderRepositoryContextBlock(root)
	canonical, err := security.CanonicalDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{
		"ACTIVE PROJECT ROOT: " + canonical,
		"REPOSITORY GUIDELINES: AGENTS.md",
		"BUILD MANIFEST: go.mod",
		"END REPOSITORY CONTEXT",
	} {
		if !strings.Contains(block, marker) {
			t.Errorf("repository context block misses %q:\n%s", marker, block)
		}
	}
}

func TestCoderRepositoryContextBlockRefusesForeignRoots(t *testing.T) {
	root, restore := repositoryContextHarness(t)
	defer restore()

	foreign := t.TempDir()
	block := coderRepositoryContextBlock(foreign)
	if !strings.Contains(block, "CONTEXT UNAVAILABLE") {
		t.Fatalf("a foreign root was not refused: %s", block)
	}
	if !strings.Contains(block, "does not match") {
		t.Fatalf("the refusal does not name the mismatch: %s", block)
	}
	if strings.Contains(block, "REPOSITORY GUIDELINES") {
		t.Fatalf("a foreign root leaked repository evidence: %s", block)
	}

	// The active root still works after a refusal; the provider is not stateful.
	if block := coderRepositoryContextBlock(root); !strings.Contains(block, "REPOSITORY GUIDELINES") {
		t.Fatalf("the active root stopped working after a refusal: %s", block)
	}
}

func TestCoderRepositoryContextBlockRefusesWithoutAnOpenProject(t *testing.T) {
	_, restore := repositoryContextHarness(t)
	defer restore()
	ClearCodeWorkspaceRoot()
	block := coderRepositoryContextBlock(t.TempDir())
	if !strings.Contains(block, "no VGT Code project is currently open") {
		t.Fatalf("a closed project was not stated as the reason: %s", block)
	}
	if !strings.Contains(block, "ACTIVE PROJECT ROOT:") {
		t.Fatalf("the refusal block lost the active-root line: %s", block)
	}
}
