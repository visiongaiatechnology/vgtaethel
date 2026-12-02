package provider

import (
	"testing"
)

// TestOpenAICacheRulesBeyondPrice covers the documented controls that are not prices:
// the visible-token basis of the minimum, the single supported TTL value, the write
// limit, prewarm, the accounting key and the configuration update.
func TestOpenAICacheRulesBeyondPrice(t *testing.T) {
	for _, model := range []string{"openai-native/gpt-6-astra", "openai-native/gpt-6.1-sol", "openai-native/gpt-6-luna"} {
		capability, ok := CachingCapabilityFor(model)
		if !ok {
			t.Fatalf("%s has no caching row", model)
		}
		if capability.MinPrefixTokens != 1024 {
			t.Errorf("%s minimum is %d tokens, the vendor documents 1024", model, capability.MinPrefixTokens)
		}
		if capability.MinPrefixBasis != "visible input tokens" {
			t.Errorf("%s counts its minimum over %q, but the vendor counts visible input tokens",
				model, capability.MinPrefixBasis)
		}
		if capability.TTLRequestValue != "30m" {
			t.Errorf("%s sends TTL %q, the vendor currently accepts only \"30m\"", model, capability.TTLRequestValue)
		}
		if capability.MaxCacheWritesPerRequest != 4 {
			t.Errorf("%s allows %d cache writes per request, the vendor documents 4",
				model, capability.MaxCacheWritesPerRequest)
		}
		if !capability.SupportsPrewarm {
			t.Errorf("%s does not record prewarm, so a warm-up request cannot be expressed", model)
		}
		if capability.CacheKeyField != "prompt_cache_key" {
			t.Errorf("%s accounting key field is %q, want prompt_cache_key", model, capability.CacheKeyField)
		}
		if !capability.SupportsConfigurationUpdate {
			t.Errorf("%s does not record configuration_update, which changes effort without dropping the cache", model)
		}
		if !capability.supports(CacheAutomaticPrefix) || !capability.supports(CacheExplicitBreakpoint) {
			t.Errorf("%s modes are %v, want both the implicit and the explicit mode", model, capability.Modes)
		}
	}
}

// TestGroqCachingIsVolatileAndModelGated covers the provider whose caching cannot be
// disabled, cannot be pinned, and exists for three models only. The gating is the
// part that matters: assuming every Groq model caches is what breaks Qwen.
func TestGroqCachingIsVolatileAndModelGated(t *testing.T) {
	for _, model := range []string{"openai/gpt-oss-120b", "openai/gpt-oss-20b"} {
		capability, ok := CachingCapabilityFor(model)
		if !ok {
			t.Fatalf("%s has no caching row", model)
		}
		if !containsString(groqCacheEligibleModels, model) {
			t.Errorf("%s caches but is not on the vendor's allow-list %v", model, groqCacheEligibleModels)
		}
		if len(capability.Modes) != 1 || capability.Modes[0] != CacheAutomaticPrefix {
			t.Errorf("%s modes are %v, want automatic_prefix alone", model, capability.Modes)
		}
		if capability.ManualControl {
			t.Errorf("%s is marked manually controllable, but the cache cannot even be disabled", model)
		}
		if capability.TTL != "2h idle" {
			t.Errorf("%s TTL is %q, the vendor expires entries after 2h idle", model, capability.TTL)
		}
		if !capability.VolatileOnly {
			t.Errorf("%s is not marked volatile, but there is no persistent storage API", model)
		}
		if !capability.CachedTokensExemptFromRateLimit {
			t.Errorf("%s does not record that cached tokens skip the normal rate limits", model)
		}
		if !capability.RequiresIdenticalPrefix {
			t.Errorf("%s does not record that only an identical prefix hits", model)
		}
		// The vendor publishes "50% saving" rather than a rate, so the derived read
		// price has to stay half the input price.
		if !cacheClose(capability.Prices.ReadPerMTok*2, capability.Prices.InputPerMTok) {
			t.Errorf("%s read rate %.4f is not half its input rate %.4f",
				model, capability.Prices.ReadPerMTok, capability.Prices.InputPerMTok)
		}
	}
	// The 20b read rate is derived, so the derivation itself is pinned.
	twenty, _ := CachingCapabilityFor("openai/gpt-oss-20b")
	if !cacheClose(twenty.Prices.ReadPerMTok, 0.0375) {
		t.Errorf("the 20b read rate is %.4f, want the derived 0.0375", twenty.Prices.ReadPerMTok)
	}
}

