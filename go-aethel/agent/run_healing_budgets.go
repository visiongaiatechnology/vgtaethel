// STATUS: DIAMANT VGT SUPREME
package agent

import (
	"encoding/json"
	"time"
)

func extendRunDeadline(run *AgentRun) {
	if run == nil {
		return
	}
	now := time.Now().UTC()
	run.DeadlineAt = now.Add(runDeadlineExtension)
	run.DeadlineExtensions++
}

// maximumRunCostBudgetUSD bounds what an operator can authorise in one raise.
const maximumRunCostBudgetUSD = 500.0

// tokenBudgetExtension is the margin a resume adds to an exhausted token budget.
const tokenBudgetExtension = 200000

// extendTokenBudget raises a run's token ceilings after the operator resumes it.
func extendTokenBudget(run *AgentRun) {
	if run == nil {
		return
	}
	budget := &run.Continuity.TokenBudget
	if !budget.Exhausted {
		return
	}
	usedTotal := budget.InputTokens + budget.OutputTokens
	raise := func(ceiling, used int) int {
		raised := ceiling + tokenBudgetExtension
		if minimum := used + tokenBudgetExtension; raised < minimum {
			raised = minimum
		}
		return raised
	}
	budget.MaxInputTokens = raise(budget.MaxInputTokens, budget.InputTokens)
	budget.MaxOutputTokens = raise(budget.MaxOutputTokens, budget.OutputTokens)
	budget.MaxTotalTokens = raise(budget.MaxTotalTokens, usedTotal)
	budget.Exhausted = budget.InputTokens > budget.MaxInputTokens ||
		budget.OutputTokens > budget.MaxOutputTokens ||
		usedTotal > budget.MaxTotalTokens
	run.TokenBudgetExtensions++
}

// stepBudgetExtension is how many steps an operator resume grants.
const stepBudgetExtension = 12

// maximumRunSteps caps the step allowance a run can accumulate across resumes.
const maximumRunSteps = 512

// extendStepBudget raises a run's step allowance when it has spent it.
func extendStepBudget(run *AgentRun) {
	if run == nil {
		return
	}
	if run.MaxSteps <= 0 {
		run.MaxSteps = len(run.Steps)
	}
	if len(run.Steps) < run.MaxSteps {
		return
	}
	run.MaxSteps += stepBudgetExtension
	if run.MaxSteps > maximumRunSteps {
		run.MaxSteps = maximumRunSteps
	}
	run.StepBudgetExtensions++
}

func extendTurnBudget(run *AgentRun) {
	if run == nil || !isConversationalAgentMode(run.Mode) {
		return
	}
	if run.AgentTurn < run.MaxAgentTurns {
		return
	}
	run.MaxAgentTurns += turnBudgetExtension
	if run.MaxAgentTurns > maximumAgentTurns {
		run.MaxAgentTurns = maximumAgentTurns
	}
	run.TurnBudgetExtensions++
}

// marshalUserMessage builds one user-role message for the durable conversation.
func marshalUserMessage(content string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"role": "user", "content": content})
}

// IsConversationalRunMode reports whether a run mode drives the conversational
// agent loop.
func IsConversationalRunMode(mode string) bool {
	return isConversationalAgentMode(mode)
}
