package agent

// Fuzz the tool-argument validator: it parses untrusted model output, so it must never panic,
// never allocate unboundedly on hostile nesting and never echo an unbounded value into the
// repair message the model reads.

import (
	"encoding/json"
	"strings"
	"testing"
)

func FuzzValidateToolArguments(f *testing.F) {
	f.Add(`{"path":"a","max_bytes":10,"mode":"read","tags":["x"]}`)
	f.Add(`{}`)
	f.Add(`[]`)
	f.Add(`""`)
	f.Add(``)
	f.Add(strings.Repeat("[", 64) + strings.Repeat("]", 64))
	f.Add(`{"path":"äöü","mode":"stat"}`)
	f.Add(`{"path":"a","path":"b"}`)
	f.Add(`{"path":"a","tags":["a","b","c"]}`)
	f.Add(`{"path":"a","extra":{"deep":{"deeper":[1,2,{"x":true}]}}}`)
	f.Add(`{"path":"a","mode":"` + strings.Repeat("x", 2000) + `"}`)
	f.Fuzz(func(t *testing.T, payload string) {
		schema := stringSchema()
		err := ValidateToolArguments(schema, json.RawMessage(payload))
		if err == nil {
			return
		}
		// The error text goes to the model and into ClampRunDetail; it must stay bounded even
		// when the payload carries huge strings or deeply nested values.
		if len(err.Error()) > 2048 {
			t.Fatalf("validator error is unbounded (%d bytes) for payload of %d bytes", len(err.Error()), len(payload))
		}
	})
}
