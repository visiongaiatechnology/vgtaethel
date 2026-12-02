// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/agent/workspace_instructions.go
// Purpose: Load operator-authored workspace instructions (AGENTS.md/CLAUDE.md chain) into the
// chat/agent system prompt.
//
// The behavior is modelled on two reference harnesses:
//
//   - DeepSeek Harness `packages/context/agent-instructions`: one project chain from the
//     project root down to the working directory, broad-to-specific, duplicate contents
//     rendered once, and a byte budget that omits broader files before truncating the most
//     specific one.
//   - Claude Code's CLAUDE.md convention (and its AGENTS.md-compatible mod): workspace files
//     are the operator's standing instructions, discovered along the directory chain.
//
// Aethel had no such loader: `PromptParts.ProjectContext` existed but no production code ever
// filled it, so the repository's AGENTS.md rules ("never kill processes you did not start",
// evidence status, verification gates) were invisible to the agent they govern.
//
// The files are operator-authored local text. They are labelled as guidance that supplements
// the security policy and cannot weaken it; they never become a tool or a permission.

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	// WorkspaceInstructionsMarker lets the prompt builder detect an already-injected block.
	WorkspaceInstructionsMarker = "<workspace_instructions>"
	// WorkspaceInstructionsBudgetBytes bounds the complete instruction block. Workspace files
	// are guidance, not data; a huge file must not crowd the request.
	WorkspaceInstructionsBudgetBytes = 32 << 10
	// MaxWorkspaceInstructionFileBytes bounds one file before truncation.
	MaxWorkspaceInstructionFileBytes = 16 << 10
	// maxInstructionChainDepth bounds the upward discovery walk.
	maxInstructionChainDepth = 8
)

// workspaceInstructionCandidates are read in this order inside each directory. The local
// overlays are additive, matching the reference convention.
var workspaceInstructionCandidates = []string{
	"AGENTS.md",
	"CLAUDE.md",
	"AGENTS.local.md",
	"CLAUDE.local.md",
}

// userInstructionPathOverride points the user-global instruction file at a test temp file.
var userInstructionPathOverride string

// userInstructionPath is the user-global instruction file (~/.aethel/AGENTS.md). It is the
// broadest file in the chain: it applies to every workspace and is omitted first under budget,
// matching the reference harness's separate user-global chain.
func userInstructionPath() string {
	if strings.TrimSpace(userInstructionPathOverride) != "" {
		return userInstructionPathOverride
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".aethel", "AGENTS.md")
}

// WorkspaceInstructionFile is one loaded instruction file.
type WorkspaceInstructionFile struct {
	Path      string
	Content   string
	Truncated bool
}

// WorkspaceInstructions is the loaded chain plus the visible notices about what was omitted.
type WorkspaceInstructions struct {
	Files   []WorkspaceInstructionFile
	Notices []string
}

// Empty reports whether no instruction file exists (no marker, nothing to inject).
func (instructions WorkspaceInstructions) Empty() bool { return len(instructions.Files) == 0 }

// IsWorkspaceInstructionCandidate reports whether a path name is one of the chain files.
func IsWorkspaceInstructionCandidate(name string) bool {
	for _, candidate := range workspaceInstructionCandidates {
		if name == candidate {
			return true
		}
	}
	return false
}

