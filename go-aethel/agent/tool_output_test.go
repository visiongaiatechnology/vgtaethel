package agent

// Tool-output bounding: small payloads must pass through byte-identically, oversized ones must
// spill to the workspace with a visible locator, and a failed spill must stay visible instead of
// silently shortening the result.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func withToolOutputRoot(t *testing.T, root string) {
	t.Helper()
	previous := toolOutputRootOverride
	toolOutputRootOverride = root
	t.Cleanup(func() { toolOutputRootOverride = previous })
}

func TestBoundToolOutputKeepsSmallResultsIdentical(t *testing.T) {
	withToolOutputRoot(t, t.TempDir())
	content := "Kurzer Tool-Output mit Umlauten: äöü."
	bound := boundToolOutput("RUN-1", "fs_read_file", "STEP-1", content)
	if bound.Spilled || bound.Content != content {
		t.Fatalf("a small result was changed: %+v", bound)
	}

	exact := strings.Repeat("x", MaxInlineToolOutputBytes)
	identical := boundToolOutput("RUN-1", "fs_read_file", "STEP-2", exact)
	if identical.Spilled || identical.Content != exact {
		t.Fatalf("a result at the inline limit was changed: spilled=%t len=%d", identical.Spilled, len(identical.Content))
	}
}

func TestBoundToolOutputSpillsOversizedResults(t *testing.T) {
	root := t.TempDir()
	withToolOutputRoot(t, root)
	content := strings.Repeat("ä", ToolOutputPreviewBytes) + strings.Repeat("tail-", 4000)

	bound := boundToolOutput("RUN-1", "fs_read_file", "STEP-1", content)
	if !bound.Spilled {
		t.Fatalf("an oversized result was not spilled: %+v", bound)
	}
	if bound.OriginalBytes != len(content) {
		t.Fatalf("original size = %d, want %d", bound.OriginalBytes, len(content))
	}
	if !strings.HasPrefix(bound.Content, ToolOutputMarker) {
		t.Fatalf("the model message does not carry the bounding marker: %q", bound.Content[:80])
	}
	if !strings.Contains(bound.Content, "full_output: ") || !strings.Contains(bound.Content, "fs_read_file") {
		t.Fatal("the model message carries no locator and no retrieval guidance")
	}
	if len(bound.Content) >= len(content) {
		t.Fatalf("the bounded message (%d bytes) is not smaller than the original (%d bytes)", len(bound.Content), len(content))
	}
	spilled, err := os.ReadFile(bound.SpillPath)
	if err != nil {
		t.Fatalf("spill file is not readable: %v", err)
	}
	if string(spilled) != content {
		t.Fatal("the spill file does not hold the exact full result")
	}
	preview := bound.Content[strings.LastIndex(bound.Content, "\n---\n")+5:]
	if len(preview) > ToolOutputPreviewBytes || !utf8.ValidString(preview) {
		t.Fatalf("preview is not bounded valid UTF-8: %d bytes", len(preview))
	}
}

func TestBoundToolOutputSpillPathCannotEscapeTheWorkspace(t *testing.T) {
	root := t.TempDir()
	withToolOutputRoot(t, root)
	bound := boundToolOutput("../../evil", "fs_read_file", "../../step", strings.Repeat("x", MaxInlineToolOutputBytes+1))
	if !bound.Spilled {
		t.Fatalf("result was not spilled: %+v", bound)
	}
	relative, err := filepath.Rel(root, bound.SpillPath)
	if err != nil || strings.HasPrefix(relative, "..") || filepath.IsAbs(relative) {
		t.Fatalf("spill path escaped the workspace root: %q (%v)", bound.SpillPath, err)
	}
}

func TestBoundToolOutputReportsAFailedSpill(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked-root")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0600); err != nil {
		t.Fatalf("prepare blocked root: %v", err)
	}
	withToolOutputRoot(t, blocked)

	bound := boundToolOutput("RUN-1", "fs_read_file", "STEP-1", strings.Repeat("y", MaxInlineToolOutputBytes+100))
	if bound.Spilled {
		t.Fatalf("spill reported success into a blocked root: %+v", bound)
	}
	if !strings.Contains(bound.Content, "spill_failed") || !strings.Contains(bound.Content, "NICHT verfügbar") {
		t.Fatalf("a failed spill is not visible in the model message: %q", bound.Content)
	}
	if !strings.HasPrefix(bound.Content, ToolOutputMarker) {
		t.Fatal("a failed spill lost the bounding marker")
	}
}

