// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"strings"

	"go-aethel/provider"
)

// ═══════════════════════════════════════════════════════════════════════════
// REASONING ADAPTERS
// ═══════════════════════════════════════════════════════════════════════════
//
// These functions translate the interface's one reasoning vocabulary into the
// request shape each vendor expects. They are the ONLY place a dialect is encoded.
//
// They used to branch on the model name directly, and that cost real correctness:
// the family checks drifted from the vendor documentation and nobody noticed.
// Recording the defects that were found here, because each one is a class of bug a
// name-matching adapter produces:
//
//   - Claude Fable 5.1 received an effort but no `thinking` object at all, so the
//     field the model actually requires was simply absent.
//   - Claude Haiku 4.5 received `output_config.effort`, which it does not have. It
//     uses a token budget, and no effort ladder exists for it.
//   - Sonnet's accepted list was missing `xhigh`, so an operator choosing it was
//     silently downgraded.
//   - Opus and Sonnet had their documented defaults swapped.
//   - GPT-OSS was sent `reasoning_format`, which Groq does not support for that
//     model; it takes `include_reasoning`.
//   - DeepSeek's `low` was raised to `high`, discarding the operator's choice.
//
// None of those are possible from the matrix, because the matrix is data and the
// tests assert it against the vendor rules.

// applyReasoningOptions encodes the reasoning request for the model's dialect.
//
// An unknown model produces no fields: sending a plausible-looking guess to a
// vendor that never agreed to accept it is worse than sending nothing.
func applyReasoningOptions(payload map[string]interface{}, modelID string, request ChatRequest) {
	dialect, ok := provider.ReasoningDialectFor(modelID)
	if !ok {
		return
	}

	level, _, ok := provider.NormalizeReasoningLevel(modelID, provider.ReasoningLevel(request.ReasoningEffort))
	if !ok {
		return
	}

	// Tool calling can constrain the reasoning level. Luna supports function calling
	// on Chat Completions, but only with reasoning switched off, so asking for both is
	// a request the vendor rejects. Tools win: a tool loop that cannot call tools is
	// useless, whereas one that reasons less still does the work.
	if request.UseTools {
		if constraint, known := provider.ToolCallingConstraintFor(modelID); known && constraint.ForcesNoReasoning {
			level = provider.ReasoningNone
		}
	}

	switch dialect {
	// ── Gemini ────────────────────────────────────────────────────────────────
	// Exactly low | medium | high. "minimal" is rejected by the vendor rather than
	// clamped, so the matrix never lets it through.
	case provider.DialectGeminiLevel:
		payload["reasoning_effort"] = string(level)

	// ── OpenAI ────────────────────────────────────────────────────────────────
	// reasoning.effort on the Responses API. Astra has no provider default, and the
	// matrix leaves its Default empty so a caller cannot rely on one existing.
	case provider.DialectOpenAIEffort:
		payload["reasoning_effort"] = string(level)

	// ── Groq: GPT-OSS ─────────────────────────────────────────────────────────
	// This model does NOT accept reasoning_format. Visibility is carried by
	// include_reasoning instead — sending the other field is silently ignored at
	// best and rejected at worst.
	case provider.DialectGroqInclude:
		payload["reasoning_effort"] = string(level)
		payload["include_reasoning"] = reasoningVisibility(request) != "hidden"

	// ── Groq: Qwen ────────────────────────────────────────────────────────────
	// This one DOES take reasoning_format. "raw" is illegal together with tool
	// calling or structured JSON, and "hidden" is the production default because
	// parsed reasoning in a tool loop is noise the operator did not ask for.
	case provider.DialectGroqFormat:
		switch {
		case reasoningVisibility(request) == "hidden":
			payload["reasoning_format"] = "hidden"
		case request.UseTools || request.StructuredJSON || reasoningVisibility(request) == "raw":
			// "raw" is refused by the vendor whenever tools or structured JSON are in
			// play, so it is downgraded here rather than sent and rejected.
			payload["reasoning_format"] = "parsed"
		default:
			payload["reasoning_format"] = "hidden"
		}
		payload["reasoning_effort"] = string(level)

	// ── DeepSeek ──────────────────────────────────────────────────────────────
	case provider.DialectDeepSeekEffort:
		applyDeepSeekReasoningOptions(payload, modelID, request)

	// Adaptive Claude and the Haiku budget dialect are encoded by the Claude
	// adapter, which owns the thinking object.
	case provider.DialectClaudeAdaptive, provider.DialectClaudeBudget:
		return
	}
}

