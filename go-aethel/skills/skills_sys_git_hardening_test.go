package skills

// Tests for the hardened git invocation (FIND-003 residual).
//
// Rationale, measured on Git 2.55 (Windows) in a scratch repository outside this
// tree: a repository that sets diff.external, diff.<driver>.command,
// diff.<driver>.textconv, core.fsmonitor, log.showSignature+gpg.program or
// gpg.ssh.program (plus an in-repo gpg.ssh.allowedSignersFile) made plain
// `git diff`, `git status`, `git blame` and `git log -p/--format=%G?` execute the
// configured helper binaries. The hardened argv produced the same normal output
// with zero helper executions; empty gpg.program/gpg.ssh.program fail closed with
// "cannot spawn". `-c diff.external=` was measured NOT usable: an empty value
// makes Git spawn an empty program and abort the diff (exit 128), so
// --no-ext-diff is used instead.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
)

func equalStringSlices(got, want []string) bool {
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

func forcedGitConfigKeys() []string {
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

func TestGitHardeningPreamblePrecedesSubcommand(t *testing.T) {
	caller := []string{"status", "--short"}
	argv, err := buildExecArguments("git", caller)
	if err != nil {
		t.Fatalf("hardened git argv rejected: %v", err)
	}
	preamble := gitForcedTopLevelOptions()
	if len(preamble) == 0 || preamble[0] != "--no-pager" {
		t.Fatalf("preamble must start with --no-pager: %q", preamble)
	}
	if len(argv) != len(preamble)+len(caller) {
		t.Fatalf("unexpected argv length %d: %q", len(argv), argv)
	}
	if !equalStringSlices(argv[:len(preamble)], preamble) {
		t.Fatalf("kernel preamble is not the argv prefix:\n got %q\nwant %q", argv[:len(preamble)], preamble)
	}
	if argv[len(preamble)] != "status" {
		t.Fatalf("subcommand must directly follow the preamble, got %q", argv[len(preamble)])
	}
	if !equalStringSlices(argv[len(preamble)+1:], []string{"--short"}) {
		t.Fatalf("caller arguments must follow the subcommand in order: %q", argv)
	}
	if len(argv) > security.MaximumProcessArguments {
		t.Fatalf("argv exceeds the broker ceiling %d: %d", security.MaximumProcessArguments, len(argv))
	}
	again, err := buildExecArguments("git", caller)
	if err != nil || !equalStringSlices(argv, again) {
		t.Fatalf("git argv construction is not deterministic: %q vs %q (err %v)", argv, again, err)
	}
}

func TestGitHardeningPreambleIsTheForcedConfigSet(t *testing.T) {
	preamble := gitForcedTopLevelOptions()
	want := forcedGitConfigKeys()
	if len(preamble) != 1+2*len(want) {
		t.Fatalf("preamble shape changed: %q", preamble)
	}
	for index, key := range want {
		if got := preamble[1+2*index]; got != "-c" {
			t.Fatalf("forced options must be passed as -c before the subcommand, got %q at %d", got, 1+2*index)
		}
		if got := preamble[2+2*index]; got != key {
			t.Fatalf("forced config %q missing at position %d, got %q (preamble %q)", key, 2+2*index, got, preamble)
		}
	}
	joined := strings.Join(preamble, "\n")
	for _, omitted := range []string{"diff.external=", "core.symlinks=", "core.pager=", "pager.diff"} {
		if strings.Contains(joined, omitted) {
			t.Fatalf("deliberately omitted option %q is present: diff.external= is measured broken (empty value aborts diffs), core.pager=/pager.diff are moot under the authoritative --no-pager: %q", omitted, preamble)
		}
	}
}

func TestGitSafetyFlagsFollowSubcommandOnlyWhereAccepted(t *testing.T) {
	cases := []struct {
		caller []string
		flags  []string
	}{
		{[]string{"diff", "--stat"}, []string{"--no-ext-diff", "--no-textconv"}},
		{[]string{"log", "--oneline"}, []string{"--no-ext-diff", "--no-textconv"}},
		{[]string{"show", "HEAD"}, []string{"--no-ext-diff", "--no-textconv"}},
		{[]string{"blame", "main.go"}, []string{"--no-textconv"}},
		{[]string{"status", "--short"}, nil},
		{[]string{"branch", "-a"}, nil},
		{[]string{"rev-parse", "--show-toplevel"}, nil},
		{[]string{"ls-files"}, nil},
		{[]string{"describe", "--tags"}, nil},
	}
	preambleLen := len(gitForcedTopLevelOptions())
	for _, testCase := range cases {
		argv, err := buildExecArguments("git", testCase.caller)
		if err != nil {
			t.Fatalf("git %q rejected: %v", testCase.caller, err)
		}
		if got := argv[preambleLen]; got != testCase.caller[0] {
			t.Fatalf("git %q: subcommand %q not directly after preamble: %q", testCase.caller, testCase.caller[0], argv)
		}
		rest := argv[preambleLen+1:]
		if len(testCase.flags) > len(rest) || !equalStringSlices(rest[:len(testCase.flags)], testCase.flags) {
			t.Fatalf("git %q: safety flags %q must come directly after the subcommand, got %q", testCase.caller, testCase.flags, rest)
		}
		if !equalStringSlices(rest[len(testCase.flags):], testCase.caller[1:]) {
			t.Fatalf("git %q: caller arguments must follow the safety flags: %q", testCase.caller, rest)
		}
	}
}

func TestGitCallerCannotInjectConfigOrHelperOptions(t *testing.T) {
	hostile := [][]string{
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
		{"log", "--textconv"},
		{"diff", "--ext-diff"},
		{"log", "--show-signature"},
	}
	skill := &ExecuteCommandSkill{}
	for _, args := range hostile {
		if err := validateCommandArguments("git", args); err == nil {
			t.Fatalf("hostile git arguments were accepted: git %q", args)
		}
		payload, err := json.Marshal(ExecArgs{Command: "git", Args: args})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := skill.Execute(payload); err == nil {
			t.Fatalf("hostile git invocation reached execution setup: git %q", args)
		}
	}
}

func TestGitCallerArgumentBudgetFitsBrokerCeiling(t *testing.T) {
	for _, subcommand := range []string{"status", "diff", "log", "show", "blame", "branch", "rev-parse", "ls-files", "describe"} {
		limit := gitCallerArgumentLimit(subcommand)
		if limit < 5 {
			t.Fatalf("git %s caller argument budget is unusably small: %d", subcommand, limit)
		}
		args := make([]string, limit)
		args[0] = subcommand
		for index := 1; index < limit; index++ {
			args[index] = "--short"
		}
		argv, err := buildExecArguments("git", args)
		if err != nil {
			t.Fatalf("git %s at the documented limit %d was rejected: %v", subcommand, limit, err)
		}
		if len(argv) != security.MaximumProcessArguments {
			t.Fatalf("git %s at the limit produced %d argv entries, broker ceiling is %d", subcommand, len(argv), security.MaximumProcessArguments)
		}
		tooMany := append(append([]string(nil), args...), "--short")
		if _, err := buildExecArguments("git", tooMany); err == nil || !strings.Contains(err.Error(), "at most") {
			t.Fatalf("git %s above the limit was not rejected with a budget error: %v", subcommand, err)
		}
	}
}

func TestGitBuildRejectsSubcommandsOutsideTheClosedAllowlist(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"clone", "https://example.test/repo.git"},
		{"fetch", "origin"},
		{"status;whoami"},
		{"-c", "core.pager=cat", "status"},
	} {
		if _, err := buildExecArguments("git", args); err == nil {
			t.Fatalf("exec argv was built for non-allowlisted git invocation %q", args)
		}
	}
}

func TestNonGitCommandsAreNotWrapped(t *testing.T) {
	for _, testCase := range []struct {
		command string
		args    []string
	}{
		{"go", []string{"test", "./..."}},
		{"rg", []string{"pattern", "."}},
	} {
		argv, err := buildExecArguments(testCase.command, testCase.args)
		if err != nil {
			t.Fatalf("non-git command rejected: %v", err)
		}
		if !equalStringSlices(argv, testCase.args) {
			t.Fatalf("%s argv was modified: got %q want %q", testCase.command, argv, testCase.args)
		}
	}
}

func TestRestrictedCommandEnvironmentKeepsGitDenials(t *testing.T) {
	environment := strings.Join(restrictedCommandEnvironment(), "\n")
	for _, required := range []string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=",
		"GIT_PAGER=cat",
		"PAGER=cat",
	} {
		if !strings.Contains(environment, required) {
			t.Fatalf("git hardening environment entry %q missing: %s", required, environment)
		}
	}
}
