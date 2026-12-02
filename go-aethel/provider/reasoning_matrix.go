// STATUS: DIAMANT VGT SUPREME
package provider

import (
	"strings"
	"sync"
)

// ═══════════════════════════════════════════════════════════════════════════
// REASONING CAPABILITY MATRIX
// ═══════════════════════════════════════════════════════════════════════════
//
// Every vendor invented its own way of saying "think harder", and they disagree
// about almost everything: the vocabulary, the default, whether thinking can be
// switched off at all, and which knob carries the setting.
//
//   Claude Fable/Opus   thinking:{type:"adaptive"} + output_config.effort
//   Claude Haiku        thinking:{type:"enabled",budget_tokens:N} — no enum at all
//   OpenAI              reasoning.effort (+ a separate reasoning.mode axis)
//   DeepSeek            reasoning_effort + optional thinking.type
//   Gemini              generationConfig.thinkingConfig.thinkingLevel
//   Groq Qwen           reasoning_effort + reasoning_format
//   Groq GPT-OSS        reasoning_effort + include_reasoning (NOT reasoning_format)
//
// The interface speaks ONE vocabulary. This file owns the translation. Nothing
// outside it should branch on a vendor name to decide what a reasoning level means.
//
// The two rules that keep this honest:
//
//   1. A model's Level set is what the vendor actually accepts — not a tidied-up
//      ladder. Haiku 4.5 gets no effort levels because it has none. Inventing
//      low/medium/high for it would look consistent and be a lie.
//   2. Normalisation may only move a request to a level the vendor accepts.
//      It never sends a value the vendor rejects, and it never silently discards
//      an operator's intent without reporting that it did.

// ReasoningLevel is the provider-independent reasoning vocabulary.
type ReasoningLevel string

const (
	ReasoningNone    ReasoningLevel = "none"
	ReasoningMinimal ReasoningLevel = "minimal"
	ReasoningLow     ReasoningLevel = "low"
	ReasoningMedium  ReasoningLevel = "medium"
	ReasoningHigh    ReasoningLevel = "high"
	ReasoningXHigh   ReasoningLevel = "xhigh"
	ReasoningMax     ReasoningLevel = "max"
	ReasoningUltra   ReasoningLevel = "ultra"
)

// ReasoningDialect names the request shape a vendor expects. It is the only thing
// the adapters are allowed to switch on.
type ReasoningDialect string

const (
	// DialectClaudeAdaptive: thinking adaptive + output_config.effort.
	// Cannot be disabled at all.
	DialectClaudeAdaptive ReasoningDialect = "claude-adaptive"
	// DialectClaudeBetweenTools: like adaptive, but up-front thinking is off and
	// thinking happens only between tool calls. Only low/medium/high are legal.
	DialectClaudeBetweenTools ReasoningDialect = "claude-between-tools"
	// DialectClaudeBudget: thinking enabled + budget_tokens. No effort enum.
	DialectClaudeBudget ReasoningDialect = "claude-budget"
	// DialectOpenAIEffort: reasoning.effort, with a separate reasoning.mode axis.
	DialectOpenAIEffort ReasoningDialect = "openai-effort"
	// DialectDeepSeekEffort: reasoning_effort + optional thinking.type.
	DialectDeepSeekEffort ReasoningDialect = "deepseek-effort"
	// DialectGeminiLevel: generationConfig.thinkingConfig.thinkingLevel.
	DialectGeminiLevel ReasoningDialect = "gemini-level"
	// DialectGroqFormat: reasoning_effort + reasoning_format.
	DialectGroqFormat ReasoningDialect = "groq-format"
	// DialectGroqInclude: reasoning_effort + include_reasoning.
	DialectGroqInclude ReasoningDialect = "groq-include"
	// DialectNone: standard chat completion with no vendor reasoning parameters.
	DialectNone ReasoningDialect = "none"
)

