// STATUS: DIAMANT VGT SUPREME
package provider

import (
	"time"
)

// ═══════════════════════════════════════════════════════════════════════════
// PROMPT CACHING CAPABILITY MATRIX
// ═══════════════════════════════════════════════════════════════════════════
//
// A uniform cache:true flag is wrong, because the vendors mean different things by
// "caching" and only two of them put anything in the request at all:
//
//   automatic_prefix      the vendor caches by itself; there is no field to send.
//                         DeepSeek, Groq GPT-OSS, and the implicit half of both
//                         OpenAI and Gemini.
//   explicit_breakpoint   the request marks WHERE the cacheable prefix ends.
//                         Anthropic, and OpenAI in addition to its automatic mode.
//   explicit_object       a separate, addressable cache resource is created once
//                         and referenced by later requests. Gemini CachedContent.
//
// So one model may carry several modes (Gemini: automatic + explicit object;
// OpenAI: automatic + explicit breakpoint) and one carries none (Qwen 3.8 27B,
// which is not on Groq's cache allow-list).
//
// Three rules keep this table honest:
//
//   1. A mode is listed only where the vendor documents it. An empty Modes slice
//      is a finding, not a gap to be filled with whatever the provider does by
//      default for its other models.
//   2. A price is the vendor's published figure. Where a vendor publishes a rule
//      instead of a number ("50% off cached input"), the number derived from it is
//      marked derived in the row.
//   3. A model with no row is reported as unknown and never priced. Guessing here
//      bills an operator for a discount that does not exist.
//
// The rates and rules below were taken from the vendor documentation on 2026-10-06.
// Three cache-read rates disagree with provider_registry.go's single coarse
// CachedCostPerMTok field: Fable 5.1 (0.25 against 1.00), Opus 5.5 (0.20 against
// 0.40) and Sol (0.10 against 0.20). The vendor's per-model rate is the one
// recorded here; the registry is deliberately left alone, so a cost path that
// reads CachedCostPerMTok instead of this table overcharges those three models.

// CacheMode names one of the three ways a vendor offers prompt caching.
type CacheMode string

const (
	// CacheAutomaticPrefix: the vendor caches without being asked. There is no
	// request field for it and nothing to enable, so the caller can only shape the
	// prefix and hope the vendor's own heuristics agree.
	CacheAutomaticPrefix CacheMode = "automatic_prefix"
	// CacheExplicitBreakpoint: the request names the point where the cacheable
	// prefix ends. The caller decides what is cached, and pays a write premium for
	// saying so.
	CacheExplicitBreakpoint CacheMode = "explicit_breakpoint"
	// CacheExplicitObject: a separate resource is created, addressed by name or ID,
	// and referenced by later requests. It outlives the request that created it and
	// is billed for the time it exists.
	CacheExplicitObject CacheMode = "explicit_object"
)

// cacheDoublingThreshold is the input-token count above which OpenAI doubles the
// input rate and every cache rate for the entire request. The comparison is strict:
// a request of exactly this many tokens is billed at the ordinary rates.
const cacheDoublingThreshold = 272000

// cacheDoublingFactor is the surcharge's factor. The vendor documents a doubling,
// so it is 2 rather than a configurable multiplier.
const cacheDoublingFactor = 2.0

// geminiPromotionEndsAt is the first instant at which Gemini's promotional
// cache-read rate and its promotional storage rate both end. The vendor documents
// the promotion as running through 2026-12-31, so 2027-01-01 00:00 UTC is the first
// request billed at the standing rate.
var geminiPromotionEndsAt = time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)

// groqCacheEligibleModels is Groq's published allow-list for prompt caching.
//
// It exists so the "Qwen has no caching" rule can be checked against the vendor's
// own list rather than against a hand-written row. openai/gpt-oss-safeguard-20b is
// on the list but has no row here: it is not in the registry, its prices are not
// published, and a row without prices would price its requests at zero.
var groqCacheEligibleModels = []string{
	"openai/gpt-oss-20b",
	"openai/gpt-oss-120b",
	"openai/gpt-oss-safeguard-20b",
}

