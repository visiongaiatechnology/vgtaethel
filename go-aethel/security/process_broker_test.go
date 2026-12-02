package security

// STATUS: DIAMANT VGT SUPREME

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func skipIfCIRestrictedWindowStationDLLInit(t *testing.T, detail string) {
	t.Helper()
	if os.Getenv("GITHUB_ACTIONS") == "true" && strings.Contains(strings.ToLower(detail), "0xc0000142") {
		t.Skipf("non-interactive GitHub Actions Windows runner WindowStation blocks restricted-token user32 init (0xc0000142): %s", detail)
	}
}

func TestProcessBrokerRejectsUnboundedNetworkAndKillSwitch(t *testing.T) {
	request := ProcessRequest{
		Executable: filepath.Join(t.TempDir(), "tool.exe"),
		Limits:     ProcessLimits{Timeout: time.Second, MemoryBytes: 64 << 20, MaximumProcesses: 1, MaximumOutput: 4096, AllowNetwork: true},
	}
	if _, err := validateProcessRequest(request); err == nil {
		t.Fatal("network process without an egress allowlist was accepted")
	}
	request.Limits.EgressHosts = []string{"api.example.test"}
	if _, err := validateProcessRequest(request); err == nil || !strings.Contains(err.Error(), "network broker") {
		t.Fatal("process broker accepted network authority that belongs to the restricted network broker")
	}
	request.Limits.AllowNetwork = false
	request.Limits.EgressHosts = nil
	broker := NewProcessBroker()
	broker.KillAll()
	if _, err := broker.Execute(context.Background(), request); err == nil || !strings.Contains(err.Error(), "kill switch") {
		t.Fatal("process broker kill switch did not fail closed")
	}
}

func TestBrokerChildEnvironmentInjectsNetworkDenyAndDropsAmbientSecrets(t *testing.T) {
	request := ProcessRequest{
		Executable: `C:\Windows\System32\whoami.exe`,
		Environment: []string{
			AethelNetworkEnvironmentVariable + "=allow",
			"GROQ_API_KEY=must-not-leak",
			"GOPROXY=off",
			"GIT_TERMINAL_PROMPT=0",
			"PATH=C:\\Windows\\System32",
			"TEMP=caller-controlled-temp",
		},
	}
	environment := strings.Join(brokerChildEnvironment(request, `C:\isolated-temp`), "\n")
	if !strings.Contains(environment, AethelNetworkDenyEnvironment) {
		t.Fatalf("brokered child environment does not declare the network policy: %s", environment)
	}
	for _, forbidden := range []string{"AETHEL_NETWORK=allow", "must-not-leak", "caller-controlled-temp"} {
		if strings.Contains(environment, forbidden) {
			t.Fatalf("brokered child environment leaked %q: %s", forbidden, environment)
		}
	}
	for _, required := range []string{"GOPROXY=off", "GIT_TERMINAL_PROMPT=0", "TEMP=C:\\isolated-temp", "TMP=C:\\isolated-temp"} {
		if !strings.Contains(environment, required) {
			t.Fatalf("brokered child environment is missing %q: %s", required, environment)
		}
	}
}

func TestBrokeredChildReceivesNetworkDenyEnvironment(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the hardened child environment is exercised on Windows by the same code path")
	}
	broker := NewProcessBroker()
	result, err := broker.Execute(context.Background(), ProcessRequest{
		Executable:  `C:\Windows\System32\cmd.exe`,
		Arguments:   []string{"/d", "/c", "set", AethelNetworkEnvironmentVariable},
		WorkingDir:  t.TempDir(),
		Environment: []string{"PATH=C:\\Windows\\System32"},
		Limits:      ProcessLimits{Timeout: 10 * time.Second, MemoryBytes: 128 << 20, MaximumProcesses: 1, MaximumOutput: 4096},
	})
	if errors.Is(err, ErrAmbientTokenAlreadyRestricted) {
		t.Skipf("environment limitation: ambient process token is already restricted and no safe fallback launch token could be constructed: %v", err)
	}
	if err != nil {
		skipIfCIRestrictedWindowStationDLLInit(t, result.ExitError)
		t.Fatalf("brokered child failed: result=%+v err=%v", result, err)
	}
	if strings.TrimSpace(result.Output) != AethelNetworkDenyEnvironment {
		t.Fatalf("brokered child did not observe %q, got %q", AethelNetworkDenyEnvironment, result.Output)
	}
}

func TestProcessBrokerExecutesWithResourceIsolation(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows restricted-token and Job Object contract")
	}
	broker := NewProcessBroker()
	result, err := broker.Execute(context.Background(), ProcessRequest{
		Executable:  `C:\Windows\System32\whoami.exe`,
		WorkingDir:  t.TempDir(),
		Environment: []string{"PATH=C:\\Windows\\System32", "SECRET_SHOULD_NOT_LEAK=value"},
		Limits:      ProcessLimits{Timeout: 10 * time.Second, MemoryBytes: 64 << 20, MaximumProcesses: 1, MaximumOutput: 4096},
	})
	// The only tolerated non-success is the measured environment limitation that the
	// ambient token is already restricted and no safe fallback launch token exists.
	// Every other error, including an unrestricted ambient token that cannot be
	// restricted, still fails this test.
	if errors.Is(err, ErrAmbientTokenAlreadyRestricted) {
		t.Skipf("environment limitation: ambient process token is already restricted and no safe fallback launch token could be constructed: %v", err)
	}
	if err != nil {
		skipIfCIRestrictedWindowStationDLLInit(t, result.ExitError)
	}
	if err != nil || result.PID <= 0 || strings.TrimSpace(result.Output) == "" {
		t.Fatalf("isolated process failed: result=%+v err=%v", result, err)
	}
	if strings.Contains(result.Output, "SECRET_SHOULD_NOT_LEAK") {
		t.Fatal("secret environment data leaked into isolated process output")
	}
}
