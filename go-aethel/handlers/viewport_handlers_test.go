package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
)

func TestSphereEnginesAccessorSharesTheHandlerEngines(t *testing.T) {
	initTestSphereEnv(t)

	runtime := SphereEngines()
	if runtime == nil {
		t.Fatal("SphereEngines returned nil after InitSphereServices")
	}
	if runtime.Service == nil || runtime.Documents == nil || runtime.Travel == nil || runtime.Planner == nil || runtime.Research == nil || runtime.Notes == nil || runtime.Relations == nil || runtime.Attachments == nil {
		t.Fatalf("SphereEngines returned an incomplete runtime: %+v", runtime)
	}
	if runtime.DocumentEngine() != runtime.Documents || runtime.TravelEngine() != runtime.Travel || runtime.NotesEngine() != runtime.Notes || runtime.RelationsEngine() != runtime.Relations || runtime.AttachmentsEngine() != runtime.Attachments {
		t.Fatal("nil-safe accessors do not return the runtime engines")
	}

	var absent *SphereRuntime
	if absent.DocumentEngine() != nil || absent.TravelEngine() != nil || absent.PlannerEngine() != nil ||
		absent.ResearchEngine() != nil || absent.NotesEngine() != nil || absent.RelationsEngine() != nil ||
		absent.AttachmentsEngine() != nil || absent.SendToService() != nil {
		t.Fatal("a nil runtime must expose no engines")
	}
}

func TestLegacyDocumentEndpointIsReadOnly(t *testing.T) {
	root := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}

	// A POST used to write raw HTML into ./vgt_workspace/sphere_document.html, a
	// second document store the Writer UI no longer reads. It must now refuse
	// explicitly and leave the filesystem untouched.
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/sphere/document", strings.NewReader("<p>injected</p>"))
	handleSphereDocument(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("legacy write returned %d, want 405: %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "legacy_document_write_retired") {
		t.Fatalf("legacy write refusal does not name the condition: %s", recorder.Body.String())
	}
	written := filepath.Join(security.WorkspaceDir, "sphere_document.html")
	if _, statErr := os.Stat(written); statErr == nil || !os.IsNotExist(statErr) {
		t.Fatalf("legacy write created a file at %s (err=%v)", written, statErr)
	}

	// The GET half stays: it is the one-time import of an older build's file.
	// It answers as data, never as an HTML document on the app origin.
	getRecorder := httptest.NewRecorder()
	handleSphereDocument(getRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/document", nil))
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("legacy read returned %d: %s", getRecorder.Code, getRecorder.Body.String())
	}
	if contentType := getRecorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/plain") {
		t.Fatalf("legacy read served %q, want text/plain", contentType)
	}
	if getRecorder.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("legacy read is missing nosniff")
	}
}

func TestSphereWorkspaceIndexExposesOnlySafeMetadata(t *testing.T) {
	root := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(root, "vgt_workspace")
	if err := os.MkdirAll(filepath.Join(ws, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "notes", "brief.md"), []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "vault.key"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("TOKEN=no"), 0600); err != nil {
		t.Fatal(err)
	}

	// handleSphereWorkspace walks security.WorkspaceDir (./vgt_workspace relative to CWD).
	_ = security.WorkspaceDir
	recorder := httptest.NewRecorder()
	handleSphereWorkspace(recorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/workspace", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("workspace index returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Entries []sphereWorkspaceEntry `json:"entries"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	joined := make([]string, 0, len(payload.Entries))
	for _, entry := range payload.Entries {
		joined = append(joined, entry.Path)
	}
	visible := strings.Join(joined, "\n")
	if !strings.Contains(visible, "notes") || strings.Contains(visible, "vault.key") || strings.Contains(visible, ".env") {
		t.Fatalf("unsafe workspace index: %s", visible)
	}
}