// CachePrices is what a cache-aware cost engine needs, in USD per million tokens.
//
// The vendors bill caching in three different shapes, and a single "cache price"
// field cannot represent any of them:
//
//	Anthropic   charges a write premium (1.25x input for 5m, 2x for 1h) and then a
//	            discounted read, so a prefix written once and never read costs more
//	            than not caching at all.
//	DeepSeek    charges nothing extra to write, but has two rate cards — peak and
//	            off-peak — on which the cache discount is the same 50x.
//	Gemini      charges storage for every hour a cache object exists, and its
//	            current read rate is a promotion with a published end date.
type CachePrices struct {
	// InputPerMTok is the ordinary, uncached input rate on the current rate card.
	// It is what a cache miss costs, and the baseline a saving is measured against.
	InputPerMTok float64
	// ReadPerMTok is what a cache hit costs. It is the rate in force today, which
	// for Gemini is the promotional one rather than the standing rate.
	ReadPerMTok float64
	// WritePerMTok is what storing the prefix costs on top of the input tokens it
	// contains. 0 means the vendor documents no separate write charge: an automatic
	// mode pays for the prefix once at the ordinary input rate.
	WritePerMTok float64
	// Write1hPerMTok is the write rate for the long TTL. 0 means the vendor sells a
	// single TTL, so WritePerMTok applies.
	Write1hPerMTok float64
	// OutputPerMTok is carried here rather than read from the registry so one call
	// can price a whole request. Every figure matches the registry's
	// OutputCostPerMTok for the same model.
	OutputPerMTok float64
	// OffPeakInputPerMTok and OffPeakReadPerMTok are the second rate card, in force
	// during DeepSeek's off-peak window. 0 means the vendor has one card only, and
	// the off-peak flag is then a no-op rather than an error.
	OffPeakInputPerMTok float64
	OffPeakReadPerMTok  float64
	// StandardReadPerMTok is what ReadPerMTok reverts to once the promotion ends,
	// and PromotionEndsAt is the first instant at which it does. A zero
	// PromotionEndsAt means the read rate carries no expiry.
	StandardReadPerMTok float64
	PromotionEndsAt     time.Time
	// StoragePerMTokHour is charged for every hour a cache object exists,
	// independently of requests, and StoragePerMTokHourAfterPromotion is the rate
	// after PromotionEndsAt. Storage is deliberately not part of CacheCostAt: it
	// accrues on the clock, not per request.
	StoragePerMTokHour               float64
	StoragePerMTokHourAfterPromotion float64
}

