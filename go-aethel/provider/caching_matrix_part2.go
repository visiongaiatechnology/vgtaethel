package provider

import (
	"strings"
	"time"
)

// claudeCacheCapability builds one Anthropic row.
//
// All four Claude models document the same cache geometry — the same prefix order,
// the same four breakpoints including the automatic one, the same twenty-block
// lookback, the same invalidators — and differ only in the minimum prefix length
// and in price. Keeping the shared rules in one place is what stops a row from
// drifting when one of them is corrected.
func claudeCacheCapability(minPrefixTokens int, prices CachePrices) CachingCapability {
	return CachingCapability{
		Modes:           []CacheMode{CacheExplicitBreakpoint},
		MinPrefixTokens: minPrefixTokens,
		TTL:             "5m",
		LongTTL:         "1h",
		ManualControl:   true,
		Metrics:         []string{"cache_read_input_tokens"},
		Prices:          prices,
		PrefixOrder:     []string{"tools", "system", "messages"},

		MaxBreakpoints:                  4,
		AutomaticBreakpointOccupiesSlot: true,
		CacheLookbackBlocks:             20,
		ShortPrefixIsError:              false,
		Invalidators: []string{
			"tool definitions (everything cached after them is discarded)",
			"tool_choice",
			"images",
			"thinking configuration",
			"output_config.effort",
			"tool-call JSON whose key order is not stable across requests",
		},
	}
}

// openAICacheCapability builds one OpenAI row. All three models document the same
// cache rules and differ only in their rate card.
func openAICacheCapability(prices CachePrices) CachingCapability {
	return CachingCapability{
		Modes:           []CacheMode{CacheAutomaticPrefix, CacheExplicitBreakpoint},
		MinPrefixTokens: 1024,
		MinPrefixBasis:  "visible input tokens",
		TTL:             ">=30m",
		TTLRequestValue: "30m",
		ManualControl:   true,
		Metrics:         []string{"cached_tokens", "cache_write_tokens"},
		Prices:          prices,

		MaxCacheWritesPerRequest:    4,
		SupportsPrewarm:             true,
		CacheKeyField:               "prompt_cache_key",
		DoublesAboveTokens:          cacheDoublingThreshold,
		DoublingFactor:              cacheDoublingFactor,
		SupportsConfigurationUpdate: true,
	}
}

// cachingProviderPrefixes are the registry's provider prefixes. Lookup tries the
// registry ID first and then each prefixed form, so a bare vendor model name from a
// log line or a vendor API response resolves to the same row as the registry ID.
var cachingProviderPrefixes = []string{"claude/", "openai-native/", "openai/", "deepseek/", "gemini/", "qwen/"}

// CachingCapabilityFor returns the matrix row for a model.
//
// It accepts both the registry ID ("claude/claude-opus-5-5") and the bare vendor
// name ("claude-opus-5-5"). The row it returns is a copy, so a caller cannot edit
// the shared table by writing into a slice a row handed out.
func CachingCapabilityFor(modelID string) (CachingCapability, bool) {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" {
		return CachingCapability{}, false
	}
	if capability, ok := cachingMatrix[id]; ok {
		return capability.clone(), true
	}
	for _, prefix := range cachingProviderPrefixes {
		if capability, ok := cachingMatrix[prefix+id]; ok {
			return capability.clone(), true
		}
	}
	return CachingCapability{}, false
}

// SupportsCaching reports whether the model can cache a prefix at all.
//
// An unknown model reports false, and so does a known model the vendor documents no
// caching for. A caller that must tell those two apart — to warn an operator that it
// does not know the model, rather than that the model cannot do it — has to use
// CachingCapabilityFor, because this function deliberately answers one question.
func SupportsCaching(modelID string) bool {
	capability, ok := CachingCapabilityFor(modelID)
	return ok && len(capability.Modes) > 0
}

// SupportsCacheMode reports whether the model offers one specific mode, which is
// the question that decides what the adapter may send.
func SupportsCacheMode(modelID string, mode CacheMode) bool {
	capability, ok := CachingCapabilityFor(modelID)
	return ok && capability.supports(mode)
}

// CacheModesFor returns the model's modes for a UI to offer, or nil if it has none.
func CacheModesFor(modelID string) []CacheMode {
	capability, ok := CachingCapabilityFor(modelID)
	if !ok {
		return nil
	}
	return append([]CacheMode(nil), capability.Modes...)
}

