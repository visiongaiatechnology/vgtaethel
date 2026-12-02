// STATUS: DIAMANT VGT SUPREME
package coder

// BOUNDED REPOSITORY CONTEXT TESTS
//
// The context is model input built from operator files, which makes it a trust
// boundary: it must stay bounded (hard byte caps), must never carry binaries or
// private keys, and must state an unavailable project root instead of silently
// producing an empty block. These tests pin those three properties.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
)

func projectContextTestRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "AGENTS.md"), "# Rules\n\nOnly touch the project root.\napi_key = sk-live-super-secret-value\n")
	writeTestFile(t, filepath.Join(root, "README.md"), "# Demo\n\nA small project used by the repository-context test.\n")
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.test\n\ngo 1.22\n")
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {}\n")
	writeTestFile(t, filepath.Join(root, "notes.txt"), "operator note\n")
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "node_modules", "pkg", "index.js"), "module.exports = 1\n")
	if err := os.MkdirAll(filepath.Join(root, "src", "deep", "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "src", "deep", "deeper", "too_deep.go"), "package deeper\n")
	writeTestFile(t, filepath.Join(root, "src", "main.go"), "package src\n")
	return root
}

func TestProjectContextIncludesBoundedRepositoryEvidence(t *testing.T) {
	root := projectContextTestRoot(t)
	context := BuildProjectContext(root)
	if context.Error != "" {
		t.Fatalf("context error for an existing root: %s", context.Error)
	}
	if context.RequestedRoot != root || context.ActiveRoot == "" {
		t.Fatalf("active root not recorded: requested=%q active=%q", context.RequestedRoot, context.ActiveRoot)
	}
	if len(context.Guidelines) == 0 || context.Guidelines[0].Path != "AGENTS.md" {
		t.Fatalf("AGENTS.md guideline missing: %+v", context.Guidelines)
	}
	if len(context.Manifests) == 0 || context.Manifests[0].Path != "go.mod" {
		t.Fatalf("go.mod manifest missing: %+v", context.Manifests)
	}
	tree := strings.Join(context.Tree, "\n")
	for _, expected := range []string{"main.go", "src/main.go", "README.md", "go.mod"} {
		if !strings.Contains(tree, expected) {
			t.Errorf("file tree misses %q: %s", expected, tree)
		}
	}
	for _, forbidden := range []string{"node_modules", "too_deep.go"} {
		if strings.Contains(tree, forbidden) {
			t.Errorf("file tree leaks ignored/deep entry %q: %s", forbidden, tree)
		}
	}
	rendered := context.Render()
	for _, marker := range []string{
		"REPOSITORY CONTEXT (bounded, read-only snapshot",
		"ACTIVE PROJECT ROOT: ",
		"ACTIVE PROJECT ROOT: " + context.ActiveRoot,
		"REPOSITORY GUIDELINES: AGENTS.md",
		"BUILD MANIFEST: go.mod",
		"WORKTREE:",
		"END REPOSITORY CONTEXT",
	} {
		if !strings.Contains(rendered, marker) {
			t.Errorf("rendered context misses %q", marker)
		}
	}
}

func TestProjectContextRedactsSecretLikeContent(t *testing.T) {
	root := projectContextTestRoot(t)
	rendered := BuildProjectContext(root).Render()
	if strings.Contains(rendered, "sk-live-super-secret-value") {
		t.Fatal("the rendered context leaked the credential value from AGENTS.md")
	}
	if !strings.Contains(rendered, "api_key = [REDACTED]") {
		t.Fatalf("the credential line was not redacted in place: %s", rendered)
	}
	if strings.Contains(rendered, "BEGIN RSA PRIVATE KEY") {
		t.Fatal("the rendered context leaked private key material")
	}
}

func TestProjectContextRefusesBinaryAndKeyMaterial(t *testing.T) {
	root := t.TempDir()
	canonicalRoot, canonicalErr := security.CanonicalDir(root)
	if canonicalErr != nil {
		t.Fatal(canonicalErr)
	}
	binary := filepath.Join(canonicalRoot, "binary.bin")
	if err := os.WriteFile(binary, []byte{0x00, 0x01, 0xff, 0xfe}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := readProjectContextFile(canonicalRoot, "binary.bin", 1000); ok {
		t.Fatal("a NUL-containing binary file was accepted as repository context")
	}
	keyPath := filepath.Join(canonicalRoot, "key.pem")
	writeTestFile(t, keyPath, "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----\n")
	file, ok := readProjectContextFile(canonicalRoot, "key.pem", 1000)
	if !ok {
		t.Fatal("the key file was not recognized as a readable file")
	}
	if strings.Contains(file.Content, "MIIEowIBAAKCAQEA") {
		t.Fatal("private key material was included in the context file")
	}
	if !strings.Contains(file.Content, "REDACTED") {
		t.Fatalf("key material was not visibly redacted: %q", file.Content)
	}
	if _, ok := readProjectContextFile(canonicalRoot, "random/does-not-exist.txt", 1000); ok {
		t.Fatal("a path outside the project root was read")
	}
}

func TestProjectContextRenderHonoursTheByteCap(t *testing.T) {
	context := ProjectContext{
		ActiveRoot: "/workspace/project",
		VCSMode:    "GIT",
		Guidelines: []ProjectContextFile{{Path: "AGENTS.md", Bytes: 40000, Content: strings.Repeat("rule line\n", 4000)}},
		Manifests:  []ProjectContextFile{{Path: "go.mod", Bytes: 2000, Content: "module example.test\n"}},
		Tree:       []string{"main.go", "src/app.go"},
	}
	rendered := context.Render()
	if len(rendered) > ProjectContextMaxBytes {
		t.Fatalf("rendered context is %d bytes, above the hard cap %d", len(rendered), ProjectContextMaxBytes)
	}
	if !strings.Contains(rendered, "repository context truncated at the byte cap") {
		t.Fatalf("an over-budget context must state the truncation: %d bytes", len(rendered))
	}
	if !strings.HasSuffix(rendered, "END REPOSITORY CONTEXT") {
		t.Fatal("the truncated context lost its end marker")
	}
}

func TestProjectContextFailsVisibleWhenRootIsUnknown(t *testing.T) {
	unknown := BuildProjectContext("")
	if unknown.Error == "" {
		t.Fatal("an empty project root was accepted")
	}
	rendered := unknown.Render()
	for _, marker := range []string{"ACTIVE PROJECT ROOT: UNKNOWN", "CONTEXT UNAVAILABLE", "END REPOSITORY CONTEXT"} {
		if !strings.Contains(rendered, marker) {
			t.Errorf("unknown-root block misses %q: %s", marker, rendered)
		}
	}

	missing := filepath.Join(t.TempDir(), "not-a-project")
	missingContext := BuildProjectContext(missing)
	if missingContext.Error == "" {
		t.Fatal("a missing project directory was accepted")
	}
	if block := missingContext.Render(); !strings.Contains(block, missing) || !strings.Contains(block, "CONTEXT UNAVAILABLE") {
		t.Fatalf("a missing root must be named and explained: %s", block)
	}

	refusal := ProjectContextRefusal("/workspace/other", "the operator has a different project open")
	if !strings.Contains(refusal, "CONTEXT UNAVAILABLE: the operator has a different project open") ||
		!strings.Contains(refusal, "ACTIVE PROJECT ROOT: /workspace/other") {
		t.Fatalf("the refusal block is not self-explaining: %s", refusal)
	}
}

func TestRepositoryContextPromptSurvivesAnUnreadableRoot(t *testing.T) {
	block := RepositoryContextPrompt("")
	if !strings.Contains(block, "CONTEXT UNAVAILABLE") || !strings.Contains(block, "END REPOSITORY CONTEXT") {
		t.Fatalf("the never-fail entry point returned an unusable block: %s", block)
	}
}

func TestProjectContextEmptyProjectStillRenders(t *testing.T) {
	root := t.TempDir()
	context := BuildProjectContext(root)
	if context.Error != "" {
		t.Fatalf("an empty project root must not be an error: %s", context.Error)
	}
	rendered := context.Render()
	if !strings.Contains(rendered, "no text files inside the depth/ignore filter") {
		t.Fatalf("an empty tree must be stated, not silently omitted: %s", rendered)
	}
}
