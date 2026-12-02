// STATUS: DIAMANT VGT SUPREME
package agent

// CAN A RUN ACTUALLY CONTINUE AFTER IT PAUSES?
//
// The operator's report is that a task stops half-done. Several causes were fixed: tool
// faults became observations, the prompt stopped offering unusable tools, the resolver
// stopped choosing profiles that cannot act. This file asks a different question about
// the same symptom:
//
//	when a run pauses at a budget, and the operator resumes it, can it make progress?
//
// A pause that says "Resume to continue" and a resume that cannot continue is worse than
// a failure, because the operator is told the task is recoverable and it is not. The run
// simply pauses again at the same bound, for ever.
//
// The budgets are two: MaxAgentTurns, which extendTurnBudget raises on resume, and
// MaxSteps, which bounds the total number of steps the run may record. These tests walk
// both to their bound and then resume.

import (
	"encoding/json"
	"fmt"
	"testing"

	"go-aethel/security"
	"go-aethel/skills"
)

// runToStepBudget drives a run to its step budget with ordinary verified tool calls and
// returns the paused run.
func runToStepBudget(t *testing.T, engine *RunEngine, policy *security.PolicyEngine, registry *skills.SkillRegistry, run AgentRun) AgentRun {
	t.Helper()
	current := run
	for attempt := 0; attempt < 200; attempt++ {
		if current.Status == RunPaused {
			return current
		}
		if current.Status != RunRunning {
			t.Fatalf("the run left Running for %s before reaching its step budget", current.Status)
		}
		calls := []AgentToolCall{{
			ID:        fmt.Sprintf("call_%03d", attempt),
			Name:      "weather_lookup",
			Arguments: json.RawMessage(`{"city":"step-budget-` + fmt.Sprint(attempt) + `"}`),
		}}
		if _, err := engine.AppendAgentToolSteps(current.ID, calls); err != nil {
			// The budget refusal is the expected way this loop ends.
			refreshed, ok := engine.Get(current.ID)
			if !ok {
				t.Fatalf("the run disappeared: %v", err)
			}
			return refreshed
		}
		advanced, err := engine.Advance(current.ID, policy, registry)
		if err != nil {
			t.Fatalf("advancing step %d failed: %v", attempt, err)
		}
		current = advanced
	}
	t.Fatal("the run never reached its step budget in 200 attempts")
	return AgentRun{}
}

// TestARunPausedOnItsStepBudgetCanContinue is the contract the pause message promises.
func TestARunPausedOnItsStepBudgetCanContinue(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&okWeatherSkill{})
	run := startAgentRun(t, engine, policy, registry, "researcher", "Prüfe viele Verzeichnisse")

	paused := runToStepBudget(t, engine, policy, registry, run)
	if paused.Status != RunPaused {
		t.Fatalf("the run ended in %s instead of pausing at its step budget", paused.Status)
	}
	stepsAtPause := len(paused.Steps)

	// The operator follows the instruction in the pause message.
	resumed, err := engine.Start(paused.ID)
	if err != nil {
		t.Fatalf("the paused run could not be resumed: %v", err)
	}
	if resumed.Status != RunRunning {
		t.Fatalf("resume left the run in %s", resumed.Status)
	}

	// The next step is what decides whether resuming meant anything.
	_, appendErr := engine.AppendAgentToolSteps(resumed.ID, []AgentToolCall{{
		ID:        "call_after_resume",
		Name:      "weather_lookup",
		Arguments: json.RawMessage(`{"city":"after-resume"}`),
	}})
	if appendErr != nil {
		t.Fatalf("the run was resumed but cannot take another step, so the pause message "+
			"\"Resume to continue\" is false and the task can never be completed:\n"+
			"  steps recorded at pause: %d\n"+
			"  refusal: %v", stepsAtPause, appendErr)
	}
}

// TestARunPausedOnItsTurnBudgetCanContinue covers the other budget. extendTurnBudget is
// the mechanism that makes a turn-limited resume meaningful, so this asserts it moves.
func TestARunPausedOnItsTurnBudgetCanContinue(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&alwaysFailReadSkill{})
	run := startAgentRun(t, engine, policy, registry, "researcher", "Prüfe viele Verzeichnisse")

	spent, ok := engine.Get(run.ID)
	if !ok {
		t.Fatal("the run disappeared")
	}
	if !isConversationalAgentMode(spent.Mode) {
		t.Fatalf("mode %q is not conversational, so the turn budget does not apply", spent.Mode)
	}
	spent.AgentTurn = spent.MaxAgentTurns
	before := spent.MaxAgentTurns
	extendTurnBudget(&spent)
	if spent.MaxAgentTurns <= before {
		t.Fatalf("resuming did not raise the turn budget: %d then %d — the run would pause "+
			"again immediately, which makes resume useless", before, spent.MaxAgentTurns)
	}
	if spent.TurnBudgetExtensions == 0 {
		t.Error("the extension was not recorded, so the operator cannot see that resume widened the budget")
	}
}