// CacheUsage is the token accounting one request needs to be priced.
type CacheUsage struct {
	// InputTokens is the whole input, including the parts served from cache and
	// written to it. That matches Anthropic's input_tokens /
	// cache_read_input_tokens / cache_creation_input_tokens split and the registry's
	// CalculateInferenceCost convention, so the two can be compared.
	InputTokens int
	// CachedTokens is the part served from the cache: a read, billed at the cache
	// read rate.
	CachedTokens int
	// WriteTokens is the part stored into the cache. It is disjoint from
	// CachedTokens, not a subset of it.
	WriteTokens int
	// OutputTokens is billed at the row's output rate and carried here so one call
	// can price a whole request. 0 prices the input side alone.
	OutputTokens int
	// LongTTL selects the long-TTL write rate where the row prices one.
	LongTTL bool
	// OffPeak selects the off-peak rate card where the row has one.
	OffPeak bool
}

// CacheRates is the effective per-MTok rate card for one request, after the
// vendor's clock, the caller's TTL choice and OpenAI's long-context surcharge have
// all been applied. The flags say which of them fired, so a cost report can explain
// a figure rather than just assert it.
type CacheRates struct {
	InputPerMTok  float64
	ReadPerMTok   float64
	WritePerMTok  float64
	OutputPerMTok float64
	// Doubled reports that the long-context surcharge fired: every input-side rate
	// above is twice the published one for this request.
	Doubled bool
	// Promotional reports that ReadPerMTok is a promotional rate with a published
	// end date rather than the standing one.
	Promotional bool
	// OffPeak reports that the off-peak rate card is in force.
	OffPeak bool
	// LongTTL reports that the long-TTL write rate is in force.
	LongTTL bool
}

// CacheRatesFor resolves the rates for one request at a given instant.
//
// at is a parameter rather than time.Now() so a run recorded last month can be
// replayed at the prices that were in force then, instead of at today's promotion.
func CacheRatesFor(modelID string, usage CacheUsage, at time.Time) (CacheRates, bool) {
	capability, ok := CachingCapabilityFor(modelID)
	if !ok {
		return CacheRates{}, false
	}
	prices := capability.Prices
	rates := CacheRates{
		InputPerMTok:  prices.InputPerMTok,
		ReadPerMTok:   prices.ReadPerMTok,
		WritePerMTok:  prices.WritePerMTok,
		OutputPerMTok: prices.OutputPerMTok,
	}

	// A promotion is in force strictly before the instant it ends: the vendor's own
	// date is the first day of the new price.
	if !prices.PromotionEndsAt.IsZero() {
		if at.Before(prices.PromotionEndsAt) {
			rates.Promotional = true
		} else {
			rates.ReadPerMTok = prices.StandardReadPerMTok
		}
	}

	// Off-peak applies only where the vendor publishes a second card. A vendor with
	// no clock bills the same rate at every hour, so the flag is a no-op rather than
	// an error.
	if usage.OffPeak && prices.OffPeakInputPerMTok > 0 {
		rates.InputPerMTok = prices.OffPeakInputPerMTok
		rates.OffPeak = true
		if prices.OffPeakReadPerMTok > 0 {
			rates.ReadPerMTok = prices.OffPeakReadPerMTok
		}
	}

	if usage.LongTTL && prices.Write1hPerMTok > 0 {
		rates.WritePerMTok = prices.Write1hPerMTok
		rates.LongTTL = true
	}

	// A model with no mode has no discounted read rate. If a caller reports cache
	// traffic for it anyway — a vendor metric that means something else, a bug in an
	// adapter — those tokens are billed at the ordinary input rate. Billing them at
	// a discount would turn a capability gap into a silent saving.
	if len(capability.Modes) == 0 {
		rates.ReadPerMTok = prices.InputPerMTok
		rates.WritePerMTok = prices.InputPerMTok
	}

	// Where a vendor documents no separate write charge, the tokens written were
	// sent as ordinary input and are billed as such rather than at zero.
	if rates.WritePerMTok == 0 {
		rates.WritePerMTok = rates.InputPerMTok
	}

	// OpenAI's long-context surcharge: above the threshold the input rate and every
	// cache rate double for the entire request, not only for the tokens over the
	// line. The write rate is a multiple of the input rate, so it moves with it.
	if capability.DoublesAboveTokens > 0 && usage.InputTokens > capability.DoublesAboveTokens {
		factor := capability.DoublingFactor
		if factor <= 0 {
			factor = cacheDoublingFactor
		}
		rates.InputPerMTok *= factor
		rates.ReadPerMTok *= factor
		rates.WritePerMTok *= factor
		rates.Doubled = true
	}

	return rates, true
}

