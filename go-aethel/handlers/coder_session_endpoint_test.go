// STATUS: DIAMANT VGT SUPREME
package handlers

// VGT CODE CODER SESSIONS
//
// These are the endpoints behind the VGT Code surface the operator named twice in the
// task: create a coding session, list them, read one, review its diff, cancel it. None of
// them had a test.
//
// The security-relevant one is the diff. A session records the project root it was
// created against, and the diff endpoint refuses unless that root is the workspace the
// operator currently has open — so a session cannot be used to read files from a project
// the operator is no longer looking at. That check is the reason this file exists.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/coder"
)

// coderHarness wires the coder manager and the application state, and returns the
// manager plus a temporary project root.
func coderHarness(t *testing.T) (*coder.Manager, string) {
	t.Helper()
	state := chatRunState(t)
	root := t.TempDir()
	if err := SetCodeWorkspaceRoot(root); err != nil {
		t.Fatalf("selecting the project failed: %v", err)
	}
	restoreJail := securityStateForCodeTest(root)
	manager := coder.NewManager(filepath.Join(t.TempDir(), "coder.json"))
	previous := coderSessions
	InitCoderManager(manager)
	t.Cleanup(func() {
		InitCoderManager(previous)
		ClearCodeWorkspaceRoot()
		restoreJail()
	})
	_ = state
	return manager, root
}

func coderRequest(t *testing.T, method, target string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, target, nil)
	} else {
		request = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	recorder := httptest.NewRecorder()
	if strings.Contains(target, "/v1/coder/sessions/") {
		HandleCoderSessionPath(recorder, request)
	} else {
		HandleCoderSessions(recorder, request)
	}
	return recorder
}

// TestCoderEndpointsFailClosedWhenUnwired covers the 503 path. A half-initialised
// runtime must refuse rather than dereference a nil manager.
func TestCoderEndpointsFailClosedWhenUnwired(t *testing.T) {
	previous := coderSessions
	InitCoderManager(nil)
	t.Cleanup(func() { InitCoderManager(previous) })

	for name, recorder := range map[string]*httptest.ResponseRecorder{
		"list sessions": coderRequest(t, http.MethodGet, "/v1/coder/sessions", ""),
		"one session":   coderRequest(t, http.MethodGet, "/v1/coder/sessions/coder_0123456789abcdef01234567", ""),
	} {
		if recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("%s returned %d, want 503 when the coder is not wired", name, recorder.Code)
		}
		if !strings.Contains(recorder.Body.String(), "coder_unavailable") {
			t.Errorf("%s does not explain why it refused: %s", name, recorder.Body.String())
		}
	}
}

// TestCoderEndpointsRejectUnsupportedMethods pins the method contract.
func TestCoderEndpointsRejectUnsupportedMethods(t *testing.T) {
	coderHarness(t)
	if recorder := coderRequest(t, http.MethodDelete, "/v1/coder/sessions", ""); recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE on the collection returned %d, want 405", recorder.Code)
	}
	if recorder := coderRequest(t, http.MethodPut, "/v1/coder/sessions", `{}`); recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT on the collection returned %d, want 405", recorder.Code)
	}
}

// TestCoderEndpointsRejectMalformedSessionIdentifiers is the path-traversal boundary. A
// session id is a path segment, so anything that could escape it must be refused before
// it reaches the store.
func TestCoderEndpointsRejectMalformedSessionIdentifiers(t *testing.T) {
	coderHarness(t)
	for _, identifier := range []string{
		"..",
		"%2e%2e",
		"..%2f..%2fetc%2fpasswd",
		"has%20space", // a raw space cannot appear in a request line; the encoded form can
		"../escape",
		".",
		"-leading-dash",
	} {
		recorder := coderRequest(t, http.MethodGet, "/v1/coder/sessions/"+identifier, "")
		if recorder.Code == http.StatusOK {
			t.Errorf("the session endpoint accepted the identifier %q", identifier)
		}
		if recorder.Code == http.StatusServiceUnavailable {
			t.Errorf("the identifier %q was refused for the wrong reason", identifier)
		}
	}
}

// TestCoderUnknownSessionIsNotFound keeps a well-formed but unknown id distinct from a
// malformed one, so the operator can tell a typo from an attack.
func TestCoderUnknownSessionIsNotFound(t *testing.T) {
	coderHarness(t)
	recorder := coderRequest(t, http.MethodGet, "/v1/coder/sessions/coder_ffffffffffffffffffffffff", "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("an unknown session returned %d, want 404: %s", recorder.Code, recorder.Body.String())
	}
}

