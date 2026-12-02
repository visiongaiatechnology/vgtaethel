// STATUS: DIAMANT VGT SUPREME
package coder

// Tests for the hardened coder tracker git invocation (FIND-003 residual).
//
// Rationale, measured on Git 2.55 (Windows) in a scratch repository: a
// repository that sets core.fsmonitor or diff.<driver>.textconv (plus the
// matching .gitattributes entry) makes plain `git status` / `git diff` execute
// the configured helper. The hardened argv built by buildGitCommandArguments
// runs no helper and produces the same normal tracker output; the last test here
// repeats that measurement in a scratch repository so the claim stays
// falsifiable instead of being a comment.

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func coderGitExpectedForcedConfig() []string {
	return []string{
		"core.fsmonitor=false",
		"core.hooksPath=" + filepath.Join(os.TempDir(), "aethel-git-hooks-disabled"),
		"submodule.recurse=false",
		"status.submoduleSummary=false",
		"log.showSignature=false",
		"gpg.program=",
		"gpg.ssh.program=",
		"protocol.ext.allow=never",
		"protocol.file.allow=never",
		"credential.helper=",
	}
}

func equalGitArguments(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func TestCoderGitCommandPreamblePrecedesRepositoryAndSubcommand(t *testing.T) {
	root := t.TempDir()
	caller := []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}
	argv, err := buildGitCommandArguments(root, caller)
	if err != nil {
		t.Fatalf("hardened git argv rejected: %v", err)
	}
	wantPrefix := []string{"--no-pager"}
	for _, key := range coderGitExpectedForcedConfig() {
		wantPrefix = append(wantPrefix, "-c", key)
	}
	if len(argv) != len(wantPrefix)+len(caller)+2 {
		t.Fatalf("unexpected argv length %d: %q", len(argv), argv)
	}
	if !equalGitArguments(argv[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("hardening preamble is not the argv prefix:\n got %q\nwant %q", argv[:len(wantPrefix)], wantPrefix)
	}
	offset := len(wantPrefix)
	if argv[offset] != "-C" || argv[offset+1] != root {
		t.Fatalf("repository root must follow the preamble as -C <root>, got %q", argv[offset:offset+2])
	}
	if argv[offset+2] != "status" {
		t.Fatalf("subcommand must directly follow -C <root>, got %q", argv[offset+2])
	}
	if !equalGitArguments(argv[offset+3:], caller[1:]) {
		t.Fatalf("caller arguments must follow the subcommand in order: %q", argv)
	}
	again, err := buildGitCommandArguments(root, caller)
	if err != nil || !equalGitArguments(argv, again) {
		t.Fatalf("git argv construction is not deterministic: %q vs %q (err %v)", argv, again, err)
	}
}

func TestCoderGitCommandPreambleIsTheForcedConfigSet(t *testing.T) {
	preamble := coderGitForcedTopLevelOptions()
	want := coderGitExpectedForcedConfig()
	if len(preamble) != 1+2*len(want) {
		t.Fatalf("preamble shape changed: %q", preamble)
	}
	if preamble[0] != "--no-pager" {
		t.Fatalf("preamble must start with --no-pager: %q", preamble)
	}
	for index, key := range want {
		if got := preamble[1+2*index]; got != "-c" {
			t.Fatalf("forced option %q is not passed as -c: %q", key, preamble)
		}
		if got := preamble[2+2*index]; got != key {
			t.Fatalf("forced config %q missing at position %d, got %q (preamble %q)", key, 2+2*index, got, preamble)
		}
	}
	joined := strings.Join(preamble, "\n")
	for _, omitted := range []string{"diff.external=", "core.pager=", "pager.diff"} {
		if strings.Contains(joined, omitted) {
			t.Fatalf("deliberately omitted option %q is present: diff.external= is measured broken (empty value aborts diffs), core.pager=/pager.diff are moot under the authoritative --no-pager: %q", omitted, preamble)
		}
	}
}

func TestCoderGitCommandSafetyFlagsFollowSubcommand(t *testing.T) {
	root := t.TempDir()
	prefixLen := len(coderGitForcedTopLevelOptions()) + 2 // + -C <root>
	cases := []struct {
		caller []string
		flags  []string
	}{
		{[]string{"diff", "--unified=3", "HEAD", "--", "a.txt"}, []string{"--no-ext-diff", "--no-textconv"}},
		{[]string{"log", "--oneline"}, []string{"--no-ext-diff", "--no-textconv"}},
		{[]string{"show", "HEAD"}, []string{"--no-ext-diff", "--no-textconv"}},
		{[]string{"blame", "a.txt"}, []string{"--no-textconv"}},
		{[]string{"status", "--porcelain=v1"}, nil},
		{[]string{"branch", "--show-current"}, nil},
		{[]string{"rev-parse", "--show-toplevel"}, nil},
		{[]string{"symbolic-ref", "refs/remotes/origin/HEAD"}, nil},
	}
	for _, testCase := range cases {
		argv, err := buildGitCommandArguments(root, testCase.caller)
		if err != nil {
			t.Fatalf("git %q rejected: %v", testCase.caller, err)
		}
		if argv[prefixLen] != testCase.caller[0] {
			t.Fatalf("git %q: subcommand not at its fixed position: %q", testCase.caller, argv)
		}
		rest := argv[prefixLen+1:]
		if len(rest) < len(testCase.flags) || !equalGitArguments(rest[:len(testCase.flags)], testCase.flags) {
			t.Fatalf("git %q: safety flags %q must come directly after the subcommand, got %q", testCase.caller, testCase.flags, rest)
		}
		if !equalGitArguments(rest[len(testCase.flags):], testCase.caller[1:]) {
			t.Fatalf("git %q: caller arguments must follow the safety flags: %q", testCase.caller, rest)
		}
	}

	// A caller that already passes a safety flag must not get it twice.
	argv, err := buildGitCommandArguments(root, []string{"diff", "--no-ext-diff", "HEAD", "--", "a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	rest := argv[prefixLen+1:]
	noExt := 0
	for _, arg := range rest {
		if arg == "--no-ext-diff" {
			noExt++
		}
	}
	if noExt != 1 {
		t.Fatalf("caller-supplied safety flag must appear exactly once, got %d in %q", noExt, rest)
	}
	if rest[0] != "--no-textconv" {
		t.Fatalf("only the missing safety flag belongs directly after the subcommand: %q", rest)
	}
}

func TestCoderGitCommandRejectsCallerConfigInjection(t *testing.T) {
	hostile := [][]string{
		nil,
		{"-c", "core.fsmonitor=true", "status"},
		{"-ccore.fsmonitor=true", "status"},
		{"status", "-c", "core.fsmonitor=true"},
		{"-C", ".", "status"},
		{"--config-env=core.fsmonitor=true", "status"},
		{"status", "--config-env=core.fsmonitor=true"},
		{"--exec-path=C:\\evil", "status"},
		{"status", "--exec-path", "C:\\evil"},
		{"--git-dir=evil", "status"},
		{"status", "--work-tree=evil"},
		{"status", "--no-pager"},
		{"status", "--help"},
		{"status", "--output=out.txt"},
		{"log", "--textconv"},
		{"diff", "--ext-diff"},
		{"log", "--show-signature"},
	}
	for _, args := range hostile {
		if _, err := buildGitCommandArguments(t.TempDir(), args); err == nil {
			t.Fatalf("hostile git caller arguments were accepted: git %q", args)
		}
	}
	if _, err := buildGitCommandArguments("", []string{"status"}); err == nil {
		t.Fatal("empty repository root was accepted")
	}
}

func TestCoderGitCommandAllowsOptionLikePathAfterDoubleDash(t *testing.T) {
	root := t.TempDir()
	argv, err := buildGitCommandArguments(root, []string{"diff", "--", "-c-hostile.txt"})
	if err != nil {
		t.Fatalf("option-like pathspec after -- was rejected: %v", err)
	}
	if argv[len(argv)-1] != "-c-hostile.txt" {
		t.Fatalf("pathspec after -- was not preserved: %q", argv)
	}
}

// coderGitShellPath renders an absolute path for the shell Git uses on this host
// (MSYS sh on Windows), so the hostile-helper measurement can write a marker.
func coderGitShellPath(path string) string {
	if runtime.GOOS != "windows" {
		return filepath.ToSlash(path)
	}
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' {
		return filepath.ToSlash(path)
	}
	return "/" + strings.ToLower(volume[:1]) + filepath.ToSlash(path[len(volume):])
}

func hostileHelperCommand(marker, suffix string) string {
	return "echo ran > \"" + coderGitShellPath(marker) + "\"" + suffix
}

func runRawGitForMeasurement(t *testing.T, root string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", root}, args...)...)
	configureBackgroundProcess(command)
	// The marker file, not the exit code, is the measurement: a hostile helper
	// that consumes the file path differently may still make the command fail.
	_ = command.Run()
}

func TestCoderGitCommandNeutralizesHostileRepositoryHelpers(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	root := initializeTestRepository(t)
	marker := filepath.Join(t.TempDir(), "helper-ran.txt")

	// core.fsmonitor: plain `git status` runs the repository-config hook.
	runTestGit(t, root, "config", "core.fsmonitor", hostileHelperCommand(marker, " && echo 0"))
	runRawGitForMeasurement(t, root, "status", "--porcelain=v1", "--untracked-files=all")
	if _, err := os.Stat(marker); err != nil {
		t.Skipf("this git build did not execute a repository core.fsmonitor helper; containment measurement unavailable here: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "hostile.txt"), "fresh\n")
	status, err := runGit(root, 10*time.Second, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		t.Fatalf("hardened git status failed: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("hardened git status executed the hostile core.fsmonitor helper")
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if !strings.Contains(status, "?? hostile.txt") {
		t.Fatalf("hardened status no longer reports the untracked file: %q", status)
	}

	// diff.<driver>.textconv: plain `git diff` runs the repository-config helper.
	runTestGit(t, root, "config", "--unset", "core.fsmonitor")
	runTestGit(t, root, "config", "diff.hostile.textconv", hostileHelperCommand(marker, "; cat"))
	writeTestFile(t, filepath.Join(root, ".gitattributes"), "*.txt diff=hostile\n")
	writeTestFile(t, filepath.Join(root, "alpha.txt"), "one\nchanged\n")
	runRawGitForMeasurement(t, root, "diff", "HEAD", "--", "alpha.txt")
	if _, err := os.Stat(marker); err != nil {
		t.Logf("this git build did not execute a repository diff.<driver>.textconv helper; textconv containment not measured here: %v", err)
		return
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	diff, err := runGit(root, 10*time.Second, "diff", "HEAD", "--", "alpha.txt")
	if err != nil {
		t.Fatalf("hardened git diff failed: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("hardened git diff executed the hostile diff.<driver>.textconv helper")
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "+changed") {
		t.Fatalf("hardened diff lost its normal output: %q", diff)
	}
}
