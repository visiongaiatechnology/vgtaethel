// STATUS: DIAMANT VGT SUPREME
package handlers

// VGT CODE WORKSPACE API
//
// These are the editor's own endpoints: the file tree, the file read and the file
// write. They are what the operator's VGT Code surface calls, and none of them had a
// test. The code was hardened in an earlier round — path jail, size boundary, binary
// rejection, unknown-field rejection, pre-write snapshot — and hardening that is never
// exercised is an assumption.
//
// Everything runs against a temporary project selected through the real
// SetCodeWorkspaceRoot. The snapshot store is rooted at a process-relative path, so the
// write tests relocate the working directory first; otherwise a test would deposit
// snapshots in the operator's own workspace.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// codeProject creates a temporary project, selects it, and returns its root.
func codeProject(t *testing.T) string {
	t.Helper()
	// Relocate first. The snapshot store is rooted at ./vgt_workspace/file_snapshots and
	// the engine captures desktop evidence through other relative paths, so a test that
	// forgets this deposits artefacts inside the repository. Two tests did exactly that
	// before the relocation moved here, where it cannot be omitted.
	t.Chdir(t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "internal"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "internal", "util.go"), []byte("package internal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Directories the tree must skip.
	for _, skipped := range []string{".git", "node_modules", "vendor"} {
		directory := filepath.Join(root, skipped)
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "noise.txt"), []byte("noise"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetCodeWorkspaceRoot(root); err != nil {
		t.Fatalf("selecting the project failed: %v", err)
	}
	// The jail has to authorise the temporary project, otherwise every path is
	// rejected as an escape — which is what an earlier version of this file measured.
	restore := securityStateForCodeTest(root)
	t.Cleanup(func() {
		ClearCodeWorkspaceRoot()
		restore()
	})
	return root
}

func getCodeFile(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/v1/code/workspace/file?path="+path, nil)
	recorder := httptest.NewRecorder()
	HandleCodeWorkspaceFile(recorder, request)
	return recorder
}

func putCodeFile(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPut, "/v1/code/workspace/file", strings.NewReader(body))
	recorder := httptest.NewRecorder()
	HandleCodeWorkspaceFile(recorder, request)
	return recorder
}

func getCodeTree(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/v1/code/workspace/tree?path="+path, nil)
	recorder := httptest.NewRecorder()
	HandleCodeWorkspaceTree(recorder, request)
	return recorder
}

func TestCodeWorkspaceRequiresAProject(t *testing.T) {
	ClearCodeWorkspaceRoot()
	for name, recorder := range map[string]*httptest.ResponseRecorder{
		"tree":  getCodeTree(t, "."),
		"read":  getCodeFile(t, "main.go"),
		"write": putCodeFile(t, `{"path":"main.go","content":"x"}`),
	} {
		if recorder.Code != http.StatusConflict {
			t.Errorf("%s without a project returned %d, want 409", name, recorder.Code)
		}
		if !strings.Contains(recorder.Body.String(), "no_project") {
			t.Errorf("%s does not explain that no project is selected: %s", name, recorder.Body.String())
		}
	}
}

func TestCodeTreeListsTheProjectAndSkipsNoise(t *testing.T) {
	codeProject(t)
	recorder := getCodeTree(t, ".")
	if recorder.Code != http.StatusOK {
		t.Fatalf("the tree returned %d: %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, expected := range []string{"main.go", "internal"} {
		if !strings.Contains(body, expected) {
			t.Errorf("the tree omits %q: %s", expected, body)
		}
	}
	for _, skipped := range []string{"node_modules", "vendor"} {
		if strings.Contains(body, skipped) {
			t.Errorf("the tree includes %q, which the editor must not traverse", skipped)
		}
	}
	if strings.Contains(body, "noise.txt") {
		t.Error("the tree descends into a skipped directory")
	}
}

func TestCodeTreeRejectsTraversalAndUnknownDirectories(t *testing.T) {
	codeProject(t)
	for _, path := range []string{"../", "..%2F..%2F", "../../../../etc"} {
		recorder := getCodeTree(t, path)
		if recorder.Code == http.StatusOK {
			t.Errorf("the tree accepted the escaping path %q", path)
		}
	}
	// The path jail rejects an unresolvable path before the 404 branch is reached, so a
	// refusal is what matters; the exact code is an implementation detail.
	if recorder := getCodeTree(t, "does-not-exist"); recorder.Code == http.StatusOK {
		t.Error("an unknown directory was accepted")
	}
}

func TestCodeFileReadReturnsContent(t *testing.T) {
	codeProject(t)
	recorder := getCodeFile(t, "main.go")
	if recorder.Code != http.StatusOK {
		t.Fatalf("reading a project file returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Size    int    `json:"size_bytes"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("the response is not the documented payload: %v", err)
	}
	if payload.Content != "package main\n" {
		t.Errorf("content is %q", payload.Content)
	}
	if payload.Size != len("package main\n") {
		t.Errorf("size is %d", payload.Size)
	}
	if payload.Path == "" {
		t.Error("the response carries no relative path, so the editor cannot label the tab")
	}
}

func TestCodeFileReadRejectsEscapesAndUnreadableFiles(t *testing.T) {
	codeProject(t)
	for _, path := range []string{"../outside.go", "..%2Foutside.go", "../../../../etc/passwd"} {
		if recorder := getCodeFile(t, path); recorder.Code == http.StatusOK {
			t.Errorf("the reader accepted the escaping path %q", path)
		}
	}
	if recorder := getCodeFile(t, "missing.go"); recorder.Code == http.StatusOK {
		t.Error("a missing file was accepted")
	}
}

func TestCodeFileReadRejectsBinaryAndOversizedFiles(t *testing.T) {
	root := codeProject(t)

	binary := filepath.Join(root, "image.bin")
	if err := os.WriteFile(binary, []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0x01, 0x02}, 0o600); err != nil {
		t.Fatal(err)
	}
	if recorder := getCodeFile(t, "image.bin"); recorder.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a binary file returned %d, want 415", recorder.Code)
	}

	large := filepath.Join(root, "large.txt")
	if err := os.WriteFile(large, bytes.Repeat([]byte("a"), (2<<20)+16), 0o600); err != nil {
		t.Fatal(err)
	}
	if recorder := getCodeFile(t, "large.txt"); recorder.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized file returned %d, want 413", recorder.Code)
	}
}