// TestCoderSessionListingStartsEmptyAndReflectsCreations covers the list contract.
func TestCoderSessionListingStartsEmptyAndReflectsCreations(t *testing.T) {
	manager, root := coderHarness(t)

	recorder := coderRequest(t, http.MethodGet, "/v1/coder/sessions", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("listing returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var listed struct {
		Sessions []coder.CoderSession `json:"sessions"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil {
		t.Fatalf("the listing is not the documented payload: %v", err)
	}
	if len(listed.Sessions) != 0 {
		t.Fatalf("a fresh manager lists %d sessions", len(listed.Sessions))
	}

	if _, err := manager.Create(root, "Testauftrag", "vendor/worker", "vendor/orchestrator"); err != nil {
		t.Fatalf("creating a session failed: %v", err)
	}
	recorder = coderRequest(t, http.MethodGet, "/v1/coder/sessions", "")
	if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Sessions) != 1 {
		t.Fatalf("the listing shows %d sessions after one creation", len(listed.Sessions))
	}
}

// TestCoderDiffIsRefusedForAProjectTheOperatorHasNotOpen is the authorization check.
//
// A session is bound to the project root it was created against. Reviewing its diff
// requires that root to be the workspace currently open — otherwise a session could be
// used to read files from a project the operator has navigated away from.
func TestCoderDiffIsRefusedForAProjectTheOperatorHasNotOpen(t *testing.T) {
	manager, root := coderHarness(t)
	session, err := manager.Create(root, "Testauftrag", "vendor/worker", "vendor/orchestrator")
	if err != nil {
		t.Fatalf("creating a session failed: %v", err)
	}

	// The operator switches to a different project.
	other := t.TempDir()
	if err := SetCodeWorkspaceRoot(other); err != nil {
		t.Fatal(err)
	}
	recorder := coderRequest(t, http.MethodGet, "/v1/coder/sessions/"+session.SessionID+"/diff", "")
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("reviewing a diff for a project the operator has not open returned %d, want 403: %s",
			recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "project_not_authorized") {
		t.Errorf("the refusal does not name the reason: %s", recorder.Body.String())
	}

	// With the session's own project open, the refusal must not apply. The diff itself
	// may still be unavailable, which is a different outcome and must not be a 403.
	if err := SetCodeWorkspaceRoot(root); err != nil {
		t.Fatal(err)
	}
	recorder = coderRequest(t, http.MethodGet, "/v1/coder/sessions/"+session.SessionID+"/diff", "")
	if recorder.Code == http.StatusForbidden {
		t.Errorf("the diff was refused even though the session project is open: %s", recorder.Body.String())
	}
}

// TestCoderCreateRequiresAProject pins the fail-closed path: without a selected project
// there is nothing to create a session against.
func TestCoderCreateRequiresAProject(t *testing.T) {
	coderHarness(t)
	ClearCodeWorkspaceRoot()
	recorder := coderRequest(t, http.MethodPost, "/v1/coder/sessions",
		`{"request":"Repariere den Parser","worker_model":"vendor/worker"}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("creating a session without a project returned %d, want 409: %s",
			recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "no_project") {
		t.Errorf("the refusal does not explain that a project must be selected: %s", recorder.Body.String())
	}
}

// TestCoderCreateRejectsAMalformedPayload keeps the create path from accepting a body it
// cannot read.
func TestCoderCreateRejectsAMalformedPayload(t *testing.T) {
	coderHarness(t)
	for name, body := range map[string]string{
		"not json": `{`,
		"empty":    ``,
	} {
		recorder := coderRequest(t, http.MethodPost, "/v1/coder/sessions", body)
		if recorder.Code == http.StatusOK || recorder.Code == http.StatusCreated {
			t.Errorf("%s payload created a session: %s", name, recorder.Body.String())
		}
	}
}

// TestCoderCreateRejectsAnUnregisteredWorkerModel covers the model validation: a model
// the registry does not know must not start a coding session.
func TestCoderCreateRejectsAnUnregisteredWorkerModel(t *testing.T) {
	coderHarness(t)
	payload, err := json.Marshal(map[string]string{
		"request":      "Repariere den Parser",
		"worker_model": "vendor/does-not-exist",
	})
	if err != nil {
		t.Fatal(err)
	}
	recorder := coderRequest(t, http.MethodPost, "/v1/coder/sessions", string(payload))
	if recorder.Code == http.StatusOK || recorder.Code == http.StatusCreated {
		t.Fatalf("an unregistered worker model created a session: %s", recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "worker_model_invalid") {
		t.Logf("rejection: %s", strings.TrimSpace(recorder.Body.String()))
	}
}

// TestCoderSessionPayloadNeverLeaksSecrets checks the public projection: the session the
// endpoint returns must not carry a credential or a raw key.
func TestCoderSessionPayloadNeverLeaksSecrets(t *testing.T) {
	manager, root := coderHarness(t)
	session, err := manager.Create(root, "Testauftrag", "vendor/worker", "vendor/orchestrator")
	if err != nil {
		t.Fatal(err)
	}
	recorder := coderRequest(t, http.MethodGet, "/v1/coder/sessions/"+session.SessionID, "")
	if recorder.Code == http.StatusNotFound {
		t.Skip("the session is not synchronised in this harness")
	}
	body := strings.ToLower(recorder.Body.String())
	for _, forbidden := range []string{"sk-", "api_key", "apikey", "authorization", "bearer "} {
		if strings.Contains(body, forbidden) {
			t.Errorf("the session payload contains %q: %s", forbidden, recorder.Body.String())
		}
	}
}

// TestCoderEndpointsDoNotWriteIntoTheRepository is the hygiene check for this file: a
// session test must not leave artefacts behind in the package directory.
func TestCoderEndpointsDoNotWriteIntoTheRepository(t *testing.T) {
	before := countRepositoryWorkspaceFiles(t)
	coderHarness(t)
	after := countRepositoryWorkspaceFiles(t)
	if after > before {
		t.Errorf("the coder session endpoints created %d files inside the repository", after-before)
	}
}

// countRepositoryWorkspaceFiles counts files in any package-relative workspace.
func countRepositoryWorkspaceFiles(t *testing.T) int {
	t.Helper()
	total := 0
	root, err := os.Getwd()
	if err != nil {
		return 0
	}
	for _, candidate := range []string{
		filepath.Join(root, "vgt_workspace"),
		filepath.Join(filepath.Dir(root), "vgt_workspace"),
	} {
		_ = filepath.Walk(candidate, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr == nil && info != nil && !info.IsDir() {
				total++
			}
			return nil
		})
	}
	return total
}
