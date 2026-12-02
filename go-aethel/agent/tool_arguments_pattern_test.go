package agent

// The `pattern` keyword must be enforced for strings, with bounded compile work and bounded
// cache growth. A pattern that does not compile is a schema defect that must be named.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func patternSchema(pattern interface{}) map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name": map[string]interface{}{"type": "string", "pattern": pattern},
		},
		"required":             []string{"name"},
		"additionalProperties": false,
	}
}

func TestPatternValidation(t *testing.T) {
	schema := patternSchema(`^[a-z][a-z0-9_]{2,15}$`)
	for _, payload := range []string{`{"name":"abc"}`, `{"name":"a_1"}`, `{"name":"agent_007"}`} {
		if err := ValidateToolArguments(schema, json.RawMessage(payload)); err != nil {
			t.Fatalf("valid payload %s was rejected: %v", payload, err)
		}
	}
	for _, payload := range []string{`{"name":"Agent"}`, `{"name":"ab"}`, `{"name":"a-b"}`, `{"name":"agent!007"}`} {
		err := ValidateToolArguments(schema, json.RawMessage(payload))
		if err == nil {
			t.Fatalf("payload %s violated the pattern but was accepted", payload)
		}
		if !strings.Contains(err.Error(), "does not match pattern") {
			t.Fatalf("payload %s failed with %q, want a pattern mismatch", payload, err.Error())
		}
		if !strings.Contains(err.Error(), "arguments.name") {
			t.Fatalf("pattern error lost the field path: %q", err.Error())
		}
	}
}

func TestPatternWithoutDeclaredType(t *testing.T) {
	schema := map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"id": map[string]interface{}{"pattern": `^\d+$`},
		},
	}
	if err := ValidateToolArguments(schema, json.RawMessage(`{"id":"42"}`)); err != nil {
		t.Fatalf("a matching untyped string was rejected: %v", err)
	}
	if err := ValidateToolArguments(schema, json.RawMessage(`{"id":"4x2"}`)); err == nil {
		t.Fatal("an untyped string violating the pattern was accepted")
	}
	// JSON-Schema semantics: pattern never applies to non-strings.
	if err := ValidateToolArguments(schema, json.RawMessage(`{"id":42}`)); err != nil {
		t.Fatalf("pattern was applied to a number: %v", err)
	}
}

func TestPatternSchemaErrors(t *testing.T) {
	err := ValidateToolArguments(patternSchema(`([a-z`), json.RawMessage(`{"name":"abc"}`))
	if err == nil {
		t.Fatal("a pattern that does not compile was ignored")
	}
	if !strings.Contains(err.Error(), "arguments.name") || !strings.Contains(err.Error(), "does not compile") {
		t.Fatalf("compile error does not name the field and the defect: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "([a-z") {
		t.Fatalf("compile error does not name the pattern: %q", err.Error())
	}

	tooLong := strings.Repeat("a", maxToolPatternBytes+1)
	err = ValidateToolArguments(patternSchema(tooLong), json.RawMessage(`{"name":"abc"}`))
	if err == nil || !strings.Contains(err.Error(), "over the 512-byte limit") {
		t.Fatalf("an oversized pattern was accepted: %v", err)
	}

	err = ValidateToolArguments(patternSchema(7), json.RawMessage(`{"name":"abc"}`))
	if err == nil || !strings.Contains(err.Error(), "must be a string") {
		t.Fatalf("a non-string pattern keyword was accepted: %v", err)
	}

	// The 512-byte boundary itself must still compile.
	exact := strings.Repeat("a", maxToolPatternBytes)
	exactPayload := `{"name":"` + exact + `"}`
	if err := ValidateToolArguments(patternSchema(exact), json.RawMessage(exactPayload)); err != nil {
		t.Fatalf("a %d-byte pattern was rejected, although it is inside the limit: %v", maxToolPatternBytes, err)
	}
}

func TestPatternCacheIsBounded(t *testing.T) {
	for index := 0; index < maxToolPatternCacheSize+48; index++ {
		pattern := fmt.Sprintf("^tool_argument_cache_case_%d$", index)
		if _, err := compileToolPattern(pattern); err != nil {
			t.Fatalf("cache test pattern %q did not compile: %v", pattern, err)
		}
	}
	if size := compiledToolPatterns.size(); size > maxToolPatternCacheSize {
		t.Fatalf("pattern cache grew to %d entries, over the %d limit", size, maxToolPatternCacheSize)
	}
	first, err := compileToolPattern(`^tool_argument_cache_pointer$`)
	if err != nil {
		t.Fatalf("cache pointer pattern did not compile: %v", err)
	}
	second, err := compileToolPattern(`^tool_argument_cache_pointer$`)
	if err != nil {
		t.Fatalf("cached pattern did not compile on the second lookup: %v", err)
	}
	if first != second {
		t.Fatal("the pattern cache returned a new compiled expression instead of the cached one")
	}
}
