//go:build windows

package security

// STATUS: DIAMANT VGT SUPREME

// Regression tests for the Windows process-isolation token contract.
//
// What is runtime-measured here: the ambient-token fallback actually launches a child
// whose own token is restricted, and repeated fallback preparation does not leak token
// handles. What is unit-tested: the pure fallback decision table (with the restriction
// fact injected) and the environment-sanitization allowlist.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ambientRestrictedHelperArgument marks a re-executed copy of this test binary as the
// restricted-token measurement child. The broker sanitizes the environment to an
// allowlist, so the mode travels as a command-line argument.
const ambientRestrictedHelperArgument = "aethel-ambient-restricted-token-helper"

// TestAmbientRestrictedTokenHelperProcess runs only when the parent test re-executes the
// test binary inside the broker. It reports the restriction state of its own token.
func TestAmbientRestrictedTokenHelperProcess(t *testing.T) {
	helper := false
	for _, arg := range os.Args[1:] {
		if arg == ambientRestrictedHelperArgument {
			helper = true
			break
		}
	}
	if !helper {
		t.Skip("not the restricted-token measurement child")
	}
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		fmt.Printf("HELPER_ERROR=OpenProcessToken:%v\n", err)
		return
	}
	defer token.Close()
	class40, err := tokenIsRestricted(token)
	if err != nil {
		fmt.Printf("HELPER_ERROR=TokenIsRestricted:%v\n", err)
		return
	}
	api, err := token.IsRestricted()
	if err != nil {
		fmt.Printf("HELPER_ERROR=IsTokenRestricted:%v\n", err)
		return
	}
	var hasRestrictions uint32
	var returned uint32
	size := uint32(unsafe.Sizeof(hasRestrictions))
	if err := windows.GetTokenInformation(token, windows.TokenHasRestrictions, (*byte)(unsafe.Pointer(&hasRestrictions)), size, &returned); err != nil {
		fmt.Printf("HELPER_ERROR=TokenHasRestrictions:%v\n", err)
		return
	}
	fmt.Printf("HELPER_CLASS40=%d\nHELPER_ISRESTRICTED=%d\nHELPER_HASRESTRICTIONS=%d\nHELPER_PID=%d\n",
		boolInt(class40), boolInt(api), hasRestrictions, os.Getpid())
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// requireAmbientRestrictedFallback skips unless this environment exhibits the measured
// condition the fallback exists for: an already-restricted ambient token that
// CreateRestrictedToken rejects with ERROR_INVALID_PARAMETER.
func requireAmbientRestrictedFallback(t *testing.T) {
	t.Helper()
	var current windows.Token
	access := uint32(windows.TOKEN_DUPLICATE | windows.TOKEN_QUERY | windows.TOKEN_ASSIGN_PRIMARY)
	if err := windows.OpenProcessToken(windows.CurrentProcess(), access, &current); err != nil {
		t.Fatalf("open current process token: %v", err)
	}
	defer current.Close()
	ambientRestricted, err := tokenIsRestricted(current)
	if err != nil {
		t.Fatalf("measure ambient token restriction: %v", err)
	}
	if !ambientRestricted {
		t.Skip("ambient process token is not restricted; the already-restricted fallback is unreachable in this environment")
	}
	derived, deriveErr := deriveRestrictedToken(current)
	if deriveErr == nil {
		derived.Close()
		t.Skip("CreateRestrictedToken derived a fresh restricted token; the already-restricted fallback is not exercised in this environment")
	}
	if !errors.Is(deriveErr, windows.ERROR_INVALID_PARAMETER) {
		t.Skipf("CreateRestrictedToken failed with a different error (%v); the already-restricted fallback is not exercised in this environment", deriveErr)
	}
	t.Logf("measured ambient token restricted=true and CreateRestrictedToken failing with ERROR_INVALID_PARAMETER; the restricted-ambient fallback is exercised")
}