// ReasoningCapability is one row of the matrix.
type ReasoningCapability struct {
	Dialect ReasoningDialect
	// Levels is exactly what the vendor accepts. Empty means the model has no
	// effort vocabulary and is driven by BudgetTokens instead.
	Levels []ReasoningLevel
	// Default is the level the vendor uses when the caller sends nothing. Empty
	// means the vendor has no default and the caller must choose.
	Default ReasoningLevel
	// CanDisable reports whether thinking can be switched off. Where it is false,
	// a request for "none" is raised to the model's lowest supported level rather
	// than sent, because sending a disabled-thinking directive returns HTTP 400.
	CanDisable bool
	// BetweenToolsLevels lists the levels legal together with the between_tools
	// mode. Empty means the mode is unavailable on this model.
	BetweenToolsLevels []ReasoningLevel
	// BudgetTokens is the thinking budget used for the budget dialect. It must be
	// at least MinBudgetTokens and below the request's max_tokens.
	BudgetTokens int
	// MinBudgetTokens is the vendor's floor for a thinking budget.
	MinBudgetTokens int
	// SupportsProMode reports the separate OpenAI reasoning.mode axis, which is
	// NOT an effort level and must not be folded into one.
	SupportsProMode bool

	// ToolCallingNeedsResponsesAPI reports that this model cannot combine tool
	// calling with reasoning on the Chat Completions endpoint at all. Astra and Sol
	// require the Responses API for that combination, and because neither can switch
	// thinking off, no legal Chat Completions request carries tools for them.
	ToolCallingNeedsResponsesAPI bool

	// ToolCallingForcesNoReasoning reports that this model can use tools on Chat
	// Completions, but only with reasoning switched off. Luna is the case: tool
	// calling works there, reasoning alongside it does not.
	ToolCallingForcesNoReasoning bool
}

// ToolCallingConstraint describes what a model requires when tools are in the request.
type ToolCallingConstraint struct {
	// NeedsResponsesAPI is true when no legal Chat Completions request carries tools.
	NeedsResponsesAPI bool
	// ForcesNoReasoning is true when tools require reasoning to be switched off.
	ForcesNoReasoning bool
}

// ToolCallingConstraintFor reports how a model must be called when tools are present.
//
// The constraint is modelled rather than handled at the call site because getting it
// wrong is silent from the outside: the vendor answers HTTP 400 and the operator sees
// a failed turn with no indication that the model and the endpoint disagree.
func ToolCallingConstraintFor(modelID string) (ToolCallingConstraint, bool) {
	capability, ok := ReasoningCapabilityFor(modelID)
	if !ok {
		return ToolCallingConstraint{}, false
	}
	return ToolCallingConstraint{
		NeedsResponsesAPI: capability.ToolCallingNeedsResponsesAPI,
		ForcesNoReasoning: capability.ToolCallingForcesNoReasoning,
	}, true
}

// minimumThinkingBudget is Anthropic's documented floor for thinking.budget_tokens.
const minimumThinkingBudget = 1024

