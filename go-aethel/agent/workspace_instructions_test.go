package agent

// The workspace instruction chain is operator-authored guidance loaded from local files. These
// tests use temp directories, so they never read the repository's own AGENTS.md.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func writeInstructionFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestWorkspaceInstructionsLoadTheChainBroadToSpecific(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	writeInstructionFile(t, filepath.Join(root, "AGENTS.md"), "ROOT RULE: never kill processes.")
	writeInstructionFile(t, filepath.Join(root, "work", "AGENTS.md"), "WORK RULE: verify by rendering.")
	deep := filepath.Join(root, "work", "deep")
	if err := os.MkdirAll(deep, 0700); err != nil {
		t.Fatalf("mkdir deep: %v", err)
	}

	instructions := LoadWorkspaceInstructions(deep, WorkspaceInstructionsBudgetBytes)
	if len(instructions.Files) != 2 {
		t.Fatalf("loaded %d files, want 2: %+v", len(instructions.Files), instructions.Files)
	}
	if !strings.Contains(instructions.Files[0].Content, "ROOT RULE") {
		t.Fatalf("the broadest file does not come first: %+v", instructions.Files)
	}
	if !strings.Contains(instructions.Files[1].Content, "WORK RULE") {
		t.Fatalf("the most specific file does not come last: %+v", instructions.Files)
	}

	block := BuildWorkspaceInstructionsBlock(instructions)
	for _, required := range []string{
		WorkspaceInstructionsMarker,
		"AGENTS.md",
		"ROOT RULE",
		"WORK RULE",
		"können sie nicht abschwächen",
		"</workspace_instructions>",
	} {
		if !strings.Contains(block, required) {
			t.Fatalf("instruction block is missing %q:\n%s", required, block)
		}
	}
}

func TestWorkspaceInstructionsDeduplicateIdenticalContent(t *testing.T) {
	root := t.TempDir()
	content := "GLEICHE REGEL: evidence status is mandatory."
	writeInstructionFile(t, filepath.Join(root, "AGENTS.md"), content)
	writeInstructionFile(t, filepath.Join(root, "CLAUDE.md"), content)

	instructions := LoadWorkspaceInstructions(root, WorkspaceInstructionsBudgetBytes)
	if len(instructions.Files) != 1 {
		t.Fatalf("identical AGENTS.md/CLAUDE.md content was rendered %d times, want 1", len(instructions.Files))
	}
	if strings.Count(BuildWorkspaceInstructionsBlock(instructions), "GLEICHE REGEL") != 1 {
		t.Fatal("duplicate instruction content reached the prompt block")
	}
}

func TestWorkspaceInstructionsRespectTheBudget(t *testing.T) {
	root := t.TempDir()
	writeInstructionFile(t, filepath.Join(root, "AGENTS.md"), strings.Repeat("A", 60))
	writeInstructionFile(t, filepath.Join(root, "work", "AGENTS.md"), strings.Repeat("B", 60))

	instructions := LoadWorkspaceInstructions(filepath.Join(root, "work"), 70)
	if len(instructions.Files) != 1 {
		t.Fatalf("budget kept %d files, want only the specific one: %+v", len(instructions.Files), instructions.Files)
	}
	if !strings.Contains(instructions.Files[0].Content, "B") || strings.Contains(instructions.Files[0].Content, "A") {
		t.Fatalf("the wrong file survived the budget: %+v", instructions.Files)
	}
	if !strings.Contains(strings.Join(instructions.Notices, "\n"), "ausgelassen") {
		t.Fatalf("the omitted file is not named in the notices: %+v", instructions.Notices)
	}
}

func TestWorkspaceInstructionsTruncateAtRuneBoundary(t *testing.T) {
	root := t.TempDir()
	writeInstructionFile(t, filepath.Join(root, "AGENTS.md"), strings.Repeat("ü", 40))

	instructions := LoadWorkspaceInstructions(root, 51)
	if len(instructions.Files) != 1 || !instructions.Files[0].Truncated {
		t.Fatalf("oversized file was not truncated: %+v", instructions.Files)
	}
	if !strings.Contains(strings.Join(instructions.Notices, "\n"), "gekürzt") {
		t.Fatalf("truncation is not visible in the notices: %+v", instructions.Notices)
	}
	// 51 bytes cuts inside a two-byte rune; the boundary fix must keep valid UTF-8.
	if !utf8.ValidString(instructions.Files[0].Content) {
		t.Fatalf("truncation produced invalid UTF-8: %q", instructions.Files[0].Content)
	}
}

