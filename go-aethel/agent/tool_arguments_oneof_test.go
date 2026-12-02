package agent

// `oneOf` must accept exactly one matching sub-schema and must name both failure modes: no
// match and ambiguous match. Trial validation must not leak errors from non-matching branches,
// and nested oneOf trees must stay inside the shared evaluation budget.

import (
	"encoding/json"
	"strings"
	"testing"
)

func oneOfSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"target": map[string]interface{}{
				"oneOf": []interface{}{
					map[string]interface{}{"type": "string", "pattern": "^file:"},
					map[string]interface{}{"type": "integer", "minimum": 1},
				},
			},
		},
		"required":             []string{"target"},
		"additionalProperties": false,
	}
}

func TestOneOfValidation(t *testing.T) {
	schema := oneOfSchema()
	for _, payload := range []string{`{"target":"file:notes.txt"}`, `{"target":3}`} {
		if err := ValidateToolArguments(schema, json.RawMessage(payload)); err != nil {
			t.Fatalf("valid payload %s was rejected: %v", payload, err)
		}
	}
	for _, payload := range []string{`{"target":"notes.txt"}`, `{"target":0}`, `{"target":true}`, `{"target":[]}`} {
		err := ValidateToolArguments(schema, json.RawMessage(payload))
		if err == nil {
			t.Fatalf("payload %s matched no oneOf branch but was accepted", payload)
		}
		if !strings.Contains(err.Error(), "arguments.target") || !strings.Contains(err.Error(), "does not match exactly one") {
			t.Fatalf("payload %s failed with %q, want a oneOf mismatch naming the field", payload, err.Error())
		}
	}

	// A top-level oneOf without a declared type behaves the same way.
	top := map[string]interface{}{
		"oneOf": []interface{}{
			map[string]interface{}{"type": "string"},
			map[string]interface{}{"type": "boolean"},
		},
	}
	if err := ValidateToolArguments(top, json.RawMessage(`"ok"`)); err != nil {
		t.Fatalf("top-level oneOf rejected a matching string: %v", err)
	}
	if err := ValidateToolArguments(top, json.RawMessage(`7`)); err == nil {
		t.Fatal("top-level oneOf accepted a value no branch matches")
	}
}

func TestOneOfAmbiguous(t *testing.T) {
	schema := map[string]interface{}{
		"oneOf": []interface{}{
			map[string]interface{}{"type": "string"},
			map[string]interface{}{"type": "string", "minLength": 1},
		},
	}
	err := ValidateToolArguments(schema, json.RawMessage(`"x"`))
	if err == nil {
		t.Fatal("a value matching two oneOf branches was accepted")
	}
	message := err.Error()
	if !strings.Contains(message, "more than one") || !strings.Contains(message, "sub-schemas 1 and 2") {
		t.Fatalf("ambiguity error does not name the conflicting branches: %q", message)
	}
}

func TestOneOfTrialDoesNotLeakErrors(t *testing.T) {
	// The first branch fails on a required field and a pattern; the second matches. Trial
	// errors from the first branch must not surface as the result of a successful match.
	schema := map[string]interface{}{
		"oneOf": []interface{}{
			map[string]interface{}{
				"type":     "object",
				"required": []string{"needed"},
				"properties": map[string]interface{}{
					"needed": map[string]interface{}{"type": "string", "pattern": "^n"},
				},
			},
			map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"other": map[string]interface{}{"type": "integer"},
				},
			},
		},
	}
	if err := ValidateToolArguments(schema, json.RawMessage(`{"other":1}`)); err != nil {
		t.Fatalf("a matching oneOf branch reported an unrelated trial error: %v", err)
	}
}

func TestOneOfSchemaErrors(t *testing.T) {
	overflow := make([]interface{}, maxToolOneOfSchemas+1)
	for index := range overflow {
		overflow[index] = map[string]interface{}{"type": "string"}
	}
	cases := []struct {
		name   string
		schema map[string]interface{}
		want   string
	}{
		{"branch limit", map[string]interface{}{"oneOf": overflow}, "over the limit of 16"},
		{"not an array", map[string]interface{}{"oneOf": "nope"}, "must be an array"},
		{"empty", map[string]interface{}{"oneOf": []interface{}{}}, "has no sub-schemas"},
		{"non-object entry", map[string]interface{}{"oneOf": []interface{}{"nope"}}, "sub-schema 1 is not a schema object"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateToolArguments(testCase.schema, json.RawMessage(`"x"`))
			if err == nil {
				t.Fatalf("malformed oneOf (%s) was accepted", testCase.name)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("malformed oneOf (%s) failed with %q, want %q", testCase.name, err.Error(), testCase.want)
			}
		})
	}
}

// TestOneOfTrialBudgetIsBounded builds a shared-structure oneOf tree whose naive expansion is
// far beyond the budget. The validator must stop with a schema error instead of exploring it.
func TestOneOfTrialBudgetIsBounded(t *testing.T) {
	var build func(depth int) map[string]interface{}
	build = func(depth int) map[string]interface{} {
		if depth == 0 {
			return map[string]interface{}{"type": "integer"}
		}
		inner := build(depth - 1)
		branches := make([]interface{}, maxToolOneOfSchemas)
		for index := range branches {
			branches[index] = inner
		}
		return map[string]interface{}{"oneOf": branches}
	}
	// 16^5 naive branches; the shared inner maps keep the fixture small.
	err := ValidateToolArguments(build(5), json.RawMessage(`"x"`))
	if err == nil {
		t.Fatal("an exponentially nested oneOf tree was validated without hitting the budget")
	}
	if !strings.Contains(err.Error(), "evaluation budget") && !strings.Contains(err.Error(), "too complex") {
		t.Fatalf("budget exhaustion was not reported clearly: %q", err.Error())
	}
}