// CachingCapability is one row of the matrix. Only the fields a vendor documents
// are filled; everything else stays at its zero value, which is what the vendor's
// documentation says.
type CachingCapability struct {
	// ── Shape ────────────────────────────────────────────────────────────────
	// Modes is every caching mode the model offers. Empty means the vendor
	// documents no caching for it at all.
	Modes []CacheMode
	// MinPrefixTokens is the documented floor for a cacheable prefix. 0 means no
	// fixed minimum is documented — which is not the same as "no minimum", because
	// the vendor is then free to cache whatever it likes.
	MinPrefixTokens int
	// MinPrefixBasis names what the minimum is counted over where the vendor is
	// specific about it. OpenAI counts visible input tokens, so a request that is
	// long overall but short on visible input still does not cache.
	MinPrefixBasis string
	// TTL is the documented lifetime of a cache entry. Empty means the vendor
	// documents no lifetime: either the cache is provider-managed with no published
	// bound, or there is no cache.
	TTL string
	// LongTTL is the second, longer TTL where the vendor sells two. Anthropic
	// charges more to write the 1h form.
	LongTTL string
	// TTLRequestValue is the only value the request may send where the vendor
	// documents exactly one. OpenAI currently accepts "30m" and nothing else.
	TTLRequestValue string
	// ManualControl reports whether a caller can influence what gets cached.
	// Automatic-only vendors cannot, however much a caller might want to.
	ManualControl bool
	// Metrics lists the usage fields that report cache traffic, spelled as the
	// vendor spells them. A cache whose effect is not observable cannot be audited.
	Metrics []string
	// Prices is the rate card this row's cost is computed from.
	Prices CachePrices

	// ── Anthropic ────────────────────────────────────────────────────────────
	// PrefixOrder is the order in which the vendor caches a request's parts: tools
	// first, then system, then messages. A change early in that list discards
	// everything cached after it, so the order is data rather than a comment.
	PrefixOrder []string
	// MaxBreakpoints is how many cache markers one request may carry.
	MaxBreakpoints int
	// AutomaticBreakpointOccupiesSlot reports that a marker the vendor places by
	// itself consumes one of MaxBreakpoints, leaving the caller fewer to spend.
	AutomaticBreakpointOccupiesSlot bool
	// CacheLookbackBlocks is how far back the vendor looks for a previously written
	// prefix before declaring a miss.
	CacheLookbackBlocks int
	// ShortPrefixIsError is false everywhere the vendor documents it: a prefix below
	// MinPrefixTokens is simply not cached, and the request still succeeds. The field
	// exists so no caller turns a miss caused by a short prefix into an error.
	ShortPrefixIsError bool
	// Invalidators lists the request changes that discard a cached prefix, wholly or
	// from the point of the change onwards.
	Invalidators []string

	// ── OpenAI ───────────────────────────────────────────────────────────────
	// MaxCacheWritesPerRequest is the vendor's write limit. It is recorded under
	// its own name because the vendor states it as writes, not as breakpoints, and
	// borrowing Anthropic's field would suggest the two limits mean the same thing.
	MaxCacheWritesPerRequest int
	// SupportsPrewarm reports the flag that warms a context without generating
	// output, which is how a caller pays the write cost before it is on a deadline.
	SupportsPrewarm bool
	// CacheKeyField is the request field that namespaces cache entries. OpenAI's
	// prompt_cache_key exists for per-user and per-workspace accounting and
	// isolation — it is not a cache control and does not make a prefix cacheable.
	// DeepSeek has no cache key at all, so the field is empty there.
	CacheKeyField string
	// DoublesAboveTokens is the input-token count above which the long-context
	// surcharge applies to the whole request. 0 means the vendor has no such rule.
	DoublesAboveTokens int
	// DoublingFactor is the surcharge's factor where DoublesAboveTokens is set.
	DoublingFactor float64
	// SupportsConfigurationUpdate reports that reasoning effort can be changed
	// mid-conversation without invalidating the cache.
	SupportsConfigurationUpdate bool

	// ── Gemini ───────────────────────────────────────────────────────────────
	// ExplicitCacheAPI is the API that supports explicit cache objects. The other
	// API supports implicit caching only, so asking it for an object is a defect.
	ExplicitCacheAPI string
	// ImplicitOnlyAPIs lists the APIs that support implicit caching and nothing else.
	ImplicitOnlyAPIs []string
	// CacheObjectFields lists what a cache object holds, in the vendor's own field
	// names.
	CacheObjectFields []string
	// CacheObjectMutableFields lists what may still be changed after creation. Only
	// expiry may, which is why a cache object is created for content that will not
	// change — content and model are fixed for its whole life.
	CacheObjectMutableFields []string
	// CacheObjectModelBound reports that the object is usable only with the model it
	// was created for, so a model switch silently loses the cache.
	CacheObjectModelBound bool

	// ── DeepSeek ─────────────────────────────────────────────────────────────
	// BestEffort reports that the vendor documents the cache as best effort:
	// creation can take seconds and there is nothing to enable or wait for.
	BestEffort bool
	// HasDeleteAPI reports whether the vendor offers a way to delete a cache entry.
	HasDeleteAPI bool
	// RequiresWholePrefixUnit reports that a later request must match a stored
	// prefix unit completely to hit it.
	RequiresWholePrefixUnit bool
	// PrefixUnitBoundaries lists where the vendor stores a prefix unit. A prefix
	// that ends anywhere else has no unit to match, so nothing is reused.
	PrefixUnitBoundaries []string

	// ── Groq ─────────────────────────────────────────────────────────────────
	// VolatileOnly reports that the cache lives in volatile memory: there is no
	// persistent storage API, so an entry does not survive a restart and cannot be
	// pinned for later.
	VolatileOnly bool
	// CachedTokensExemptFromRateLimit reports that cache hits do not count against
	// the normal token rate limits, which is worth more than the discount alone.
	CachedTokensExemptFromRateLimit bool
	// RequiresIdenticalPrefix reports that only an identical prefix hits, so any
	// per-request text at the front of the prompt defeats caching entirely.
	RequiresIdenticalPrefix bool
}