// reasoningMatrix maps a registry model ID to its capability row.
//
// This is data, and it is the single place a vendor's reasoning vocabulary is
// described. Every entry was checked against the vendor's own documentation; where
// a vendor has no default, Default is left empty on purpose rather than filled with
// a plausible-looking guess.
var reasoningMatrix = map[string]ReasoningCapability{
	// ── Claude ────────────────────────────────────────────────────────────────
	// Fable and Opus cannot turn thinking off: "disabled" and the legacy
	// enabled+budget_tokens form both return HTTP 400 on these models.
	"claude/claude-fable-5-2": {
		Dialect:    DialectClaudeAdaptive,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:    ReasoningHigh,
		CanDisable: false,
	},
	"claude/claude-fable-5-1": {
		Dialect:    DialectClaudeAdaptive,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:    ReasoningHigh,
		CanDisable: false,
	},
	"claude/claude-haiku-5-5": {
		Dialect:    DialectClaudeAdaptive,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh},
		Default:    ReasoningMedium,
		CanDisable: false,
	},
	"claude/claude-opus-5-5": {
		Dialect:    DialectClaudeAdaptive,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:    ReasoningMedium,
		CanDisable: false,
	},
	// Sonnet adds between_tools, which suppresses up-front thinking and only thinks
	// between tool calls. It is legal with low/medium/high and returns HTTP 400 with
	// xhigh or max — so the mode and the level are not independent.
	"claude/claude-sonnet-5-5": {
		Dialect:            DialectClaudeAdaptive,
		Levels:             []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:            ReasoningHigh,
		CanDisable:         false,
		BetweenToolsLevels: []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh},
	},
	// Haiku 4.5 has no effort enum whatsoever. It still uses classic extended
	// thinking with an explicit token budget, and adaptive thinking is unsupported.
	// Levels is therefore empty: any effort ladder here would be invented.
	"claude/claude-haiku-4-5-20251001": {
		Dialect:         DialectClaudeBudget,
		Levels:          nil,
		Default:         ReasoningNone,
		CanDisable:      true,
		BudgetTokens:    8192,
		MinBudgetTokens: minimumThinkingBudget,
	},

	// ── OpenAI ────────────────────────────────────────────────────────────────
	"openai-native/gpt-6.2-astra": {
		Dialect:                      DialectOpenAIEffort,
		Levels:                       []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:                      "",
		CanDisable:                   false,
		SupportsProMode:              true,
		ToolCallingNeedsResponsesAPI: true,
	},
	"openai-native/gpt-6.2-sol": {
		Dialect:                      DialectOpenAIEffort,
		Levels:                       []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:                      ReasoningMedium,
		CanDisable:                   false,
		SupportsProMode:              true,
		ToolCallingNeedsResponsesAPI: true,
	},
	"openai-native/gpt-6.1-terra": {
		Dialect:                      DialectOpenAIEffort,
		Levels:                       []ReasoningLevel{ReasoningNone, ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:                      ReasoningMedium,
		CanDisable:                   true,
		SupportsProMode:              true,
		ToolCallingForcesNoReasoning: true,
	},
	// Astra has no default: the caller must state an effort explicitly.
	"openai-native/gpt-6-astra": {
		Dialect:         DialectOpenAIEffort,
		Levels:          []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:         "",
		CanDisable:      false,
		SupportsProMode: true,
		// Neither Astra nor Sol can switch thinking off, and tool calling with
		// reasoning requires the Responses API. On Chat Completions there is
		// therefore no legal request at all that carries tools.
		ToolCallingNeedsResponsesAPI: true,
	},
	// Sol forbids none and minimal outright.
	"openai-native/gpt-6.1-sol": {
		Dialect:                      DialectOpenAIEffort,
		Levels:                       []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:                      ReasoningMedium,
		CanDisable:                   false,
		SupportsProMode:              true,
		ToolCallingNeedsResponsesAPI: true,
	},
	"openai-native/gpt-6-luna": {
		Dialect:         DialectOpenAIEffort,
		Levels:          []ReasoningLevel{ReasoningNone, ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh, ReasoningMax},
		Default:         ReasoningMedium,
		CanDisable:      true,
		SupportsProMode: true,
		// Luna does support function calling on Chat Completions, but only with
		// reasoning switched off. Asking for both is the combination the vendor
		// rejects, so tools force the level to none.
		ToolCallingForcesNoReasoning: true,
	},

	// ── DeepSeek ──────────────────────────────────────────────────────────────
	// Thinking is on by default at "high". The vendor publishes an explicit
	// compatibility table for levels it does not accept natively, which is what
	// NormalizeReasoningLevel applies below.
	"deepseek/deepseek-flash": {
		Dialect:    DialectDeepSeekEffort,
		Levels:     []ReasoningLevel{ReasoningNone, ReasoningLow, ReasoningHigh, ReasoningMax},
		Default:    ReasoningHigh,
		CanDisable: true,
	},
	"deepseek/deepseek-v4-pro": {
		Dialect:    DialectDeepSeekEffort,
		Levels:     []ReasoningLevel{ReasoningNone, ReasoningLow, ReasoningHigh, ReasoningMax},
		Default:    ReasoningHigh,
		CanDisable: true,
	},

	// ── Gemini ────────────────────────────────────────────────────────────────
	"gemini/gemini-4-argon": {
		Dialect:    DialectGeminiLevel,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh},
		Default:    ReasoningMedium,
		CanDisable: false,
	},
	"gemini/gemini-4-carbon": {
		Dialect:    DialectGeminiLevel,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh},
		Default:    ReasoningHigh,
		CanDisable: false,
	},
	"gemini/gemini-4-neon": {
		Dialect:    DialectGeminiLevel,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh, ReasoningXHigh},
		Default:    ReasoningHigh,
		CanDisable: false,
	},
	"gemini/gemini-4-hydrogen": {
		Dialect:    DialectGeminiLevel,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh},
		Default:    ReasoningMedium,
		CanDisable: false,
	},
	// Exactly three levels. "minimal" is rejected with an error rather than
	// clamped, and there is no thinking-off.
	"gemini/gemini-3.8-flash": {
		Dialect:    DialectGeminiLevel,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh},
		Default:    ReasoningMedium,
		CanDisable: false,
	},

	// ── Groq ──────────────────────────────────────────────────────────────────
	// Qwen's "default" and "none" are mode switches, not depth: none is instruct
	// mode, default turns thinking on. The three depths sit alongside them.
	"qwen/qwen3.8-27b": {
		Dialect:    DialectGroqFormat,
		Levels:     []ReasoningLevel{ReasoningNone, "default", ReasoningLow, ReasoningMedium, ReasoningHigh},
		Default:    ReasoningNone,
		CanDisable: true,
	},
	// GPT-OSS on Groq does not support reasoning_format at all; visibility is
	// carried by include_reasoning instead.
	"openai/gpt-oss-120b": {
		Dialect:    DialectGroqInclude,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh},
		Default:    ReasoningMedium,
		CanDisable: false,
	},
	"openai/gpt-oss-20b": {
		Dialect:    DialectGroqInclude,
		Levels:     []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh},
		Default:    ReasoningMedium,
		CanDisable: false,
	},
	"llama-3.3-70b-versatile": {
		Dialect:    DialectNone,
		Levels:     nil,
		Default:    ReasoningNone,
		CanDisable: true,
	},
	"llama-3.1-8b-instant": {
		Dialect:    DialectNone,
		Levels:     nil,
		Default:    ReasoningNone,
		CanDisable: true,
	},
}

