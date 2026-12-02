package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ────────────────────────────────────────────────────────────────────
// GOROUTINE SUPERVISION INVARIANT
//
// A panic inside a goroutine that net/http does not own terminates the whole
// process. Aethel runs long-lived workers in the intelligence, OSINT, GEOINT,
// agent, mail, personal, provider and handler layers; before this invariant,
// one defect in any of them took the application down.
//
// Every detached goroutine must therefore either
//
//	(a) run through security.ProtectBackgroundTask / ProtectBackgroundWorker /
//	    CaptureBackgroundFault, or
//	(b) delegate to a function that owns its own supervision boundary, or
//	(c) be listed below with an explicit reason.
//
// A new unsupervised goroutine fails this test, which forces the decision to be
// deliberate instead of accidental.
// ────────────────────────────────────────────────────────────────────

// supervisedByDelegation maps a goroutine call target to the reason it is
// already protected by the callee.
var supervisedByDelegation = map[string]string{
	"te.runTask(":              "TaskEngine.runTask recovers at the worker boundary and always publishes its result",
	"s.runWorker(":             "GeoIntService.runWorker supervises every iteration",
	"agent.DriveChatAgentRun(": "DriveChatAgentRun recovers at the agent worker boundary",
	"agent.LogCacheMetrics(":   "pure logging helper with no fallible work",
}

// unsupervisedAllowlist documents the remaining goroutines that provably cannot
// panic. Each entry needs a reason; an entry without one is a test failure.
var unsupervisedAllowlist = map[string]string{
	"agent/run_healing.go": "StartHeartbeat runs a fixed ticker whose only action is RunEngine.Touch, " +
		"which takes a mutex and assigns a timestamp; the ticker and its join channel are owned locally",
}

type goroutineSite struct {
	file string
	line int
	text string
	body string
}

func TestEveryDetachedGoroutineIsSupervised(t *testing.T) {
	root := moduleRoot(t)
	sites := collectGoroutineSites(t, root)
	if len(sites) < 20 {
		t.Fatalf("goroutine scan found only %d sites; the scan is broken", len(sites))
	}
	supervised := 0
	allowlisted := 0
	for _, site := range sites {
		if strings.Contains(site.text, "ProtectBackground") || strings.Contains(site.text, "CaptureBackgroundFault") {
			supervised++
			continue
		}
		if strings.Contains(site.body, "ProtectBackground") || strings.Contains(site.body, "CaptureBackgroundFault") {
			supervised++
			continue
		}
		if reason := delegatedReason(site.text); reason != "" {
			supervised++
			continue
		}
		if _, ok := unsupervisedAllowlist[site.file]; ok {
			allowlisted++
			continue
		}
		t.Errorf("%s:%d runs an unsupervised goroutine: %s\n"+
			"Route it through security.ProtectBackgroundTask/CaptureBackgroundFault, delegate to a supervised worker, "+
			"or add an explicit reason to unsupervisedAllowlist.",
			site.file, site.line, strings.TrimSpace(site.text))
	}
	t.Logf("supervised goroutine sites: %d, explicitly allowlisted: %d, total: %d", supervised, allowlisted, len(sites))
}

func TestSupervisionAllowlistEntriesCarryReasons(t *testing.T) {
	for file, reason := range unsupervisedAllowlist {
		if len(strings.TrimSpace(reason)) < 40 {
			t.Errorf("allowlist entry %q needs a substantive reason, got %q", file, reason)
		}
	}
	for target, reason := range supervisedByDelegation {
		if len(strings.TrimSpace(reason)) < 20 {
			t.Errorf("delegation entry %q needs a substantive reason, got %q", target, reason)
		}
	}
}

func delegatedReason(text string) string {
	for target, reason := range supervisedByDelegation {
		if strings.Contains(text, target) {
			return reason
		}
	}
	return ""
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory unavailable: %v", err)
	}
	return workingDirectory
}

// collectGoroutineSites finds every `go` statement that starts a detached
// goroutine, together with the body of an inline func literal.
func collectGoroutineSites(t *testing.T, root string) []goroutineSite {
	t.Helper()
	sites := make([]goroutineSite, 0, 64)
	walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			name := entry.Name()
			if name == "vendor" || name == "node_modules" || name == ".git" || name == "frontend" || name == "build" || name == "testdata" {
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
		lines := strings.Split(string(content), "\n")
		for index, line := range lines {
			trimmed := strings.TrimSpace(line)
			if !isGoroutineStatement(trimmed) {
				continue
			}
			site := goroutineSite{file: relative, line: index + 1, text: line}
			if strings.HasPrefix(trimmed, "go func(") {
				site.body = funcLiteralBody(lines, index)
			}
			sites = append(sites, site)
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("goroutine scan failed: %v", walkErr)
	}
	return sites
}

func isGoroutineStatement(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "go ") {
		return false
	}
	if strings.HasPrefix(trimmed, "go func(") {
		return true
	}
	rest := strings.TrimPrefix(trimmed, "go ")
	if rest == "" {
		return false
	}
	first := rest[0]
	return first >= 'a' && first <= 'z' || first >= 'A' && first <= 'Z' || first == '_'
}

// funcLiteralBody returns the text of an inline `go func(...) { ... }()` body by
// matching the closing `}()` at the same indentation as the opening statement.
func funcLiteralBody(lines []string, start int) string {
	opening := lines[start]
	indent := opening[:len(opening)-len(strings.TrimLeft(opening, " \t"))]
	closing := indent + "}()"
	var builder strings.Builder
	for index := start + 1; index < len(lines); index++ {
		if lines[index] == closing {
			return builder.String()
		}
		builder.WriteString(lines[index])
		builder.WriteByte('\n')
		if index-start > 400 {
			return builder.String()
		}
	}
	return builder.String()
}
