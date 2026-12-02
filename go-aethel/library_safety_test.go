// STATUS: DIAMANT VGT SUPREME
package main

// LIBRARY SAFETY INVARIANT
//
// Only the process entry point may terminate the process. A panic, a log.Fatal
// or an os.Exit anywhere else is a latent crash: a handler, a tool, a store or a
// background worker can be reached from a request, a goroutine or an agent turn,
// and none of those has a recovery boundary that turns process death into a
// reportable error.
//
// This test was written after a real defect: the Sphere workspace accessor
// panicked when initialisation failed, and every Sphere HTTP handler called it,
// so a single persistent misconfiguration dropped the connection on every
// request with no explanation. The accessor now returns an error.

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// processKillingAllowlist names the files that may terminate the process, each
// with the reason it is allowed to.
var processKillingAllowlist = map[string]string{
	"main.go": "the process entry point: boot preconditions fail fast with an explicit message, " +
		"and the recovered panic is recorded in the release service before being re-raised",
	"app.go": "the Wails startup hook has no error return, so a failed boot precondition must stop " +
		"the process explicitly; the allowance is narrowed to log.Fatalf by the check below",
}

type processKillingCall struct {
	file string
	line int
	text string
}

var processKillingPattern = regexp.MustCompile(`\b(panic\(|log\.Fatal|log\.Fatalf|os\.Exit)\b`)

func TestOnlyTheEntryPointMayTerminateTheProcess(t *testing.T) {
	root := moduleRoot(t)
	calls := collectProcessKillingCalls(t, root)
	if len(calls) == 0 {
		t.Fatal("the scan found no entry-point calls at all; it is broken")
	}
	for _, call := range calls {
		if _, allowed := processKillingAllowlist[call.file]; allowed {
			continue
		}
		t.Errorf("%s:%d terminates the process from library code: %s\n"+
			"Return an error instead, or add the file to processKillingAllowlist with a reason.",
			call.file, call.line, strings.TrimSpace(call.text))
	}
}

func TestProcessKillingAllowlistEntriesCarryReasons(t *testing.T) {
	for file, reason := range processKillingAllowlist {
		if len(strings.TrimSpace(reason)) < 40 {
			t.Errorf("allowlist entry %q needs a substantive reason, got %q", file, reason)
		}
	}
}

func TestAllowlistedEntryPointsAreRealFiles(t *testing.T) {
	root := moduleRoot(t)
	for file := range processKillingAllowlist {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(file))); err != nil {
			t.Errorf("allowlist names %q, which does not exist", file)
		}
	}
}

// TestStartupHookFatalIsNarrow keeps the app.go allowance honest: the startup
// hook may stop the process for a boot precondition it cannot report otherwise,
// but it must never panic and must never exit from a request path.
func TestStartupHookFatalIsNarrow(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(moduleRoot(t), "app.go"))
	if err != nil {
		t.Fatalf("app.go is unavailable: %v", err)
	}
	text := string(source)
	if strings.Contains(text, "panic(") || strings.Contains(text, "os.Exit") {
		t.Fatal("the composition root panics or exits directly instead of reporting a failure")
	}
	if count := strings.Count(text, "log.Fatal"); count != 1 {
		t.Fatalf("the composition root has %d fatal calls; the allowance covers exactly one boot precondition", count)
	}
	startup := strings.Index(text, "func (a *App) startup(")
	if startup < 0 {
		t.Fatal("the startup hook is missing")
	}
	if fatal := strings.Index(text, "log.Fatal"); fatal < startup {
		t.Fatal("the fatal call is no longer inside the startup hook")
	}
}

// TestSphereWorkspaceAccessorNeverPanics pins the specific regression. The
// accessor is reached from six handler files; a panic there is not a local
// failure, it is every Sphere endpoint failing at once.
func TestSphereWorkspaceAccessorNeverPanics(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(moduleRoot(t), "handlers", "sphere_handlers.go"))
	if err != nil {
		t.Fatalf("sphere handlers are unavailable: %v", err)
	}
	text := string(source)
	start := strings.Index(text, "func getSphereService()")
	if start < 0 {
		t.Fatal("the sphere workspace accessor is missing")
	}
	end := strings.Index(text[start:], "\n}")
	if end < 0 {
		t.Fatal("the accessor body could not be delimited")
	}
	body := text[start : start+end]
	if strings.Contains(body, "panic(") {
		t.Fatal("the sphere workspace accessor panics again instead of returning an error")
	}
	if !strings.Contains(body, "*sphere.Service, error") {
		t.Fatal("the accessor no longer reports an initialisation failure to its callers")
	}
	// Every handler that depends on it must handle the failure.
	router, err := os.ReadFile(filepath.Join(moduleRoot(t), "handlers", "sphere_handlers.go"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(router), "sphereUnavailable(w, sphereErr)") < 5 {
		t.Error("sphere handlers no longer report an unavailable workspace to the operator")
	}
}

func collectProcessKillingCalls(t *testing.T, root string) []processKillingCall {
	t.Helper()
	calls := make([]processKillingCall, 0, 16)
	walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			switch entry.Name() {
			case "vendor", "node_modules", ".git", "frontend", "build", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			relative = path
		}
		relative = filepath.ToSlash(relative)
		for index, line := range strings.Split(string(content), "\n") {
			trimmed := strings.TrimSpace(line)
			// Skip comments and the pattern's own documentation.
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
				continue
			}
			if processKillingPattern.MatchString(line) {
				calls = append(calls, processKillingCall{file: relative, line: index + 1, text: line})
			}
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("process-killing scan failed: %v", walkErr)
	}
	sort.Slice(calls, func(i, j int) bool {
		if calls[i].file == calls[j].file {
			return calls[i].line < calls[j].line
		}
		return calls[i].file < calls[j].file
	})
	return calls
}
