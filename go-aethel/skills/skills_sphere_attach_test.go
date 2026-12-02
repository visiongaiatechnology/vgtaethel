package skills

// sphere_attach_file is the agent-facing attachment tool. These tests use a temp directory
// as the active workspace, so they never read or write the repository's vgt_workspace.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
	"go-aethel/sphere"
	"go-aethel/sphere/attachments"
)

func newAttachToolRuntime(t *testing.T) (*SphereAttachFileSkill, *attachments.Engine, *sphere.ObjectStore, string) {
	t.Helper()
	workspace := t.TempDir()
	service, err := sphere.NewService(t.TempDir())
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	owner := &sphere.SphereObject{ID: "DOC-1", Type: sphere.TypeDocument, Title: "Befund", Data: json.RawMessage(`{}`)}
	if err := store.Put(owner); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	engine := attachments.NewEngine(store, filepath.Join(t.TempDir(), "blobs"))
	// The tool reads through security.ValidatePathForAccess; make the temp dir the active
	// workspace and restore the previous context afterwards.
	security.InitState(nil, func() string { return workspace })
	t.Cleanup(func() { security.InitState(nil) })
	return &SphereAttachFileSkill{Engine: engine}, engine, store, workspace
}

func TestSphereAttachFileCopiesWorkspaceFile(t *testing.T) {
	skill, engine, _, workspace := newAttachToolRuntime(t)
	path := filepath.Join(workspace, "befund.txt")
	payload := []byte("Befund: Lieferkette unterbrochen.")
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	result, err := executeSkill(t, skill, `{"object_id":"DOC-1","path":"befund.txt","display_name":"Befund 1.txt"}`)
	if err != nil {
		t.Fatalf("attach failed: %v", err)
	}
	if !strings.Contains(result, "Anhang") || !strings.Contains(result, "DOC-1") {
		t.Fatalf("attach result does not describe the stored attachment: %q", result)
	}

	list, err := engine.ListByObject("DOC-1")
	if err != nil {
		t.Fatalf("ListByObject: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("owner has %d attachments, want 1", len(list))
	}
	if list[0].FileName != "Befund 1.txt" || list[0].SizeBytes != int64(len(payload)) {
		t.Fatalf("attachment metadata mismatch: %+v", list[0])
	}
	_, data, err := engine.Open(list[0].ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if string(data) != string(payload) {
		t.Fatalf("stored bytes differ from the file: %q", data)
	}
}

func TestSphereAttachFileRefusesEscapesAndBadInput(t *testing.T) {
	skill, _, _, workspace := newAttachToolRuntime(t)

	if _, err := executeSkill(t, skill, `{"object_id":"DOC-1","path":"missing.txt"}`); err == nil {
		t.Fatal("a missing file was attached")
	}
	outside := filepath.Join(filepath.Dir(workspace), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatalf("write outside fixture: %v", err)
	}
	if _, err := executeSkill(t, skill, `{"object_id":"DOC-1","path":"../outside.txt"}`); err == nil {
		t.Fatal("a path traversal outside the workspace was attached")
	}
	if _, err := executeSkill(t, skill, `{"object_id":"DOC-1","path":"."}`); err == nil {
		t.Fatal("a directory was attached")
	}

	empty := filepath.Join(workspace, "empty.txt")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatalf("write empty fixture: %v", err)
	}
	if _, err := executeSkill(t, skill, `{"object_id":"DOC-1","path":"empty.txt"}`); err == nil {
		t.Fatal("an empty file was attached")
	}

	for name, payload := range map[string]string{
		"missing object id": `{"path":"befund.txt"}`,
		"missing path":      `{"object_id":"DOC-1"}`,
		"unknown field":     `{"object_id":"DOC-1","path":"befund.txt","unexpected":true}`,
		"unknown owner":     `{"object_id":"DOC-MISSING","path":"befund.txt"}`,
	} {
		if err := os.WriteFile(filepath.Join(workspace, "befund.txt"), []byte("x"), 0600); err != nil {
			t.Fatalf("write fixture: %v", err)
		}
		if _, err := executeSkill(t, skill, payload); err == nil {
			t.Fatalf("%s was accepted by the attach tool", name)
		}
	}

	var noEngine *SphereAttachFileSkill
	if _, err := executeSkill(t, noEngine, `{"object_id":"DOC-1","path":"befund.txt"}`); err == nil {
		t.Fatal("attach reported success without an engine")
	}
}

func TestSphereAttachFileRejectsOversizedFile(t *testing.T) {
	skill, _, _, workspace := newAttachToolRuntime(t)
	oversized := filepath.Join(workspace, "big.bin")
	handle, err := os.Create(oversized)
	if err != nil {
		t.Fatalf("create oversized fixture: %v", err)
	}
	// Sparse file: the size check must reject before the bytes are read into memory.
	if err := handle.Truncate(attachments.MaxAttachmentBytes + 1); err != nil {
		handle.Close()
		t.Fatalf("truncate oversized fixture: %v", err)
	}
	handle.Close()
	if _, err := executeSkill(t, skill, `{"object_id":"DOC-1","path":"big.bin"}`); err == nil {
		t.Fatal("an oversized file was attached")
	}
}