// TestEveryRegistryModelHasACachingRow is the anti-drift test. The registry decides
// what an operator may run; the matrix decides what that model does with a prefix. A
// model without a row gets no caching behaviour at all, which is a silent gap rather
// than a decision.
func TestEveryRegistryModelHasACachingRow(t *testing.T) {
	specs := defaultModelSpecs()
	if len(specs) == 0 {
		t.Fatal("the registry is empty")
	}
	for _, spec := range specs {
		capability, ok := CachingCapabilityFor(spec.ID)
		if !ok {
			t.Errorf("model %q has no caching row, so its caching is undefined", spec.ID)
			continue
		}
		if SupportsCaching(spec.ID) != (len(capability.Modes) > 0) {
			t.Errorf("model %q disagrees with itself about whether it caches", spec.ID)
		}
	}
}

// TestUnknownCacheModelsAreReportedNotGuessed keeps the matrix from inventing
// behaviour for a model it has never seen, and from pricing one it cannot price.
//
// It is separate from the reasoning matrix's own unknown-model test: the two tables
// answer different questions and can fail independently.
func TestUnknownCacheModelsAreReportedNotGuessed(t *testing.T) {
	// gpt-oss-safeguard-20b is on Groq's allow-list but has no published prices, so
	// it has no row: a row without prices would bill its requests at zero.
	for _, model := range []string{"some/vendor-model", "", "   ", "openai/gpt-oss-safeguard-20b"} {
		if _, ok := CachingCapabilityFor(model); ok {
			t.Errorf("%q produced a capability row", model)
		}
		if SupportsCaching(model) {
			t.Errorf("%q reported caching support", model)
		}
		if _, ok := CacheRatesFor(model, CacheUsage{InputTokens: 1000}, cacheMatrixDate); ok {
			t.Errorf("%q produced a rate card", model)
		}
		if cost, ok := CacheCostAt(model, CacheUsage{InputTokens: 1000}, cacheMatrixDate); ok || cost != 0 {
			t.Errorf("%q was priced at %.6f (ok=%t) instead of being reported", model, cost, ok)
		}
	}
	if modes := CacheModesFor("some/vendor-model"); modes != nil {
		t.Errorf("an unknown model returned modes %v", modes)
	}
}

