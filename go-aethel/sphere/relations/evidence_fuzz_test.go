package relations

// Fuzz the evidence-id normalizer: the ids come from the agent and HTTP bodies. Whatever the
// input, normalization must either fail cleanly or return a bounded, deduplicated list without
// empty ids — it must never panic or pass an over-cap list through.

import (
	"strings"
	"testing"
)

func FuzzNormalizeEvidenceIDs(f *testing.F) {
	f.Add("DOC-A,CLIP-B,DOC-A")
	f.Add("")
	f.Add(" , , ")
	f.Add("x")
	f.Add(strings.Repeat("A", maxIDLength+1))
	f.Add(strings.Join([]string{"a", "b", "c"}, ","))

	f.Fuzz(func(t *testing.T, raw string) {
		values := strings.Split(raw, ",")
		result, err := normalizeEvidenceIDs(values)
		if err != nil {
			if len(raw) == 0 {
				t.Fatalf("normalizer failed on empty input: %v", err)
			}
			return
		}
		seen := make(map[string]bool, len(result))
		for _, value := range result {
			if value == "" {
				t.Fatal("normalizer returned an empty evidence id")
			}
			if seen[value] {
				t.Fatalf("normalizer returned a duplicate evidence id: %q", value)
			}
			seen[value] = true
			if len(value) > maxIDLength {
				t.Fatalf("normalizer returned an over-long evidence id (%d bytes)", len(value))
			}
		}
		if len(result) > MaxEvidenceIDs {
			t.Fatalf("normalizer returned %d evidence ids, cap is %d", len(result), MaxEvidenceIDs)
		}
	})
}
