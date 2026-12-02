// STATUS: DIAMANT VGT SUPREME
package provider

import (
	"math"
	"strings"
	"testing"
	"time"
)

// PROVIDER CACHING INVARIANTS
//
// Each test below encodes a rule that costs money, silently loses a cache, or bills
// for a discount that does not exist when it is broken. They are written against the
// matrix, not against the adapters, so the translation stays correct even if an
// adapter is rewritten.
//
// cacheMatrixDate is the day the vendor documentation behind the table was read. It
// is used wherever a price is checked, so a test cannot accidentally assert today's
// promotional rate for a run that happened months ago.
var cacheMatrixDate = time.Date(2026, time.October, 6, 12, 0, 0, 0, time.UTC)

// cacheClose compares two money figures. The rates are decimal values with no exact
// binary representation, so equality is not a usable test but a 1e-9 difference in
// USD per MTok is far below any invoice's resolution.
func cacheClose(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// TestQwenReportsNoCachingSupport is the row a provider-wide "caching: yes" default
// would get wrong. Qwen 3.8 27B is not on Groq's cache allow-list, so it must report
// no support rather than inherit its sibling's behaviour.
func TestQwenReportsNoCachingSupport(t *testing.T) {
	const qwen = "qwen/qwen3.8-27b"
	capability, ok := CachingCapabilityFor(qwen)
	if !ok {
		t.Fatal("Qwen has no caching row, so its lack of caching is invisible instead of stated")
	}
	if len(capability.Modes) != 0 {
		t.Errorf("Qwen declares caching modes %v, but the vendor documents none", capability.Modes)
	}
	if capability.ManualControl {
		t.Error("Qwen claims manual cache control on a model with no cache")
	}
	if SupportsCaching(qwen) {
		t.Error("SupportsCaching is true for Qwen, which caches nothing")
	}
	for _, mode := range []CacheMode{CacheAutomaticPrefix, CacheExplicitBreakpoint, CacheExplicitObject} {
		if SupportsCacheMode(qwen, mode) {
			t.Errorf("Qwen reports support for %q", mode)
		}
	}
	// The vendor's allow-list is the reason, so it has to say so.
	if containsString(groqCacheEligibleModels, qwen) {
		t.Error("Qwen is on Groq's cache allow-list, but the vendor does not list it")
	}
}

// TestGeminiSupportsAutomaticAndExplicitObject covers the model with two modes at
// once. Treating the modes as exclusive would drop one of them; treating them as
// interchangeable would send a breakpoint marker Gemini has no field for.
func TestGeminiSupportsAutomaticAndExplicitObject(t *testing.T) {
	const gemini = "gemini/gemini-3.8-flash"
	capability, ok := CachingCapabilityFor(gemini)
	if !ok {
		t.Fatal("Gemini has no caching row")
	}
	if !capability.supports(CacheAutomaticPrefix) || !capability.supports(CacheExplicitObject) {
		t.Errorf("Gemini modes are %v, want automatic_prefix and explicit_object", capability.Modes)
	}
	if capability.supports(CacheExplicitBreakpoint) {
		t.Error("Gemini is marked with an explicit breakpoint mode, which the vendor does not offer")
	}
	if !SupportsCaching(gemini) {
		t.Error("SupportsCaching is false for Gemini, which caches implicitly and explicitly")
	}
	// Explicit caching exists only on one of the two APIs. Asking the Interactions
	// API for a cache object is the defect this field prevents.
	if capability.ExplicitCacheAPI != "generateContent" {
		t.Errorf("explicit caching API is %q, want generateContent", capability.ExplicitCacheAPI)
	}
	if !containsString(capability.ImplicitOnlyAPIs, "interactions") {
		t.Errorf("implicit-only APIs are %v, want the interactions API listed", capability.ImplicitOnlyAPIs)
	}
	if !capability.CacheObjectModelBound {
		t.Error("a Gemini cache object is marked as reusable across models, but it is bound to the one it was created for")
	}
	if len(capability.CacheObjectFields) == 0 {
		t.Error("the cache object's fields are not recorded, so nobody can tell what creation freezes")
	}
	for _, field := range []string{"contents", "systemInstruction", "tools", "toolConfig", "model"} {
		if !containsString(capability.CacheObjectFields, field) {
			t.Errorf("cache object field %q is missing from %v", field, capability.CacheObjectFields)
		}
	}
	// Only expiry may be changed after creation, so the mutable list must not grow
	// into the content fields.
	if len(capability.CacheObjectMutableFields) != 1 || capability.CacheObjectMutableFields[0] != "expireTime" {
		t.Errorf("mutable cache object fields are %v, want only expireTime", capability.CacheObjectMutableFields)
	}
}

// TestDeepSeekIsAutomaticOnlyAndCannotBeControlled covers the vendor that offers no
// lever at all: no key, no mode, no delete API. A UI that offered a "cache this"
// switch for DeepSeek would be offering a request field that does not exist.
func TestDeepSeekIsAutomaticOnlyAndCannotBeControlled(t *testing.T) {
	const deepseek = "deepseek/deepseek-flash"
	capability, ok := CachingCapabilityFor(deepseek)
	if !ok {
		t.Fatal("DeepSeek has no caching row")
	}
	if len(capability.Modes) != 1 || capability.Modes[0] != CacheAutomaticPrefix {
		t.Errorf("DeepSeek modes are %v, want automatic_prefix alone", capability.Modes)
	}
	if capability.ManualControl {
		t.Error("DeepSeek is marked as manually controllable, but there is nothing to send")
	}
	if capability.MinPrefixTokens != 0 {
		t.Errorf("DeepSeek declares a minimum of %d tokens, but the vendor documents no fixed minimum",
			capability.MinPrefixTokens)
	}
	if capability.TTL != "" {
		t.Errorf("DeepSeek declares TTL %q, but the vendor documents no lifetime", capability.TTL)
	}
	if capability.CacheKeyField != "" {
		t.Errorf("DeepSeek declares cache key field %q, but it has no cache key", capability.CacheKeyField)
	}
	if !capability.BestEffort {
		t.Error("DeepSeek is not marked best effort, but creation can take seconds and nothing can be waited on")
	}
	if capability.HasDeleteAPI {
		t.Error("DeepSeek is marked as having a delete API, which the vendor does not document")
	}
	// A later request only hits if it matches a stored prefix unit completely, so
	// the boundaries are the difference between a hit and a silent miss.
	if !capability.RequiresWholePrefixUnit {
		t.Error("DeepSeek is not marked as requiring a whole prefix unit to match")
	}
	if len(capability.PrefixUnitBoundaries) < 4 {
		t.Errorf("prefix unit boundaries are %v, but the vendor documents four kinds", capability.PrefixUnitBoundaries)
	}
}

// TestClaudeMinimumPrefixDiffersBetweenModels pins the trap in Anthropic's table:
// the three large models cache from 512 tokens and Haiku 4.5 needs 4096. A prefix of
// 1000 tokens caches on Sonnet and is silently uncached on Haiku, with no error.
func TestClaudeMinimumPrefixDiffersBetweenModels(t *testing.T) {
	const haiku = "claude/claude-haiku-4-5-20251001"
	for _, model := range []string{"claude/claude-fable-5-1", "claude/claude-opus-5-5", "claude/claude-sonnet-5-5"} {
		capability, ok := CachingCapabilityFor(model)
		if !ok {
			t.Fatalf("%s has no caching row", model)
		}
		if capability.MinPrefixTokens != 512 {
			t.Errorf("%s minimum is %d tokens, the vendor documents 512", model, capability.MinPrefixTokens)
		}
		if capability.ShortPrefixIsError {
			t.Errorf("%s treats a short prefix as an error, but the request succeeds uncached", model)
		}
	}
	haikuCapability, ok := CachingCapabilityFor(haiku)
	if !ok {
		t.Fatal("Haiku has no caching row")
	}
	if haikuCapability.MinPrefixTokens != 4096 {
		t.Errorf("Haiku minimum is %d tokens, the vendor documents 4096", haikuCapability.MinPrefixTokens)
	}
	if haikuCapability.ShortPrefixIsError {
		t.Error("Haiku treats a short prefix as an error, but the request succeeds uncached")
	}
	if haikuCapability.MinPrefixTokens <= 512 {
		t.Error("Haiku's minimum collapsed to the other models', which is the drift this test exists for")
	}
}

// TestClaudePrefixGeometryIsRecordedNotAssumed covers the rules that decide whether
// a breakpoint hits: the order the parts are cached in, how many markers fit, how far
// back the vendor looks, and what discards the prefix.
func TestClaudePrefixGeometryIsRecordedNotAssumed(t *testing.T) {
	models := []string{
		"claude/claude-fable-5-1",
		"claude/claude-opus-5-5",
		"claude/claude-sonnet-5-5",
		"claude/claude-haiku-4-5-20251001",
	}
	for _, model := range models {
		capability, ok := CachingCapabilityFor(model)
		if !ok {
			t.Fatalf("%s has no caching row", model)
		}
		if len(capability.PrefixOrder) != 3 ||
			capability.PrefixOrder[0] != "tools" ||
			capability.PrefixOrder[1] != "system" ||
			capability.PrefixOrder[2] != "messages" {
			t.Errorf("%s caches in order %v, the vendor documents tools, system, messages",
				model, capability.PrefixOrder)
		}
		if capability.MaxBreakpoints != 4 {
			t.Errorf("%s allows %d breakpoints, the vendor documents 4", model, capability.MaxBreakpoints)
		}
		if !capability.AutomaticBreakpointOccupiesSlot {
			t.Errorf("%s does not record that the automatic breakpoint uses one of the 4 slots", model)
		}
		if capability.CacheLookbackBlocks != 20 {
			t.Errorf("%s looks back %d blocks, the vendor documents 20", model, capability.CacheLookbackBlocks)
		}
		// Rewriting a tool definition discards everything cached after it, which is
		// the most expensive of the invalidators and must not fall out of the list.
		found := false
		for _, invalidator := range capability.Invalidators {
			if strings.Contains(invalidator, "tool definitions") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s does not list tool-definition changes as a cache invalidator: %v",
				model, capability.Invalidators)
		}
	}
}