// TestBareAndRegistryModelIDsResolveToTheSameRow covers the two spellings a caller
// can hold: the registry ID and the vendor's own model name from a log line or an API
// response. A lookup that only knows the first silently reports no caching for the
// second.
func TestBareAndRegistryModelIDsResolveToTheSameRow(t *testing.T) {
	// The registry IDs are spelled out rather than derived, so this test cannot
	// agree with a wrong mapping by re-deriving it.
	pairs := map[string]string{
		"claude-opus-5-5":           "claude/claude-opus-5-5",
		"claude-haiku-4-5-20251001": "claude/claude-haiku-4-5-20251001",
		"gpt-6.1-sol":               "openai-native/gpt-6.1-sol",
		"gpt-6-luna":                "openai-native/gpt-6-luna",
		"gpt-oss-120b":              "openai/gpt-oss-120b",
		"gpt-oss-20b":               "openai/gpt-oss-20b",
		"deepseek-flash":            "deepseek/deepseek-flash",
		"gemini-3.8-flash":          "gemini/gemini-3.8-flash",
		"qwen3.8-27b":               "qwen/qwen3.8-27b",
	}
	for bare, registryID := range pairs {
		bareCapability, ok := CachingCapabilityFor(bare)
		if !ok {
			t.Errorf("the bare name %q did not resolve", bare)
			continue
		}
		fullCapability, ok := CachingCapabilityFor(registryID)
		if !ok {
			t.Errorf("the registry ID %q did not resolve", registryID)
			continue
		}
		if len(bareCapability.Modes) != len(fullCapability.Modes) {
			t.Errorf("%q and %q resolved to different rows", bare, registryID)
		}
		if !cacheClose(bareCapability.Prices.InputPerMTok, fullCapability.Prices.InputPerMTok) {
			t.Errorf("%q is priced at %.4f, its registry ID at %.4f",
				bare, bareCapability.Prices.InputPerMTok, fullCapability.Prices.InputPerMTok)
		}
		if bareCapability.MinPrefixTokens != fullCapability.MinPrefixTokens {
			t.Errorf("%q has minimum %d, its registry ID %d",
				bare, bareCapability.MinPrefixTokens, fullCapability.MinPrefixTokens)
		}
	}
	// Case and surrounding whitespace come from log lines and stored run records.
	upper, ok := CachingCapabilityFor("  CLAUDE/Claude-Opus-5-5 ")
	if !ok {
		t.Fatal("an upper-case, padded model ID did not resolve")
	}
	if upper.MinPrefixTokens != 512 {
		t.Errorf("the padded ID resolved to minimum %d, want 512", upper.MinPrefixTokens)
	}
}

// TestCacheMatrixRowsAreInternallyConsistent checks the shape of every row rather
// than any one vendor's rules, so a new row cannot be added with a mode nobody
// defined or a price that contradicts its own flags.
func TestCacheMatrixRowsAreInternallyConsistent(t *testing.T) {
	known := map[CacheMode]bool{
		CacheAutomaticPrefix:    true,
		CacheExplicitBreakpoint: true,
		CacheExplicitObject:     true,
	}
	for model, capability := range cachingMatrix {
		seen := map[CacheMode]bool{}
		for _, mode := range capability.Modes {
			if !known[mode] {
				t.Errorf("%s declares the unknown mode %q", model, mode)
			}
			if seen[mode] {
				t.Errorf("%s lists the mode %q twice", model, mode)
			}
			seen[mode] = true
		}
		if capability.Prices.InputPerMTok <= 0 || capability.Prices.OutputPerMTok <= 0 {
			t.Errorf("%s cannot be priced: input %.4f, output %.4f",
				model, capability.Prices.InputPerMTok, capability.Prices.OutputPerMTok)
		}
		if capability.MinPrefixTokens < 0 {
			t.Errorf("%s declares a negative minimum prefix of %d tokens", model, capability.MinPrefixTokens)
		}
		if len(capability.Modes) == 0 {
			if capability.ManualControl {
				t.Errorf("%s has no caching mode but claims manual control", model)
			}
			if capability.Prices.ReadPerMTok != 0 || capability.Prices.WritePerMTok != 0 {
				t.Errorf("%s has no cache but publishes a cache rate: read %.4f, write %.4f",
					model, capability.Prices.ReadPerMTok, capability.Prices.WritePerMTok)
			}
			if len(capability.Metrics) != 0 {
				t.Errorf("%s has no cache but names metrics %v", model, capability.Metrics)
			}
			continue
		}
		if capability.Prices.ReadPerMTok > capability.Prices.InputPerMTok {
			t.Errorf("%s reads the cache at %.4f, more than the input rate %.4f",
				model, capability.Prices.ReadPerMTok, capability.Prices.InputPerMTok)
		}
		if capability.Prices.WritePerMTok > 0 && !capability.ManualControl {
			t.Errorf("%s charges %.4f per MTok for a write it cannot be asked to perform",
				model, capability.Prices.WritePerMTok)
		}
		if capability.Prices.Write1hPerMTok > 0 {
			if capability.Prices.WritePerMTok <= 0 {
				t.Errorf("%s prices a 1h write without a base write rate", model)
			}
			if capability.LongTTL == "" {
				t.Errorf("%s prices a 1h write but declares no long TTL", model)
			}
		}
		if capability.Prices.OffPeakReadPerMTok > 0 && capability.Prices.OffPeakInputPerMTok <= 0 {
			t.Errorf("%s has an off-peak read rate without an off-peak input rate", model)
		}
		if !capability.Prices.PromotionEndsAt.IsZero() && capability.Prices.StandardReadPerMTok <= 0 {
			t.Errorf("%s ends a promotion without publishing the rate it reverts to", model)
		}
		if capability.Prices.StoragePerMTokHour > 0 && capability.Prices.StoragePerMTokHourAfterPromotion <= 0 {
			t.Errorf("%s charges storage but not what storage costs after the promotion", model)
		}
	}
}

