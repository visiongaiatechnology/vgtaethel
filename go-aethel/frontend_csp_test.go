// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/frontend_csp_test.go
// Purpose: the shell must be loadable under the shipped CSP (`script-src 'self'`).
//
// FIND-012: index.html carried an inline `window.CESIUM_BASE_URL = …` while server mode
// sends `script-src 'self'` with no `unsafe-inline`. The browser refused the inline
// assignment; whether Cesium still found its assets then depended on a fallback rather
// than on the value the shell intended to set. The bootstrap now lives in a local asset
// that the policy permits, loaded before the Cesium runtime. These tests fail if an
// inline script (or inline event handler) is reintroduced, if the local bootstrap is
// missing or ordered after Cesium, or if it disappears from the embedded binary.

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	scriptTagPattern = regexp.MustCompile(`(?is)<script\b([^>]*)>`)
	scriptSrcPattern = regexp.MustCompile(`(?i)\bsrc\s*=`)
	inlineHandler    = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
)

// TestShellHasNoInlineScriptOrInlineEventHandler is the CSP contract. Chrome blocks both
// under `script-src 'self'`; an inline script that only sets one global is still a
// violation, and a violation in the shell rejects the whole block.
func TestShellHasNoInlineScriptOrInlineEventHandler(t *testing.T) {
	indexPath := filepath.Join("frontend", "index.html")
	content, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read %s: %v", indexPath, err)
	}
	html := string(content)

	tags := scriptTagPattern.FindAllStringSubmatch(html, -1)
	if len(tags) == 0 {
		t.Fatal("index.html has no script tags; the extraction pattern is stale")
	}
	for _, tag := range tags {
		if !scriptSrcPattern.MatchString(tag[1]) {
			t.Errorf("index.html contains an inline <script%s>; it is blocked by script-src 'self'", tag[1])
		}
	}
	if match := inlineHandler.FindString(html); match != "" {
		t.Errorf("index.html contains an inline event handler %q; it is blocked by script-src 'self'", strings.TrimSpace(match))
	}
}

// TestCesiumBaseURLIsSetByLocalScriptLoadedBeforeCesium pins the ordering that matters:
// Cesium reads window.CESIUM_BASE_URL when its runtime script executes, so the local
// bootstrap has to be an earlier, blocking classic script.
func TestCesiumBaseURLIsSetByLocalScriptLoadedBeforeCesium(t *testing.T) {
	indexPath := filepath.Join("frontend", "index.html")
	content, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read %s: %v", indexPath, err)
	}
	html := string(content)

	if strings.Contains(html, "window.CESIUM_BASE_URL") {
		t.Error("index.html still assigns window.CESIUM_BASE_URL inline; move it into frontend/cesium_base.js")
	}
	baseOffset := strings.Index(html, `src="cesium_base.js`)
	cesiumOffset := strings.Index(html, `src="vendor/cesium/Cesium.js"`)
	if baseOffset < 0 {
		t.Fatal("index.html does not load frontend/cesium_base.js")
	}
	if cesiumOffset < 0 {
		t.Fatal("index.html does not load the locally bundled Cesium runtime")
	}
	if baseOffset > cesiumOffset {
		t.Error("cesium_base.js is loaded after Cesium.js; the base URL must be set before the runtime reads it")
	}

	bootstrapPath := filepath.Join("frontend", "cesium_base.js")
	bootstrap, err := os.ReadFile(bootstrapPath)
	if err != nil {
		t.Fatalf("read %s: %v", bootstrapPath, err)
	}
	if !strings.Contains(string(bootstrap), "window.CESIUM_BASE_URL = 'vendor/cesium/'") {
		t.Error("frontend/cesium_base.js does not set the expected Cesium base URL")
	}

	// Desktop (Wails asset server) and server mode both serve the embedded tree. A file
	// on disk that is not embedded is invisible to the shipped binary.
	if _, err := fs.Stat(frontendFS, "frontend/cesium_base.js"); err != nil {
		t.Fatalf("the binary does not embed frontend/cesium_base.js: %v", err)
	}
}