// deepSeekCompatibility is DeepSeek's published mapping for levels it does not
// accept natively. Applying it is strictly better than sending a value the API
// rejects, and better than dropping the operator's intent silently.
var deepSeekCompatibility = map[ReasoningLevel]ReasoningLevel{
	ReasoningMinimal: ReasoningLow,
	ReasoningLow:     ReasoningLow,
	ReasoningMedium:  ReasoningHigh,
	ReasoningHigh:    ReasoningHigh,
	ReasoningXHigh:   ReasoningHigh,
	ReasoningMax:     ReasoningMax,
	ReasoningUltra:   ReasoningMax,
}

// ReasoningCapabilityFor returns the matrix row for a model.
//
// Two ID forms reach this function and both must resolve:
//
//	the registry ID      "claude/claude-opus-5-5"   (from ModelSpec, from the UI)
//	the vendor model ID  "claude-opus-5-5"          (what the transport actually sends)
//
// The second form is not hypothetical. chat_handlers.go resolves the transport model
// by stripping the provider prefix and then passes THAT to the reasoning adapters, so
// a lookup that only matched the registry form would silently return no capability and
// every model would fall through to "send no reasoning fields at all". Matching on the
// final path segment covers both forms with one rule.
func ReasoningCapabilityFor(modelID string) (ReasoningCapability, bool) {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" {
		return ReasoningCapability{}, false
	}
	if capability, ok := reasoningMatrix[id]; ok {
		return capability, true
	}
	// Match on the segment after the last slash: "vendor/name" and "name" are the
	// same model, and the matrix keys carry the vendor.
	leaf := id
	if index := strings.LastIndex(id, "/"); index >= 0 {
		leaf = id[index+1:]
	}
	if leaf == "" {
		return ReasoningCapability{}, false
	}
	// The index is built once; the matrix is static data and never mutated at runtime.
	reasoningLeafIndexOnce.Do(buildReasoningLeafIndex)
	if capability, ok := reasoningLeafIndex[leaf]; ok {
		return capability, true
	}
	return ReasoningCapability{}, false
}

var (
	reasoningLeafIndexOnce sync.Once
	reasoningLeafIndex     map[string]ReasoningCapability
)

func buildReasoningLeafIndex() {
	reasoningLeafIndex = make(map[string]ReasoningCapability, len(reasoningMatrix))
	for key, capability := range reasoningMatrix {
		leaf := key
		if index := strings.LastIndex(key, "/"); index >= 0 {
			leaf = key[index+1:]
		}
		reasoningLeafIndex[leaf] = capability
	}
}

