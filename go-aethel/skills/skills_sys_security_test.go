package skills

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
)

func TestCommandArgumentsRejectInlineInterpretersAndShellShapes(t *testing.T) {
	invalid := []struct {
		command string
		args    []string
	}{
		{"node", []string{"--eval=process.exit(0)"}},
		{"node", []string{"-r", "./hook.js"}},
		{"python", []string{"-c", "print(1)"}},
		{"python", []string{"-m", "http.server"}},
		{"git", []string{"status;whoami"}},
		{"go", []string{"test\nwhoami"}},
	}
	for _, input := range invalid {
		if err := validateCommandArguments(input.command, input.args); err == nil {
			t.Fatalf("unsafe invocation accepted: %s %q", input.command, input.args)
		}
	}
	for _, input := range []struct {
		command string
		args    []string
	}{{"go", []string{"test", "./..."}}, {"git", []string{"status", "--short"}}, {"node", []string{"scripts/check.mjs"}}} {
		if err := validateCommandArguments(input.command, input.args); err != nil {
			t.Fatalf("valid invocation rejected: %s %q: %v", input.command, input.args, err)
		}
	}
}

func TestGitSubcommandPolicyIsClosedAndReadOnly(t *testing.T) {
	allowed := [][]string{
		{"status"}, {"status", "--short"}, {"diff", "--stat"}, {"log", "--oneline", "-5"},
		{"show", "HEAD"}, {"branch"}, {"branch", "-a"}, {"branch", "--show-current"},
		{"branch", "--contains", "HEAD"}, {"rev-parse", "--show-toplevel"}, {"ls-files"},
		{"describe", "--tags"}, {"blame", "main.go"},
	}
	for _, args := range allowed {
		if err := validateCommandArguments("git", args); err != nil {
			t.Fatalf("read-only git invocation rejected: git %q: %v", args, err)
		}
	}
	denied := [][]string{
		{}, {"clone", "https://example.test/repo.git"}, {"fetch", "origin"}, {"pull"},
		{"push"}, {"remote", "-v"}, {"config", "--list"}, {"credential", "fill"},
		{"archive", "HEAD"}, {"submodule", "update"}, {"clean", "-fdx"}, {"reset", "--hard"},
		{"checkout", "main"}, {"merge", "main"}, {"rebase", "main"}, {"init"}, {"add", "."},
		{"commit", "-m", "x"}, {"worktree", "add", "x"}, {"branch", "-D", "main"},
		{"branch", "-m", "renamed"}, {"branch", "feature"}, {"branch", "--set-upstream-to", "origin/main"},
		{"-c", "core.pager=cat", "status"}, {"--version"}, {"log", "--output=secret.txt"},
		{"diff", "--ext-diff"}, {"log", "HEAD", "--output=secret.txt"},
	}
	for _, args := range denied {
		if err := validateCommandArguments("git", args); err == nil {
			t.Fatalf("non-read-only git invocation accepted: git %q", args)
		}
	}
}

func TestGoSubcommandPolicyDeniesCodeExecutionAndNetworkSubcommands(t *testing.T) {
	allowed := [][]string{
		{"build", "./..."}, {"test", "./..."}, {"test", "-run", "TestFoo", "./..."},
		{"vet", "./..."}, {"fmt", "./..."}, {"env"}, {"version"}, {"list", "./..."},
		{"mod", "graph"}, {"mod", "verify"}, {"mod", "why", "./..."},
	}
	for _, args := range allowed {
		if err := validateCommandArguments("go", args); err != nil {
			t.Fatalf("allowed go invocation rejected: go %q: %v", args, err)
		}
	}
	denied := [][]string{
		{}, {"run", "main.go"}, {"generate", "./..."}, {"tool", "nm"}, {"work", "sync"},
		{"install", "./..."}, {"get", "example.test/mod"}, {"mod"}, {"mod", "download"},
		{"mod", "tidy"}, {"mod", "edit"}, {"env", "-w", "GOFLAGS=-mod=mod"},
		{"test", "-exec", "calc", "./..."}, {"test", "-exec=calc", "./..."},
		{"build", "-toolexec=calc", "./..."}, {"build", "-toolexec", "calc", "./..."},
	}
	for _, args := range denied {
		if err := validateCommandArguments("go", args); err == nil {
			t.Fatalf("unsafe go invocation accepted: go %q", args)
		}
	}
}