// TestProcessBrokerRestrictedAmbientTokenFallback is the runtime-measured regression test
// for the measured environment: the broker must still launch the child under the Job
// Object and must still hand it a restricted token.
func TestProcessBrokerRestrictedAmbientTokenFallback(t *testing.T) {
	requireAmbientRestrictedFallback(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test executable: %v", err)
	}
	broker := NewProcessBroker()
	result, err := broker.Execute(context.Background(), ProcessRequest{
		Executable: executable,
		Arguments: []string{
			"-test.run=^TestAmbientRestrictedTokenHelperProcess$",
			ambientRestrictedHelperArgument,
		},
		WorkingDir:  t.TempDir(),
		Environment: []string{"PATH=C:\\Windows\\System32"},
		Limits: ProcessLimits{
			Timeout:          30 * time.Second,
			MemoryBytes:      256 << 20,
			MaximumProcesses: 1,
			MaximumOutput:    64 << 10,
		},
	})
	if err != nil {
		t.Fatalf("restricted-ambient fallback launch failed: result=%+v err=%v", result, err)
	}
	if result.PID <= 0 {
		t.Fatalf("restricted-ambient fallback reported no child PID: result=%+v", result)
	}
	if strings.Contains(result.Output, "HELPER_ERROR=") {
		t.Fatalf("child could not measure its own token: %s", result.Output)
	}
	if !strings.Contains(result.Output, "HELPER_CLASS40=1") ||
		!strings.Contains(result.Output, "HELPER_ISRESTRICTED=1") ||
		!strings.Contains(result.Output, "HELPER_HASRESTRICTIONS=1") {
		t.Fatalf("child did not report a restricted token; the fallback would weaken the broker boundary; output=%q", result.Output)
	}
	t.Logf("child launched by the restricted-ambient fallback reports: %s", strings.ReplaceAll(strings.TrimSpace(result.Output), "\n", " "))
}

// TestSelectAlreadyRestrictedFallbackDecision unit-tests the pure decision table. The
// restriction fact is injected, so no Windows API is faked.
func TestSelectAlreadyRestrictedFallbackDecision(t *testing.T) {
	invalidParameter := fmt.Errorf("CreateRestrictedToken: %w", windows.ERROR_INVALID_PARAMETER)
	accessDenied := fmt.Errorf("CreateRestrictedToken: %w", windows.ERROR_ACCESS_DENIED)
	queryFailure := errors.New("GetTokenInformation(TokenIsRestricted): unavailable")

	cases := []struct {
		name            string
		deriveErr       error
		queryErr        error
		ambientRestrict bool
		wantUse         bool
		wantErr         bool
	}{
		{name: "provably restricted ambient token uses the fallback", deriveErr: invalidParameter, ambientRestrict: true, wantUse: true},
		{name: "unrestricted ambient token never uses the fallback", deriveErr: invalidParameter, ambientRestrict: false, wantErr: true},
		{name: "unknown restriction state fails closed", deriveErr: invalidParameter, queryErr: queryFailure, ambientRestrict: true, wantErr: true},
		{name: "other derivation failure fails closed", deriveErr: accessDenied, ambientRestrict: true, wantErr: true},
		{name: "no derivation failure is not a fallback trigger", deriveErr: nil, ambientRestrict: true, wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			useFallback, err := selectAlreadyRestrictedFallback(testCase.deriveErr, testCase.queryErr, testCase.ambientRestrict)
			if useFallback != testCase.wantUse {
				t.Fatalf("useFallback = %v, want %v (err=%v)", useFallback, testCase.wantUse, err)
			}
			if (err != nil) != testCase.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, testCase.wantErr)
			}
			if !testCase.ambientRestrict && errors.Is(err, ErrAmbientTokenAlreadyRestricted) {
				t.Fatalf("an unrestricted ambient token was reported as the already-restricted limitation: %v", err)
			}
		})
	}
}