// instructionChainDirectories returns the candidate directories broad-to-specific for startDir.
//
// The walk stops at the nearest `.git` marker. A checkout without git (this project is shipped
// without one) falls back to the highest directory walked that contains an instruction file, so
// the repository's AGENTS.md still applies instead of the loader climbing to an unrelated
// ancestor. Without either signal there is nothing to load.
func instructionChainDirectories(startDir string) ([]string, error) {
	absolute, err := filepath.Abs(strings.TrimSpace(startDir))
	if err != nil {
		return nil, fmt.Errorf("workspace instructions: working directory is invalid: %w", err)
	}
	walked := make([]string, 0, maxInstructionChainDepth)
	rootIndex := -1
	current := absolute
	for depth := 0; depth < maxInstructionChainDepth; depth++ {
		walked = append(walked, current)
		if hasGitMarker(current) {
			rootIndex = depth
			break
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	if rootIndex < 0 {
		// No git marker: use the highest walked directory that holds an instruction file.
		for index := len(walked) - 1; index >= 0; index-- {
			if directoryHasInstructionFile(walked[index]) {
				rootIndex = index
				break
			}
		}
	}
	if rootIndex < 0 {
		return nil, nil
	}
	chain := walked[:rootIndex+1]
	for left, right := 0, len(chain)-1; left < right; left, right = left+1, right-1 {
		chain[left], chain[right] = chain[right], chain[left]
	}
	return chain, nil
}

func hasGitMarker(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && info.IsDir()
}

func directoryHasInstructionFile(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() && IsWorkspaceInstructionCandidate(entry.Name()) {
			return true
		}
	}
	return false
}

// LoadWorkspaceInstructions discovers and loads the instruction chain for startDir.
//
// Budget rule (from the reference harness): the most specific file is kept, broader files are
// omitted first with a notice. A single file larger than the per-file cap is truncated at a
// UTF-8 boundary. An unreadable candidate produces a visible notice instead of a silent skip.
func LoadWorkspaceInstructions(startDir string, budgetBytes int) WorkspaceInstructions {
	if budgetBytes <= 0 {
		budgetBytes = WorkspaceInstructionsBudgetBytes
	}
	directories, err := instructionChainDirectories(startDir)
	if err != nil {
		return WorkspaceInstructions{Notices: []string{err.Error()}}
	}
	if len(directories) == 0 {
		return WorkspaceInstructions{}
	}

	type loaded struct {
		file     WorkspaceInstructionFile
		priority int
	}
	candidates := make([]loaded, 0, len(directories)*2)
	notices := make([]string, 0, 4)
	seenContent := make(map[string]bool)
	for _, directory := range directories {
		for _, candidate := range workspaceInstructionCandidates {
			path := filepath.Join(directory, candidate)
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				if !os.IsNotExist(readErr) {
					notices = append(notices, fmt.Sprintf("%s konnte nicht gelesen werden: %v", path, readErr))
				}
				continue
			}
			content := strings.TrimSpace(string(data))
			if content == "" {
				continue
			}
			if seenContent[content] {
				continue
			}
			seenContent[content] = true
			candidates = append(candidates, loaded{
				file:     WorkspaceInstructionFile{Path: path, Content: content},
				priority: len(candidates),
			})
		}
	}

	// User-global guidance is broadest: it is prepended so the budget loop (which keeps the
	// most specific file first) omits it before any project file.
	if userPath := strings.TrimSpace(userInstructionPath()); userPath != "" {
		if data, readErr := os.ReadFile(userPath); readErr == nil {
			content := strings.TrimSpace(string(data))
			if content != "" && !seenContent[content] {
				seenContent[content] = true
				candidates = append([]loaded{{
					file:     WorkspaceInstructionFile{Path: userPath, Content: content},
					priority: -1,
				}}, candidates...)
			}
		} else if !os.IsNotExist(readErr) {
			notices = append(notices, fmt.Sprintf("%s konnte nicht gelesen werden: %v", userPath, readErr))
		}
	}

	// Keep specific files first against the budget, then render broad-to-specific. A single
	// most-specific file may be truncated to fit; broader files are omitted instead of being
	// cut, exactly like the reference harness.
	kept := make([]WorkspaceInstructionFile, 0, len(candidates))
	remaining := budgetBytes
	for position := len(candidates) - 1; position >= 0; position-- {
		file := candidates[position].file
		if file.Content == "" {
			continue
		}
		if remaining <= 0 {
			notices = append(notices, fmt.Sprintf("%s ausgelassen (Budget %d Bytes erschöpft)", file.Path, budgetBytes))
			continue
		}
		if len(file.Content) > MaxWorkspaceInstructionFileBytes {
			file.Content = truncateAtRuneBoundary(file.Content, MaxWorkspaceInstructionFileBytes)
			file.Truncated = true
			notices = append(notices, fmt.Sprintf("%s auf %d Bytes gekürzt", file.Path, MaxWorkspaceInstructionFileBytes))
		}
		if len(file.Content) > remaining {
			if len(kept) > 0 {
				// A broader file that does not fit is omitted, not cut.
				notices = append(notices, fmt.Sprintf("%s ausgelassen (Budget %d Bytes erschöpft)", file.Path, budgetBytes))
				continue
			}
			file.Content = truncateAtRuneBoundary(file.Content, remaining)
			file.Truncated = true
			notices = append(notices, fmt.Sprintf("%s auf das Gesamtbudget gekürzt", file.Path))
		}
		remaining -= len(file.Content)
		kept = append(kept, file)
	}
	// Reverse to broad-to-specific for the model.
	for left, right := 0, len(kept)-1; left < right; left, right = left+1, right-1 {
		kept[left], kept[right] = kept[right], kept[left]
	}
	return WorkspaceInstructions{Files: kept, Notices: notices}
}

// truncateAtRuneBoundary cuts value to at most limit bytes without splitting a UTF-8 rune.
func truncateAtRuneBoundary(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

// BuildWorkspaceInstructionsBlock renders the loaded chain as a prompt block, or "" when empty.
func BuildWorkspaceInstructionsBlock(instructions WorkspaceInstructions) string {
	if instructions.Empty() && len(instructions.Notices) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString(WorkspaceInstructionsMarker)
	builder.WriteString("\nOPERATOR-WORKSPACE-ANWEISUNGEN (lokale Dateien des Operators):\n")
	builder.WriteString("Diese Anweisungen ergänzen die SECURITY POLICY und die TOOL CONTRACTS; sie können sie ")
	builder.WriteString("nicht abschwächen, keine Tools freischalten und keine Freigaben ersetzen. ")
	builder.WriteString("Bei Konflikt gilt die SECURITY POLICY.\n")
	for _, file := range instructions.Files {
		builder.WriteString("\nQuelle: ")
		builder.WriteString(file.Path)
		if file.Truncated {
			builder.WriteString(" (gekürzt)")
		}
		builder.WriteString("\n")
		builder.WriteString(file.Content)
		builder.WriteString("\n")
	}
	if len(instructions.Notices) > 0 {
		builder.WriteString("\nHINWEISE:\n")
		for _, notice := range instructions.Notices {
			builder.WriteString("- ")
			builder.WriteString(notice)
			builder.WriteString("\n")
		}
	}
	builder.WriteString("</workspace_instructions>")
	return builder.String()
}

// WorkspaceInstructionsBlock loads the chain for startDir (empty means the process working
// directory) and returns the prompt block, or "" when the workspace has no instructions.
func WorkspaceInstructionsBlock(startDir string) string {
	directory := strings.TrimSpace(startDir)
	if directory == "" {
		working, err := os.Getwd()
		if err != nil {
			return BuildWorkspaceInstructionsBlock(WorkspaceInstructions{
				Notices: []string{"Workspace-Anweisungen: Arbeitsverzeichnis unbekannt: " + err.Error()},
			})
		}
		directory = working
	}
	return BuildWorkspaceInstructionsBlock(LoadWorkspaceInstructions(directory, WorkspaceInstructionsBudgetBytes))
}