// TestOpenAILongContextSurchargeDoublesTheWholeRequest covers the rule that turns a
// cheap cached call into an expensive one: above 272K input tokens the input rate and
// every cache rate double for the entire request, not just for the tokens over the
// line.
func TestOpenAILongContextSurchargeDoublesTheWholeRequest(t *testing.T) {
	const astra = "openai-native/gpt-6-astra"
	capability, ok := CachingCapabilityFor(astra)
	if !ok {
		t.Fatal("Astra has no caching row")
	}
	if capability.DoublesAboveTokens != 272000 {
		t.Fatalf("the doubling threshold is %d tokens, the vendor documents 272000", capability.DoublesAboveTokens)
	}

	small := CacheUsage{InputTokens: 200000, CachedTokens: 100000}
	big := CacheUsage{InputTokens: 300000, CachedTokens: 100000}

	smallRates, ok := CacheRatesFor(astra, small, cacheMatrixDate)
	if !ok {
		t.Fatal("Astra has no rate card")
	}
	if smallRates.Doubled {
		t.Error("a 200K request was surcharged, which the vendor's threshold does not say")
	}
	if !cacheClose(smallRates.InputPerMTok, capability.Prices.InputPerMTok) {
		t.Errorf("below the threshold the input rate is %.4f, want the published %.4f",
			smallRates.InputPerMTok, capability.Prices.InputPerMTok)
	}

	bigRates, _ := CacheRatesFor(astra, big, cacheMatrixDate)
	if !bigRates.Doubled {
		t.Fatal("a 300K request was not surcharged")
	}
	if !cacheClose(bigRates.InputPerMTok, 2*capability.Prices.InputPerMTok) {
		t.Errorf("surcharged input rate is %.4f, want twice the published %.4f",
			bigRates.InputPerMTok, capability.Prices.InputPerMTok)
	}
	if !cacheClose(bigRates.ReadPerMTok, 2*capability.Prices.ReadPerMTok) {
		t.Errorf("surcharged cache read rate is %.4f, want twice the published %.4f",
			bigRates.ReadPerMTok, capability.Prices.ReadPerMTok)
	}
	// The write rate is a multiple of the input rate, so it moves with it. Leaving
	// it behind would make writing to the cache cheaper than sending plain input.
	if !cacheClose(bigRates.WritePerMTok, 2*capability.Prices.WritePerMTok) {
		t.Errorf("surcharged cache write rate is %.4f, want twice the published %.4f",
			bigRates.WritePerMTok, capability.Prices.WritePerMTok)
	}

	// 100K misses at 10 + 100K reads at 1.00, then 200K misses at 20 + 100K reads at 2.
	if cost, ok := CacheCostAt(astra, small, cacheMatrixDate); !ok || !cacheClose(cost, 1.10) {
		t.Errorf("cost of the 200K request is %.6f (ok=%t), want 1.10", cost, ok)
	}
	if cost, ok := CacheCostAt(astra, big, cacheMatrixDate); !ok || !cacheClose(cost, 4.20) {
		t.Errorf("cost of the 300K request is %.6f (ok=%t), want 4.20", cost, ok)
	}

	// The comparison is strict: the vendor says "above", so the threshold itself is
	// billed at the ordinary rates.
	atThreshold, _ := CacheRatesFor(astra, CacheUsage{InputTokens: capability.DoublesAboveTokens}, cacheMatrixDate)
	if atThreshold.Doubled {
		t.Error("a request of exactly the threshold was surcharged; the vendor says above it")
	}
	justOver, _ := CacheRatesFor(astra, CacheUsage{InputTokens: capability.DoublesAboveTokens + 1}, cacheMatrixDate)
	if !justOver.Doubled {
		t.Error("a request one token over the threshold was not surcharged")
	}

	// It is OpenAI's rule, not a general long-context rule: the same input size on
	// another vendor must not be doubled.
	other, _ := CacheRatesFor("claude/claude-opus-5-5", CacheUsage{InputTokens: 300000}, cacheMatrixDate)
	if other.Doubled {
		t.Error("a 300K request on a non-OpenAI model was surcharged, spreading the rule to vendors that do not have it")
	}
}