// NormalizeReasoningLevel translates a requested level into one the model accepts.
//
// It returns the level to send and whether it differs from what was asked for, so a
// caller can tell the operator their request was adjusted instead of pretending it
// was honoured. An unknown model is reported as ok=false and the caller should send
// nothing rather than guess.
func NormalizeReasoningLevel(modelID string, requested ReasoningLevel) (level ReasoningLevel, changed bool, ok bool) {
	capability, ok := ReasoningCapabilityFor(modelID)
	if !ok {
		return "", false, false
	}
	want := ReasoningLevel(strings.ToLower(strings.TrimSpace(string(requested))))
	if want == "" {
		return capability.Default, false, true
	}
	if capability.Dialect == DialectNone {
		return ReasoningNone, want != ReasoningNone, true
	}

	// DeepSeek publishes its own mapping, so use it rather than a generic clamp:
	// it moves medium to high, which no "nearest level" rule would produce.
	if capability.Dialect == DialectDeepSeekEffort {
		if mapped, exists := deepSeekCompatibility[want]; exists {
			return mapped, mapped != want, true
		}
	}

	if containsLevel(capability.Levels, want) {
		return want, false, true
	}

	// A budget-driven model has no levels to clamp to; it either thinks or it does
	// not, and the depth is expressed by the budget.
	// A budget-driven model has no ladder to clamp to: it either thinks with a token
	// budget or it does not, and the depth is expressed by the budget itself. Anything
	// other than "none" therefore passes through as a request to think — mapping it to
	// the model default would turn every request into "off", because the default of a
	// budget model is no thinking at all.
	if len(capability.Levels) == 0 {
		if want == ReasoningNone {
			return ReasoningNone, false, true
		}
		return want, false, true
	}

	// Clamp by rank, not by position in the list.
	//
	// Clamping to the first entry is only correct when the request is *below* the
	// model's range. A request above it must clamp to the highest available level:
	// sending "max" to a model that tops out at "high" has to produce "high", and
	// returning "low" would hand the operator the least thinking after they asked
	// for the most.
	if want == ReasoningNone || reasoningRank(want) < reasoningRank(lowestLevel(capability.Levels)) {
		// Either thinking cannot be switched off, or the request is below the floor.
		// Both land on the model's lowest supported level.
		lowest := lowestLevel(capability.Levels)
		return lowest, lowest != want, true
	}
	if reasoningRank(want) > reasoningRank(highestLevel(capability.Levels)) {
		highest := highestLevel(capability.Levels)
		return highest, highest != want, true
	}

	// The request sits inside the range but on a level this model does not offer
	// (a gap in the ladder). The provider's own default is the safest landing spot.
	if capability.Default != "" && containsLevel(capability.Levels, capability.Default) {
		return capability.Default, true, true
	}
	return nearestLevel(capability.Levels, want), true, true
}

// reasoningRank orders the levels by depth. "default" is a Qwen mode switch rather
// than a depth, so it ranks with the middle rather than at either end.
func reasoningRank(level ReasoningLevel) int {
	switch level {
	case ReasoningNone:
		return 0
	case ReasoningMinimal:
		return 1
	case ReasoningLow:
		return 2
	case "default", ReasoningMedium:
		return 3
	case ReasoningHigh:
		return 4
	case ReasoningXHigh:
		return 5
	case ReasoningMax:
		return 6
	case ReasoningUltra:
		return 7
	}
	return -1
}

// nearestLevel returns the level whose rank is closest to the requested one,
// preferring the deeper option when two are equally close.
func nearestLevel(levels []ReasoningLevel, want ReasoningLevel) ReasoningLevel {
	wantRank := reasoningRank(want)
	best := levels[0]
	bestDistance := -1
	for _, level := range levels {
		distance := reasoningRank(level) - wantRank
		if distance < 0 {
			distance = -distance
		}
		if bestDistance < 0 || distance < bestDistance ||
			(distance == bestDistance && reasoningRank(level) > reasoningRank(best)) {
			best = level
			bestDistance = distance
		}
	}
	return best
}

// highestLevel returns the deepest level the model accepts.
func highestLevel(levels []ReasoningLevel) ReasoningLevel {
	best := ReasoningLevel("")
	for _, level := range levels {
		if best == "" || reasoningRank(level) > reasoningRank(best) {
			best = level
		}
	}
	return best
}
