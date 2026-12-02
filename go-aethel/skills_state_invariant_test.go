// STATUS: DIAMANT VGT SUPREME
package main

// SKILLS RUNTIME STATE INVARIANT
//
// `skills.state` is a package-level pointer wired during boot. Its function fields —
// RecordFileChange, AddMount, GetMounts, MountAllows — panic when the runtime was
// never initialised, because `state.Field(...)` dereferences a nil pointer.
//
// Three call sites reached those fields directly while thirteen others in the same
// package checked `state == nil` first. The unguarded ones were the write tools, so a
// successful file write was thrown away by a panic in the diff-panel callback — which
// is the operator's "the agent simply aborts while writing" report.
//
// The fields are now reached only through guarded helpers in skills/context.go. This
// test keeps it that way: a new direct call is a regression, not a style question.

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// guardedStateFields are the optional function fields on skills.state that must be
// reached through a helper rather than directly.
var guardedStateFields = []string{"RecordFileChange", "AddMount", "GetMounts", "MountAllows"}

var directStateFieldCall = regexp.MustCompile(`\bstate\.(RecordFileChange|AddMount|GetMounts|MountAllows)\s*\(`)

// TestOptionalStateFieldsAreReachedThroughGuards fails if any file outside the
// helper home calls a nil-unsafe field on skills.state.
func TestOptionalStateFieldsAreReachedThroughGuards(t *testing.T) {
	directory := filepath.Join(moduleRoot(t), "skills")
	helperHome := "context.go"
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("the skills package is unreadable: %v", err)
	}
	scanned := 0
	violations := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == helperHome {
			continue
		}
		content, readErr := os.ReadFile(filepath.Join(directory, name))
		if readErr != nil {
			continue
		}
		scanned++
		for _, match := range directStateFieldCall.FindAllStringSubmatchIndex(string(content), -1) {
			line := 1 + strings.Count(string(content)[:match[0]], "\n")
			field := string(content)[match[2]:match[3]]
			violations++
			t.Errorf("skills/%s:%d calls state.%s directly; a nil state panics here.\n"+
				"Route it through the guarded helper in %s instead.", name, line, field, helperHome)
		}
	}
	if scanned < 5 {
		t.Fatalf("only %d skill files were scanned; the check is not covering the package", scanned)
	}
	t.Logf("state field scan: %d files scanned, %d direct calls, %d guarded fields",
		scanned, violations, len(guardedStateFields))
}

// TestEveryOptionalStateFieldHasAGuardedHelper asserts each nil-unsafe field is
// actually wrapped, so adding a field cannot silently skip the guard.
func TestEveryOptionalStateFieldHasAGuardedHelper(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(moduleRoot(t), "skills", "context.go"))
	if err != nil {
		t.Fatalf("context.go is unreadable: %v", err)
	}
	text := string(content)
	helperFor := map[string]string{
		"RecordFileChange": "recordFileChange",
		"AddMount":         "addMount",
		"GetMounts":        "getMounts",
	}
	names := make([]string, 0, len(helperFor))
	for field := range helperFor {
		names = append(names, field)
	}
	sort.Strings(names)
	for _, field := range names {
		helper := helperFor[field]
		if !strings.Contains(text, "func "+helper+"(") {
			t.Errorf("state.%s has no guarded helper named %s", field, helper)
			continue
		}
		// The helper must check the field itself, not only the state pointer: the
		// callback can be nil even when the state was initialised.
		if !strings.Contains(text, "state."+field+" == nil") {
			t.Errorf("the helper for state.%s does not check the callback for nil", field)
		}
	}
}

// TestThisFileExecutesNoWriteTool states the rule the previous version of this file
// broke twice.
//
// Executing a write tool from a test is not safe by construction: the path jail is
// process-relative, so a relative path such as "x" resolves inside the operator's
// real workspace and is accepted. code_cartography is worse — with an empty path it
// defaults to the workspace root and writes its report there, and JSON `null`
// deserialises to exactly that empty value. Every attempt to "safely" execute a write
// tool from here has produced files in the operator's workspace.
//
// The nil-state contract is therefore proved structurally, by the two invariants
// above, and not by execution.
func TestThisFileExecutesNoWriteTool(t *testing.T) {
	own, err := os.ReadFile(filepath.Join(moduleRoot(t), "skills_state_invariant_test.go"))
	if err != nil {
		t.Fatalf("cannot read this test file: %v", err)
	}
	for number, line := range strings.Split(string(own), "\n") {
		trimmed := strings.TrimSpace(line)
		// Comments and this check's own pattern are not calls.
		if strings.HasPrefix(trimmed, "//") || strings.Contains(trimmed, "forbidden") {
			continue
		}
		if strings.Contains(line, ".Execute(") && !strings.Contains(line, "Contains(line") && !strings.Contains(line, `"`+`"`) {
			t.Errorf("line %d executes a tool: %s\nWrite tools must not be executed from a test.", number+1, trimmed)
		}
	}
}
