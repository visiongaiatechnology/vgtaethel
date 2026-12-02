// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/agent/tool_output.go
// Purpose: Bound oversized tool results before they enter the model's context.
//
// Pattern from DeepSeek Harness `packages/spill` (spill-policy): an oversized tool result is
// stored outside the context and the model receives a preview plus a locator with retrieval
// guidance. Aethel's agent loop previously put `step.Result` into the tool message verbatim, so
// a page dump or a large file read could consume the context in one call.
//
// The full result stays in the durable run state (the UI needs it) and a copy is written to the
// operator workspace, where the agent can read it with `fs_read_file`. If the copy cannot be
// written, the model gets a bounded preview and a visible notice — never a silent cut that looks
// like the whole result.

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go-aethel/security"
)

const (
	// MaxInlineToolOutputBytes is the largest tool result passed through unchanged.
	MaxInlineToolOutputBytes = 24 << 10
	// ToolOutputPreviewBytes is how much of an oversized result stays inline.
	ToolOutputPreviewBytes = 8 << 10
	// ToolOutputMarker lets tests and the model recognise a bounded result.
	ToolOutputMarker = "TOOL_RESULT_BOUNDED"
	// ToolOutputSpillMaxAge and ToolOutputSpillMaxFiles bound the spill directory at startup:
	// files older than the age or beyond the file count are removed. The full run state keeps
	// the result; the spill copy is a convenience, not the record.
	ToolOutputSpillMaxAge   = 7 * 24 * time.Hour
	ToolOutputSpillMaxFiles = 500
)

// toolOutputRootOverride redirects the spill directory in tests, so a unit test never writes
// into the repository's operator workspace.
var toolOutputRootOverride string

// ToolOutputBound is the model-facing form of one tool result.
type ToolOutputBound struct {
	Content       string
	Spilled       bool
	SpillPath     string
	OriginalBytes int
	PreviewBytes  int
}

func safeOutputSegment(value string) string {
	value = strings.TrimSpace(value)
	var builder strings.Builder
	for _, runeValue := range value {
		switch {
		case runeValue >= 'a' && runeValue <= 'z',
			runeValue >= 'A' && runeValue <= 'Z',
			runeValue >= '0' && runeValue <= '9',
			runeValue == '-', runeValue == '_':
			builder.WriteRune(runeValue)
		default:
			builder.WriteByte('_')
		}
	}
	result := strings.Trim(builder.String(), "_")
	if result == "" {
		return "unknown"
	}
	if len(result) > 80 {
		result = result[:80]
	}
	return result
}

// toolOutputRoot is the directory oversized results are spilled to.
func toolOutputRoot() string {
	if strings.TrimSpace(toolOutputRootOverride) != "" {
		return toolOutputRootOverride
	}
	return filepath.Join(security.WorkspaceDir, "agent_outputs")
}

// ToolOutputSpillRoot is the production spill directory (tests override it internally).
func ToolOutputSpillRoot() string {
	return toolOutputRoot()
}

// PruneToolOutputSpills removes spill files older than maxAge and, after that, the oldest files
// beyond maxFiles. Only regular `.txt` files below root are touched; symlinks are skipped and
// empty run directories are removed. A missing root is an empty store, not an error.
func PruneToolOutputSpills(root string, maxAge time.Duration, maxFiles int) (int, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return 0, fmt.Errorf("agent: spill root is empty")
	}
	if maxFiles < 0 {
		return 0, fmt.Errorf("agent: spill file cap must not be negative")
	}
	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("agent: spill root is unavailable: %w", err)
	}

	cutoff := time.Now().Add(-maxAge)
	type spillFile struct {
		path    string
		modTime time.Time
	}
	files := make([]spillFile, 0, 64)
	walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(entry.Name()), ".txt") {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		files = append(files, spillFile{path: path, modTime: info.ModTime()})
		return nil
	})
	if walkErr != nil {
		return 0, fmt.Errorf("agent: spill directory could not be scanned: %w", walkErr)
	}

	removed := 0
	remaining := make([]spillFile, 0, len(files))
	for _, file := range files {
		if maxAge > 0 && file.modTime.Before(cutoff) {
			if err := os.Remove(file.path); err != nil && !os.IsNotExist(err) {
				return removed, fmt.Errorf("agent: expired spill file could not be removed: %w", err)
			}
			removed++
			continue
		}
		remaining = append(remaining, file)
	}

	if maxFiles > 0 && len(remaining) > maxFiles {
		sort.SliceStable(remaining, func(left, right int) bool {
			return remaining[left].modTime.Before(remaining[right].modTime)
		})
		for _, file := range remaining[:len(remaining)-maxFiles] {
			if err := os.Remove(file.path); err != nil && !os.IsNotExist(err) {
				return removed, fmt.Errorf("agent: old spill file could not be removed: %w", err)
			}
			removed++
		}
	}

	// Remove run directories that became empty; ignore errors so a live writer is not an
	// error condition of the maintenance pass.
	if entries, err := os.ReadDir(root); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			child := filepath.Join(root, entry.Name())
			if children, childErr := os.ReadDir(child); childErr == nil && len(children) == 0 {
				_ = os.Remove(child)
			}
		}
	}
	return removed, nil
}

// boundToolOutput returns the content for a tool message. Small results pass through
// byte-identically so no tool contract or parser sees a changed payload.
func boundToolOutput(runID, toolName, stepID, content string) ToolOutputBound {
	bound := ToolOutputBound{Content: content, OriginalBytes: len(content)}
	if len(content) <= MaxInlineToolOutputBytes {
		return bound
	}

	preview := truncateAtRuneBoundary(content, ToolOutputPreviewBytes)
	preview = strings.ToValidUTF8(preview, "\uFFFD")
	bound.PreviewBytes = len(preview)

	directory := filepath.Join(toolOutputRoot(), safeOutputSegment(runID))
	filename := safeOutputSegment(toolName) + "-" + safeOutputSegment(stepID) + ".txt"
	path := filepath.Join(directory, filename)
	spillErr := os.MkdirAll(directory, 0700)
	if spillErr == nil {
		spillErr = os.WriteFile(path, []byte(content), 0600)
	}

	var builder strings.Builder
	builder.WriteString(ToolOutputMarker)
	builder.WriteString("\noriginal_bytes: ")
	builder.WriteString(fmt.Sprintf("%d", len(content)))
	builder.WriteString("\npreview_bytes: ")
	builder.WriteString(fmt.Sprintf("%d", len(preview)))
	if spillErr == nil {
		bound.Spilled = true
		bound.SpillPath = path
		builder.WriteString("\nfull_output: ")
		builder.WriteString(path)
		builder.WriteString("\nhint: Der vollständige Tool-Output liegt in full_output. Lies ihn mit fs_read_file, wenn die Vorschau nicht reicht; behaupte nichts, was nur im vollständigen Output steht.")
	} else {
		// A failed spill must be visible: the model has to know it is looking at a preview.
		builder.WriteString("\nspill_failed: ")
		builder.WriteString(fmt.Sprintf("%v", spillErr))
		builder.WriteString("\nhint: Der vollständige Output konnte nicht ausgelagert werden und ist NICHT verfügbar. Arbeite mit der Vorschau oder wiederhole die Abfrage enger.")
	}
	builder.WriteString("\n---\n")
	builder.WriteString(preview)
	bound.Content = builder.String()
	return bound
}
