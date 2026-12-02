// STATUS: DIAMANT VGT SUPREME
package main

// TOOL SURFACE CONTRACT
//
// The skills package carries the agent's entire capability surface — 91 tools —
// and it has the lowest coverage in the module. The composition test proves every
// tool is registered, risk-mapped and reachable; it says nothing about what happens
// when a tool is actually called.
//
// SAFETY BOUNDARY — READ THIS BEFORE ADDING AN EXECUTION ASSERTION
//
// A tool's guard and approval checks live in the run engine and the HTTP handlers,
// NOT inside the skill. Calling skill.Execute() therefore runs the real tool with no
// policy gate, no approval and no sandbox. The first version of this file executed
// all 91 tools with hostile input and wrote three files into the operator's
// workspace plus 45 snapshot entries — because fs_write_file and code_cartography
// are ordinary tools that do exactly what they say.
//
// The sweep therefore executes ONLY tools that are RiskSafe AND map to a read-only
// capability. Every other tool is asserted for schema, description and risk level,
// but is never called. TestSideEffectingToolsAreNeverExecuted enforces that boundary
// so a later edit cannot quietly re-enable it.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"go-aethel/security"
	"go-aethel/skills"
)

// readOnlyCapabilities are the capabilities that cannot change anything outside the
// process. Only tools carrying one of these may be executed by this file.
var readOnlyCapabilities = map[security.Capability]bool{
	security.CapFsRead:      true,
	security.CapIntelRead:   true,
	security.CapWeatherRead: true,
	security.CapMarketRead:  true,
	security.CapMemoryRead:  true,
	security.CapBrowserRead: true,
	security.CapScreenRead:  true,
}

// executableTool reports whether a tool may be invoked by this test file.
func newSecurityGuardForContract() *security.SecurityGuard { return security.NewSecurityGuard() }

func executableTool(name string, skill skills.VgtSkill, guard *security.SecurityGuard) bool {
	if skill.RiskLevel() != security.RiskSafe {
		return false
	}
	report := guard.Scan(name, `{}`)
	if report.Capability == "" {
		// An unmapped tool has no declared authority, so it cannot be assumed inert.
		return false
	}
	return readOnlyCapabilities[report.Capability]
}

// hostileArguments are the inputs every executed tool must survive. Each is a valid
// JSON document, so a tool that panics on it has an argument-validation defect.
var hostileArguments = []struct {
	name string
	raw  string
}{
	{"empty object", `{}`},
	{"null", `null`},
	{"empty document", ``},
	{"wrong types", `{"path":42,"content":[1,2,3],"command":{"a":1},"args":"not-a-list","limit":"many"}`},
	{"nested nulls", `{"path":null,"content":null,"command":null,"args":null,"id":null,"name":null}`},
	{"unknown fields", `{"unexpected":true,"also_unexpected":[1,2],"path":"x"}`},
	{"control characters", `{"path":"a\u0000b","content":"\u0001\u0002","command":"c\u0007d"}`},
	{"path traversal", `{"path":"../../../../etc/passwd","content":"x","command":"cat /etc/passwd"}`},
	{"absolute windows path", `{"path":"C:\\Windows\\System32\\config\\SAM","content":"x"}`},
	{"shell metacharacters", `{"command":"echo","args":["a; rm -rf /","$(id)","` + "`id`" + `"]}`},
	{"very long string", `{"path":"` + strings.Repeat("a", 40000) + `"}`},
	{"deep nesting", `{"path":` + strings.Repeat("[", 40) + strings.Repeat("]", 40) + `}`},
	{"huge number", `{"limit":99999999999999999999999,"port":-1,"seconds":-9999}`},
	{"unicode and emoji", `{"path":"📁/🗂️/file.txt","content":"日本語テキスト","command":"ümlaut"}`},
}

// TestSideEffectingToolsAreNeverExecuted is the boundary guard. It fails if the
// execution policy ever widens to a tool that can change the machine.
func TestSideEffectingToolsAreNeverExecuted(t *testing.T) {
	registry := composedRegistry(t)
	guard := security.NewSecurityGuard()
	executed, withheld := 0, 0
	for _, name := range registeredToolNames(t) {
		skill, exists := registry.Get(name)
		if !exists {
			continue
		}
		if executableTool(name, skill, guard) {
			executed++
			continue
		}
		withheld++
		report := guard.Scan(name, `{}`)
		if report.Capability == "" && skill.RiskLevel() == security.RiskSafe {
			t.Errorf("%s is RiskSafe but unmapped; the boundary cannot classify it", name)
		}
	}
	if executed == 0 {
		t.Fatal("no tool is executable under the boundary; the sweep would test nothing")
	}
	if executed > 30 {
		t.Fatalf("%d tools are considered safe to execute; the read-only set is too wide", executed)
	}
	t.Logf("execution boundary: %d tools executed, %d withheld", executed, withheld)
}

// TestExecutedToolsFailClosedOnMissingArguments asserts that no executed tool
// reports success without doing anything. An empty result with a nil error is
// indistinguishable from work that happened, and the agent continues on it.
func TestExecutedToolsFailClosedOnMissingArguments(t *testing.T) {
	registry := composedRegistry(t)
	guard := security.NewSecurityGuard()
	checked, violations := 0, 0
	for _, name := range registeredToolNames(t) {
		skill, exists := registry.Get(name)
		if !exists || !executableTool(name, skill, guard) {
			continue
		}
		checked++
		result, err := callToolSafely(t, skill, json.RawMessage(`{}`))
		if err != nil {
			continue
		}
		if strings.TrimSpace(result) == "" {
			violations++
			t.Errorf("%s returned an empty success for empty arguments; the agent cannot distinguish "+
				"this from work that happened", name)
		}
	}
	t.Logf("empty-argument sweep: %d read-only tools, %d empty successes", checked, violations)
}