func TestUnsafeInterpretersRequireExplicitOptIn(t *testing.T) {
	for _, command := range []string{"node", "npm", "python"} {
		if executableApproved(command) {
			t.Fatalf("%s must not be approved by default", command)
		}
	}
	args, err := json.Marshal(ExecArgs{Command: "node", Args: []string{"scripts/check.mjs"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&ExecuteCommandSkill{}).Execute(args); err == nil || !strings.Contains(err.Error(), "not in the approved") {
		t.Fatalf("node execution was not rejected by the default allowlist: %v", err)
	}

	t.Setenv(allowUnsafeExecEnv, "1")
	for _, command := range []string{"node", "npm", "python"} {
		if !executableApproved(command) {
			t.Fatalf("%s was not enabled by %s=1", command, allowUnsafeExecEnv)
		}
	}
	for _, input := range []struct {
		command string
		args    []string
	}{
		{"node", []string{"scripts/check.mjs"}},
		{"python", []string{"scripts/check.py"}},
		{"npm", []string{"test"}},
	} {
		if err := validateCommandArguments(input.command, input.args); err != nil {
			t.Fatalf("opt-in invocation rejected: %s %q: %v", input.command, input.args, err)
		}
	}
	for _, input := range []struct {
		command string
		args    []string
	}{
		{"node", []string{"--version"}}, {"node", []string{"-e", "1"}},
		{"python", []string{"-c", "print(1)"}}, {"python", []string{"plain.txt"}},
		{"npm", []string{"install"}}, {"npm", []string{"publish"}}, {"npm", []string{"exec", "x"}},
	} {
		if err := validateCommandArguments(input.command, input.args); err == nil {
			t.Fatalf("unsafe opt-in invocation accepted: %s %q", input.command, input.args)
		}
	}
}

func TestUnsafeOptInRequiresExactFlagValue(t *testing.T) {
	t.Setenv(allowUnsafeExecEnv, "true")
	if executableApproved("node") {
		t.Fatal("AETHEL_ALLOW_UNSAFE_EXEC=true must not enable interpreters; only =1 does")
	}
	t.Setenv(allowUnsafeExecEnv, "0")
	if executableApproved("node") {
		t.Fatal("AETHEL_ALLOW_UNSAFE_EXEC=0 enabled interpreters")
	}
}

func TestSchemaEnumMatchesEnforcedAllowlist(t *testing.T) {
	enum := schemaCommandEnum(t)
	if len(enum) == 0 {
		t.Fatal("command enum is empty")
	}
	if !sort.StringsAreSorted(enum) {
		t.Fatalf("command enum is not deterministic: %v", enum)
	}
	for _, unsafe := range []string{"node", "npm", "python"} {
		if containsString(enum, unsafe) {
			t.Fatalf("schema advertises %s without operator opt-in: %v", unsafe, enum)
		}
	}
	for name := range defaultApprovedExecutables {
		if !containsString(enum, name) {
			t.Fatalf("schema omits default-approved %s: %v", name, enum)
		}
	}

	t.Setenv(allowUnsafeExecEnv, "1")
	optInEnum := schemaCommandEnum(t)
	for _, unsafe := range []string{"node", "npm", "python"} {
		if !containsString(optInEnum, unsafe) {
			t.Fatalf("schema does not advertise opted-in %s: %v", unsafe, optInEnum)
		}
	}
}

func schemaCommandEnum(t *testing.T) []string {
	t.Helper()
	parameters := (&ExecuteCommandSkill{}).Parameters()
	properties, ok := parameters["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("execute command schema has no properties")
	}
	command, ok := properties["command"].(map[string]interface{})
	if !ok {
		t.Fatal("execute command schema has no command property")
	}
	enum, ok := command["enum"].([]string)
	if !ok {
		t.Fatal("execute command schema command property has no string enum")
	}
	return enum
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestRestrictedCommandEnvironmentDoesNotInheritSecrets(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "must-not-leak")
	t.Setenv("NODE_OPTIONS", "--require=evil.js")
	t.Setenv(allowUnsafeExecEnv, "1")
	environment := strings.Join(restrictedCommandEnvironment(), "\n")
	for _, forbidden := range []string{"must-not-leak", "NODE_OPTIONS", allowUnsafeExecEnv} {
		if strings.Contains(environment, forbidden) {
			t.Fatalf("sensitive or opt-in process environment leaked: %s", environment)
		}
	}
	for _, required := range []string{
		"PATH=", "GOTOOLCHAIN=go1.26.5+auto",
		// Tool-level network switches: honest, tool-honoured denials.
		"GOPROXY=off", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=",
	} {
		if !strings.Contains(environment, required) {
			t.Fatalf("required restricted environment entry %q missing: %s", required, environment)
		}
	}
}
