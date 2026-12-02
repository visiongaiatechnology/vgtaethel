// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/frontend_sanitizer_test.go
// Purpose: FIND-013 — the dead blocklist chat sanitizer must stay gone and the
// productive allowlist path must be the one the chat renders through.
//
// frontend/modules/chat_addmessage.js was never imported. It carried a tag blocklist
// (`blockedTags`) that removed known-bad elements and attributes; a blocklist is the
// weaker design because any tag or attribute nobody remembered survives. The productive
// path is chat_markdown.js, which keeps only an explicit allowlist and replaces every
// other element with its text. A dead weaker sanitizer is not harmless: the next person
// who wires it up gets the weaker behaviour with no test failing.

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoBlocklistSanitizerRemains fails if the deleted blocklist builder or another
// blocklist-shaped sanitizer is reintroduced anywhere in the shipped frontend.
func TestNoBlocklistSanitizerRemains(t *testing.T) {
	deadPath := filepath.Join("frontend", "modules", "chat_addmessage.js")
	if _, err := os.Stat(deadPath); err == nil {
		t.Errorf("%s still exists; the unused blocklist sanitizer must stay deleted", deadPath)
	}

	root := filepath.Join("frontend", "modules")
	scanned := 0
	blocklistMarkers := []string{"blockedtags", "blocked_tags", "blockedattributes", "blocked_attributes", "blockedattrs"}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".js") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		scanned++
		lowered := strings.ToLower(string(content))
		for _, marker := range blocklistMarkers {
			if strings.Contains(lowered, marker) {
				t.Errorf("%s contains blocklist sanitizer marker %q; use an allowlist (chat_markdown.js) instead", path, marker)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend modules: %v", err)
	}
	if scanned == 0 {
		t.Fatal("no frontend modules were scanned; the guard is broken")
	}
}

// TestChatRendersThroughTheAllowlistSanitizer pins the productive path that replaced the
// dead file: chat_message.js renders through formatMarkdown, and formatMarkdown runs the
// allowlist sanitizer in chat_markdown.js.
func TestChatRendersThroughTheAllowlistSanitizer(t *testing.T) {
	read := func(relative string) string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join("frontend", "modules", relative))
		if err != nil {
			t.Fatalf("read %s: %v", relative, err)
		}
		return string(content)
	}

	markdown := read("chat_markdown.js")
	for _, required := range []string{
		"const allowedTags = new Set([",
		"const allowedAttributes = new Set([",
		"!allowedTags.has(tag)",
		"node.replaceWith(doc.createTextNode(",
		"window.marked.parse(text",
	} {
		if !strings.Contains(markdown, required) {
			t.Errorf("chat_markdown.js is missing the allowlist sanitizer contract %q", required)
		}
	}
	if !strings.Contains(markdown, "export function sanitizeHtml(html)") {
		t.Error("chat_markdown.js no longer exports the sanitizer used by the chat path")
	}

	message := read("chat_message.js")
	if !strings.Contains(message, "import { escapeHtml, formatMarkdown } from './chat_markdown.js'") {
		t.Error("chat_message.js must render through chat_markdown.js, not through a local sanitizer")
	}
	if !strings.Contains(message, "formatMarkdown(content)") {
		t.Error("chat_message.js does not call formatMarkdown, so the allowlist path is not the productive one")
	}

	chat := read("chat.js")
	if !strings.Contains(chat, "export { formatMarkdown } from './chat_markdown.js'") {
		t.Error("chat.js must re-export the allowlist-backed formatMarkdown")
	}
}
