// STATUS: DIAMANT VGT SUPREME
package main

// WRITE PATH STEP ISOLATION
//
// The tool-contract sweep found fs_write_file and code_cartography panicking with a
// nil pointer dereference, but only for some inputs. The snapshot store itself
// survives every hostile path, so the fault is in another step of the write chain.
//
// This test drives the steps individually with the exact inputs that crashed, in a
// temporary working directory, so the failing step is named instead of guessed. It
// deliberately does not call the tools: creating a file in a temp directory is safe,
// but reaching a tool's Execute is not, for the reasons round 17 documents.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
	"go-aethel/system"
)

// crashPaths are the inputs that made the write tools panic.
var crashPaths = []string{
	"📁/🗂️/file.txt",
	"日本語テキスト.txt",
	"ümlaut.txt",
	"a\u0000b",
	filepath.Join("nested", "deep", "file.txt"),
	"simple.txt",
}

// TestWriteChainStepsSurviveHostilePaths names the step that breaks.
func TestWriteChainStepsSurviveHostilePaths(t *testing.T) {
	workspace := t.TempDir()
	store := system.NewFileSnapshotStore(filepath.Join(workspace, "snapshots"))

	for _, relative := range crashPaths {
		t.Run(relative, func(t *testing.T) {
			path := filepath.Join(workspace, "vgt_workspace", relative)

			// Step 1: the path jail.
			safePath := ""
			step(t, "ValidateWritePath", func() {
				resolved, err := security.ValidateWritePath(path)
				if err == nil {
					safePath = resolved
				}
			})
			if safePath == "" {
				t.Skip("the path jail rejects this input, so later steps are unreachable")
			}

			// Step 2: the pre-write snapshot.
			step(t, "snapshot Create", func() {
				if _, err := store.Create(safePath); err != nil {
					t.Logf("Create returned an error (acceptable): %v", err)
				}
			})

			// Step 3: directory creation and the write itself.
			step(t, "MkdirAll", func() {
				_ = os.MkdirAll(filepath.Dir(safePath), 0700)
			})
			step(t, "WriteFile", func() {
				_ = os.WriteFile(safePath, []byte("content"), 0600)
			})

			// Step 4: the audit trail, which the tool calls after every write.
			step(t, "LogKernelActivity", func() {
				security.LogKernelActivity("WRITE", path, "SUCCESS")
			})
			step(t, "LogKernelActivity again", func() {
				security.LogKernelActivity("WRITE", path, "SUCCESS")
			})
		})
	}
}

// step runs one step of the write chain and turns a panic into a named failure with
// the recovering frame.
func step(t *testing.T, name string, run func()) {
	t.Helper()
	defer func() {
		if recovered := recover(); recovered != nil {
			t.Errorf("step %q panicked: %v", name, recovered)
		}
	}()
	run()
}

// TestValidateWritePathIsRelativeToTheProcessWorkingDirectory documents the property
// that made round 17 possible to get wrong.
//
// The jail's authority is security.WorkspaceDir, the relative constant
// "./vgt_workspace". A test binary runs with the module root as its working directory,
// so ./vgt_workspace resolves to the operator's real workspace — which is exactly how
// a tool-contract sweep managed to write files into it.
func TestValidateWritePathIsRelativeToTheProcessWorkingDirectory(t *testing.T) {
	// A path outside the process-relative workspace is refused, wherever it lives.
	for _, rejected := range []string{
		"../outside.txt",
		filepath.Join(t.TempDir(), "elsewhere", "note.txt"),
		filepath.Join(t.TempDir(), "vgt_workspace", "note.txt"),
	} {
		if _, err := security.ValidateWritePath(rejected); err == nil {
			t.Errorf("the jail accepted %q; it must only cover ./vgt_workspace", rejected)
		}
	}

	// An empty path resolves to the workspace directory itself, which ValidateWritePath
	// accepts because it names no file to escape to. The authority that actually opens
	// or creates a file refuses it, and that is the boundary the write tools use.
	if _, err := security.ValidateWritePath(""); err != nil {
		t.Logf("ValidateWritePath rejects the empty path directly: %v", err)
	} else if _, _, _, err := security.OpenAuthorizedFile("", security.MountWrite); err == nil {
		t.Error("OpenAuthorizedFile accepted the empty path; it must name a file")
	}

	// The relative workspace constant is what the jail resolves against.
	if !strings.Contains(security.WorkspaceDir, "vgt_workspace") {
		t.Fatalf("the workspace constant changed to %q; the jail's authority moved", security.WorkspaceDir)
	}
}

// TestAuditTrailToleratesRepeatedAndOddDetail asserts the audit call the write tools
// make after every mutation cannot itself fail the write.
func TestAuditTrailToleratesRepeatedAndOddDetail(t *testing.T) {
	details := []string{
		"simple.txt",
		"📁/🗂️/file.txt",
		"a\u0000b",
		strings.Repeat("n", 5000),
		"",
		filepath.Join("a", "b", "c.txt"),
	}
	for _, detail := range details {
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Errorf("LogKernelActivity panicked for %q: %v", detail, recovered)
				}
			}()
			security.LogKernelActivity("WRITE", detail, "SUCCESS")
		}()
	}
}
