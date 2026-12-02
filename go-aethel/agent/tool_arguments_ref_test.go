package agent

// Local $ref resolution: "#/$defs/<name>" and "#/definitions/<name>" resolve against the ROOT
// schema only, chains are hop-capped, and every unsupported or unresolved form is rejected
// with a clear error instead of being ignored.

import (
	"encoding/json"
	"strings"
	"testing"
)

func refSchema() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"mode": map[string]interface{}{"$ref": "#/$defs/mode"},
			"path": map[string]interface{}{"$ref": "#/definitions/path"},
			"tags": map[string]interface{}{
				"type":  "array",
				"items": map[string]interface{}{"$ref": "#/$defs/tag"},
			},
		},
		"required":             []string{"mode", "path"},
		"additionalProperties": false,
		"$defs": map[string]interface{}{
			"mode": map[string]interface{}{"type": "string", "enum": []string{"read", "write"}},
			"tag":  map[string]interface{}{"type": "string", "pattern": "^[a-z]+$"},
		},
		"definitions": map[string]interface{}{
			"path": map[string]interface{}{"type": "string", "pattern": "^/"},
		},
	}
}

func TestRefResolution(t *testing.T) {
	schema := refSchema()
	for _, payload := range []string{
		`{"mode":"read","path":"/tmp/x"}`,
		`{"mode":"write","path":"/","tags":["alpha","beta"]}`,
	} {
		if err := ValidateToolArguments(schema, json.RawMessage(payload)); err != nil {
			t.Fatalf("valid payload %s was rejected: %v", payload, err)
		}
	}
	for _, testCase := range []struct {
		payload string
		want    string
	}{
		{`{"mode":"execute","path":"/tmp"}`, "not one of the allowed values"},
		{`{"mode":"read","path":"tmp"}`, "does not match pattern"},
		{`{"mode":"read","path":"/tmp","tags":["ALPHA"]}`, "arguments.tags[0]"},
		{`{"mode":"read","path":"/tmp","tags":[7]}`, "expected a string"},
	} {
		err := ValidateToolArguments(schema, json.RawMessage(testCase.payload))
		if err == nil {
			t.Fatalf("payload %s should have failed", testCase.payload)
		}
		if !strings.Contains(err.Error(), testCase.want) {
			t.Fatalf("payload %s failed with %q, want %q", testCase.payload, err.Error(), testCase.want)
		}
	}

	// A $ref inside a oneOf branch resolves through the same root.
	branches := map[string]interface{}{
		"oneOf": []interface{}{
			map[string]interface{}{"$ref": "#/$defs/word"},
			map[string]interface{}{"$ref": "#/$defs/number"},
		},
		"$defs": map[string]interface{}{
			"word":   map[string]interface{}{"type": "string", "pattern": "^[a-z]+$"},
			"number": map[string]interface{}{"type": "integer", "minimum": 1},
		},
	}
	if err := ValidateToolArguments(branches, json.RawMessage(`"hello"`)); err != nil {
		t.Fatalf("a $ref inside oneOf did not resolve: %v", err)
	}
	if err := ValidateToolArguments(branches, json.RawMessage(`7`)); err != nil {
		t.Fatalf("the integer $ref inside oneOf did not resolve: %v", err)
	}
	if err := ValidateToolArguments(branches, json.RawMessage(`false`)); err == nil {
		t.Fatal("a value matching neither $ref branch was accepted")
	}

	// JSON-Pointer escapes in a definition name are honoured.
	escaped := map[string]interface{}{
		"$ref": "#/$defs/a~1b",
		"$defs": map[string]interface{}{
			"a/b": map[string]interface{}{"type": "string"},
		},
	}
	if err := ValidateToolArguments(escaped, json.RawMessage(`"x"`)); err != nil {
		t.Fatalf("an escaped definition name did not resolve: %v", err)
	}
}

