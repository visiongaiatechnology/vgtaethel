package attachments

// Fuzz the uploader-controlled display name. The blob path is always the SHA-256, so this is
// a metadata-boundary test: whatever the sender names the file, sanitizeFileName must return a
// bounded, separator-free, control-free name and never an empty string.

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func FuzzSanitizeFileName(f *testing.F) {
	f.Add("Anhang (1).pdf")
	f.Add("../../etc/passwd")
	f.Add(`..\..\windows\system32\cmd.exe`)
	f.Add("a\x00b")
	f.Add(strings.Repeat("ä", 500))
	f.Add("...")
	f.Add("")
	f.Add("  .hidden  ")
	f.Add("Evidenz_2026-11-23.txt")

	f.Fuzz(func(t *testing.T, input string) {
		name := sanitizeFileName(input)
		if name == "" {
			t.Fatal("sanitizeFileName returned an empty name")
		}
		if strings.ContainsAny(name, `/\`) {
			t.Fatalf("sanitized name contains a path separator: %q -> %q", input, name)
		}
		if strings.ContainsRune(name, '\x00') {
			t.Fatalf("sanitized name contains NUL: %q", name)
		}
		if trimmed := strings.Trim(name, " ._-"); trimmed != name {
			t.Fatalf("sanitized name keeps a leading/trailing separator character: %q", name)
		}
		if runes := utf8.RuneCountInString(name); runes > maxFileNameRunes {
			t.Fatalf("sanitized name has %d runes, limit is %d", runes, maxFileNameRunes)
		}
		for _, runeValue := range name {
			if unicode.IsControl(runeValue) {
				t.Fatalf("sanitized name contains control rune %U: %q", runeValue, name)
			}
		}
	})
}
