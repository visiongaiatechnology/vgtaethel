// STATUS: DIAMANT VGT SUPREME
package provider

import (
	"strings"
	"testing"
)

// PROVIDER REASONING INVARIANTS
//
// Each test below encodes a rule that a vendor returns HTTP 400 for when broken.
// They are written against the matrix, not against the adapters, so the translation
// stays correct even if an adapter is rewritten.

// TestClaudeAdaptiveModelsCannotDisableThinking covers the rule with the sharpest
// failure mode: Fable and Opus reject both "disabled" and the legacy
// enabled+budget_tokens form. A request for "none" must therefore be raised, never sent.
func TestClaudeAdaptiveModelsCannotDisableThinking(t *testing.T) {
	for _, model := range []string{"claude/claude-fable-5-1", "claude/claude-opus-5-5", "claude/claude-sonnet-5-5"} {
		level, changed, ok := NormalizeReasoningLevel(model, ReasoningNone)
		if !ok {
			t.Fatalf("%s has no capability row", model)
		}
		if level == ReasoningNone {
			t.Errorf("%s normalised \"none\" to none — the vendor answers 400 for that", model)
		}
		if !changed {
			t.Errorf("%s did not report that the requested level was changed", model)
		}
		capability, _ := ReasoningCapabilityFor(model)
		if capability.CanDisable {
			t.Errorf("%s is marked as able to disable thinking, which the vendor rejects", model)
		}
		if !containsLevel(capability.Levels, level) {
			t.Errorf("%s normalised to %q, which it does not accept", model, level)
		}
	}
}

// TestClaudeSonnetBetweenToolsIsLevelDependent covers the interaction the vendor
// documents: between_tools is legal with low/medium/high and returns 400 with
// xhigh or max. The mode and the level are not independent.
func TestClaudeSonnetBetweenToolsIsLevelDependent(t *testing.T) {
	const sonnet = "claude/claude-sonnet-5-5"
	for _, legal := range []ReasoningLevel{ReasoningLow, ReasoningMedium, ReasoningHigh} {
		if level, allowed := NormalizeBetweenTools(sonnet, legal); !allowed || level != legal {
			t.Errorf("between_tools with %q should be legal and unchanged, got %q allowed=%t", legal, level, allowed)
		}
	}
	for _, illegal := range []ReasoningLevel{ReasoningXHigh, ReasoningMax} {
		level, allowed := NormalizeBetweenTools(sonnet, illegal)
		if !allowed {
			t.Errorf("between_tools with %q was refused outright; it should clamp", illegal)
		}
		if containsLevel([]ReasoningLevel{ReasoningXHigh, ReasoningMax}, level) {
			t.Errorf("between_tools with %q stayed at %q — the vendor answers 400", illegal, level)
		}
	}
	// The mode is opt-in per model: models without the window must not offer it.
	if _, allowed := NormalizeBetweenTools("claude/claude-opus-5-5", ReasoningMedium); allowed {
		t.Error("between_tools was offered on a model whose matrix row has no such window")
	}
}

// TestClaudeHaikuHasNoEffortLadder is the case that would be easiest to fake and
// worst to get wrong. Haiku 4.5 has no effort enum: it either thinks with a token
// budget or it does not. Handing it low/medium/high would be invented semantics.
func TestClaudeHaikuHasNoEffortLadder(t *testing.T) {
	const haiku = "claude/claude-haiku-4-5-20251001"
	capability, ok := ReasoningCapabilityFor(haiku)
	if !ok {
		t.Fatal("Haiku has no capability row")
	}
	if len(capability.Levels) != 0 {
		t.Errorf("Haiku declares effort levels %v, but the model has no effort enum", capability.Levels)
	}
	if capability.Dialect != DialectClaudeBudget {
		t.Errorf("Haiku dialect is %q, want %q", capability.Dialect, DialectClaudeBudget)
	}
	if !capability.CanDisable {
		t.Error("Haiku cannot disable thinking, but it can: without a budget it runs normally")
	}
	if budget, ok := ThinkingBudget(haiku, 0, 64000); !ok || budget != capability.BudgetTokens {
		t.Errorf("default thinking budget is %d (ok=%t), want %d", budget, ok, capability.BudgetTokens)
	}
}

