//go:build cgo && (windows || sherpa)

package voice

import (
	"strings"
	"testing"
)

func TestSherpaSplitSpeechChunksBoundsSentenceLength(t *testing.T) {
	if chunks := splitSpeechChunks("   \n\t  ", 280); len(chunks) != 0 {
		t.Fatalf("expected zero chunks for blank text, got %v", chunks)
	}

	long := strings.Repeat("Souveräne Sicherheitsarchitektur schützt lokale Datenströme zuverlässig. ", 25)
	chunks := splitSpeechChunks(long, 280)
	if len(chunks) < 5 {
		t.Fatalf("expected multiple bounded chunks for long response, got %d", len(chunks))
	}
	for i, c := range chunks {
		if n := len([]rune(c)); n == 0 || n > 280 {
			t.Fatalf("chunk %d length %d out of bounds (1..280): %q", i, n, c)
		}
	}
}