// TestSolReadsTheCacheAtHalfTheStandardOpenAIDiscount covers the one model where a
// shared OpenAI assumption is wrong. Astra and Luna read at 0.1x input; Sol reads at
// 0.05x, so a cost engine with one constant undercharges or overcharges by 2x on
// exactly one model.
func TestSolReadsTheCacheAtHalfTheStandardOpenAIDiscount(t *testing.T) {
	want := map[string]float64{
		"openai-native/gpt-6-astra": 0.10,
		"openai-native/gpt-6-luna":  0.10,
		"openai-native/gpt-6.1-sol": 0.05,
	}
	for model, ratio := range want {
		capability, ok := CachingCapabilityFor(model)
		if !ok {
			t.Fatalf("%s has no caching row", model)
		}
		got := capability.Prices.ReadPerMTok / capability.Prices.InputPerMTok
		if !cacheClose(got, ratio) {
			t.Errorf("%s caches a read at %.4fx input, the vendor publishes %.2fx", model, got, ratio)
		}
		// The write premium is 1.25x on all three, so a smaller read discount is not
		// compensated anywhere else.
		premium := capability.Prices.WritePerMTok / capability.Prices.InputPerMTok
		if !cacheClose(premium, 1.25) {
			t.Errorf("%s charges a write premium of %.4fx input, the vendor publishes 1.25x", model, premium)
		}
	}
	sol, _ := CachingCapabilityFor("openai-native/gpt-6.1-sol")
	astra, _ := CachingCapabilityFor("openai-native/gpt-6-astra")
	if !cacheClose(sol.Prices.ReadPerMTok, 0.10) {
		t.Errorf("Sol's read rate is %.4f per MTok, the vendor publishes 0.10", sol.Prices.ReadPerMTok)
	}
	if !cacheClose(astra.Prices.ReadPerMTok, 1.00) {
		t.Errorf("Astra's read rate is %.4f per MTok, the vendor publishes 1.00", astra.Prices.ReadPerMTok)
	}
	// Same discount would make the two indistinguishable in a cost report, which is
	// exactly the mistake this test exists to catch.
	solRatio := sol.Prices.ReadPerMTok / sol.Prices.InputPerMTok
	astraRatio := astra.Prices.ReadPerMTok / astra.Prices.InputPerMTok
	if cacheClose(solRatio, astraRatio) {
		t.Errorf("Sol and Astra both read at %.4fx input; Sol's published discount is half of Astra's",
			solRatio)
	}
}