// CacheCostAt prices one request at the rates in force at a given instant.
//
// It reports ok=false for a model with no row, because an unknown model cannot be
// priced without inventing a rate. A known model with no caching is priced: its
// cache rates equal its input rate, so claiming cache traffic for it costs full
// price instead of earning a discount.
func CacheCostAt(modelID string, usage CacheUsage, at time.Time) (float64, bool) {
	rates, ok := CacheRatesFor(modelID, usage, at)
	if !ok {
		return 0, false
	}
	// Cached and written tokens are disjoint and are already billed at their own
	// rates, so what remains of the input is what a miss is charged for. A negative
	// count is a bug in whoever reported the usage, and it must not become a credit.
	missTokens := nonNegative(usage.InputTokens) - nonNegative(usage.CachedTokens) - nonNegative(usage.WriteTokens)
	if missTokens < 0 {
		missTokens = 0
	}
	cost := float64(missTokens)*rates.InputPerMTok +
		float64(nonNegative(usage.CachedTokens))*rates.ReadPerMTok +
		float64(nonNegative(usage.WriteTokens))*rates.WritePerMTok +
		float64(nonNegative(usage.OutputTokens))*rates.OutputPerMTok
	return cost / 1000000.0, true
}

// CacheCost is CacheCostAt at the current instant, which is what a live request
// wants. A replay of an old run wants CacheCostAt so the promotion in force at the
// time is the one applied.
func CacheCost(modelID string, usage CacheUsage) (float64, bool) {
	return CacheCostAt(modelID, usage, time.Now())
}

// CacheReadPriceAt returns the cache read rate in force at a given instant, on the
// vendor's standard card. DeepSeek's off-peak card is not reachable from here; ask
// CacheRatesFor with OffPeak set for that.
func CacheReadPriceAt(modelID string, at time.Time) (float64, bool) {
	rates, ok := CacheRatesFor(modelID, CacheUsage{}, at)
	if !ok {
		return 0, false
	}
	return rates.ReadPerMTok, true
}

// CacheStoragePriceAt returns what a cache object costs to keep, in USD per MTok per
// hour, at a given instant.
//
// Storage is separate from CacheCostAt on purpose: it accrues on the clock whether
// or not a request is made, so folding it into a per-request figure would make an
// idle cache look free and a busy one look expensive.
func CacheStoragePriceAt(modelID string, at time.Time) (float64, bool) {
	capability, ok := CachingCapabilityFor(modelID)
	if !ok {
		return 0, false
	}
	prices := capability.Prices
	if prices.StoragePerMTokHour <= 0 {
		return 0, true // the vendor charges nothing to keep a cache it manages itself
	}
	if !prices.PromotionEndsAt.IsZero() && !at.Before(prices.PromotionEndsAt) {
		if prices.StoragePerMTokHourAfterPromotion > 0 {
			return prices.StoragePerMTokHourAfterPromotion, true
		}
	}
	return prices.StoragePerMTokHour, true
}

// supports reports whether the row carries a mode. It is a method rather than a
// loop at each call site so the "no modes" case cannot be forgotten.
func (c CachingCapability) supports(mode CacheMode) bool {
	for _, candidate := range c.Modes {
		if candidate == mode {
			return true
		}
	}
	return false
}

// clone returns a row whose slices belong to the caller. Rows hand out slice fields
// (Modes, Metrics, Invalidators, the cache-object field lists) and the table is
// shared package state, so without this a caller that sorted or truncated a slice
// would silently edit what every later lookup sees.
func (c CachingCapability) clone() CachingCapability {
	c.Modes = append([]CacheMode(nil), c.Modes...)
	c.Metrics = append([]string(nil), c.Metrics...)
	c.PrefixOrder = append([]string(nil), c.PrefixOrder...)
	c.Invalidators = append([]string(nil), c.Invalidators...)
	c.CacheObjectFields = append([]string(nil), c.CacheObjectFields...)
	c.CacheObjectMutableFields = append([]string(nil), c.CacheObjectMutableFields...)
	c.ImplicitOnlyAPIs = append([]string(nil), c.ImplicitOnlyAPIs...)
	c.PrefixUnitBoundaries = append([]string(nil), c.PrefixUnitBoundaries...)
	return c
}

// nonNegative clamps a reported token count. Usage numbers come from vendor
// responses and from persisted runs, so a negative one is possible and must not
// turn into a credit on the invoice.
func nonNegative(tokens int) int {
	if tokens < 0 {
		return 0
	}
	return tokens
}