func TestRefRejectsUnsupportedReferences(t *testing.T) {
	cases := []struct {
		name   string
		schema map[string]interface{}
		want   string
	}{
		{"external https", map[string]interface{}{"$ref": "https://example.com/schema.json"}, "external $ref"},
		{"external file", map[string]interface{}{"$ref": "file:///etc/passwd"}, "external $ref"},
		{"external relative", map[string]interface{}{"$ref": "other.json#/$defs/x"}, "external $ref"},
		{"unsupported pointer", map[string]interface{}{"$ref": "#/components/schemas/x"}, "unsupported $ref"},
		{"root pointer", map[string]interface{}{"$ref": "#"}, "unsupported $ref"},
		{"nested pointer", map[string]interface{}{"$ref": "#/$defs/a/properties/b"}, "unsupported $ref"},
		{"empty name", map[string]interface{}{"$ref": "#/$defs/"}, "unsupported $ref"},
		{"non-string ref", map[string]interface{}{"$ref": 7}, "must be a string"},
		{
			"oversized ref",
			map[string]interface{}{"$ref": "#" + strings.Repeat("/x", maxToolRefBytes)},
			"over the 512-byte limit",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateToolArguments(testCase.schema, json.RawMessage(`"x"`))
			if err == nil {
				t.Fatalf("reference form %q was accepted", testCase.name)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("reference form %q failed with %q, want %q", testCase.name, err.Error(), testCase.want)
			}
		})
	}
}

func TestRefUnresolved(t *testing.T) {
	cases := []struct {
		name   string
		schema map[string]interface{}
		want   string
	}{
		{
			"missing name",
			map[string]interface{}{
				"$ref":  "#/$defs/missing",
				"$defs": map[string]interface{}{"present": map[string]interface{}{"type": "string"}},
			},
			"does not resolve",
		},
		{
			"missing container",
			map[string]interface{}{"$ref": "#/definitions/missing"},
			"does not resolve",
		},
		{
			"non-schema target",
			map[string]interface{}{
				"$ref":  "#/$defs/scalar",
				"$defs": map[string]interface{}{"scalar": "not a schema"},
			},
			"does not resolve",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateToolArguments(testCase.schema, json.RawMessage(`"x"`))
			if err == nil {
				t.Fatalf("unresolved reference (%s) was accepted", testCase.name)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("unresolved reference (%s) failed with %q, want %q", testCase.name, err.Error(), testCase.want)
			}
		})
	}
}

func TestRefCycleIsBounded(t *testing.T) {
	schema := map[string]interface{}{
		"$ref": "#/$defs/a",
		"$defs": map[string]interface{}{
			"a": map[string]interface{}{"$ref": "#/$defs/b"},
			"b": map[string]interface{}{"$ref": "#/$defs/a"},
		},
	}
	err := ValidateToolArguments(schema, json.RawMessage(`"x"`))
	if err == nil {
		t.Fatal("a reference cycle was accepted")
	}
	if !strings.Contains(err.Error(), "possible reference cycle") {
		t.Fatalf("reference cycle error is not clear: %q", err.Error())
	}
}

func TestRefHopLimitCountsLegitimateChains(t *testing.T) {
	// A chain of four definitions is inside the hop limit and must validate normally.
	schema := map[string]interface{}{
		"$ref": "#/$defs/one",
		"$defs": map[string]interface{}{
			"one":   map[string]interface{}{"$ref": "#/$defs/two"},
			"two":   map[string]interface{}{"$ref": "#/$defs/three"},
			"three": map[string]interface{}{"$ref": "#/$defs/four"},
			"four":  map[string]interface{}{"type": "string", "minLength": 1},
		},
	}
	if err := ValidateToolArguments(schema, json.RawMessage(`"ok"`)); err != nil {
		t.Fatalf("a legal $ref chain was rejected: %v", err)
	}
	if err := ValidateToolArguments(schema, json.RawMessage(`""`)); err == nil {
		t.Fatal("the resolved target constraint was not enforced")
	}
}