// TestLookupHandsOutCopiesNotTheMatrixRows keeps one caller from editing the shared
// table for everyone else. The rows carry slices, and in-place edits to a slice are
// invisible until some later lookup reads the changed value.
func TestLookupHandsOutCopiesNotTheMatrixRows(t *testing.T) {
	const opus = "claude/claude-opus-5-5"
	first, ok := CachingCapabilityFor(opus)
	if !ok {
		t.Fatal("Opus has no caching row")
	}
	first.Modes[0] = CacheExplicitObject
	first.Metrics[0] = "made_up"
	first.PrefixOrder[0] = "messages"
	first.Invalidators[0] = "nothing"
	first.Prices.InputPerMTok = 0

	second, _ := CachingCapabilityFor(opus)
	if second.Modes[0] != CacheExplicitBreakpoint {
		t.Errorf("a caller's edit reached the matrix: mode is now %q", second.Modes[0])
	}
	if second.Metrics[0] != "cache_read_input_tokens" {
		t.Errorf("a caller's edit reached the matrix: metric is now %q", second.Metrics[0])
	}
	if second.PrefixOrder[0] != "tools" {
		t.Errorf("a caller's edit reached the matrix: prefix order is now %v", second.PrefixOrder)
	}
	if second.Invalidators[0] != "tool definitions (everything cached after them is discarded)" {
		t.Errorf("a caller's edit reached the matrix: invalidators are now %v", second.Invalidators)
	}
	if !cacheClose(second.Prices.InputPerMTok, 4) {
		t.Errorf("a caller's edit reached the matrix: input price is now %.4f", second.Prices.InputPerMTok)
	}
}

// TestCacheCostBillsMissReadAndWriteSeparately pins the arithmetic, including the
// write premium that makes caching a bet: a prefix written and never read costs more
// than not caching at all, so a cost engine that hides the write is lying to the
// operator.
func TestCacheCostBillsMissReadAndWriteSeparately(t *testing.T) {
	const fable = "claude/claude-fable-5-1"
	usage := CacheUsage{InputTokens: 100000, CachedTokens: 60000, WriteTokens: 10000}

	// 30K misses at 10, 60K reads at 0.25, 10K writes at 12.50.
	cost, ok := CacheCostAt(fable, usage, cacheMatrixDate)
	if !ok {
		t.Fatal("Fable has no caching row")
	}
	if !cacheClose(cost, 0.44) {
		t.Errorf("the cached request costs %.6f, want 0.44 (0.30 miss + 0.015 read + 0.125 write)", cost)
	}

	// The 1h form writes at 2x, so the same request costs more without caching more.
	longTTL := usage
	longTTL.LongTTL = true
	longCost, _ := CacheCostAt(fable, longTTL, cacheMatrixDate)
	if !cacheClose(longCost, 0.515) {
		t.Errorf("the 1h form costs %.6f, want 0.515 (0.20 write instead of 0.125)", longCost)
	}
	if longCost <= cost {
		t.Error("the 1h write rate did not raise the cost, so the LongTTL flag was ignored")
	}

	// The comparison that makes caching a decision: the same request uncached.
	uncached, _ := CacheCostAt(fable, CacheUsage{InputTokens: 100000}, cacheMatrixDate)
	if !cacheClose(uncached, 1.00) {
		t.Errorf("the uncached request costs %.6f, want 1.00", uncached)
	}
	if cost >= uncached {
		t.Errorf("the cache saved nothing: %.6f cached against %.6f uncached", cost, uncached)
	}
	writeEverything, _ := CacheCostAt(fable, CacheUsage{InputTokens: 100000, WriteTokens: 100000}, cacheMatrixDate)
	if !cacheClose(writeEverything, 1.25) {
		t.Errorf("writing the whole prefix costs %.6f, want 1.25", writeEverything)
	}
	if writeEverything <= uncached {
		t.Error("writing a prefix that is never read is not more expensive than not caching it, " +
			"but the vendor's 1.25x write premium says it is")
	}
}