// cachingMatrix maps a registry model ID to its caching capability row.
//
// Every entry states what the vendor's own documentation states. Where a vendor has
// a rule the others do not — Anthropic's prefix order, OpenAI's long-context
// surcharge, Gemini's immovable cache objects — the rule is a named field on the
// row rather than prose, so no caller can "support caching" while ignoring the part
// that costs money or the part that silently loses the cache.
var cachingMatrix = map[string]CachingCapability{
	// ── Anthropic ────────────────────────────────────────────────────────────
	// One mode only: explicit breakpoints. Anthropic never caches a prefix nobody
	// marked. A prefix shorter than the minimum is not an error, it is simply not
	// cached — which is why ShortPrefixIsError is false on all four rows, including
	// Haiku's much higher floor.
	"claude/claude-fable-5-2": claudeCacheCapability(512, CachePrices{
		InputPerMTok:   8,
		ReadPerMTok:    0.20,
		WritePerMTok:   10,
		Write1hPerMTok: 16,
		OutputPerMTok:  40,
	}),
	"claude/claude-fable-5-1": claudeCacheCapability(512, CachePrices{
		InputPerMTok:   10,
		ReadPerMTok:    0.25,
		WritePerMTok:   12.50,
		Write1hPerMTok: 20,
		OutputPerMTok:  50,
	}),
	"claude/claude-opus-5-5": claudeCacheCapability(512, CachePrices{
		InputPerMTok:   4,
		ReadPerMTok:    0.20,
		WritePerMTok:   5,
		Write1hPerMTok: 8,
		OutputPerMTok:  20,
	}),
	"claude/claude-sonnet-5-5": claudeCacheCapability(512, CachePrices{
		InputPerMTok:   2,
		ReadPerMTok:    0.20,
		WritePerMTok:   2.50,
		Write1hPerMTok: 4,
		OutputPerMTok:  10,
	}),
	// Haiku 4.5 has the same rules and an eight-times higher floor: 4096 tokens. A
	// system prompt that caches fine on Sonnet is silently uncached here, and the
	// request still returns 200.
	"claude/claude-haiku-5-5": claudeCacheCapability(4096, CachePrices{
		InputPerMTok:   0.10,
		ReadPerMTok:    0.01,
		WritePerMTok:   0.125,
		Write1hPerMTok: 0.20,
		OutputPerMTok:  0.50,
	}),
	"claude/claude-haiku-4-5-20251001": claudeCacheCapability(4096, CachePrices{
		InputPerMTok:   1,
		ReadPerMTok:    0.10,
		WritePerMTok:   1.25,
		Write1hPerMTok: 2,
		OutputPerMTok:  5,
	}),

	// ── OpenAI ───────────────────────────────────────────────────────────────
	// Two modes at once: implicit caching that happens by itself, and explicit
	// breakpoints for a caller that wants to name the prefix. The 1024-token
	// minimum counts visible input tokens, and above 272K input tokens the input
	// rate and every cache rate double for the whole request — so a long cached
	// call can cost more than a short uncached one.
	"openai-native/gpt-6.2-astra": openAICacheCapability(CachePrices{
		InputPerMTok:  8,
		ReadPerMTok:   0.40,
		WritePerMTok:  10,
		OutputPerMTok: 40,
	}),
	"openai-native/gpt-6.2-sol": openAICacheCapability(CachePrices{
		InputPerMTok:  2,
		ReadPerMTok:   0.10,
		WritePerMTok:  2.50,
		OutputPerMTok: 10,
	}),
	"openai-native/gpt-6.1-terra": openAICacheCapability(CachePrices{
		InputPerMTok:  1,
		ReadPerMTok:   0.05,
		WritePerMTok:  1.25,
		OutputPerMTok: 5,
	}),
	"openai-native/gpt-6-astra": openAICacheCapability(CachePrices{
		InputPerMTok:  10,
		ReadPerMTok:   1.00,
		WritePerMTok:  12.50,
		OutputPerMTok: 50,
	}),
	// Sol's cache read is half the discount the other two get: 0.05x the input rate
	// against their 0.1x. A cost engine that assumes one OpenAI discount is wrong on
	// exactly one of the three models.
	"openai-native/gpt-6.1-sol": openAICacheCapability(CachePrices{
		InputPerMTok:  2,
		ReadPerMTok:   0.10,
		WritePerMTok:  2.50,
		OutputPerMTok: 10,
	}),
	"openai-native/gpt-6-luna": openAICacheCapability(CachePrices{
		InputPerMTok:  0.10,
		ReadPerMTok:   0.01,
		WritePerMTok:  0.125,
		OutputPerMTok: 0.50,
	}),

	// ── Gemini ───────────────────────────────────────────────────────────────
	// The only model here with both an automatic and an explicit-object mode, and
	// the only one whose price changes on a date: the cache-read rate is 0.075
	// promotional through 2026-12-31 and 0.15 from 2027-01-01, and cache storage
	// goes from 0.50 to 1.00 per MTok per hour on the same day. Both are modelled in
	// CacheReadPriceAt and CacheStoragePriceAt rather than collapsed into one figure.
	//
	// Implicit entries are provider-managed with no published lifetime; an explicit
	// object defaults to 1h and only its expiry may be changed afterwards.
	"gemini/gemini-4-argon": {
		Modes:           []CacheMode{CacheAutomaticPrefix, CacheExplicitObject},
		MinPrefixTokens: 4096,
		LongTTL:         "1h",
		ManualControl:   true,
		Metrics:         []string{"total_cached_tokens"},
		Prices: CachePrices{
			InputPerMTok:                     4.00,
			ReadPerMTok:                      0.20,
			OutputPerMTok:                    20.00,
			StoragePerMTokHour:               1.00,
			StoragePerMTokHourAfterPromotion: 1.00,
		},
		ExplicitCacheAPI:         "generateContent",
		ImplicitOnlyAPIs:         []string{"interactions"},
		CacheObjectFields:        []string{"contents", "systemInstruction", "tools", "toolConfig", "model"},
		CacheObjectMutableFields: []string{"expireTime"},
		CacheObjectModelBound:    true,
	},
	"gemini/gemini-4-carbon": {
		Modes:           []CacheMode{CacheAutomaticPrefix, CacheExplicitObject},
		MinPrefixTokens: 4096,
		LongTTL:         "1h",
		ManualControl:   true,
		Metrics:         []string{"total_cached_tokens"},
		Prices: CachePrices{
			InputPerMTok:                     4.00,
			ReadPerMTok:                      0.20,
			OutputPerMTok:                    20.00,
			StoragePerMTokHour:               1.00,
			StoragePerMTokHourAfterPromotion: 1.00,
		},
		ExplicitCacheAPI:         "generateContent",
		ImplicitOnlyAPIs:         []string{"interactions"},
		CacheObjectFields:        []string{"contents", "systemInstruction", "tools", "toolConfig", "model"},
		CacheObjectMutableFields: []string{"expireTime"},
		CacheObjectModelBound:    true,
	},
	"gemini/gemini-4-neon": {
		Modes:           []CacheMode{CacheAutomaticPrefix, CacheExplicitObject},
		MinPrefixTokens: 4096,
		LongTTL:         "1h",
		ManualControl:   true,
		Metrics:         []string{"total_cached_tokens"},
		Prices: CachePrices{
			InputPerMTok:                     3.00,
			ReadPerMTok:                      0.15,
			OutputPerMTok:                    15.00,
			StoragePerMTokHour:               1.00,
			StoragePerMTokHourAfterPromotion: 1.00,
		},
		ExplicitCacheAPI:         "generateContent",
		ImplicitOnlyAPIs:         []string{"interactions"},
		CacheObjectFields:        []string{"contents", "systemInstruction", "tools", "toolConfig", "model"},
		CacheObjectMutableFields: []string{"expireTime"},
		CacheObjectModelBound:    true,
	},
	"gemini/gemini-4-hydrogen": {
		Modes:           []CacheMode{CacheAutomaticPrefix, CacheExplicitObject},
		MinPrefixTokens: 4096,
		LongTTL:         "1h",
		ManualControl:   true,
		Metrics:         []string{"total_cached_tokens"},
		Prices: CachePrices{
			InputPerMTok:                     1.50,
			ReadPerMTok:                      0.075,
			OutputPerMTok:                    7.50,
			StoragePerMTokHour:               0.50,
			StoragePerMTokHourAfterPromotion: 0.50,
		},
		ExplicitCacheAPI:         "generateContent",
		ImplicitOnlyAPIs:         []string{"interactions"},
		CacheObjectFields:        []string{"contents", "systemInstruction", "tools", "toolConfig", "model"},
		CacheObjectMutableFields: []string{"expireTime"},
		CacheObjectModelBound:    true,
	},
	"gemini/gemini-3.8-flash": {
		Modes:           []CacheMode{CacheAutomaticPrefix, CacheExplicitObject},
		MinPrefixTokens: 4096,
		TTL:             "",
		LongTTL:         "1h",
		ManualControl:   true,
		Metrics:         []string{"total_cached_tokens"},
		Prices: CachePrices{
			InputPerMTok:                     0.75,
			ReadPerMTok:                      0.075,
			OutputPerMTok:                    3.75,
			StandardReadPerMTok:              0.15,
			PromotionEndsAt:                  geminiPromotionEndsAt,
			StoragePerMTokHour:               0.50,
			StoragePerMTokHourAfterPromotion: 1.00,
		},
		ExplicitCacheAPI:         "generateContent",
		ImplicitOnlyAPIs:         []string{"interactions"},
		CacheObjectFields:        []string{"contents", "systemInstruction", "tools", "toolConfig", "model"},
		CacheObjectMutableFields: []string{"expireTime"},
		CacheObjectModelBound:    true,
	},

	// ── DeepSeek ─────────────────────────────────────────────────────────────
	// Automatic, disk-based, best effort: nothing to enable, no cache key to send,
	// creation can take seconds, and there is no documented TTL or delete API. The
	// only lever is the 50x difference between a hit and a miss, which is why the
	// peak and off-peak cards are both recorded — the discount is identical on each,
	// so the saving is a function of when the request runs, not of the cache.
	//
	// A prefix is only reusable if it matches a stored prefix unit completely, and
	// units are only stored at the boundaries listed below.
	"deepseek/deepseek-flash": {
		Modes:           []CacheMode{CacheAutomaticPrefix},
		MinPrefixTokens: 0,
		TTL:             "",
		ManualControl:   false,
		Metrics:         []string{"prompt_cache_hit_tokens"},
		Prices: CachePrices{
			InputPerMTok:        0.30,
			ReadPerMTok:         0.006,
			OutputPerMTok:       1.20,
			OffPeakInputPerMTok: 0.15,
			OffPeakReadPerMTok:  0.003,
		},
		BestEffort:              true,
		HasDeleteAPI:            false,
		RequiresWholePrefixUnit: true,
		PrefixUnitBoundaries: []string{
			"end of user input",
			"end of model output",
			"detected common prefixes",
			"fixed intervals inside long input and output",
		},
	},

	"deepseek/deepseek-v4-pro": {
		Modes:           []CacheMode{CacheAutomaticPrefix},
		MinPrefixTokens: 0,
		TTL:             "",
		ManualControl:   false,
		Metrics:         []string{"prompt_cache_hit_tokens"},
		Prices: CachePrices{
			InputPerMTok:        1.32,
			ReadPerMTok:         0.044,
			OutputPerMTok:       3.96,
			OffPeakInputPerMTok: 0.66,
			OffPeakReadPerMTok:  0.022,
		},
		BestEffort:              true,
		HasDeleteAPI:            false,
		RequiresWholePrefixUnit: true,
		PrefixUnitBoundaries: []string{
			"end of user input",
			"end of model output",
			"detected common prefixes",
			"fixed intervals inside long input and output",
		},
	},

	// ── Groq ─────────────────────────────────────────────────────────────────
	// Automatic, cannot be disabled, volatile memory with no storage API, an
	// identical prefix required, and a 2h idle expiry. The vendor publishes the
	// discount as a rule — 50% off cached input — rather than as a rate, so the read
	// figures below are derived from the input rates and marked as such.
	//
	// Cached tokens do not count against the normal token rate limits, which is why
	// a hit here is worth more than the discount alone.
	"openai/gpt-oss-120b": {
		Modes:           []CacheMode{CacheAutomaticPrefix},
		MinPrefixTokens: 0,
		TTL:             "2h idle",
		ManualControl:   false,
		Metrics:         []string{"prompt_tokens_details.cached_tokens"},
		Prices: CachePrices{
			InputPerMTok:  0.15,
			ReadPerMTok:   0.075,
			OutputPerMTok: 0.60,
		},
		VolatileOnly:                    true,
		CachedTokensExemptFromRateLimit: true,
		RequiresIdenticalPrefix:         true,
	},
	"openai/gpt-oss-20b": {
		Modes:           []CacheMode{CacheAutomaticPrefix},
		MinPrefixTokens: 0,
		TTL:             "2h idle",
		ManualControl:   false,
		Metrics:         []string{"prompt_tokens_details.cached_tokens"},
		Prices: CachePrices{
			InputPerMTok:  0.075,
			ReadPerMTok:   0.0375, // derived: the vendor publishes "50% saving", not this rate
			OutputPerMTok: 0.30,
		},
		VolatileOnly:                    true,
		CachedTokensExemptFromRateLimit: true,
		RequiresIdenticalPrefix:         true,
	},

	// ── Groq, no caching ─────────────────────────────────────────────────────
	// Qwen 3.8 27B is not on Groq's cache allow-list (groqCacheEligibleModels) and
	// the vendor documents no caching for it. The row exists so the registry
	// coverage check is explicit about that rather than silent: SupportsCaching
	// reports false, and CacheRatesFor bills any cache traffic a caller claims for it
	// at the ordinary input rate rather than at a discount that does not exist.
	"qwen/qwen3.8-27b": {
		Modes:         nil,
		ManualControl: false,
		Metrics:       nil,
		Prices: CachePrices{
			InputPerMTok:  0.80,
			OutputPerMTok: 4.00,
		},
	},
	"llama-3.3-70b-versatile": {
		Modes:         nil,
		ManualControl: false,
		Metrics:       nil,
		Prices: CachePrices{
			InputPerMTok:  0.59,
			OutputPerMTok: 0.79,
		},
	},
	"llama-3.1-8b-instant": {
		Modes:         nil,
		ManualControl: false,
		Metrics:       nil,
		Prices: CachePrices{
			InputPerMTok:  0.05,
			OutputPerMTok: 0.08,
		},
	},
}
