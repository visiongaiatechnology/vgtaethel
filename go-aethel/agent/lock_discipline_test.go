// STATUS: DIAMANT VGT SUPREME
package agent

// LOCK DISCIPLINE
//
// The engine protects its state with one RWMutex. Persistence used to happen
// while that lock was held, so every reader — the Run Center, the coder health
// check, a delegated parent polling its child — waited for a sealed write of the
// whole engine. The measurements that motivated the split are in
// docs/AGENT_HARDENING.md; this file keeps the split from regressing.
//
// A converted method must encode under the lock and write after releasing it. The
// remaining in-lock writers are enumerated with a reason, so the migration state
// is explicit rather than folklore: adding a save to a hot path must be a
// deliberate, reviewed decision instead of an unnoticed regression.

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// convertedSavers are the methods that must persist outside the state lock. They
// are the per-turn and per-tool-call paths, which is where the writes actually
// are: one coding run performs several of these per model turn.
var convertedSavers = []string{
	"UpdateAgentProgress",
	"BeginAgentInference",
	"RecordInference",
	"Advance",
	"PauseWithReason",
	"AppendAgentCorrection",
	"RegisterCompletionRejection",
	"RecordTraceEvent",
}

// inLockSaversStillToConvert are the remaining writers that may still persist
// while holding the state lock. They are operator-triggered or once-per-run
// paths, so the reader cost is not on the critical loop. Each entry must move to
// the split pattern before this list is allowed to grow.
var inLockSaversStillToConvert = map[string]string{
	"Create":                  "once per run, including each delegated child",
	"Start":                   "operator action",
	"transition":              "operator action",
	"Approve":                 "operator action",
	"Cancel":                  "operator action",
	"load":                    "startup migration, no concurrent readers yet",
	"RecordCost":              "tool-result accounting, operator-triggered",
	"FailAgent":               "terminal transition",
	"PauseOnTurnLimit":        "terminal transition",
	"PauseForExhaustedBudget": "terminal transition",
	"CompleteAgent":           "terminal transition",
	"AppendAgentToolSteps":    "queueing a tool call, once per model turn",
	"Compensate":              "operator-triggered rollback",
	"ReleaseAdvancing":        "no persistence",
}

var (
	goFileFunctionPattern = regexp.MustCompile(`(?m)^func (?:\(e \*RunEngine\) )?(\w+)\(`)
	saveCallPattern       = regexp.MustCompile(`e\.saveLocked\(\)`)
	encodeCallPattern     = regexp.MustCompile(`e\.encodeLocked\(\)`)
	persistCallPattern    = regexp.MustCompile(`e\.persist\(`)
)

type engineFunction struct {
	name string
	body string
	file string
}

func engineFunctions(t *testing.T) []engineFunction {
	t.Helper()
	// Go runs a package's tests with the package directory as the working
	// directory, so the engine sources are right here.
	directory := "."
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("the agent package is unreadable: %v", err)
	}
	functions := make([]engineFunction, 0, 128)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		content, readErr := os.ReadFile(filepath.Join(directory, name))
		if readErr != nil {
			t.Fatalf("cannot read %s: %v", name, readErr)
		}
		text := string(content)
		matches := goFileFunctionPattern.FindAllStringSubmatchIndex(text, -1)
		for index, match := range matches {
			end := len(text)
			if index+1 < len(matches) {
				end = matches[index+1][0]
			}
			functions = append(functions, engineFunction{
				name: text[match[2]:match[3]],
				body: text[match[0]:end],
				file: name,
			})
		}
	}
	return functions
}

