package main

// STATUS: DIAMANT VGT SUPREME
//
// The shipped local-API/SSR CSP is a security boundary, not a suggestion: the browser
// enforces `script-src`. These tests pin the exact script-src allowlist so that the
// minimal WebAssembly exception Cesium needs cannot grow into a general eval/inline
// relaxation unnoticed.

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// cspDirectives parses a Content-Security-Policy header value into directive -> sources.
func cspDirectives(policy string) map[string][]string {
	directives := make(map[string][]string)
	for _, part := range strings.Split(policy, ";") {
		fields := strings.Fields(part)
		if len(fields) == 0 {
			continue
		}
		directives[fields[0]] = append(directives[fields[0]], fields[1:]...)
	}
	return directives
}

func containsSource(sources []string, want string) bool {
	for _, source := range sources {
		if source == want {
			return true
		}
	}
	return false
}

// TestLocalAPIHeadersAllowWasmEvalButNotJSEval is the FIND-012 follow-up: Cesium 1.122
// initialises a WebAssembly task processor at 3D-viewer creation. Under `script-src 'self'`
// Chrome blocks it (securitypolicyviolation blockedURI=wasm-eval) and Cesium raises
// uncaught CompileErrors. The narrow fix is 'wasm-unsafe-eval' — it enables WebAssembly
// compilation only and does NOT re-enable JavaScript eval()/new Function().
func TestLocalAPIHeadersAllowWasmEvalButNotJSEval(t *testing.T) {
	recorder := httptest.NewRecorder()
	setLocalAPIHeaders(recorder)
	policy := recorder.Header().Get("Content-Security-Policy")
	if policy == "" {
		t.Fatal("Content-Security-Policy header is empty")
	}
	directives := cspDirectives(policy)

	scriptSources := directives["script-src"]
	if !containsSource(scriptSources, "'self'") {
		t.Fatalf("script-src must keep 'self': %v", scriptSources)
	}
	if !containsSource(scriptSources, "'wasm-unsafe-eval'") {
		t.Fatalf("script-src must allow WebAssembly via 'wasm-unsafe-eval': %v", scriptSources)
	}
	if len(scriptSources) != 2 {
		t.Fatalf("script-src must be exactly ['self' 'wasm-unsafe-eval'], got %v", scriptSources)
	}

	// The WebAssembly exception must not become a JavaScript-eval or inline exception.
	for _, forbidden := range []string{"'unsafe-eval'", "'unsafe-inline'", "'unsafe-hashes'", "'wasm-eval'", "*", "data:", "blob:", "http:", "https:"} {
		if containsSource(scriptSources, forbidden) {
			t.Fatalf("script-src must not contain %q: %v", forbidden, scriptSources)
		}
	}
	// No other directive may carry a script execution exception; img-src keeps data: for
	// local imagery by design. style-src-attr is the one documented exception: inline
	// style attributes cannot execute script, and the shipped UI relies on them.
	for name, sources := range directives {
		for _, forbidden := range []string{"'unsafe-eval'", "'wasm-unsafe-eval'"} {
			if containsSource(sources, forbidden) && name != "script-src" {
				t.Fatalf("%s must not contain %q: %v", name, forbidden, sources)
			}
		}
		if containsSource(sources, "'unsafe-inline'") && name != "style-src-attr" {
			t.Fatalf("%s must not contain 'unsafe-inline': %v", name, sources)
		}
	}
	if !containsSource(directives["style-src-attr"], "'unsafe-inline'") {
		t.Fatalf("style-src-attr must allow inline style attributes: %v", directives["style-src-attr"])
	}
	if !containsSource(directives["style-src-elem"], "'self'") {
		t.Fatalf("style-src-elem must stay 'self': %v", directives["style-src-elem"])
	}

	expected := map[string]string{
		"default-src":     "'self'",
		"style-src":       "'self'",
		"connect-src":     "'self'",
		"object-src":      "'none'",
		"base-uri":        "'none'",
		"frame-ancestors": "'none'",
		"form-action":     "'self'",
		"manifest-src":    "'self'",
		"worker-src":      "'self'",
	}
	for name, source := range expected {
		if !containsSource(directives[name], source) {
			t.Fatalf("%s must keep %q: %v", name, source, directives[name])
		}
	}
	if !containsSource(directives["img-src"], "'self'") || !containsSource(directives["img-src"], "data:") {
		t.Fatalf("img-src must keep 'self' data: for local imagery: %v", directives["img-src"])
	}
}

// TestLocalAPIHeadersKeepDefenseInDepthHeaders pins the sibling headers that must not be
// lost while the CSP is adjusted.
func TestLocalAPIHeadersKeepDefenseInDepthHeaders(t *testing.T) {
	recorder := httptest.NewRecorder()
	setLocalAPIHeaders(recorder)
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := recorder.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q, want DENY", got)
	}
	if got := recorder.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Fatalf("Referrer-Policy = %q", got)
	}
	if got := recorder.Header().Get("Strict-Transport-Security"); got == "" {
		t.Fatal("Strict-Transport-Security header missing")
	}
}