func TestCodeFileWriteSavesContentAndReturnsASnapshot(t *testing.T) {
	// The snapshot store is rooted at ./vgt_workspace relative to the working
	// directory, so the write must land in a temporary one.
	root := codeProject(t)

	const content = "package main\n\nfunc main() {}\n"
	payload, err := json.Marshal(map[string]string{"path": "main.go", "content": content})
	if err != nil {
		t.Fatal(err)
	}
	recorder := putCodeFile(t, string(payload))
	if recorder.Code != http.StatusOK {
		t.Fatalf("saving a project file returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Path       string `json:"path"`
		Size       int    `json:"size_bytes"`
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.SnapshotID == "" {
		t.Error("the save reports no snapshot, so the operator cannot undo it")
	}
	if response.Size != len(content) {
		t.Errorf("reported size is %d, want %d", response.Size, len(content))
	}
	written, err := os.ReadFile(filepath.Join(root, "main.go"))
	if err != nil {
		t.Fatalf("the file was not written: %v", err)
	}
	if string(written) != content {
		t.Errorf("written content is %q", written)
	}
	// The editor requests 0600, but on Windows the mode bits are not the effective
	// access control: the ACL is. Asserting the bits there would report a permission
	// problem that does not exist.
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(filepath.Join(root, "main.go"))
		if statErr != nil {
			t.Fatal(statErr)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("the saved file is readable by other accounts: %v", info.Mode().Perm())
		}
	}
}

func TestCodeFileWriteRejectsMalformedPayloads(t *testing.T) {
	root := codeProject(t)

	cases := []struct {
		name string
		body string
	}{
		{"unknown field", `{"path":"main.go","content":"x","extra":true}`},
		{"two payloads", `{"path":"main.go","content":"x"}{"path":"main.go","content":"y"}`},
		{"not json", `{`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := putCodeFile(t, testCase.body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("%s returned %d, want 400", testCase.name, recorder.Code)
			}
		})
	}
	// Nothing may have been written by a rejected request.
	payload, err := os.ReadFile(filepath.Join(root, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != "package main\n" {
		t.Errorf("a rejected write modified the file: %q", payload)
	}
}

func TestCodeFileWriteRejectsEscapingPaths(t *testing.T) {
	root := codeProject(t)

	// Only genuine traversal belongs here. A percent-encoded slash in a JSON body is a
	// literal filename, not an encoded separator, so accepting it would be correct — an
	// earlier version of this test asserted the status code and reported a false escape.
	for _, path := range []string{"../escaped.go", "internal/../../escaped.go", "..\\escaped.go"} {
		payload, err := json.Marshal(map[string]string{"path": path, "content": "x"})
		if err != nil {
			t.Fatal(err)
		}
		recorder := putCodeFile(t, string(payload))
		if recorder.Code == http.StatusOK {
			t.Errorf("the editor accepted the escaping path %q", path)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escaped.go")); err == nil {
		t.Fatal("a write escaped the selected project")
	}
	if _, err := os.Stat(filepath.Join(root, "escaped.go")); err == nil {
		t.Fatal("a traversal path still wrote inside the project")
	}
}

func TestCodeWorkspaceRejectsUnsupportedMethods(t *testing.T) {
	codeProject(t)
	request := httptest.NewRequest(http.MethodDelete, "/v1/code/workspace/file", nil)
	recorder := httptest.NewRecorder()
	HandleCodeWorkspaceFile(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE returned %d, want 405", recorder.Code)
	}
	request = httptest.NewRequest(http.MethodPost, "/v1/code/workspace/tree", nil)
	recorder = httptest.NewRecorder()
	HandleCodeWorkspaceTree(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST on the tree returned %d, want 405", recorder.Code)
	}
}