func withUserInstructionPath(t *testing.T, path string) {
	t.Helper()
	previous := userInstructionPathOverride
	userInstructionPathOverride = path
	t.Cleanup(func() { userInstructionPathOverride = previous })
}

func TestUserGlobalInstructionsAreTheBroadestFile(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	writeInstructionFile(t, filepath.Join(root, "AGENTS.md"), "PROJEKT-REGEL: Evidenz statt Behauptung.")
	userFile := filepath.Join(t.TempDir(), "user-global-AGENTS.md")
	writeInstructionFile(t, userFile, "GLOBALE REGEL: niemals fremde Prozesse beenden.")
	withUserInstructionPath(t, userFile)

	instructions := LoadWorkspaceInstructions(root, WorkspaceInstructionsBudgetBytes)
	if len(instructions.Files) != 2 {
		t.Fatalf("loaded %d files, want user-global + project: %+v", len(instructions.Files), instructions.Files)
	}
	if instructions.Files[0].Path != userFile {
		t.Fatalf("user-global instruction is not the broadest file: %+v", instructions.Files)
	}
	if !strings.Contains(instructions.Files[1].Content, "PROJEKT-REGEL") {
		t.Fatalf("project instruction is not the most specific file: %+v", instructions.Files)
	}
	block := BuildWorkspaceInstructionsBlock(instructions)
	if !strings.Contains(block, "GLOBALE REGEL") || !strings.Contains(block, "PROJEKT-REGEL") {
		t.Fatalf("instruction block lost one of the chains:\n%s", block)
	}
}

func TestUserGlobalInstructionsAreDeduplicatedAndBudgeted(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	shared := "IDENTISCHE REGEL: Belege vor Behauptungen."
	writeInstructionFile(t, filepath.Join(root, "AGENTS.md"), shared)
	duplicate := filepath.Join(t.TempDir(), "dup-AGENTS.md")
	writeInstructionFile(t, duplicate, shared)
	withUserInstructionPath(t, duplicate)
	if instructions := LoadWorkspaceInstructions(root, WorkspaceInstructionsBudgetBytes); len(instructions.Files) != 1 {
		t.Fatalf("identical user-global content was rendered %d times: %+v", len(instructions.Files), instructions.Files)
	}

	// A large user-global file is the first thing omitted when the specific project file fits.
	userLarge := filepath.Join(t.TempDir(), "large-AGENTS.md")
	writeInstructionFile(t, userLarge, strings.Repeat("G", 200))
	withUserInstructionPath(t, userLarge)
	writeInstructionFile(t, filepath.Join(root, "AGENTS.md"), strings.Repeat("P", 40))
	instructions := LoadWorkspaceInstructions(root, 60)
	if len(instructions.Files) != 1 || !strings.Contains(instructions.Files[0].Content, "P") {
		t.Fatalf("budget kept the wrong file: %+v", instructions.Files)
	}
	if !strings.Contains(strings.Join(instructions.Notices, "\n"), "ausgelassen") {
		t.Fatalf("the omitted user-global file is not named: %+v", instructions.Notices)
	}
}

func TestWorkspaceInstructionsWithoutMarkerLoadNothing(t *testing.T) {
	unmarked := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(unmarked, 0700); err != nil {
		t.Fatalf("mkdir plain: %v", err)
	}
	if instructions := LoadWorkspaceInstructions(unmarked, WorkspaceInstructionsBudgetBytes); !instructions.Empty() {
		t.Fatalf("a directory without a project marker loaded instructions: %+v", instructions.Files)
	}
	if block := WorkspaceInstructionsBlock(unmarked); block != "" {
		t.Fatalf("an empty workspace produced a prompt block: %s", block)
	}
}

func TestWorkspaceInstructionsReportUnreadableCandidate(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "AGENTS.md"), 0700); err != nil {
		// A directory named AGENTS.md is readable as a directory but not as a file.
		t.Fatalf("mkdir AGENTS.md: %v", err)
	}
	instructions := LoadWorkspaceInstructions(root, WorkspaceInstructionsBudgetBytes)
	notices := strings.Join(instructions.Notices, "\n")
	if !strings.Contains(notices, "AGENTS.md") {
		t.Fatalf("an unreadable instruction candidate produced no visible notice: %+v", instructions.Notices)
	}
}
