package handlers

// Workspace instructions (AGENTS.md/CLAUDE.md) must reach the chat and agent system prompt:
// they are the operator's standing rules. These tests use a temp instruction tree and keep the
// cache-order contract intact (the stable head must still lead).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/agent"
)

func TestChatSystemPromptCarriesWorkspaceInstructions(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("REGEL: Belege vor Behauptungen."), 0600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	previous := workspaceInstructionsDir
	workspaceInstructionsDir = root
	t.Cleanup(func() { workspaceInstructionsDir = previous })

	prompt := buildChatSystemPrompt("SYSTEM IDENTITY: VGT AETHEL", false, "", false)
	if !strings.Contains(prompt, agent.WorkspaceInstructionsMarker) {
		t.Fatalf("the workspace instructions are missing from the system prompt:\n%s", prompt)
	}
	if !strings.Contains(prompt, "REGEL: Belege vor Behauptungen.") {
		t.Fatal("the AGENTS.md content did not reach the system prompt")
	}
	// The cache contract from chat_prompt_cache_order_test.go must survive: the platform
	// contract followed by the caller identity is still the leading prefix.
	if !strings.HasPrefix(prompt, agent.BuildStaticPrefix(agent.PromptParts{})+"\n\nSYSTEM IDENTITY: VGT AETHEL") {
		t.Fatal("workspace instructions moved the cacheable head")
	}
}

func TestWorkspaceInstructionsAreNotDuplicatedOrSentToProgrammaticCalls(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("REGEL: keine erfundenen Werte."), 0600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	previous := workspaceInstructionsDir
	workspaceInstructionsDir = root
	t.Cleanup(func() { workspaceInstructionsDir = previous })

	programmatic := buildChatSystemPrompt("SHADOW-ANALYSE. Antworte als JSON.", false, "", true)
	if strings.Contains(programmatic, agent.WorkspaceInstructionsMarker) {
		t.Fatal("a programmatic call received workspace instructions, burying its own contract")
	}

	// A caller that already carries the block must not receive it twice.
	already := "SYSTEM IDENTITY: VGT AETHEL\n" + agent.WorkspaceInstructionsMarker + "\nexisting"
	prompt := buildChatSystemPrompt(already, false, "", false)
	if count := strings.Count(prompt, agent.WorkspaceInstructionsMarker); count != 1 {
		t.Fatalf("workspace instructions appear %d times, want 1", count)
	}
}

func TestChatSystemPromptWithoutWorkspaceInstructionsAddsNoBlock(t *testing.T) {
	root := t.TempDir() // no project marker, no instruction file
	previous := workspaceInstructionsDir
	workspaceInstructionsDir = root
	t.Cleanup(func() { workspaceInstructionsDir = previous })

	prompt := buildChatSystemPrompt("SYSTEM IDENTITY: VGT AETHEL", false, "", false)
	if strings.Contains(prompt, agent.WorkspaceInstructionsMarker) {
		t.Fatal("a workspace without instructions produced an instruction block")
	}
}