// TestDeepSeekHitIsFiftyTimesCheaperThanAMiss covers the largest cache discount in
// the table and the reason the peak and off-peak cards are recorded separately: the
// 50x gap is identical on both, so moving a run into the off-peak window is worth 2x
// and not another 50x.
func TestDeepSeekHitIsFiftyTimesCheaperThanAMiss(t *testing.T) {
	const deepseek = "deepseek/deepseek-flash"
	capability, ok := CachingCapabilityFor(deepseek)
	if !ok {
		t.Fatal("DeepSeek has no caching row")
	}
	peakRatio := capability.Prices.InputPerMTok / capability.Prices.ReadPerMTok
	offPeakRatio := capability.Prices.OffPeakInputPerMTok / capability.Prices.OffPeakReadPerMTok
	if !cacheClose(peakRatio, 50) {
		t.Errorf("the peak hit/miss ratio is %.2f, the vendor publishes 50x", peakRatio)
	}
	if !cacheClose(offPeakRatio, 50) {
		t.Errorf("the off-peak hit/miss ratio is %.2f, the vendor publishes 50x", offPeakRatio)
	}
	if !cacheClose(capability.Prices.OffPeakInputPerMTok*2, capability.Prices.InputPerMTok) {
		t.Errorf("the off-peak input rate %.4f is not half the peak rate %.4f",
			capability.Prices.OffPeakInputPerMTok, capability.Prices.InputPerMTok)
	}

	// One million tokens reads at exactly the published per-MTok rate, so the figure
	// below is also the rate card spelled out.
	peakCost, ok := CacheCostAt(deepseek, CacheUsage{InputTokens: 1000000, CachedTokens: 1000000}, cacheMatrixDate)
	if !ok || !cacheClose(peakCost, 0.006) {
		t.Errorf("a million cached tokens cost %.6f on the peak card (ok=%t), want 0.006", peakCost, ok)
	}
	offPeakCost, _ := CacheCostAt(deepseek,
		CacheUsage{InputTokens: 1000000, CachedTokens: 1000000, OffPeak: true}, cacheMatrixDate)
	if !cacheClose(offPeakCost, 0.003) {
		t.Errorf("a million cached tokens cost %.6f on the off-peak card, want 0.003", offPeakCost)
	}
	if !cacheClose(peakCost, 2*offPeakCost) {
		t.Errorf("off-peak is %.6f against a peak of %.6f, the vendor halves both sides", offPeakCost, peakCost)
	}
}

