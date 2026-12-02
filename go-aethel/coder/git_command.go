// STATUS: DIAMANT VGT SUPREME
package coder

// HARDENED GIT INVOCATION FOR THE CODER TRACKER (FIND-003 residual)
//
// The tracker's queries are read-only for Git's *semantics*, but a read-only
// subcommand still makes Git execute helper programs named in repository
// config/attributes: core.fsmonitor (status/diff refresh hook), hooks
// (core.hooksPath), submodule helpers, log.showSignature + gpg.program /
// gpg.ssh.program (signature verification), diff.external and
// diff.<driver>.command/.textconv. A hostile repository could therefore execute
// code from a plain `git status` or `git diff` issued by the tracker.
//
// buildGitCommandArguments is the ONLY place the coder package composes git
// argv. Command-scope `-c` options are placed BEFORE the subcommand, because
// `-c` outranks repository config. Safety flags are placed AFTER the subcommand,
// because they outrank gitattributes. `-C <root>` stays between the preamble and
// the subcommand; it is a required top-level option for every tracker query.
//
// This mirrors the hardening in skills/skills_sys.go (gitForcedTopLevelOptions /
// gitSubcommandSafetyFlags). Measured on Git 2.55/Windows in a scratch
// repository (see git_command_test.go): plain `git status` executed a
// repository core.fsmonitor helper and plain `git diff` executed a
// diff.<driver>.textconv helper; the hardened argv executed neither and produced
// the same normal output. The deliberately omitted options are the same ones:
// `-c diff.external=` (an empty value makes Git spawn an empty program and abort
// the diff; --no-ext-diff covers it) and `-c core.pager=cat` (--no-pager is
// authoritative; pager.<cmd> cannot override it).
//
// LIMITS: containment, not a sandbox. This stops repository-config-driven helper
// execution for the tracker's fixed read-only queries. It does not restrict the
// AETHEL process environment (global/system Git config, GIT_* variables) for
// these child processes; that remains the exec broker's scope
// (security/process_broker.go, FIND-005 OS-level egress is NOT_ENFORCED).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// coderNeutralGitHooksPath is outside every repository and is never created by
// AETHEL, so no repository hook can run. It intentionally matches the neutral
// path used by the skills exec hardening.
func coderNeutralGitHooksPath() string {
	return filepath.Join(os.TempDir(), "aethel-git-hooks-disabled")
}

// coderGitForcedTopLevelOptions is placed BEFORE the subcommand; command-scope
// -c outranks repository config, so a hostile repository cannot disable it.
func coderGitForcedTopLevelOptions() []string {
	return []string{
		"--no-pager",                 // authoritative: core.pager/pager.<cmd> cannot override it
		"-c", "core.fsmonitor=false", // repo-config fsmonitor helper
		"-c", "core.hooksPath=" + coderNeutralGitHooksPath(), // hooks cannot come from the repo
		"-c", "submodule.recurse=false", // never recurse into repo-controlled submodules
		"-c", "status.submoduleSummary=false", // status must not run submodule helpers
		"-c", "log.showSignature=false", // no automatic signature verification
		"-c", "gpg.program=", // fail closed if PGP verification is requested
		"-c", "gpg.ssh.program=", // fail closed if SSH signature verification is requested
		"-c", "protocol.ext.allow=never", // no transport executables
		"-c", "protocol.file.allow=never", // no local-transport subprocesses
		"-c", "credential.helper=", // clear repo-configurable credential helpers
	}
}

// coderGitSubcommandSafetyFlags are appended AFTER the subcommand (measured:
// only diff/log/show/blame accept them; blame applies textconv by default).
func coderGitSubcommandSafetyFlags(subcommand string) []string {
	switch strings.ToLower(subcommand) {
	case "diff", "log", "show":
		return []string{"--no-ext-diff", "--no-textconv"}
	case "blame":
		return []string{"--no-textconv"}
	}
	return nil
}

// coderGitForbiddenArguments are caller options that could neutralize the
// preamble, redirect the repository root or re-enable a repo-configurable helper.
var coderGitForbiddenArguments = map[string]bool{
	"--output": true, "--config-env": true, "--exec-path": true,
	"--git-dir": true, "--work-tree": true, "--namespace": true,
	"--super-prefix": true, "--no-pager": true, "--paginate": true,
	"--bare": true, "--version": true, "--help": true,
	"--ext-diff": true, "--textconv": true, "--show-signature": true,
}

// validateCoderGitCallerArguments rejects caller arguments that could replace
// the hardening preamble. Arguments after the first `--` are pathspecs, not
// options, so they are left alone (a tracked file may legitimately start with -c).
func validateCoderGitCallerArguments(callerArgs []string) error {
	if len(callerArgs) == 0 {
		return errors.New("coder git invocation requires an explicit subcommand")
	}
	for _, arg := range callerArgs {
		if strings.ContainsRune(arg, 0) {
			return errors.New("coder git argument contains a NUL byte")
		}
	}
	if strings.HasPrefix(callerArgs[0], "-") {
		return fmt.Errorf("coder git subcommand %q must not be an option", callerArgs[0])
	}
	for _, arg := range callerArgs[1:] {
		if arg == "--" {
			break
		}
		// Reject -c anywhere (case-sensitive, so the -C root option is not caught):
		// it is Git's config override and could neutralize the forced preamble.
		if strings.HasPrefix(arg, "-c") {
			return errors.New("coder git caller must not inject -c config options; the hardening preamble is owned here")
		}
		flag := strings.ToLower(strings.SplitN(arg, "=", 2)[0])
		if coderGitForbiddenArguments[flag] {
			return fmt.Errorf("coder git caller must not inject option %s", flag)
		}
	}
	return nil
}

// buildGitCommandArguments composes the complete git argv for one tracker
// query: hardening preamble, -C <root>, subcommand, safety flags, caller args.
// The caller args keep their meaning and order; only the safety flags are
// inserted (once) directly after the subcommand.
func buildGitCommandArguments(root string, callerArgs []string) ([]string, error) {
	if strings.TrimSpace(root) == "" || strings.ContainsRune(root, 0) {
		return nil, errors.New("coder git invocation requires a repository root")
	}
	if err := validateCoderGitCallerArguments(callerArgs); err != nil {
		return nil, err
	}
	subcommand := callerArgs[0]
	preamble := coderGitForcedTopLevelOptions()
	safetyFlags := coderGitSubcommandSafetyFlags(subcommand)
	argv := make([]string, 0, len(preamble)+len(safetyFlags)+len(callerArgs)+2)
	argv = append(argv, preamble...)
	argv = append(argv, "-C", root, subcommand)
	for _, flag := range safetyFlags {
		if !containsGitArgument(callerArgs, flag) {
			argv = append(argv, flag)
		}
	}
	return append(argv, callerArgs[1:]...), nil
}

func containsGitArgument(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}