// applyClaudeReasoningOptions encodes the Claude thinking object.
//
// It returns false when the model has no Claude dialect, which the caller uses to
// decide whether a Claude-specific request path applies at all.
func applyClaudeReasoningOptions(payload map[string]interface{}, modelID string, request ChatRequest) bool {
	capability, ok := provider.ReasoningCapabilityFor(modelID)
	if !ok {
		return false
	}

	switch capability.Dialect {
	// ── Haiku 4.5: no effort enum, only a token budget ────────────────────────
	//
	// Handing this model low/medium/high would be invented semantics, so it gets
	// the classic extended-thinking form instead. Thinking is simply left off when
	// nothing is requested, because the model runs normally without it.
	case provider.DialectClaudeBudget:
		level, _, _ := provider.NormalizeReasoningLevel(modelID, provider.ReasoningLevel(request.ReasoningEffort))
		if level == provider.ReasoningNone {
			return true
		}
		budget, legal := provider.ThinkingBudget(modelID, request.ThinkingBudgetTokens, request.MaxTokens)
		if !legal {
			// No budget fits under max_tokens, so thinking cannot be enabled. The
			// request still proceeds: refusing to answer would be worse than
			// answering without extended thinking.
			return true
		}
		payload["thinking"] = map[string]interface{}{
			"type":          "enabled",
			"budget_tokens": budget,
		}
		return true

	// ── Adaptive thinking ─────────────────────────────────────────────────────
	//
	// Fable, Opus and Sonnet cannot switch thinking off: both "disabled" and the
	// legacy enabled+budget_tokens form return HTTP 400. A request for "none" is
	// therefore raised to the model's lowest supported level by the matrix, never
	// sent as a disable directive.
	case provider.DialectClaudeAdaptive:
		level, _, ok := provider.NormalizeReasoningLevel(modelID, provider.ReasoningLevel(request.ReasoningEffort))
		if !ok {
			return false
		}

		// between_tools suppresses up-front thinking and only thinks between tool
		// calls. It is legal with low/medium/high and returns HTTP 400 alongside
		// xhigh or max, so the level is normalised against the mode's own window.
		if strings.EqualFold(strings.TrimSpace(request.ThinkingMode), "between_tools") {
			modeLevel, allowed := provider.NormalizeBetweenTools(modelID, provider.ReasoningLevel(request.ReasoningEffort))
			if allowed {
				payload["thinking"] = map[string]interface{}{"type": "between_tools"}
				payload["output_config"] = map[string]interface{}{"effort": string(modeLevel)}
				return true
			}
			// The model has no between_tools window; fall through to adaptive rather
			// than dropping the reasoning setting entirely.
		}

		payload["thinking"] = map[string]interface{}{"type": "adaptive"}
		payload["output_config"] = map[string]interface{}{"effort": string(level)}
		return true
	}

	return false
}

// applyDeepSeekReasoningOptions encodes DeepSeek's effort plus thinking type.
//
// DeepSeek publishes a compatibility table for the levels it does not accept
// natively, and the matrix applies it. The previous hand-written version raised
// every non-maximum level to "high", so an operator asking for "low" received
// "high" without being told.
//
// Note for the agent loop: while tools are in the request, DeepSeek requires every
// earlier reasoning_content to be sent back in full or it answers HTTP 400. That
// invariant lives in the message path, not here.
func applyDeepSeekReasoningOptions(payload map[string]interface{}, modelID string, request ChatRequest) {
	level, _, ok := provider.NormalizeReasoningLevel(modelID, provider.ReasoningLevel(request.ReasoningEffort))
	if !ok {
		return
	}

	if level == provider.ReasoningNone {
		payload["thinking"] = map[string]interface{}{"type": "disabled"}
		delete(payload, "reasoning_effort")
		return
	}

	payload["thinking"] = map[string]interface{}{"type": "enabled"}
	payload["reasoning_effort"] = string(level)
}

// reasoningVisibility normalises the visibility field. Absent means hidden: the
// interface does not show raw chain-of-thought unless the operator asks for it.
func reasoningVisibility(request ChatRequest) string {
	visibility := strings.ToLower(strings.TrimSpace(request.ReasoningVisibility))
	if visibility == "" {
		return "hidden"
	}
	return visibility
}
