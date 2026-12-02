package handlers

// STATUS: DIAMANT VGT SUPREME

import (
	"strings"
	"testing"
)

func TestParseInternalSSESeparatesModelAssessmentFromMetadata(t *testing.T) {
	input := strings.Join([]string{
		"data: [[THINKING]]:private",
		"",
		"data: {\"severity\":\"high\",\"confidence\":80,",
		"",
		"data: \"summary\":\"Signal[VGT_NL]summary\",\"rationale\":\"Reason\",\"uncertainties\":[],\"recommended_actions\":[]}",
		"",
		"data: [[USAGE]]:{\"tokens\":10}",
	}, "\n")
	result, err := parseInternalSSE(input)
	if err != nil {
		t.Fatalf("parse internal SSE: %v", err)
	}
	if strings.Contains(result, "THINKING") || strings.Contains(result, "USAGE") || !strings.Contains(result, "Signal\nsummary") {
		t.Fatalf("SSE assessment separation failed: %q", result)
	}
	if _, err := alertAssessmentJSON(result); err != nil {
		t.Fatalf("extract assessment JSON: %v", err)
	}
}

func TestParseInternalSSERejectsProviderErrors(t *testing.T) {
	if _, err := parseInternalSSE("data: [SYSTEM ERROR]: provider unavailable\n\n"); err == nil {
		t.Fatal("provider errors must not be persisted as assessments")
	}
}

// TestBriefingReasoningContractHidesGPTOSSReasoning covers the field Groq actually
// accepts for GPT-OSS. The previous version of this test asserted reasoning_format,
// which that model does not support — so the test locked the defect in rather than
// catching it. Visibility is carried by include_reasoning.
func TestBriefingReasoningContractHidesGPTOSSReasoning(t *testing.T) {
	payload := map[string]interface{}{}
	applyReasoningOptions(payload, "openai/gpt-oss-120b", ChatRequest{
		ReasoningEffort:     "low",
		ReasoningVisibility: "hidden",
	})
	if _, wrong := payload["reasoning_format"]; wrong {
		t.Fatalf("GPT-OSS was sent reasoning_format, which Groq does not support for it: %+v", payload)
	}
	if payload["reasoning_effort"] != "low" {
		t.Fatalf("briefing reasoning effort was not applied: %+v", payload)
	}
	if payload["include_reasoning"] != false {
		t.Fatalf("hidden reasoning must not ask for reasoning to be included: %+v", payload)
	}
}

// TestUnsupportedEffortClampsUpwardNotDownward states the rule an operator would
// notice immediately if it were wrong: a model topping out at "high" that is asked
// for "max" answers with "high". Returning the lowest level would hand back the least
// thinking after a request for the most.
func TestUnsupportedEffortClampsUpwardNotDownward(t *testing.T) {
	payload := map[string]interface{}{}
	applyReasoningOptions(payload, "openai/gpt-oss-20b", ChatRequest{ReasoningEffort: "max", UseTools: true})
	if payload["reasoning_effort"] != "high" {
		t.Fatalf("an out-of-range effort was not clamped to the model's ceiling: %+v", payload)
	}
}

func TestDeepSeekStructuredJSONContract(t *testing.T) {
	payload := map[string]interface{}{}
	applyStructuredResponseOptions(payload, true, ChatRequest{StructuredJSON: true})
	format, ok := payload["response_format"].(map[string]string)
	if !ok || format["type"] != "json_object" {
		t.Fatalf("DeepSeek structured JSON mode missing: %+v", payload)
	}
}

