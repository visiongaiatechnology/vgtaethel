// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"strings"
	"testing"

	"go-aethel/agent"
)

// THE SYSTEM PROMPT ORDER IS A CACHE CONTRACT
//
// A prefix cache pays out only on the leading bytes two consecutive requests share.
// The order of the blocks in the chat system prompt therefore decides whether the
// cache can work at all — and this went unnoticed for a long time: the runtime
// context, which embeds time.Now() down to the second, was appended third, right
// after the OS context. Everything the request could have shared with the previous
// one was invalidated from that point on, on every single turn.
//
// These tests exist so the order cannot quietly drift back. They assert position,
// not content: whether a block appears is somebody else's test.

func TestChatSystemPromptPlacesTheVolatileBlockLast(t *testing.T) {
	prompt := buildChatSystemPrompt("SYSTEM IDENTITY: VGT AETHEL", false, "", false)

	runtimeAt := strings.Index(prompt, "RUNTIME CONTEXT")
	if runtimeAt < 0 {
		t.Fatal("the runtime context is missing from the system prompt")
	}
	// Everything cacheable must precede the timestamp. If any of these appear after
	// it, they are uncacheable too — the timestamp poisons the whole tail.
	for _, stable := range []string{
		agent.AETHELSystemCoreMarker,
		"OPERATING SYSTEM CONTEXT",
	} {
		at := strings.Index(prompt, stable)
		if at < 0 {
			t.Errorf("the system prompt no longer carries %q", stable)
			continue
		}
		if at > runtimeAt {
			t.Errorf("a stable block (%q at %d) sits after the per-second timestamp (%d), "+
				"so it can never be cached", stable, at, runtimeAt)
		}
	}
	if runtimeAt != strings.LastIndex(prompt, "RUNTIME CONTEXT") {
		t.Error("the runtime context appears more than once")
	}
}

// TestChatSystemPromptLeadsWithThePlatformContract is what makes the startup warmup
// meaningful: WarmupDeepSeekCache primes exactly BuildStaticPrefix, so that string has
// to be a prefix of real requests. While the chat built its own head, the warmup paid
// for a cache entry no request could ever read.
func TestChatSystemPromptLeadsWithThePlatformContract(t *testing.T) {
	prompt := buildChatSystemPrompt("SYSTEM IDENTITY: VGT AETHEL", false, "", false)
	if !strings.HasPrefix(prompt, agent.BuildStaticPrefix(agent.PromptParts{})) {
		t.Fatal("the platform contract does not lead the system prompt, so the warmup " +
			"primes a prefix that no request begins with")
	}
}

// TestChatSystemPromptDoesNotDuplicateTheContract guards the case the marker exists
// for: a caller that already ships the platform contract must not receive it twice,
// which would double its token cost and move the cache boundary for nothing.
func TestChatSystemPromptDoesNotDuplicateTheContract(t *testing.T) {
	already := agent.BuildStaticPrefix(agent.PromptParts{}) + "\n\nSYSTEM IDENTITY: VGT AETHEL"
	prompt := buildChatSystemPrompt(already, false, "", false)
	if count := strings.Count(prompt, agent.AETHELSystemCoreMarker); count != 1 {
		t.Errorf("the platform contract appears %d times in the system prompt, want 1", count)
	}
}

// TestChatSystemPromptKeepsTheStableHeadIdentical is the actual promise to the cache:
// two requests that differ only in volatile state must share a long leading prefix.
// Without it the cache ratio is whatever it happens to be.
func TestChatSystemPromptKeepsTheStableHeadIdentical(t *testing.T) {
	base := buildChatSystemPrompt("SYSTEM IDENTITY: VGT AETHEL", false, "personal context here", false)
	sphere := buildChatSystemPrompt("SYSTEM IDENTITY: VGT AETHEL", true, "personal context here", false)

	// The sphere flag is a mode toggle, so it legitimately changes the prompt — but
	// only after the shared head, never inside it. The head is the platform contract
	// followed by the caller's identity.
	//
	// The OS context is not appended separately here: BuildStaticPrefix already ends
	// with GetOSContextPrompt(), and the guard in the builder sees it and does not add
	// it twice. That is the intended behaviour, not an omission.
	shared := agent.BuildStaticPrefix(agent.PromptParts{}) + "\n\nSYSTEM IDENTITY: VGT AETHEL"
	if !strings.HasPrefix(base, shared) {
		t.Fatalf("the cacheable head is not identical between two ordinary requests;\nwant prefix: %q\ngot:          %q",
			truncateForMessage(shared), truncateForMessage(base))
	}
	if !strings.HasPrefix(sphere, shared) {
		t.Error("toggling Sphere moved the cacheable head, so switching modes " +
			"invalidates the whole prefix")
	}
}

// truncateForMessage keeps a failure readable: the full prefix is several kilobytes.
func truncateForMessage(value string) string {
	const limit = 120
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}

// TestChatSystemPromptFallsBackWithoutAClientPrompt keeps an empty request from
// producing a prompt that is only the timestamp.
func TestChatSystemPromptFallsBackWithoutAClientPrompt(t *testing.T) {
	prompt := buildChatSystemPrompt("", false, "", false)
	if strings.TrimSpace(prompt) == "" {
		t.Fatal("an empty client prompt produced an empty system prompt")
	}
	if !strings.Contains(prompt, agent.AETHELSystemCoreMarker) {
		t.Error("an empty client prompt lost the platform contract")
	}
}

// TestProgrammaticCallsDoNotReceiveThePlatformContract covers the distinction that
// matters for machine-consumed requests. The contract is roughly 35k tokens of
// chat-agent rules; injecting it into a narrow structured question buries the actual
// instruction and spends the output budget on rules that do not apply to the task.
func TestProgrammaticCallsDoNotReceiveThePlatformContract(t *testing.T) {
	analysisPrompt := "SHADOW-ANALYSE. Antworte ausschliesslich als valides JSON."

	conversational := buildChatSystemPrompt(analysisPrompt, false, "", false)
	if !strings.Contains(conversational, agent.AETHELSystemCoreMarker) {
		t.Error("a conversational request did not receive the platform contract")
	}

	programmatic := buildChatSystemPrompt(analysisPrompt, false, "", true)
	if strings.Contains(programmatic, agent.AETHELSystemCoreMarker) {
		t.Error("a programmatic request received the platform contract, which buries its own instruction")
	}
	if !strings.Contains(programmatic, "SHADOW-ANALYSE") {
		t.Error("the programmatic request lost the caller contract it did supply")
	}
	// The saving is the point, not a side effect: the contract is tens of thousands of
	// characters that a structured analysis does not need.
	if len(programmatic) >= len(conversational)/2 {
		t.Errorf("the programmatic prompt is %d characters against %d; the contract was not withheld",
			len(programmatic), len(conversational))
	}
}