// TestThinkingBudgetRespectsTheVendorFloorAndCeiling covers the two documented
// constraints at once: the budget is at least 1024 and strictly below max_tokens.
func TestThinkingBudgetRespectsTheVendorFloorAndCeiling(t *testing.T) {
	const haiku = "claude/claude-haiku-4-5-20251001"

	if budget, ok := ThinkingBudget(haiku, 10, 64000); !ok || budget < 1024 {
		t.Errorf("a budget below the documented floor survived: %d (ok=%t)", budget, ok)
	}
	if budget, ok := ThinkingBudget(haiku, 900000, 64000); !ok || budget >= 64000 {
		t.Errorf("a budget at or above max_tokens survived: %d (ok=%t)", budget, ok)
	}
	// With no room for both thinking and an answer there is no legal budget, and
	// the caller must be told so rather than sent an invalid request.
	if _, ok := ThinkingBudget(haiku, 0, 1024); ok {
		t.Error("a max_tokens too small for any legal budget was accepted")
	}
}

// TestGeminiNeverReceivesMinimal covers a level the vendor rejects with an error
// rather than clamping. Sending it is always a defect.
func TestGeminiNeverReceivesMinimal(t *testing.T) {
	const gemini = "gemini/gemini-3.8-flash"
	capability, _ := ReasoningCapabilityFor(gemini)
	if containsLevel(capability.Levels, ReasoningMinimal) {
		t.Fatal("the matrix claims Gemini accepts minimal, which it rejects")
	}
	for _, requested := range []ReasoningLevel{ReasoningMinimal, ReasoningNone, ReasoningUltra} {
		level, _, ok := NormalizeReasoningLevel(gemini, requested)
		if !ok {
			t.Fatalf("Gemini has no capability row")
		}
		if !containsLevel(capability.Levels, level) {
			t.Errorf("%q normalised to %q, which Gemini does not accept", requested, level)
		}
	}
}

// TestDeepSeekUsesItsPublishedCompatibilityTable covers the mapping the vendor
// documents itself. A generic nearest-level clamp would not produce medium -> high.
func TestDeepSeekUsesItsPublishedCompatibilityTable(t *testing.T) {
	const deepseek = "deepseek/deepseek-flash"
	expected := map[ReasoningLevel]ReasoningLevel{
		ReasoningMinimal: ReasoningLow,
		ReasoningLow:     ReasoningLow,
		ReasoningMedium:  ReasoningHigh,
		ReasoningHigh:    ReasoningHigh,
		ReasoningXHigh:   ReasoningHigh,
		ReasoningMax:     ReasoningMax,
		ReasoningUltra:   ReasoningMax,
	}
	for requested, want := range expected {
		level, _, ok := NormalizeReasoningLevel(deepseek, requested)
		if !ok {
			t.Fatal("DeepSeek has no capability row")
		}
		if level != want {
			t.Errorf("DeepSeek mapping for %q is %q, the vendor publishes %q", requested, level, want)
		}
	}
	// "none" is native on DeepSeek and must survive untouched.
	if level, changed, _ := NormalizeReasoningLevel(deepseek, ReasoningNone); level != ReasoningNone || changed {
		t.Errorf("DeepSeek none became %q changed=%t, but none is native", level, changed)
	}
}

// TestGroqDialectsAreNotInterchangeable covers the trap in the vendor docs:
// GPT-OSS on Groq does not support reasoning_format, and Qwen does. A single
// shared encoder would send the wrong field to one of them.
func TestGroqDialectsAreNotInterchangeable(t *testing.T) {
	ossDialect, ok := ReasoningDialectFor("openai/gpt-oss-120b")
	if !ok || ossDialect != DialectGroqInclude {
		t.Errorf("GPT-OSS dialect is %q (ok=%t), want %q — it does not support reasoning_format",
			ossDialect, ok, DialectGroqInclude)
	}
	qwenDialect, ok := ReasoningDialectFor("qwen/qwen3.8-27b")
	if !ok || qwenDialect != DialectGroqFormat {
		t.Errorf("Qwen dialect is %q (ok=%t), want %q", qwenDialect, ok, DialectGroqFormat)
	}
	if ossDialect == qwenDialect {
		t.Error("both Groq models resolved to the same dialect, so one of them gets the wrong field")
	}
}

// TestBothGroqModelsKeepTheirDepthLadder guards against the ladder being flattened
// while fixing the dialect above: neither model accepts "none".
func TestBothGroqModelsKeepTheirDepthLadder(t *testing.T) {
	for _, model := range []string{"openai/gpt-oss-120b", "openai/gpt-oss-20b"} {
		capability, _ := ReasoningCapabilityFor(model)
		if containsLevel(capability.Levels, ReasoningNone) {
			t.Errorf("%s offers \"none\", but the vendor has no thinking-off for it", model)
		}
		if capability.Default != ReasoningMedium {
			t.Errorf("%s default is %q, the vendor documents medium", model, capability.Default)
		}
		if level, _, _ := NormalizeReasoningLevel(model, ReasoningNone); level == ReasoningNone {
			t.Errorf("%s passed \"none\" through to a vendor that rejects it", model)
		}
	}
}

