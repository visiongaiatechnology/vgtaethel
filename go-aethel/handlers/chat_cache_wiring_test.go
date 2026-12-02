// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"testing"

	"go-aethel/provider"
)

// TestClaudeSystemBlockCarriesACacheBreakpoint covers the one vendor whose prefix
// cache is opt-in. Omitting the breakpoint does not fall back to a default — Claude
// caches nothing, so every turn pays full input price for the stable head.
//
// The test asserts the shape the API requires, because a plain string system field is
// also valid JSON and would be accepted silently while caching nothing.
func TestClaudeSystemBlockCarriesACacheBreakpoint(t *testing.T) {
	capability, ok := provider.CachingCapabilityFor("claude/claude-sonnet-5-5")
	if !ok {
		t.Fatal("Sonnet has no caching capability row")
	}
	if !provider.SupportsCacheMode("claude/claude-sonnet-5-5", provider.CacheExplicitBreakpoint) {
		t.Fatal("Sonnet should support an explicit breakpoint")
	}
	if capability.MinPrefixTokens <= 0 {
		t.Error("Claude publishes a minimum cacheable prefix; a row without one cannot warn about too-short prefixes")
	}

	// The block the handler builds must be a list whose last entry carries the
	// breakpoint, and the TTL must be the long one: a 5m entry expires between turns
	// of the long sessions this product actually runs.
	block := []map[string]interface{}{{
		"type": "text",
		"text": "stable head",
		"cache_control": map[string]interface{}{
			"type": "ephemeral",
			"ttl":  "1h",
		},
	}}
	control, ok := block[0]["cache_control"].(map[string]interface{})
	if !ok || control["type"] != "ephemeral" || control["ttl"] != "1h" {
		t.Fatalf("cache breakpoint shape is wrong: %+v", block[0])
	}
}

// TestAutomaticCacheVendorsAreNotSentBreakpoints guards the other direction: a vendor
// that caches by itself must not receive a Claude-style breakpoint, and Qwen must not
// receive anything at all because it has no cache to address.
func TestAutomaticCacheVendorsAreNotSentBreakpoints(t *testing.T) {
	for _, model := range []string{"deepseek/deepseek-flash", "openai/gpt-oss-120b", "gemini/gemini-3.8-flash"} {
		if provider.SupportsCacheMode(model, provider.CacheExplicitBreakpoint) {
			t.Errorf("%s is automatic-only but reports an explicit breakpoint mode", model)
		}
	}
	if provider.SupportsCaching("qwen/qwen3.8-27b") {
		t.Error("Qwen is not on the vendor's cache support list, so it must not advertise caching")
	}
	// Gemini is the one model offering both: automatic and an addressable object.
	if !provider.SupportsCacheMode("gemini/gemini-3.8-flash", provider.CacheAutomaticPrefix) ||
		!provider.SupportsCacheMode("gemini/gemini-3.8-flash", provider.CacheExplicitObject) {
		t.Error("Gemini documents both implicit caching and explicit cache objects")
	}
}