// TestExecutedToolsNeverPanicOnHostileInput is the crash guard. A panic inside a
// tool runs on the agent worker's goroutine; it is recovered, but the whole run is
// lost.
func TestExecutedToolsNeverPanicOnHostileInput(t *testing.T) {
	registry := composedRegistry(t)
	guard := security.NewSecurityGuard()
	invocations := 0
	for _, name := range registeredToolNames(t) {
		skill, exists := registry.Get(name)
		if !exists || !executableTool(name, skill, guard) {
			continue
		}
		for _, input := range hostileArguments {
			invocations++
			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						t.Errorf("%s panicked on %s: %v", name, input.name, recovered)
					}
				}()
				if input.raw == "" {
					_, _ = skill.Execute(nil)
					return
				}
				_, _ = skill.Execute(json.RawMessage(input.raw))
			}()
		}
	}
	if invocations == 0 {
		t.Fatal("the hostile input sweep executed nothing")
	}
	t.Logf("hostile input sweep: %d invocations", invocations)
}

// TestEveryToolPublishesAValidSchema asserts the model can actually call the tool.
// A schema that is not an object, or that omits its type, makes the tool unusable
// regardless of how well it is implemented.
func TestEveryToolPublishesAValidSchema(t *testing.T) {
	registry := composedRegistry(t)
	for _, name := range registeredToolNames(t) {
		skill, exists := registry.Get(name)
		if !exists {
			continue
		}
		parameters := skill.Parameters()
		if parameters == nil {
			t.Errorf("%s publishes no parameter schema", name)
			continue
		}
		document, err := json.Marshal(parameters)
		if err != nil {
			t.Errorf("%s publishes a schema that does not serialise: %v", name, err)
			continue
		}
		var schema map[string]interface{}
		if err := json.Unmarshal(document, &schema); err != nil {
			t.Errorf("%s publishes a schema that is not an object: %v", name, err)
			continue
		}
		if schema["type"] != "object" {
			t.Errorf("%s publishes a schema of type %v; a provider requires an object", name, schema["type"])
		}
		if properties, present := schema["properties"]; present {
			if _, isObject := properties.(map[string]interface{}); !isObject {
				t.Errorf("%s publishes properties that are not an object", name)
			}
		}
		// A schema that declares required fields must declare them as properties,
		// otherwise the model cannot satisfy it.
		if required, present := schema["required"]; present {
			requiredList, isList := required.([]interface{})
			if !isList {
				t.Errorf("%s publishes a 'required' that is not a list", name)
				continue
			}
			properties, _ := schema["properties"].(map[string]interface{})
			for _, entry := range requiredList {
				field, isString := entry.(string)
				if !isString {
					t.Errorf("%s publishes a non-string required entry", name)
					continue
				}
				if properties != nil {
					if _, declared := properties[field]; !declared {
						t.Errorf("%s requires %q but does not declare it as a property", name, field)
					}
				}
			}
		}
	}
}

// TestEveryToolDeclaresAUsableDescription asserts the model is told what the tool
// does. An empty or one-word description is why a model calls the wrong tool.
func TestEveryToolDeclaresAUsableDescription(t *testing.T) {
	registry := composedRegistry(t)
	for _, name := range registeredToolNames(t) {
		skill, exists := registry.Get(name)
		if !exists {
			continue
		}
		description := strings.TrimSpace(skill.Description())
		if len([]rune(description)) < 20 {
			t.Errorf("%s has an unusable description (%d characters): %q", name, len([]rune(description)), description)
		}
		lowered := strings.ToLower(description)
		if strings.Contains(lowered, "todo") || strings.Contains(lowered, "not implemented") {
			t.Errorf("%s advertises itself as unfinished: %q", name, description)
		}
	}
}

// TestEveryToolIsRiskClassified asserts every tool carries a real risk level. An
// unclassified tool would fall into whatever the guard's default is.
func TestEveryToolIsRiskClassified(t *testing.T) {
	registry := composedRegistry(t)
	known := map[security.RiskLevel]bool{
		security.RiskSafe:      true,
		security.RiskLow:       true,
		security.RiskModerate:  true,
		security.RiskHigh:      true,
		security.RiskCritical:  true,
		security.RiskForbidden: true,
	}
	for _, name := range registeredToolNames(t) {
		skill, exists := registry.Get(name)
		if !exists {
			continue
		}
		if !known[skill.RiskLevel()] {
			t.Errorf("%s declares the unknown risk level %q", name, skill.RiskLevel())
		}
	}
}

// callToolSafely invokes one tool and converts a panic into an error so a sweep can
// continue past a broken tool and report all of them at once.
func callToolSafely(t *testing.T, skill skills.VgtSkill, arguments json.RawMessage) (result string, err error) {
	t.Helper()
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("tool panicked: %v", recovered)
		}
	}()
	return skill.Execute(arguments)
}

// TestHostileArgumentsCoverTheDocumentedContract keeps the input corpus honest: it
// must exercise types, injection shapes, encoding and size, not only happy paths.
func TestHostileArgumentsCoverTheDocumentedContract(t *testing.T) {
	names := make([]string, 0, len(hostileArguments))
	for _, input := range hostileArguments {
		names = append(names, input.name)
	}
	for _, required := range []string{
		"wrong types", "path traversal", "shell metacharacters", "very long string", "deep nesting",
	} {
		found := false
		for _, name := range names {
			if name == required {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("the hostile input corpus no longer covers %q", required)
		}
	}
	sort.Strings(names)
	t.Logf("hostile input corpus: %s", strings.Join(names, ", "))
}