// TestHotPathSaversPersistOutsideTheStateLock is the regression guard for the
// round-10 fix. A hot-path writer that persists under the lock reintroduces a
// reader stall proportional to the engine file size.
func TestHotPathSaversPersistOutsideTheStateLock(t *testing.T) {
	functions := engineFunctions(t)
	byName := make(map[string][]engineFunction, len(functions))
	for _, function := range functions {
		byName[function.name] = append(byName[function.name], function)
	}

	for _, name := range convertedSavers {
		candidates := byName[name]
		if len(candidates) == 0 {
			t.Errorf("%s is listed as converted but no longer exists", name)
			continue
		}
		for _, function := range candidates {
			if saveCallPattern.MatchString(function.body) {
				t.Errorf("%s (%s) persists while holding the state lock; it must use encodeLocked + persist",
					name, function.file)
			}
			if !encodeCallPattern.MatchString(function.body) {
				t.Errorf("%s (%s) no longer encodes an engine snapshot", name, function.file)
			}
			if !persistCallPattern.MatchString(function.body) {
				t.Errorf("%s (%s) no longer persists outside the lock", name, function.file)
			}
			// The unlock must precede the write, otherwise the write still runs
			// under the lock and the conversion is cosmetic.
			encodeAt := strings.Index(function.body, "e.encodeLocked()")
			persistAt := strings.Index(function.body, "e.persist(")
			if encodeAt >= 0 && persistAt >= 0 {
				between := function.body[encodeAt:persistAt]
				if !strings.Contains(between, "e.mu.Unlock()") {
					t.Errorf("%s (%s) writes before releasing the state lock", name, function.file)
				}
			}
		}
	}
}

// TestInLockSaversAreDeclared keeps the migration honest. A new in-lock writer
// must be a deliberate entry, not an accident.
func TestInLockSaversAreDeclared(t *testing.T) {
	functions := engineFunctions(t)
	undeclared := map[string]string{}
	for _, function := range functions {
		if !saveCallPattern.MatchString(function.body) {
			continue
		}
		if _, declared := inLockSaversStillToConvert[function.name]; declared {
			continue
		}
		for _, converted := range convertedSavers {
			if function.name == converted {
				t.Errorf("%s is declared converted but still calls saveLocked in %s", function.name, function.file)
			}
		}
		undeclared[function.name] = function.file
	}
	names := make([]string, 0, len(undeclared))
	for name := range undeclared {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Errorf("%s (%s) persists while holding the state lock without being declared in inLockSaversStillToConvert",
			name, undeclared[name])
	}
}

func TestInLockSaverDeclarationsCarryReasons(t *testing.T) {
	for name, reason := range inLockSaversStillToConvert {
		if len(strings.TrimSpace(reason)) < 8 {
			t.Errorf("declaration for %s needs a reason, got %q", name, reason)
		}
	}
}

// TestPersistenceOrderingGuardExists pins the part that makes the split safe. A
// converted caller releases the state lock before writing, so two saves can reach
// the writer out of order; without a revision check the older snapshot would win
// and the engine would silently lose the newer state.
func TestPersistenceOrderingGuardExists(t *testing.T) {
	source, err := os.ReadFile("run_engine.go")
	if err != nil {
		t.Fatalf("run_engine.go is unreadable: %v", err)
	}
	text := string(source)
	for _, required := range []string{
		"e.persistedRevision",
		"if revision <= e.persistedRevision {",
		"e.persistedRevision = revision",
		"e.revision++",
	} {
		if !strings.Contains(text, required) {
			t.Errorf("the ordering guard is incomplete: %q is missing", required)
		}
	}
	// The durable marker must only advance after a successful write, otherwise a
	// failed write would suppress the retry of an older but still newer-than-disk
	// snapshot.
	persistAt := strings.Index(text, "func (e *RunEngine) persist(")
	if persistAt < 0 {
		t.Fatal("persist is missing")
	}
	body := text[persistAt:]
	if end := strings.Index(body, "\n}\n"); end > 0 {
		body = body[:end]
	}
	writeAt := strings.Index(body, "security.WriteSealedFile")
	markAt := strings.Index(body, "e.persistedRevision = revision")
	if writeAt < 0 || markAt < 0 || markAt < writeAt {
		t.Error("the durable revision marker is not advanced strictly after a successful write")
	}
}
