package provider

import (
	"fmt"
	"strings"
)

// NormalizeBetweenTools reports whether the between_tools mode may be used at the
// given level, and with which level. The mode and the level are not independent on
// Sonnet: xhigh and max return HTTP 400 alongside it.
func NormalizeBetweenTools(modelID string, requested ReasoningLevel) (level ReasoningLevel, allowed bool) {
	capability, ok := ReasoningCapabilityFor(modelID)
	if !ok || len(capability.BetweenToolsLevels) == 0 {
		return "", false
	}
	want := ReasoningLevel(strings.ToLower(strings.TrimSpace(string(requested))))
	if want == "" {
		want = capability.Default
	}
	if containsLevel(capability.BetweenToolsLevels, want) {
		return want, true
	}
	// Clamp into the legal window rather than refusing the mode outright: the
	// operator asked to suppress up-front thinking, which is still achievable.
	return ReasoningHigh, true
}

// ThinkingBudget resolves the token budget for the budget dialect, clamped to the
// vendor's documented floor and kept strictly below max_tokens as required.
func ThinkingBudget(modelID string, requested, maxTokens int) (int, bool) {
	capability, ok := ReasoningCapabilityFor(modelID)
	if !ok || capability.Dialect != DialectClaudeBudget {
		return 0, false
	}
	budget := requested
	if budget <= 0 {
		budget = capability.BudgetTokens
	}
	if budget < capability.MinBudgetTokens {
		budget = capability.MinBudgetTokens
	}
	// The budget must stay below max_tokens or the request is rejected. Leave room
	// for the answer rather than consuming the whole window with thinking.
	if maxTokens > 0 && budget >= maxTokens {
		budget = maxTokens / 2
		if budget < capability.MinBudgetTokens {
			return 0, false // no legal budget: thinking cannot be enabled here
		}
	}
	return budget, true
}

// ReasoningDialectFor exposes the dialect so an adapter can select its encoder
// without re-deriving it from the model name.
func ReasoningDialectFor(modelID string) (ReasoningDialect, bool) {
	capability, ok := ReasoningCapabilityFor(modelID)
	if !ok {
		return "", false
	}
	return capability.Dialect, true
}

// ReasoningLevelsFor returns the model's accepted levels for a UI to offer.
func ReasoningLevelsFor(modelID string) []ReasoningLevel {
	capability, ok := ReasoningCapabilityFor(modelID)
	if !ok {
		return nil
	}
	return append([]ReasoningLevel(nil), capability.Levels...)
}

// ValidateReasoningOptions checks the registry's declared options against the
// matrix. It exists so the two cannot drift: the registry decides what the
// operator may choose, the matrix decides what the vendor accepts, and a
// disagreement between them is a defect in one of them.
func ValidateReasoningOptions(modelID string, options []string, defaultLevel string) error {
	capability, ok := ReasoningCapabilityFor(modelID)
	if !ok {
		return fmt.Errorf("model %q has no reasoning capability row", modelID)
	}
	for _, option := range options {
		level := ReasoningLevel(strings.ToLower(strings.TrimSpace(option)))
		if !containsLevel(capability.Levels, level) {
			return fmt.Errorf("model %q offers reasoning option %q, which the %s dialect does not accept",
				modelID, option, capability.Dialect)
		}
	}
	if strings.TrimSpace(defaultLevel) == "" {
		if capability.Default != "" {
			return fmt.Errorf("model %q declares no default reasoning, but the matrix has %q",
				modelID, capability.Default)
		}
		return nil
	}
	want := ReasoningLevel(strings.ToLower(strings.TrimSpace(defaultLevel)))
	if capability.Default != want {
		return fmt.Errorf("model %q declares default %q, the matrix has %q", modelID, defaultLevel, capability.Default)
	}
	return nil
}

func containsLevel(levels []ReasoningLevel, want ReasoningLevel) bool {
	for _, level := range levels {
		if level == want {
			return true
		}
	}
	return false
}

// lowestLevel returns the first entry, which the matrix lists in ascending order.
func lowestLevel(levels []ReasoningLevel) ReasoningLevel {
	if len(levels) == 0 {
		return ""
	}
	return levels[0]
}