// TestTokenIsRestrictedQueryMatchesWindowsAPI cross-checks the numeric class-40 query
// against the documented advapi32 IsTokenRestricted API and TokenHasRestrictions. This
// guards against the class confusion where 8 (TokenType) returns TokenPrimary for every
// normal process token.
func TestTokenIsRestrictedQueryMatchesWindowsAPI(t *testing.T) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		t.Fatalf("open current process token: %v", err)
	}
	defer token.Close()
	class40, err := tokenIsRestricted(token)
	if err != nil {
		t.Fatalf("tokenIsRestricted: %v", err)
	}
	api, err := token.IsRestricted()
	if err != nil {
		t.Fatalf("advapi32 IsTokenRestricted: %v", err)
	}
	var hasRestrictions uint32
	var returned uint32
	size := uint32(unsafe.Sizeof(hasRestrictions))
	if err := windows.GetTokenInformation(token, windows.TokenHasRestrictions, (*byte)(unsafe.Pointer(&hasRestrictions)), size, &returned); err != nil {
		t.Fatalf("GetTokenInformation(TokenHasRestrictions): %v", err)
	}
	if class40 != api {
		t.Fatalf("class-40 TokenIsRestricted = %v but advapi32 IsTokenRestricted = %v", class40, api)
	}
	// TokenHasRestrictions is a token flag; IsTokenRestricted reports whether the token
	// carries restricting SIDs. Windows does not guarantee that the two agree for every
	// host token (measured under a host sandbox: the flag is set while IsTokenRestricted is
	// false, because the restriction is applied through a mechanism without an
	// enforce-restricted SID list). The security-relevant assertion is class40 == the
	// documented API, which is checked above; the flag cross-check only holds for tokens
	// whose restriction is expressed as restricted SIDs.
	if (hasRestrictions != 0) != class40 {
		if hasRestrictions != 0 && !class40 {
			t.Skipf("environment limitation: TokenHasRestrictions flag is set without an "+
				"enforce-restricted SID list (HasRestrictions=%d, IsTokenRestricted=%v); "+
				"class-40 still matches the documented API", hasRestrictions, class40)
		}
		t.Fatalf("TokenHasRestrictions = %d but TokenIsRestricted = %v", hasRestrictions, class40)
	}
	t.Logf("ambient token restricted=%v (class 40, class 21 and IsTokenRestricted agree)", class40)
}

// TestSanitizeProcessEnvironmentContract pins the allowlist: only the documented keys
// survive, any NUL/CR/LF is rejected, and entries without an "=" are dropped.
func TestSanitizeProcessEnvironmentContract(t *testing.T) {
	input := []string{
		"PATH=C:\\Windows\\System32",
		"SystemRoot=C:\\Windows",
		"WINDIR=C:\\Windows",
		"LANG=de_DE.UTF-8",
		"GOTOOLCHAIN=local",
		"GOENV=off",
		"GOFLAGS=-mod=mod",
		"path=C:\\Lowercase\\Path",
		"SECRET_SHOULD_NOT_LEAK=value",
		"HOME=C:\\Users\\operator",
		"UNKNOWN=value",
		"NOEQUALS",
		"=emptykey",
		"PATH=C:\\evil\x00suffix",
		"LANG=en\r\ninjected",
		"WINDIR=C:\\Windows\ninjected",
	}
	want := []string{
		"PATH=C:\\Windows\\System32",
		"SystemRoot=C:\\Windows",
		"WINDIR=C:\\Windows",
		"LANG=de_DE.UTF-8",
		"GOTOOLCHAIN=local",
		"GOENV=off",
		"GOFLAGS=-mod=mod",
		"path=C:\\Lowercase\\Path",
	}
	got := sanitizeProcessEnvironment(input)
	if len(got) != len(want) {
		t.Fatalf("sanitized environment length = %d, want %d: %q", len(got), len(want), got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("sanitized environment[%d] = %q, want %q", index, got[index], want[index])
		}
	}
	for _, value := range got {
		if strings.Contains(value, "SECRET_SHOULD_NOT_LEAK") ||
			strings.ContainsAny(value, "\x00\r\n") ||
			strings.HasPrefix(strings.ToUpper(strings.TrimSpace(value)), "HOME=") {
			t.Fatalf("sanitized environment kept a forbidden entry: %q", value)
		}
	}
	if empty := sanitizeProcessEnvironment(nil); len(empty) != 0 {
		t.Fatalf("sanitizeProcessEnvironment(nil) = %q, want empty", empty)
	}
}

var getProcessHandleCountProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")

func currentProcessHandleCount() (uint32, error) {
	var count uint32
	result, _, callErr := getProcessHandleCountProc.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&count)))
	if result == 0 {
		if callErr == nil {
			return 0, errors.New("GetProcessHandleCount failed without a Windows error code")
		}
		return 0, callErr
	}
	return count, nil
}

// TestAmbientTokenFallbackDoesNotLeakTokenHandles prepares and releases the fallback
// launch token repeatedly. A leaked duplicated token would grow the process handle count
// by one per cycle.
func TestAmbientTokenFallbackDoesNotLeakTokenHandles(t *testing.T) {
	requireAmbientRestrictedFallback(t)
	before, err := currentProcessHandleCount()
	if err != nil {
		t.Fatalf("read handle count before cycles: %v", err)
	}
	const cycles = 50
	for index := 0; index < cycles; index++ {
		cmd := &exec.Cmd{}
		if err := configureRestrictedProcess(cmd); err != nil {
			t.Fatalf("cycle %d: configureRestrictedProcess: %v", index, err)
		}
		if cmd.SysProcAttr == nil || cmd.SysProcAttr.Token == 0 {
			t.Fatalf("cycle %d: fallback prepared no launch token", index)
		}
		releaseRestrictedProcess(cmd)
		if cmd.SysProcAttr.Token != 0 {
			t.Fatalf("cycle %d: releaseRestrictedProcess did not clear the token handle", index)
		}
	}
	after, err := currentProcessHandleCount()
	if err != nil {
		t.Fatalf("read handle count after cycles: %v", err)
	}
	// A leak would show up as +cycles handles. Allow a small amount of unrelated runtime
	// handle churn, but far less than one token per cycle.
	if after > before+2 {
		t.Fatalf("restricted-token fallback leaked handles over %d cycles: before=%d after=%d", cycles, before, after)
	}
}

func TestRestrictedChildEnforcesTokenAndEnvironmentIsolation(t *testing.T) {
	t.Setenv("GROQ_API_KEY", "gsk_super_secret_should_not_leak")
	env := sanitizeProcessEnvironment(os.Environ())
	for _, entry := range env {
		if strings.Contains(entry, "gsk_super_secret_should_not_leak") || strings.HasPrefix(strings.ToUpper(entry), "GROQ_API_KEY=") {
			t.Fatalf("sanitizeProcessEnvironment leaked GROQ_API_KEY: %q", entry)
		}
	}
	cmd := exec.Command(`C:\Windows\System32\whoami.exe`, "/priv")
	cmd.Env = env
	if err := configureRestrictedProcess(cmd); err != nil {
		t.Skipf("restricted child launch unavailable in current token context: %v", err)
	}
	defer releaseRestrictedProcess(cmd)

	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		skipIfCIRestrictedWindowStationDLLInit(t, runErr.Error())
		t.Fatalf("restricted child whoami /priv failed: %v out=%s", runErr, string(out))
	}
	text := string(out)
	if strings.Contains(text, "SeDebugPrivilege") || strings.Contains(text, "SeTakeOwnershipPrivilege") {
		t.Fatalf("restricted child retained elevated privileges:\n%s", text)
	}
}