// TestAstraHasNoProviderDefault covers the one model where the vendor documents no
// default. Filling one in would look tidy and misrepresent the API.
func TestAstraHasNoProviderDefault(t *testing.T) {
	capability, ok := ReasoningCapabilityFor("openai-native/gpt-6-astra")
	if !ok {
		t.Fatal("Astra has no capability row")
	}
	if capability.Default != "" {
		t.Errorf("Astra declares default %q, but the vendor requires the caller to set it", capability.Default)
	}
	if _, _, ok := NormalizeReasoningLevel("openai-native/gpt-6-astra", ""); !ok {
		t.Error("an empty request on Astra should resolve to the empty default, not fail")
	}
}

// TestProModeIsNotAnEffortLevel covers the second, independent OpenAI axis.
// reasoning.mode "pro" is not a depth and must never be reachable by asking for a
// deeper level.
func TestProModeIsNotAnEffortLevel(t *testing.T) {
	capability, _ := ReasoningCapabilityFor("openai-native/gpt-6-astra")
	if !capability.SupportsProMode {
		t.Fatal("Astra should record the pro-mode axis")
	}
	for _, level := range capability.Levels {
		if strings.EqualFold(string(level), "pro") {
			t.Error("\"pro\" leaked into the effort levels, but it is a separate axis")
		}
	}
}

// TestUnknownModelsAreReportedNotGuessed keeps the matrix from silently inventing
// behaviour for a model it has never seen.
func TestUnknownModelsAreReportedNotGuessed(t *testing.T) {
	if _, ok := ReasoningCapabilityFor("some/vendor-model"); ok {
		t.Error("an unknown model produced a capability row")
	}
	if _, _, ok := NormalizeReasoningLevel("some/vendor-model", ReasoningHigh); ok {
		t.Error("an unknown model was normalised instead of reported")
	}
	if _, ok := ReasoningDialectFor(""); ok {
		t.Error("an empty model ID produced a dialect")
	}
}

// TestRegistryReasoningOptionsMatchTheMatrix is the anti-drift test. The registry
// decides what the operator may pick; the matrix decides what the vendor accepts.
// If they disagree, one of them is wrong and the UI is offering an invalid choice.
func TestRegistryReasoningOptionsMatchTheMatrix(t *testing.T) {
	specs := defaultModelSpecs()
	if len(specs) == 0 {
		t.Fatal("the registry is empty")
	}
	for _, spec := range specs {
		if err := ValidateReasoningOptions(spec.ID, spec.ReasoningOptions, spec.DefaultReasoning); err != nil {
			t.Error(err)
		}
	}
}

// TestMatrixCoversEveryRegistryModel makes a new model a build-time conversation
// rather than a silent gap: a model without a capability row gets no reasoning
// translation at all.
func TestMatrixCoversEveryRegistryModel(t *testing.T) {
	for _, spec := range defaultModelSpecs() {
		if _, ok := ReasoningCapabilityFor(spec.ID); !ok {
			t.Errorf("model %q has no reasoning capability row, so its reasoning is untranslated", spec.ID)
		}
	}
}

// TestMatrixRowsAreInternallyConsistent checks the shape of each row rather than
// any single vendor's rules.
func TestMatrixRowsAreInternallyConsistent(t *testing.T) {
	for model, capability := range reasoningMatrix {
		if capability.Dialect == "" {
			t.Errorf("%s has no dialect", model)
		}
		if capability.Default != "" && len(capability.Levels) > 0 && !containsLevel(capability.Levels, capability.Default) {
			t.Errorf("%s defaults to %q, which is not among its levels %v", model, capability.Default, capability.Levels)
		}
		if !capability.CanDisable && containsLevel(capability.Levels, ReasoningNone) {
			t.Errorf("%s accepts \"none\" but is marked as unable to disable thinking", model)
		}
		if capability.Dialect == DialectClaudeBudget && capability.MinBudgetTokens < 1024 {
			t.Errorf("%s has a budget floor of %d, below the documented 1024", model, capability.MinBudgetTokens)
		}
		if capability.Dialect == DialectClaudeAdaptive && containsLevel(capability.Levels, ReasoningNone) {
			t.Errorf("%s is adaptive and offers \"none\", which the vendor answers with 400", model)
		}
	}
}
