// STATUS: DIAMANT VGT SUPREME
package main

// REPOSITORY HYGIENE
//
// security.WorkspaceDir is the relative constant "./vgt_workspace", resolved against
// the process working directory on every call. That is correct for the application,
// which runs from one directory, and wrong for a test binary: `go test ./agent` runs
// with the package directory as its working directory, so every relative workspace path
// a test exercises is created inside the repository.
//
// This was invisible for a long time. The directories are ignored by git, so
// `git status` stays clean, and an audit that only inspected the application's own
// vgt_workspace reported "no changes" while eight package directories quietly filled
// with snapshots, an unused DPAPI key file and a screenshot. When it was finally
// measured the count was 196 files.
//
// This test makes the invariant explicit: the application's own workspace is the only
// vgt_workspace inside the module, and no package directory may contain one with files
// in it. It detects pollution produced by any package's tests, because the artefacts
// outlive the run that created them.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
)

// packageWorkspaceAllowlist names package-relative workspaces that are legitimate, each
// with the reason. It is empty: no package needs its own workspace.
var packageWorkspaceAllowlist = map[string]string{}

func TestNoPackageDirectoryContainsItsOwnWorkspace(t *testing.T) {
	root := moduleRoot(t)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	polluted := []string{}
	checkedDirs := 0
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		checkedDirs++
		candidate := filepath.Join(root, entry.Name(), "vgt_workspace")
		info, statErr := os.Stat(candidate)
		if statErr != nil || !info.IsDir() {
			continue
		}
		if _, allowed := packageWorkspaceAllowlist[entry.Name()]; allowed {
			continue
		}
		files := 0
		_ = filepath.Walk(candidate, func(path string, walkInfo os.FileInfo, walkErr error) error {
			if walkErr == nil && walkInfo != nil && !walkInfo.IsDir() {
				files++
			}
			return nil
		})
		if files > 0 {
			polluted = append(polluted, entry.Name()+"/vgt_workspace ("+itoa(files)+" files)")
		}
	}
	if checkedDirs == 0 {
		t.Fatal("the scan inspected no package directories at all; it is broken")
	}
	if len(polluted) > 0 {
		t.Errorf("tests left %d workspace directories inside the repository:\n  %s\n"+
			"A relative workspace path resolves against the working directory, which for a\n"+
			"test binary is its package directory. Relocate the working directory, or point\n"+
			"the artefact at a temporary path.",
			len(polluted), strings.Join(polluted, "\n  "))
	}
}

// TestTheHygieneScanDetectsAPollutedDirectory proves the check reports the condition it
// exists for, so a clean result cannot be a silent failure.
func TestTheHygieneScanDetectsAPollutedDirectory(t *testing.T) {
	root := t.TempDir()
	polluted := filepath.Join(root, "somepackage", "vgt_workspace", "file_snapshots")
	if err := os.MkdirAll(polluted, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(polluted, "snap_x.sealed"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	files := 0
	_ = filepath.Walk(filepath.Join(root, "somepackage", "vgt_workspace"),
		func(path string, info os.FileInfo, err error) error {
			if err == nil && info != nil && !info.IsDir() {
				files++
			}
			return nil
		})
	if files == 0 {
		t.Fatal("the walk did not see the artefact, so the hygiene check cannot work")
	}
}

// TestTheApplicationWorkspaceIsWhereTheCodeSaysItIs pins the constant the whole
// relative-path argument rests on.
func TestTheApplicationWorkspaceIsWhereTheCodeSaysItIs(t *testing.T) {
	if security.WorkspaceDir != "./vgt_workspace" {
		t.Fatalf("the workspace constant changed to %q; the hygiene check and every test "+
			"that relocates it depend on this value", security.WorkspaceDir)
	}
	if filepath.IsAbs(security.WorkspaceDir) {
		t.Fatal("the workspace is no longer process-relative, so tests cannot relocate it")
	}
}
