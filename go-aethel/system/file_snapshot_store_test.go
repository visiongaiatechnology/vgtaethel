// STATUS: DIAMANT VGT SUPREME
package system

// FILE SNAPSHOT STORE INTEGRITY
//
// The snapshot store runs before every write the agent performs, so a panic here
// aborts the whole run. The tool-contract sweep found two write tools —
// fs_write_file and code_cartography — panicking with a nil pointer dereference on
// some inputs but not others, which pointed at this package rather than at the
// tools.
//
// These tests exercise the store directly against the inputs that triggered it, in
// an isolated directory, so a failure is reproducible without touching the
// operator's workspace.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
)

func isolatedSnapshots(t *testing.T) *FileSnapshotStore {
	t.Helper()
	return NewFileSnapshotStore(filepath.Join(t.TempDir(), "snapshots"))
}

// TestCreateSurvivesHostilePaths is the regression guard for the crash the sweep
// found. Every one of these paths reached the store from a real tool call.
func TestCreateSurvivesHostilePaths(t *testing.T) {
	store := isolatedSnapshots(t)
	workspace := t.TempDir()
	target := filepath.Join(workspace, "target.txt")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}

	paths := []string{
		target,
		filepath.Join(workspace, "does-not-exist.txt"),
		filepath.Join(workspace, "📁", "🗂️", "file.txt"),
		filepath.Join(workspace, "日本語テキスト.txt"),
		filepath.Join(workspace, "ümlaut.txt"),
		filepath.Join(workspace, "a\x00b.txt"),
		filepath.Join(workspace, "x"),
		filepath.Join(workspace, strings.Repeat("a", 300)+".txt"),
		"",
		"../../../../etc/passwd",
		`C:\Windows\System32\config\SAM`,
	}
	for _, path := range paths {
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Errorf("Create panicked for %q: %v", path, recovered)
				}
			}()
			_, _ = store.Create(path)
		}()
	}
}

// TestRestoreRefusesPathsOutsideTheJail pins the authority boundary. Restore writes
// through security.OpenAuthorizedFile, so a snapshot of a path outside
// ./vgt_workspace cannot be replayed — correct behaviour, and the reason these tests
// assert the refusal rather than performing a round trip in a temp directory.
func TestRestoreRefusesPathsOutsideTheJail(t *testing.T) {
	store := isolatedSnapshots(t)
	target := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := store.Create(target)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := os.WriteFile(target, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Restore(id); err == nil {
		t.Fatal("Restore replayed a snapshot for a path outside the workspace jail")
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "changed" {
		t.Fatalf("a refused restore still modified the file: %q", content)
	}
}

// TestCreateCapturesContentAndExistence proves the snapshot is actually usable, which
// the refused restore above cannot show.
func TestCreateCapturesContentAndExistence(t *testing.T) {
	store := isolatedSnapshots(t)
	workspace := t.TempDir()
	existing := filepath.Join(workspace, "existing.txt")
	if err := os.WriteFile(existing, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := store.Create(existing)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	payload, _, err := security.ReadSealedFile(filepath.Join(store.dir, id+".sealed"))
	if err != nil {
		t.Fatalf("the snapshot was not written: %v", err)
	}
	var snapshot FileSnapshot
	if err := json.Unmarshal(payload, &snapshot); err != nil {
		t.Fatalf("the snapshot is unreadable: %v", err)
	}
	if string(snapshot.Content) != "payload" {
		t.Errorf("the snapshot captured %q, want %q", snapshot.Content, "payload")
	}
	if !snapshot.Existed {
		t.Error("the snapshot does not record that the file existed")
	}

	missing := filepath.Join(workspace, "not-yet.txt")
	id, err = store.Create(missing)
	if err != nil {
		t.Fatalf("Create for a missing file failed: %v", err)
	}
	payload, _, err = security.ReadSealedFile(filepath.Join(store.dir, id+".sealed"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Existed {
		t.Error("the snapshot claims a file existed that never did")
	}
}
func TestRestoreRejectsMalformedIdentifiers(t *testing.T) {
	store := isolatedSnapshots(t)
	for _, id := range []string{"", "short", strings.Repeat("s", 40), "../../etc/passwd", "snap_zzzz"} {
		if err := store.Restore(id); err == nil {
			t.Errorf("Restore accepted the malformed identifier %q", id)
		}
	}
}

func TestListArtifactsReflectsCreatedSnapshots(t *testing.T) {
	store := isolatedSnapshots(t)
	workspace := t.TempDir()
	target := filepath.Join(workspace, "artifact.txt")
	if err := os.WriteFile(target, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	id, err := store.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	artifacts, err := store.ListArtifacts()
	if err != nil {
		t.Fatalf("ListArtifacts failed: %v", err)
	}
	found := false
	for _, artifact := range artifacts {
		if artifact.ID == id {
			found = true
			if artifact.Path == "" {
				t.Error("the artifact carries no path")
			}
		}
	}
	if !found {
		t.Fatalf("the created snapshot %s is not listed among %d artifacts", id, len(artifacts))
	}
}

func TestCreateRejectsOversizedFiles(t *testing.T) {
	store := isolatedSnapshots(t)
	workspace := t.TempDir()
	large := filepath.Join(workspace, "large.bin")
	payload := make([]byte, (5<<20)+1024)
	if err := os.WriteFile(large, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(large); err == nil {
		t.Fatal("Create accepted a file above the 5 MiB snapshot boundary")
	}
}