func TestProviderSpecificReasoningContracts(t *testing.T) {
	t.Run("Groq Qwen", func(t *testing.T) {
		payload := map[string]interface{}{}
		applyReasoningOptions(payload, "qwen/qwen3.8-27b", ChatRequest{ReasoningEffort: "none", UseTools: true})
		if payload["reasoning_effort"] != "none" {
			t.Fatalf("Qwen reasoning effort mismatch: %+v", payload)
		}
		// Qwen takes reasoning_format, and "hidden" is the production default: chain
		// of thought inside a tool loop is noise the operator did not ask for.
		if payload["reasoning_format"] != "hidden" {
			t.Fatalf("Qwen reasoning format mismatch: %+v", payload)
		}
		// "raw" is illegal together with tool calling, and would be rejected.
		if payload["reasoning_format"] == "raw" {
			t.Fatalf("raw reasoning format was sent alongside tools: %+v", payload)
		}
	})
	t.Run("Qwen never sends raw alongside tools or JSON", func(t *testing.T) {
		for _, request := range []ChatRequest{
			{ReasoningVisibility: "raw", UseTools: true},
			{ReasoningVisibility: "raw", StructuredJSON: true},
		} {
			payload := map[string]interface{}{}
			applyReasoningOptions(payload, "qwen/qwen3.8-27b", request)
			if payload["reasoning_format"] == "raw" {
				t.Fatalf("raw survived a request that forbids it: %+v", payload)
			}
		}
	})
	t.Run("Gemini 3", func(t *testing.T) {
		payload := map[string]interface{}{}
		applyReasoningOptions(payload, "gemini-3.8-flash", ChatRequest{ReasoningEffort: "high"})
		if payload["reasoning_effort"] != "high" {
			t.Fatalf("Gemini reasoning contract mismatch: %+v", payload)
		}
	})
	t.Run("DeepSeek disabled", func(t *testing.T) {
		payload := map[string]interface{}{"reasoning_effort": "high"}
		applyDeepSeekReasoningOptions(payload, "deepseek/deepseek-flash", ChatRequest{ReasoningEffort: "none"})
		thinking, ok := payload["thinking"].(map[string]interface{})
		if !ok || thinking["type"] != "disabled" {
			t.Fatalf("DeepSeek thinking toggle mismatch: %+v", payload)
		}
		if _, exists := payload["reasoning_effort"]; exists {
			t.Fatalf("DeepSeek disabled mode retained effort: %+v", payload)
		}
	})
	// DeepSeek accepts "low" natively. The previous hand-written adapter raised every
	// non-maximum level to "high", so an operator asking for the cheapest thinking
	// silently paid for deep thinking instead.
	t.Run("DeepSeek keeps the low level it accepts", func(t *testing.T) {
		payload := map[string]interface{}{}
		applyDeepSeekReasoningOptions(payload, "deepseek/deepseek-flash", ChatRequest{ReasoningEffort: "low"})
		if payload["reasoning_effort"] != "low" {
			t.Fatalf("DeepSeek low was not preserved: %+v", payload)
		}
	})
	// Sonnet 5.5 accepts the full ladder including xhigh. The old adapter's list
	// omitted xhigh and downgraded it to medium without telling anyone.
	t.Run("Claude Sonnet accepts xhigh", func(t *testing.T) {
		payload := map[string]interface{}{}
		if !applyClaudeReasoningOptions(payload, "claude/claude-sonnet-5-5", ChatRequest{ReasoningEffort: "xhigh"}) {
			t.Fatal("Claude Sonnet reasoning was not activated")
		}
		output := payload["output_config"].(map[string]interface{})
		if output["effort"] != "xhigh" {
			t.Fatalf("Sonnet xhigh was downgraded to %v, but the model supports it", output["effort"])
		}
	})
	// Fable 5.1 sets effort but the old adapter never attached the thinking object
	// the model requires. Its absence was invisible in the payload.
	t.Run("Claude Fable carries the thinking object", func(t *testing.T) {
		payload := map[string]interface{}{}
		if !applyClaudeReasoningOptions(payload, "claude/claude-fable-5-1", ChatRequest{ReasoningEffort: "high"}) {
			t.Fatal("Claude Fable reasoning was not activated")
		}
		thinking, ok := payload["thinking"].(map[string]interface{})
		if !ok || thinking["type"] != "adaptive" {
			t.Fatalf("Claude Fable did not receive adaptive thinking: %+v", payload)
		}
	})
	// Haiku 4.5 has no effort enum. The old adapter handed it output_config.effort,
	// which the model does not have, and never sent the budget it actually needs.
	t.Run("Claude Haiku uses a token budget, not an effort", func(t *testing.T) {
		payload := map[string]interface{}{}
		if !applyClaudeReasoningOptions(payload, "claude/claude-haiku-4-5-20251001", ChatRequest{
			ReasoningEffort: "high", MaxTokens: 64000,
		}) {
			t.Fatal("Claude Haiku reasoning was not activated")
		}
		if _, wrong := payload["output_config"]; wrong {
			t.Fatalf("Haiku was given an effort, but it has no effort enum: %+v", payload)
		}
		thinking, ok := payload["thinking"].(map[string]interface{})
		if !ok || thinking["type"] != "enabled" {
			t.Fatalf("Haiku did not receive extended thinking: %+v", payload)
		}
		budget, ok := thinking["budget_tokens"].(int)
		if !ok || budget < 1024 || budget >= 64000 {
			t.Fatalf("Haiku budget %v is outside the documented window (1024 <= n < max_tokens)", thinking["budget_tokens"])
		}
	})
	// Sonnet's between_tools mode is level-dependent: legal with low/medium/high and
	// an HTTP 400 alongside xhigh or max.
	t.Run("Claude between_tools respects its own window", func(t *testing.T) {
		payload := map[string]interface{}{}
		applyClaudeReasoningOptions(payload, "claude/claude-sonnet-5-5", ChatRequest{
			ReasoningEffort: "xhigh", ThinkingMode: "between_tools",
		})
		thinking := payload["thinking"].(map[string]interface{})
		if thinking["type"] != "between_tools" {
			t.Fatalf("between_tools mode was not applied: %+v", payload)
		}
		output := payload["output_config"].(map[string]interface{})
		if output["effort"] == "xhigh" || output["effort"] == "max" {
			t.Fatalf("between_tools kept the illegal level %v, which the vendor answers with 400", output["effort"])
		}
	})
	// A model with no capability row must produce no reasoning fields at all rather
	// than a plausible-looking guess.
	t.Run("unregistered model sends nothing", func(t *testing.T) {
		payload := map[string]interface{}{}
		applyReasoningOptions(payload, "some/unknown-model", ChatRequest{ReasoningEffort: "high"})
		if len(payload) != 0 {
			t.Fatalf("an unknown model received reasoning fields: %+v", payload)
		}
	})
}
