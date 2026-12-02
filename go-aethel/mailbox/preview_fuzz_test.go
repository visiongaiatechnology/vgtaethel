package mailbox

// Fuzz the MIME preview extractor with arbitrary message bytes. A mail body is fully
// sender-controlled; extractPreview must never panic and must return bounded, valid UTF-8
// without control noise, whatever the part structure looks like.

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzExtractPreview(f *testing.F) {
	f.Add("From: a@example.test\r\nSubject: x\r\nContent-Type: text/plain\r\n\r\nHallo Welt")
	f.Add("Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nTeil\r\n--b--")
	f.Add("not a mail at all")
	f.Add("")
	f.Add("Content-Type: text/plain; charset=utf-8\r\n\r\n" + strings.Repeat("ü", 5000))
	f.Add("Content-Type: text/html\r\n\r\n<p>kein text/plain</p>")
	f.Add("Content-Type: message/rfc822\r\n\r\nFrom: b@example.test\r\n\r\nnested")

	f.Fuzz(func(t *testing.T, raw string) {
		preview := extractPreview(bytes.NewReader([]byte(raw)))
		if !utf8.ValidString(preview) {
			t.Fatalf("preview is not valid UTF-8 for input %q", raw)
		}
		if runes := utf8.RuneCountInString(preview); runes > 1200 {
			t.Fatalf("preview has %d runes, limit is 1200", runes)
		}
		if strings.ContainsAny(preview, "\x00\r") {
			t.Fatalf("preview contains control noise: %q", preview)
		}
	})
}