func TestPruneToolOutputSpillsRemovesOldAndExcess(t *testing.T) {
	root := t.TempDir()
	runDir := filepath.Join(root, "RUN-1")
	if err := os.MkdirAll(runDir, 0700); err != nil {
		t.Fatalf("mkdir run: %v", err)
	}
	writeSpill := func(name string, modTime time.Time) string {
		path := filepath.Join(runDir, name)
		if err := os.WriteFile(path, []byte("spill"), 0600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
		return path
	}
	now := time.Now()
	oldFile := writeSpill("old.txt", now.Add(-8*24*time.Hour))
	olderRecent := writeSpill("recent-old.txt", now.Add(-2*time.Hour))
	newerRecent := writeSpill("recent-new.txt", now.Add(-1*time.Hour))
	foreign := filepath.Join(runDir, "notes.md")
	if err := os.WriteFile(foreign, []byte("not a spill"), 0600); err != nil {
		t.Fatalf("write foreign file: %v", err)
	}
	// A run directory that only held an expired file must disappear.
	emptyRun := filepath.Join(root, "RUN-EMPTY")
	if err := os.MkdirAll(emptyRun, 0700); err != nil {
		t.Fatalf("mkdir empty run: %v", err)
	}
	if err := os.WriteFile(filepath.Join(emptyRun, "gone.txt"), []byte("x"), 0600); err != nil {
		t.Fatalf("write gone: %v", err)
	}
	if err := os.Chtimes(filepath.Join(emptyRun, "gone.txt"), now.Add(-9*24*time.Hour), now.Add(-9*24*time.Hour)); err != nil {
		t.Fatalf("chtimes gone: %v", err)
	}

	removed, err := PruneToolOutputSpills(root, 7*24*time.Hour, 1)
	if err != nil {
		t.Fatalf("PruneToolOutputSpills: %v", err)
	}
	// expired old + expired gone + the older of the two recent files (cap 1).
	if removed != 3 {
		t.Fatalf("pruned %d files, want 3", removed)
	}
	for _, removedPath := range []string{oldFile, olderRecent} {
		if _, statErr := os.Stat(removedPath); !os.IsNotExist(statErr) {
			t.Fatalf("expired/over-cap file survived: %s", removedPath)
		}
	}
	if _, statErr := os.Stat(newerRecent); statErr != nil {
		t.Fatalf("the newest spill file was removed: %v", statErr)
	}
	if _, statErr := os.Stat(foreign); statErr != nil {
		t.Fatalf("a non-spill file was removed: %v", statErr)
	}
	if _, statErr := os.Stat(emptyRun); !os.IsNotExist(statErr) {
		t.Fatalf("the emptied run directory was not removed: %v", statErr)
	}
}

func TestPruneToolOutputSpillsMissingRoot(t *testing.T) {
	removed, err := PruneToolOutputSpills(filepath.Join(t.TempDir(), "missing"), time.Hour, 10)
	if err != nil || removed != 0 {
		t.Fatalf("missing spill root = removed %d err %v, want 0/nil", removed, err)
	}
	if _, err := PruneToolOutputSpills(t.TempDir(), time.Hour, -1); err == nil {
		t.Fatal("a negative file cap was accepted")
	}
}

func TestSafeOutputSegment(t *testing.T) {
	for _, testCase := range []struct {
		input string
		want  string
	}{
		{"RUN-1", "RUN-1"},
		{"../../evil", "evil"},
		{"a b/c", "a_b_c"},
		{"", "unknown"},
		{strings.Repeat("x", 200), strings.Repeat("x", 80)},
	} {
		if got := safeOutputSegment(testCase.input); got != testCase.want {
			t.Errorf("safeOutputSegment(%q) = %q, want %q", testCase.input, got, testCase.want)
		}
	}
}