// TestGeminiPromotionEndsOn2027_01_01 covers the price with an expiry date. A single
// number in the table would be wrong on one side of midnight on 2027-01-01, and the
// storage rate changes on the same day, so both are checked.
func TestGeminiPromotionEndsOn2027_01_01(t *testing.T) {
	const gemini = "gemini/gemini-3.8-flash"
	lastPromotionalDay := time.Date(2026, time.December, 31, 23, 59, 59, 0, time.UTC)
	firstStandardDay := time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)

	before, ok := CacheReadPriceAt(gemini, lastPromotionalDay)
	if !ok || !cacheClose(before, 0.075) {
		t.Errorf("the read rate on 2026-12-31 is %.4f (ok=%t), want the promotional 0.075", before, ok)
	}
	after, _ := CacheReadPriceAt(gemini, firstStandardDay)
	if !cacheClose(after, 0.15) {
		t.Errorf("the read rate on 2027-01-01 is %.4f, want the standard 0.15", after)
	}
	if !cacheClose(after, 2*before) {
		t.Errorf("the standing read rate %.4f is not double the promotional %.4f", after, before)
	}

	storageBefore, ok := CacheStoragePriceAt(gemini, lastPromotionalDay)
	if !ok || !cacheClose(storageBefore, 0.50) {
		t.Errorf("storage on 2026-12-31 is %.4f per MTok per hour (ok=%t), want 0.50", storageBefore, ok)
	}
	storageAfter, _ := CacheStoragePriceAt(gemini, firstStandardDay)
	if !cacheClose(storageAfter, 1.00) {
		t.Errorf("storage on 2027-01-01 is %.4f per MTok per hour, want 1.00", storageAfter)
	}

	// The flags have to say which rate was applied, or a cost report cannot explain
	// the figure it printed.
	usage := CacheUsage{InputTokens: 1000000, CachedTokens: 1000000}
	promotionalRates, _ := CacheRatesFor(gemini, usage, lastPromotionalDay)
	if !promotionalRates.Promotional {
		t.Error("the promotional read rate was applied without being reported")
	}
	standardRates, _ := CacheRatesFor(gemini, usage, firstStandardDay)
	if standardRates.Promotional {
		t.Error("the standing read rate was reported as promotional")
	}
	if cost, _ := CacheCostAt(gemini, usage, lastPromotionalDay); !cacheClose(cost, 0.075) {
		t.Errorf("a million cached tokens cost %.4f on 2026-12-31, want 0.075", cost)
	}
	if cost, _ := CacheCostAt(gemini, usage, firstStandardDay); !cacheClose(cost, 0.15) {
		t.Errorf("a million cached tokens cost %.4f on 2027-01-01, want 0.15", cost)
	}

	// The promotion belongs to Gemini, not to the calendar: a vendor without one
	// must price identically on both days.
	astraBefore, _ := CacheReadPriceAt("openai-native/gpt-6-astra", lastPromotionalDay)
	astraAfter, _ := CacheReadPriceAt("openai-native/gpt-6-astra", firstStandardDay)
	if !cacheClose(astraBefore, astraAfter) {
		t.Errorf("Astra's read rate moved from %.4f to %.4f across the Gemini promotion boundary",
			astraBefore, astraAfter)
	}
}
