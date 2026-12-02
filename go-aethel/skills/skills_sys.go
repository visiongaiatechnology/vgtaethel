package skills

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/security"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// allowUnsafeExecEnv is the documented, explicit operator opt-in for the three
// general-purpose interpreters. They are intentionally absent from the default
// allowlist because any of them can execute arbitrary code from the workspace,
// load project dependencies and open network connections. Enabling this variable
// only widens the first gate: sys_exec_cmd stays RiskCritical and one concrete
// invocation still requires the policy-engine lease/approval. The variable is
// read from the AETHEL process environment and is never passed to the child.
const allowUnsafeExecEnv = "AETHEL_ALLOW_UNSAFE_EXEC"

type ExecuteCommandSkill struct{}

type ExecArgs struct {
	Command    string   `json:"command"`
	Args       []string `json:"args"`
	WorkingDir string   `json:"working_dir,omitempty"`
	Background bool     `json:"background,omitempty"`
}

func (s *ExecuteCommandSkill) Name() string { return "sys_exec_cmd" }
func (s *ExecuteCommandSkill) Description() string {
	return "Führt ein fest installiertes, freigegebenes Entwicklerwerkzeug mit getrennten Argumenten aus. Shells und Inline-Code sind gesperrt. git ist auf lesende Subkommandos, go auf build/test/vet/fmt/env/version/list und lesendes mod beschränkt; netzwerkfähige Subkommandos (clone/fetch/pull/push, go run/generate/tool, go mod download/tidy) sind gesperrt. node/npm/python sind standardmäßig gesperrt und nur mit Operator-Opt-in AETHEL_ALLOW_UNSAFE_EXEC=1 plus Freigabe verfügbar. Jede Ausführung ist sicherheitskritisch."
}
func (s *ExecuteCommandSkill) RiskLevel() security.RiskLevel { return security.RiskCritical }

func (s *ExecuteCommandSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"command":     map[string]interface{}{"type": "string", "enum": executableCommandEnum(), "description": "Fest installiertes Werkzeug."},
			"args":        map[string]interface{}{"type": "array", "maxItems": 32, "items": map[string]interface{}{"type": "string", "maxLength": 2048}, "description": "Getrennte Argumente ohne Shell-Syntax. Das erste Argument unterliegt der Subkommandopolitik des jeweiligen Werkzeugs. git akzeptiert 9-11 Argumente, weil ein erzwungenes Sicherheits-Preamble weitere argv-Slots belegt."},
			"working_dir": map[string]interface{}{"type": "string", "maxLength": 1024, "description": "Authorized project working directory."},
			"background":  map[string]interface{}{"type": "boolean", "description": "Nicht unterstützt; Hintergrundausführung benötigt einen dedizierten Service-Broker."},
		},
		"required":             []string{"command", "args"},
		"additionalProperties": false,
	}
}