// TestCostNeverCreditsNegativeUsage keeps a bad usage report from turning into a
// refund. Token counts come from vendor responses and from persisted runs, so a
// negative one is reachable and must clamp rather than subtract from the invoice.
func TestCostNeverCreditsNegativeUsage(t *testing.T) {
	cost, ok := CacheCostAt("openai-native/gpt-6-astra", CacheUsage{
		InputTokens:  -50000,
		CachedTokens: -10000,
		WriteTokens:  -1000,
		OutputTokens: -2000,
	}, cacheMatrixDate)
	if !ok {
		t.Fatal("Astra has no caching row")
	}
	if cost != 0 {
		t.Errorf("negative usage produced a cost of %.6f, which is a credit on the invoice", cost)
	}
	// Partly negative usage is clamped per field, not dropped whole: the real tokens
	// are still billed.
	partial, _ := CacheCostAt("openai-native/gpt-6-astra", CacheUsage{
		InputTokens:  100000,
		CachedTokens: -1,
	}, cacheMatrixDate)
	if !cacheClose(partial, 1.00) {
		t.Errorf("partly negative usage cost %.6f, want 1.00 for the 100K real tokens", partial)
	}
}

// TestUncachedRatesMatchTheRegistry is the second anti-drift test. The registry's
// InputCostPerMTok and OutputCostPerMTok are cross-checked here so a price change in
// one table and not the other is caught.
//
// The registry's single CachedCostPerMTok is deliberately NOT compared: it is a
// coarse per-model figure that disagrees with the vendor's published cache-read rate
// for Fable 5.1 (1.00 against 0.25), Opus 5.5 (0.40 against 0.20) and Sol (0.20
// against 0.10). Those three are named here so the divergence is a recorded fact
// rather than a surprise in an invoice.
func TestUncachedRatesMatchTheRegistry(t *testing.T) {
	for _, spec := range defaultModelSpecs() {
		capability, ok := CachingCapabilityFor(spec.ID)
		if !ok {
			t.Errorf("model %q has no caching row", spec.ID)
			continue
		}
		if !cacheClose(capability.Prices.InputPerMTok, spec.InputCostPerMTok) {
			t.Errorf("%s input rate is %.4f here and %.4f in the registry",
				spec.ID, capability.Prices.InputPerMTok, spec.InputCostPerMTok)
		}
		if !cacheClose(capability.Prices.OutputPerMTok, spec.OutputCostPerMTok) {
			t.Errorf("%s output rate is %.4f here and %.4f in the registry",
				spec.ID, capability.Prices.OutputPerMTok, spec.OutputCostPerMTok)
		}
	}
}

// containsString reports whether a documented list carries an entry.
func containsString(list []string, want string) bool {
	for _, entry := range list {
		if entry == want {
			return true
		}
	}
	return false
}
