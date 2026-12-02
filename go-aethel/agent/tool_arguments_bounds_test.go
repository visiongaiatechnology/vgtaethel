package agent

// The repair message is fed back to the model and into run details, so its size must be
// bounded even when the model supplied the text inside it (enum values, object keys, patterns).

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateToolArgumentsErrorTextBounded(t *testing.T) {
	schema := stringSchema()
	hostile := []string{
		// This is the seed from FuzzValidateToolArguments; it used to produce a >2048-byte error.
		`{"path":"a","mode":"` + strings.Repeat("x", 8000) + `"}`,
		`{"` + strings.Repeat("k", 8000) + `":1,"path":"a"}`,
		`{"path":"` + strings.Repeat("p", 8000) + `","mode":"write"}`,
	}
	for _, payload := range hostile {
		err := ValidateToolArguments(schema, json.RawMessage(payload))
		if err == nil {
			t.Fatalf("hostile payload was accepted: %.32q", payload)
		}
		message := err.Error()
		if len(message) > maxToolArgumentErrorBytes {
			t.Fatalf("validator error is unbounded (%d bytes): %.64q", len(message), message)
		}
		if !strings.HasPrefix(message, "arguments") {
			t.Fatalf("clamped error lost its field path: %.64q", message)
		}
	}

	// Short errors keep their exact style: field path, concise reason.
	err := ValidateToolArguments(schema, json.RawMessage(`{"path":7}`))
	if err == nil || err.Error() != "arguments.path: expected a string" {
		t.Fatalf("short error changed style: %v", err)
	}
}

// TestValidateToolArgumentsFuzzSeedBounded repeats the fuzz seed that exposed the unbounded
// enum echo, so the regression is covered by a named test and not only by the fuzzer.
func TestValidateToolArgumentsFuzzSeedBounded(t *testing.T) {
	payload := `{"path":"a","mode":"` + strings.Repeat("x", 2000) + `"}`
	err := ValidateToolArguments(stringSchema(), json.RawMessage(payload))
	if err == nil {
		t.Fatal("an oversized invalid mode value was accepted")
	}
	if len(err.Error()) > maxToolArgumentErrorBytes {
		t.Fatalf("fuzz seed regression: error is %d bytes", len(err.Error()))
	}
	if !strings.Contains(err.Error(), "not one of the allowed values") {
		t.Fatalf("fuzz seed regression: error lost its reason: %q", err.Error())
	}
}
