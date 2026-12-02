// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"strings"

	"go-aethel/agent"
)

// workspaceInstructionsDir overrides the directory whose AGENTS.md/CLAUDE.md chain is loaded.
// Empty means the process working directory; tests point it at a temp tree so they never read
// the repository's own instruction files.
var workspaceInstructionsDir string

// buildChatSystemPrompt assembles the system prompt for a chat completion.
//
// THE ORDER IS A CACHE CONTRACT, NOT A STYLE CHOICE.
//
// A prefix cache pays out on the leading bytes that two consecutive requests share,
// so the blocks are ordered by how often they change — most stable first, most
// volatile last:
//
//  1. the platform contract   identical for every request of every session
//  2. the caller's identity   stable for the life of a session or persona
//  3. the OS context          identical on a given machine
//  4. the Sphere directives   a mode flag: stable while the mode is unchanged
//  5. personal context        changes when the operator edits their profile
//  6. the runtime context     embeds time.Now() to the second — always different
//
// The runtime context is last because it is the one block guaranteed to differ on
// every request. Anything placed after it would be uncacheable as well, so nothing is.
//
// This ordering is asserted by chat_prompt_cache_order_test.go. It regressed silently
// once already: the runtime context used to sit third, which invalidated everything
// from that point on, on every turn, for every model.
// buildChatSystemPrompt assembles the system prompt for a chat completion.
//
// programmatic marks a call that is machine-consumed rather than conversational: a
// text-only structured request such as the SHADOW analysis, an alert assessment or a
// regional risk scoring. Those callers supply their own complete contract, and the
// platform contract is NOT injected for them. That distinction is not cosmetic — the
// contract is roughly 35k tokens of chat-agent rules about tool use and Global Watch
// workflows, and prepending it to a narrow JSON question buries the actual instruction,
// spends the context budget on rules that do not apply, and produced a model that
// consumed its entire output allowance without answering.
func buildChatSystemPrompt(clientPrompt string, sphereActive bool, personalContext string, programmatic bool) string {
	systemPromptText := strings.TrimSpace(clientPrompt)
	if systemPromptText == "" {
		systemPromptText = "You are VGT Aethel."
	}

	// The platform contract leads because it is byte-identical across requests, which
	// makes it the only genuinely free block after the first call. It is also what
	// WarmupDeepSeekCache primes at startup: the warmup is only useful while this
	// string is a prefix of real requests.
	//
	// The guard mirrors the OS-context guard below — a caller that already ships the
	// contract must not receive it twice.
	if !programmatic && !strings.Contains(systemPromptText, agent.AETHELSystemCoreMarker) {
		systemPromptText = agent.BuildStaticPrefix(agent.PromptParts{}) + "\n\n" + systemPromptText
	}

	if !strings.Contains(systemPromptText, "OPERATING SYSTEM CONTEXT") {
		systemPromptText += agent.GetOSContextPrompt()
	}

	// Operator workspace guidance (AGENTS.md/CLAUDE.md chain). It sits after the caller's
	// identity and before the volatile blocks, so it stays cacheable while remaining subordinate
	// to the security policy. Programmatic JSON calls keep their narrow contract.
	if !programmatic && !strings.Contains(systemPromptText, agent.WorkspaceInstructionsMarker) {
		if block := agent.WorkspaceInstructionsBlock(workspaceInstructionsDir); block != "" {
			systemPromptText += "\n\n" + block
		}
	}

	if sphereActive {
		systemPromptText += agent.SphereWorkspaceDirectives
	}

	if strings.TrimSpace(personalContext) != "" {
		systemPromptText += "\n\n" + tag("personal_context", personalContext)
	}

	// Volatile, and therefore last. See the ordering contract above.
	systemPromptText += agent.GetRuntimeContextPrompt()

	return systemPromptText
}
