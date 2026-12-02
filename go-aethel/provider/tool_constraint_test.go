// STATUS: DIAMANT VGT SUPREME
package provider

import "testing"

// costIsNear compares monetary values with a tolerance. Costs are sums of float
// products, so an exact comparison is a test that can fail for a reason unrelated to
// the rule it asserts.
func costIsNear(got, want, tolerance float64) bool {
	difference := got - want
	return difference <= tolerance && difference >= -tolerance
}

// TOOL CALLING AND LONG-CONTEXT CONSTRAINTS
//
// Both rules below were verified against the vendor documentation and both are the
// kind that fail silently from the outside: the operator sees a failed turn or a
// surprising bill, and nothing points at the cause.

// TestAstraAndSolCannotCarryToolsOnChatCompletions covers the combination that has no
// legal encoding. Tool calling with reasoning needs the Responses API, and neither
// model can switch thinking off to sidestep it.
func TestAstraAndSolCannotCarryToolsOnChatCompletions(t *testing.T) {
	for _, model := range []string{"openai-native/gpt-6-astra", "openai-native/gpt-6.1-sol"} {
		constraint, known := ToolCallingConstraintFor(model)
		if !known {
			t.Fatalf("%s has no capability row", model)
		}
		if !constraint.NeedsResponsesAPI {
			t.Errorf("%s claims it can carry tools on Chat Completions, which the vendor rejects", model)
		}
		if constraint.ForcesNoReasoning {
			t.Errorf("%s cannot disable thinking, so forcing no-reasoning is not a legal workaround", model)
		}
		// The workaround is only legal where thinking can actually be switched off.
		capability, _ := ReasoningCapabilityFor(model)
		if capability.CanDisable {
			t.Errorf("%s is marked able to disable thinking, which is what would make the workaround legal", model)
		}
	}
}

// TestLunaCarriesToolsOnlyWithoutReasoning covers the model where a workaround does
// exist, so the correct behaviour is to apply it rather than refuse.
func TestLunaCarriesToolsOnlyWithoutReasoning(t *testing.T) {
	const luna = "openai-native/gpt-6-luna"
	constraint, known := ToolCallingConstraintFor(luna)
	if !known {
		t.Fatal("Luna has no capability row")
	}
	if constraint.NeedsResponsesAPI {
		t.Error("Luna supports function calling on Chat Completions; refusing it would remove working behaviour")
	}
	if !constraint.ForcesNoReasoning {
		t.Error("Luna requires reasoning to be off alongside tools, and that is not recorded")
	}
	capability, _ := ReasoningCapabilityFor(luna)
	if !capability.CanDisable {
		t.Error("the workaround is only possible because Luna can disable thinking")
	}
}

// TestOnlyTheOpenAIModelsCarryTheToolConstraint guards against the constraint leaking
// onto models that have no such limitation.
func TestOnlyTheOpenAIModelsCarryTheToolConstraint(t *testing.T) {
	for _, model := range []string{
		"claude/claude-opus-5-5", "claude/claude-sonnet-5-5", "deepseek/deepseek-flash",
		"gemini/gemini-3.8-flash", "openai/gpt-oss-120b", "openai/gpt-oss-20b", "qwen/qwen3.8-27b",
	} {
		constraint, known := ToolCallingConstraintFor(model)
		if !known {
			t.Fatalf("%s has no capability row", model)
		}
		if constraint.NeedsResponsesAPI || constraint.ForcesNoReasoning {
			t.Errorf("%s unexpectedly carries an OpenAI tool-calling constraint: %+v", model, constraint)
		}
	}
}

// TestOpenAILongContextSurchargeDoublesInputNotOutput pins the shape of the surcharge.
// Above the threshold the input and cache rates double; the output rate does not.
// Doubling the whole total would over-report on long, output-heavy runs.
func TestOpenAILongContextSurchargeDoublesInputNotOutput(t *testing.T) {
	// 1M input at $2 and 1M output at $10: the input side doubles, the output does not.
	if cost := CalculateInferenceCost("openai-native/gpt-6.1-sol", 1000000, 1000000, 0); !costIsNear(cost, 14, 1e-9) {
		t.Errorf("long-context cost is %.6f, want 14 (input doubled, output not)", cost)
	}
	// Just below the threshold there is no surcharge at all.
	if cost := CalculateInferenceCost("openai-native/gpt-6.1-sol", 272000, 1000000, 0); !costIsNear(cost, 10.544, 1e-9) {
		t.Errorf("at the threshold the cost is %.6f, want 10.544 (no surcharge)", cost)
	}
	// A short request is unaffected.
	if cost := CalculateInferenceCost("openai-native/gpt-6.1-sol", 1000, 1000, 0); !costIsNear(cost, 0.012, 1e-12) {
		t.Errorf("short-request cost is %.6f, want 0.012", cost)
	}
	// The surcharge is OpenAI-specific: a non-OpenAI provider at the same size is not
	// doubled, which is the mistake a provider-blind rule would make.
	if cost := CalculateInferenceCost("claude/claude-sonnet-5-5", 1000000, 1000000, 0); !costIsNear(cost, 12, 1e-9) {
		t.Errorf("Claude cost is %.6f, want 12 (the OpenAI surcharge must not apply)", cost)
	}
}

// TestCachedTokensAreBilledAtTheCacheReadRate covers the 50x difference that makes
// caching worth building at all: a cached token must not be billed as a fresh one.
func TestCachedTokensAreBilledAtTheCacheReadRate(t *testing.T) {
	uncached := CalculateInferenceCost("deepseek/deepseek-flash", 1000000, 0, 0)
	cached := CalculateInferenceCost("deepseek/deepseek-flash", 1000000, 0, 1000000)
	if uncached <= 0 {
		t.Fatal("an uncached request reported no cost")
	}
	if cached >= uncached {
		t.Errorf("fully cached input (%v) was not cheaper than uncached (%v)", cached, uncached)
	}
	// The vendor publishes a 50x difference between hit and miss on this model.
	if ratio := uncached / cached; ratio < 40 || ratio > 60 {
		t.Errorf("cache read is %.1fx cheaper than a miss, the vendor publishes about 50x", ratio)
	}
}