func (s *ExecuteCommandSkill) Execute(args json.RawMessage) (string, error) {
	var input ExecArgs
	decoder := json.NewDecoder(strings.NewReader(string(args)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", err
	}
	command := strings.ToLower(strings.TrimSpace(input.Command))
	if !executableApproved(command) {
		return "", errors.New("VGT SECURITY INTERVENTION: command is not in the approved system command allowlist")
	}
	if err := validateCommandArguments(command, input.Args); err != nil {
		return "", err
	}
	// Kernel-owned hardening preamble (git) precedes the caller's subcommand.
	finalArguments, err := buildExecArguments(command, input.Args)
	if err != nil {
		return "", err
	}
	if input.Background && !approvedBackgroundCommands[command] {
		return "", errors.New("background execution is not allowed for this command")
	}
	if input.Background {
		return "", errors.New("background execution requires a dedicated supervised service broker")
	}

	cmdPath := TrustedExecutable(command)
	if cmdPath == "" {
		return "", errors.New("approved command is unavailable on this system")
	}
	auditTarget := commandArgumentDigest(command, input.Args)
	workingDir := security.WorkspaceDir
	if strings.TrimSpace(input.WorkingDir) != "" {
		resolvedWorkingDir, workErr := security.ValidatePathForAccess(input.WorkingDir, security.MountRead)
		if workErr != nil {
			return "", errors.New("VGT SECURITY INTERVENTION: working directory is outside the authorized workspace")
		}
		workingDir = resolvedWorkingDir
		info, statErr := os.Stat(workingDir)
		if statErr != nil || !info.IsDir() {
			return "", errors.New("working directory is unavailable")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	result, err := security.DefaultProcessBroker.Execute(ctx, security.ProcessRequest{
		Executable:  cmdPath,
		Arguments:   finalArguments,
		Environment: restrictedCommandEnvironment(),
		WorkingDir:  workingDir,
		Limits:      security.ProcessLimits{Timeout: 60 * time.Second, MemoryBytes: 512 << 20, MaximumProcesses: 8, MaximumOutput: 1 << 20},
	})
	if ctx.Err() == context.DeadlineExceeded {
		security.LogKernelActivity("EXEC_TIMEOUT", auditTarget, "ERROR")
		return "", errors.New("command timed out after 60 seconds")
	}
	if err != nil {
		security.LogKernelActivity("EXEC_FAILED", auditTarget, "ERROR")
		return "", fmt.Errorf("command failed: %s", clampRunDetail(result.Output))
	}
	security.LogKernelActivity("EXEC", auditTarget, "SUCCESS")
	return clampRunDetail(result.Output), nil
}

// defaultApprovedExecutables are fixed developer tools that are local-only and
// expose no general-purpose interpreter entry point through this skill.
var defaultApprovedExecutables = map[string]bool{
	"git": true, "go": true, "rg": true, "where": true, "whoami": true, "tasklist": true,
}

// optInExecutables are general-purpose interpreters: arbitrary workspace code,
// package installation and network access. They need an explicit operator
// decision at deployment time (allowUnsafeExecEnv) in addition to the risk gate.
var optInExecutables = map[string]bool{"node": true, "npm": true, "python": true}

var approvedBackgroundCommands = map[string]bool{"node": true, "npm": true}

func unsafeExecOptInEnabled() bool {
	return strings.TrimSpace(os.Getenv(allowUnsafeExecEnv)) == "1"
}

func executableApproved(command string) bool {
	if defaultApprovedExecutables[command] {
		return true
	}
	return optInExecutables[command] && unsafeExecOptInEnabled()
}

// executableCommandEnum keeps the advertised schema identical to the policy that
// Execute enforces: no interpreter is offered unless the operator opted in.
func executableCommandEnum() []string {
	names := make([]string, 0, len(defaultApprovedExecutables)+len(optInExecutables))
	for name := range defaultApprovedExecutables {
		names = append(names, name)
	}
	if unsafeExecOptInEnabled() {
		for name := range optInExecutables {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// git is restricted to subcommands that only read the local repository; network
// subcommands, mutations, inline flags and unknown subcommands are denied.
// HARDENING (FIND-003 residual): read-only commands can still make Git run
// helper programs named in repository config/attributes (diff.external,
// diff.<driver>.command/textconv, core.fsmonitor, log.showSignature +
// gpg.program/gpg.ssh.program). buildExecArguments puts gitForcedTopLevelOptions()
// BEFORE the subcommand (-c outranks repo config) and safety flags AFTER it (they
// outrank attributes), and rejects caller -c/--config-env/--exec-path/--textconv/
// --ext-diff/--show-signature/--help. Measured on Git 2.55/Windows: plain
// diff/status/blame/log -p ran configured helpers; hardened argv ran none.
// Omitted on purpose: `-c diff.external=` (measured broken: an empty value makes
// Git spawn an empty program and abort the diff; --no-ext-diff covers it) and
// `-c core.pager=cat` (--no-pager is authoritative; pager.<cmd> cannot override).
//
// LIMITS: containment, not a sandbox. OS child egress is NOT_ENFORCED (FIND-005,
// security/process_broker.go); go build/test execute workspace code; approval gate stays.
var gitReadOnlySubcommands = map[string]bool{
	"status": true, "diff": true, "log": true, "show": true, "branch": true,
	"rev-parse": true, "ls-files": true, "describe": true, "blame": true,
}

// git branch lists refs only in this policy. -d/-D/-m/-M/-f/--set-upstream-to
// and a positional branch name create, rename or delete refs and are rejected.
var gitBranchListFlags = map[string]bool{
	"-a": true, "--all": true, "-r": true, "--remotes": true, "-v": true, "-vv": true,
	"--verbose": true, "--list": true, "-l": true, "--show-current": true,
	"--column": true, "--no-column": true, "-i": true, "--ignore-case": true,
	"--omit-empty": true, "-q": true, "--quiet": true, "--no-color": true,
}

var gitBranchValueFlags = map[string]bool{
	"--contains": true, "--no-contains": true, "--merged": true, "--no-merged": true,
	"--points-at": true, "--sort": true, "--format": true,
}

// go keeps the read-only/compile/test toolchain. generate executes arbitrary
// workspace code, run compiles and executes it, tool exposes every toolchain
// binary and work/install/get write outside the build cache.
var goSubcommands = map[string]bool{
	"build": true, "test": true, "vet": true, "fmt": true,
	"env": true, "version": true, "list": true, "mod": true,
}

// go mod is narrowed to read-only subcommands. download/tidy/edit/vendor need
// network access or mutate module state and are denied.
var goModReadOnlySubcommands = map[string]bool{"graph": true, "verify": true, "why": true}

// forbiddenInlineFlags blocks a tool's own inline code/command execution.
var forbiddenInlineFlags = map[string]map[string]bool{
	"node": {
		"-e": true, "--eval": true, "-p": true, "--print": true,
		"-r": true, "--require": true, "--import": true, "--experimental-loader": true,
		"--inspect": true, "--inspect-brk": true, "--inspect-wait": true,
	},
	"python": {"-c": true, "-m": true, "-": true},
}

// forbiddenToolFlags are flags that turn an approved tool into an execution or
// file-write primitive; the extra git entries are top-level options the kernel
// owns plus the flags that would re-enable a repo-configurable helper.
var forbiddenToolFlags = map[string]map[string]bool{
	"git": {
		"--output": true, "--ext-diff": true, "--config-env": true,
		"--exec-path": true, "--git-dir": true, "--work-tree": true, "--namespace": true,
		"--super-prefix": true, "--no-pager": true, "--paginate": true,
		"--help": true, "--bare": true, "--version": true,
		"--textconv": true, "--show-signature": true,
	},
	"go": {"-toolexec": true, "--toolexec": true, "-exec": true, "--exec": true},
	"rg": {"--pre": true, "--pre-glob": true},
}

func validateCommandArguments(command string, args []string) error {
	if len(args) > 32 || command == "" || len(command) > 80 {
		return errors.New("invalid command shape")
	}
	for _, arg := range args {
		if len([]rune(arg)) > 2048 || strings.IndexByte(arg, 0) >= 0 || forbiddenShellMeta.MatchString(arg) {
			return errors.New("VGT SECURITY INTERVENTION: unsafe command argument rejected")
		}
		flag := strings.ToLower(strings.SplitN(arg, "=", 2)[0])
		if forbiddenInlineFlags[command][flag] {
			return fmt.Errorf("VGT SECURITY INTERVENTION: inline execution flag %s is forbidden", flag)
		}
		if forbiddenToolFlags[command][flag] {
			return fmt.Errorf("VGT SECURITY INTERVENTION: tool execution flag %s is forbidden", flag)
		}
	}
	return validateFirstArgumentPolicy(command, args)
}

// validateFirstArgumentPolicy enforces a strict first-argument policy: the
// subcommand must be explicitly allowlisted before any further argument is
// considered. Unknown tools keep their argument shape but have no subcommands.
func validateFirstArgumentPolicy(command string, args []string) error {
	switch command {
	case "git":
		return validateGitArguments(args)
	case "go":
		return validateGoArguments(args)
	case "node":
		return validateNodeArguments(args)
	case "python":
		return validatePythonArguments(args)
	case "npm":
		return validateNpmArguments(args)
	}
	return nil
}

func validateGitArguments(args []string) error {
	if len(args) == 0 {
		return errors.New("VGT SECURITY INTERVENTION: git requires an explicit read-only subcommand")
	}
	// Reject -c anywhere (case-sensitive, so -C copy detection stays): it is
	// Git's config override and could neutralize the forced preamble.
	for _, arg := range args {
		if strings.HasPrefix(arg, "-c") {
			return errors.New("VGT SECURITY INTERVENTION: caller-supplied git config option (-c) is forbidden; the kernel injects a fixed hardening preamble")
		}
	}
	subcommand := strings.ToLower(args[0])
	if !gitReadOnlySubcommands[subcommand] {
		return fmt.Errorf("VGT SECURITY INTERVENTION: git subcommand %q is not on the read-only allowlist", args[0])
	}
	if subcommand == "branch" {
		return validateGitBranchArguments(args[1:])
	}
	return nil
}

func validateGitBranchArguments(args []string) error {
	expectValue := false
	for _, arg := range args {
		if expectValue {
			expectValue = false
			continue
		}
		flag := strings.ToLower(strings.SplitN(arg, "=", 2)[0])
		if gitBranchValueFlags[flag] && !strings.Contains(arg, "=") {
			expectValue = true
			continue
		}
		if gitBranchListFlags[flag] && !strings.Contains(arg, "=") {
			continue
		}
		if gitBranchValueFlags[flag] || gitBranchListFlags[flag] {
			continue
		}
		return fmt.Errorf("VGT SECURITY INTERVENTION: git branch argument %q is not a read-only listing option", arg)
	}
	if expectValue {
		return errors.New("VGT SECURITY INTERVENTION: git branch filter option is missing its value")
	}
	return nil
}

// neutralGitHooksPath is outside every repository and never created by AETHEL.
func neutralGitHooksPath() string { return filepath.Join(os.TempDir(), "aethel-git-hooks-disabled") }

// gitForcedTopLevelOptions is placed BEFORE the subcommand; command-scope -c
// outranks repository config, so a repository cannot disable it.
func gitForcedTopLevelOptions() []string {
	return []string{
		"--no-pager",                 // authoritative: core.pager/pager.<cmd> cannot override it
		"-c", "core.fsmonitor=false", // repo-config fsmonitor helper
		"-c", "core.hooksPath=" + neutralGitHooksPath(), // hooks cannot come from the repo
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

// gitSubcommandSafetyFlags are appended AFTER the subcommand (measured: only
// diff/log/show/blame accept them; blame applies textconv by default).
func gitSubcommandSafetyFlags(subcommand string) []string {
	switch strings.ToLower(subcommand) {
	case "diff", "log", "show":
		return []string{"--no-ext-diff", "--no-textconv"}
	case "blame":
		return []string{"--no-textconv"}
	}
	return nil
}

// gitCallerArgumentLimit keeps preamble, safety flags and caller args within the broker ceiling.
func gitCallerArgumentLimit(subcommand string) int {
	return security.MaximumProcessArguments - len(gitForcedTopLevelOptions()) - len(gitSubcommandSafetyFlags(subcommand))
}

// buildExecArguments is the only place that composes the final child argv.
func buildExecArguments(command string, callerArgs []string) ([]string, error) {
	if strings.ToLower(command) != "git" {
		return append([]string(nil), callerArgs...), nil
	}
	if len(callerArgs) == 0 {
		return nil, errors.New("VGT SECURITY INTERVENTION: git requires an explicit read-only subcommand")
	}
	subcommand := strings.ToLower(callerArgs[0])
	if !gitReadOnlySubcommands[subcommand] {
		return nil, fmt.Errorf("VGT SECURITY INTERVENTION: git subcommand %q is not on the read-only allowlist", callerArgs[0])
	}
	if limit := gitCallerArgumentLimit(subcommand); len(callerArgs) > limit {
		return nil, fmt.Errorf("VGT SECURITY INTERVENTION: git accepts at most %d caller arguments for %s after the forced hardening preamble", limit, subcommand)
	}
	preamble := gitForcedTopLevelOptions()
	argv := make([]string, 0, len(preamble)+len(callerArgs)+4)
	argv = append(argv, preamble...)
	argv = append(argv, callerArgs[0])
	argv = append(argv, gitSubcommandSafetyFlags(subcommand)...)
	return append(argv, callerArgs[1:]...), nil
}

func validateGoArguments(args []string) error {
	if len(args) == 0 {
		return errors.New("VGT SECURITY INTERVENTION: go requires an explicit subcommand")
	}
	subcommand := strings.ToLower(args[0])
	if !goSubcommands[subcommand] {
		return fmt.Errorf("VGT SECURITY INTERVENTION: go subcommand %q is not on the allowlist", args[0])
	}
	switch subcommand {
	case "mod":
		if len(args) < 2 || !goModReadOnlySubcommands[strings.ToLower(args[1])] {
			return errors.New("VGT SECURITY INTERVENTION: only read-only go mod subcommands (graph, verify, why) are permitted")
		}
	case "env":
		for _, arg := range args[1:] {
			flag := strings.ToLower(strings.SplitN(arg, "=", 2)[0])
			if flag == "-w" || flag == "--write" || flag == "-u" || flag == "--unset" {
				return errors.New("VGT SECURITY INTERVENTION: go env may only read toolchain configuration")
			}
		}
	}
	return nil
}

func validateNodeArguments(args []string) error {
	if len(args) == 0 {
		return errors.New("VGT SECURITY INTERVENTION: node requires a workspace script path")
	}
	if strings.HasPrefix(args[0], "-") {
		return errors.New("VGT SECURITY INTERVENTION: node options are not permitted; pass a script path")
	}
	lower := strings.ToLower(args[0])
	if !strings.HasSuffix(lower, ".js") && !strings.HasSuffix(lower, ".mjs") && !strings.HasSuffix(lower, ".cjs") {
		return errors.New("VGT SECURITY INTERVENTION: node may only run an explicit .js/.mjs/.cjs script path")
	}
	return nil
}

func validatePythonArguments(args []string) error {
	if len(args) == 0 {
		return errors.New("VGT SECURITY INTERVENTION: python requires a workspace script path")
	}
	if strings.HasPrefix(args[0], "-") {
		return errors.New("VGT SECURITY INTERVENTION: python options are not permitted; pass a script path")
	}
	if !strings.HasSuffix(strings.ToLower(args[0]), ".py") {
		return errors.New("VGT SECURITY INTERVENTION: python may only run an explicit .py script path")
	}
	return nil
}

// npm is only reachable with the unsafe opt-in. Even then, package installation,
// publishing, exec and configuration subcommands are denied.
var npmReadOnlySubcommands = map[string]bool{
	"test": true, "run": true, "run-script": true, "ls": true, "list": true, "version": true,
}

func validateNpmArguments(args []string) error {
	if len(args) == 0 {
		return errors.New("VGT SECURITY INTERVENTION: npm requires an explicit read-only subcommand")
	}
	if !npmReadOnlySubcommands[strings.ToLower(args[0])] {
		return fmt.Errorf("VGT SECURITY INTERVENTION: npm subcommand %q is not on the allowlist", args[0])
	}
	return nil
}

func commandArgumentDigest(command string, args []string) string {
	digest := sha256.Sum256([]byte(strings.Join(append([]string{command}, args...), "\x00")))
	return fmt.Sprintf("%s sha256:%x argc:%d", command, digest, len(args))
}

// restrictedCommandEnvironment builds the least-privilege child environment.
// AETHEL_NETWORK=deny is injected by security.ProcessBroker for every brokered
// child (the broker owns that invariant); see the FIND-005 limitation note in
// security/process_broker.go. The Go and Git variables below are tool-level
// network/configuration denials that those tools actually honour.
func restrictedCommandEnvironment() []string {
	get := func(key string) string { return strings.TrimSpace(os.Getenv(key)) }
	values := make([]string, 0, 20)
	add := func(key, value string) {
		if value != "" && !strings.ContainsAny(value, "\r\n\x00") {
			values = append(values, key+"="+value)
		}
	}
	if runtime.GOOS == "windows" {
		add("SystemRoot", `C:\Windows`)
		add("WINDIR", `C:\Windows`)
		add("PATH", `C:\Windows\System32;C:\Program Files\Git\cmd;C:\Program Files\Go\bin;C:\Program Files\nodejs;C:\Program Files\Python312`)
		add("USERPROFILE", get("USERPROFILE"))
		add("APPDATA", get("APPDATA"))
		add("LOCALAPPDATA", get("LOCALAPPDATA"))
		add("GIT_CONFIG_GLOBAL", "NUL")
	} else {
		add("PATH", "/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin")
		add("HOME", get("HOME"))
		add("GIT_CONFIG_GLOBAL", "/dev/null")
	}
	add("TEMP", os.TempDir())
	add("TMP", os.TempDir())
	add("GOTOOLCHAIN", "go1.26.5+auto")
	add("GOENV", "off")
	add("GOFLAGS", "")
	// GOPROXY=off makes the Go toolchain refuse module-network lookups instead of
	// silently fetching. It is an honest tool-level denial, not OS-level egress
	// filtering, and it is intentionally paired with "go mod" being read-only.
	add("GOPROXY", "off")
	add("GIT_TERMINAL_PROMPT", "0")
	add("GIT_CONFIG_NOSYSTEM", "1")
	add("GIT_PAGER", "cat")
	add("PAGER", "cat")
	return values
}

func clampRunDetail(detail string) string {
	detail = strings.TrimSpace(detail)
	if len([]rune(detail)) > 6000 {
		return string([]rune(detail)[:6000]) + "..."
	}
	return detail
}
