package dashboard

// Fuzz the bounded error projection: provider errors can contain newlines, control bytes and
// arbitrary length. The dashboard must always render a short, single-line, non-empty message.

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzBoundedError(f *testing.F) {
	f.Add("trips: HTTP 503\nconnection refused")
	f.Add("\x00\x01\x02")
	f.Add(strings.Repeat("x", 5000))
	f.Add("")
	f.Add("   ")
	f.Add("Zeile 1\r\nZeile 2\tTab")

	f.Fuzz(func(t *testing.T, input string) {
		message := boundedError(input)
		if message == "" {
			t.Fatal("boundedError returned an empty message")
		}
		if runes := utf8.RuneCountInString(message); runes > 241 {
			t.Fatalf("bounded error has %d runes", runes)
		}
		if strings.ContainsAny(message, "\n\r\t\x00") {
			t.Fatalf("bounded error contains control noise: %q", message)
		}
		if strings.TrimSpace(message) != message {
			t.Fatalf("bounded error has surrounding whitespace: %q", message)
		}
	})
}
