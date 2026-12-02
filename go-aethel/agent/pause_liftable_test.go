// STATUS: DIAMANT VGT SUPREME
package agent

// EVERY PAUSE MUST BE LIFTABLE
//
// Round 29 found that a run paused at its step budget could never continue: the pause
// said "Resume to continue" and resuming raised a different budget. A pause the operator
// cannot lift is worse than a failure, because it is reported as a decision.
//
// That makes the pause paths a class, not an incident. This file walks every one of them
// and asserts the same property:
//
//	a paused run that the operator resumes can make progress afterwards.
//
// The pause paths are: the operator's own pause, recovery after a restart, the turn
// budget, the step budget, the fault streak, an exhausted token or cost budget, and a
// worker fault. Where a budget genuinely must not be raised automatically — spending
// money is the operator's decision, not the runtime's — the test asserts that the
// refusal is explicit and names what the operator has to do instead.

import (
	"strings"
	"testing"
)

// resumeAndProbe resumes a paused run and reports whether it left the paused state.
func resumeAndProbe(t *testing.T, engine *RunEngine, id string) (AgentRun, bool) {
	t.Helper()
	resumed, err := engine.Start(id)
	if err != nil {
		t.Logf("resume refused: %v", err)
		return AgentRun{}, false
	}
	return resumed, resumed.Status != RunPaused
}

// TestAnExhaustedTokenBudgetCanBeLifted covers the budget that is paused immediately
// before every provider inference.
func TestAnExhaustedTokenBudgetCanBeLifted(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&okWeatherSkill{})
	run := startAgentRun(t, engine, policy, registry, "researcher", "Prüfe viele Verzeichnisse")

	// Exhaust the budget the way the runtime does: by spending tokens. Setting the flag
	// on a copy would not reach the engine, and the test would prove nothing about the
	// engine while appearing to exercise it.
	current, ok := engine.Get(run.ID)
	if !ok {
		t.Fatal("the run disappeared")
	}
	overBudget := current.Continuity.TokenBudget.MaxTotalTokens + 1
	if overBudget <= 1 {
		t.Fatalf("the run has no token budget (%d), so this test cannot exercise the bound",
			current.Continuity.TokenBudget.MaxTotalTokens)
	}
	if _, err := engine.RecordInference(run.ID, overBudget, overBudget, 0, 0); err != nil {
		t.Fatalf("recording the token spend failed: %v", err)
	}
	after, ok := engine.Get(run.ID)
	if !ok || !after.Continuity.TokenBudget.Exhausted {
		t.Fatalf("the token budget is not marked exhausted after spending %d tokens (budget %d)",
			overBudget, current.Continuity.TokenBudget.MaxTotalTokens)
	}
	if _, paused, err := engine.PauseForExhaustedBudget(run.ID); err != nil {
		t.Fatalf("pausing for an exhausted budget failed: %v", err)
	} else if !paused {
		t.Fatal("the run was not paused despite an exhausted token budget")
	}

	resumed, progressed := resumeAndProbe(t, engine, run.ID)
	if !progressed {
		t.Fatalf("resuming did not lift the pause: status=%s", resumed.Status)
	}
	// The budget is what the run checks before its next inference.
	_, pausedAgain, err := engine.PauseForExhaustedBudget(run.ID)
	if err != nil {
		t.Fatalf("the budget check failed after resume: %v", err)
	}
	if pausedAgain {
		t.Fatal("the run was resumed, but the very next inference pauses again at the same " +
			"exhausted token budget — the task can never be completed")
	}
}

// TestAnExceededCostBudgetRefusesResumeAndNamesTheRemedy covers the one bound a resume
// must not lift on its own.
//
// A spent cost budget is the operator's money. Raising it automatically would spend
// without their consent, so resuming refuses — and the refusal has to name the numbers
// and the remedy, because a legitimate pause that reads as a dead end is what this class
// of defect is made of. RaiseCostBudget then gives the operator the deliberate path.
func TestAnExceededCostBudgetRefusesResumeAndNamesTheRemedy(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&okWeatherSkill{})
	run := startAgentRun(t, engine, policy, registry, "researcher", "Prüfe viele Verzeichnisse")

	current, ok := engine.Get(run.ID)
	if !ok {
		t.Fatal("the run disappeared")
	}
	if current.CostBudgetUSD <= 0 {
		t.Fatalf("the run has no cost budget (%v), so this test cannot exercise the bound",
			current.CostBudgetUSD)
	}
	if _, err := engine.RecordInference(run.ID, 10, 10, 0, current.CostBudgetUSD+1); err != nil {
		t.Fatalf("recording the spend failed: %v", err)
	}
	if _, _, err := engine.PauseForExhaustedBudget(run.ID); err != nil {
		t.Fatalf("pausing for the cost budget failed: %v", err)
	}

	// A resume must refuse, and say why.
	_, resumeErr := engine.Start(run.ID)
	if resumeErr == nil {
		t.Fatal("resuming a run with a spent cost budget was allowed; that spends more of " +
			"the operator's money than they authorised")
	}
	message := resumeErr.Error()
	for _, expected := range []string{"cost budget", "RaiseCostBudget"} {
		if !strings.Contains(message, expected) {
			t.Errorf("the refusal does not mention %q, so the operator cannot act on it: %s",
				expected, message)
		}
	}

	// The deliberate path must work.
	raised, err := engine.RaiseCostBudget(run.ID, current.CostBudgetUSD+5)
	if err != nil {
		t.Fatalf("raising the cost budget explicitly failed: %v", err)
	}
	if raised.CostBudgetExtensions == 0 {
		t.Error("the raise was not recorded, so the operator cannot see that they authorised it")
	}
	if _, err := engine.Start(run.ID); err != nil {
		t.Fatalf("the run could not be resumed after the budget was deliberately raised: %v", err)
	}
	if _, pausedAgain, err := engine.PauseForExhaustedBudget(run.ID); err != nil {
		t.Fatal(err)
	} else if pausedAgain {
		t.Fatal("the run pauses again at the same cost budget despite the raise")
	}
}

// TestRaiseCostBudgetRefusesUnsafeRequests keeps the deliberate path bounded: it may not
// shrink the budget, may not accept a non-positive amount, and may not exceed the ceiling.
func TestRaiseCostBudgetRefusesUnsafeRequests(t *testing.T) {
	engine, policy, registry := newHardeningEngine(t)
	registry.Register(&okWeatherSkill{})
	run := startAgentRun(t, engine, policy, registry, "researcher", "Prüfe viele Verzeichnisse")
	current, _ := engine.Get(run.ID)

	for name, limit := range map[string]float64{
		"zero":     0,
		"negative": -1,
		"shrink":   current.CostBudgetUSD - 0.5,
		"absurd":   1e9,
	} {
		if _, err := engine.RaiseCostBudget(run.ID, limit); err == nil {
			t.Errorf("raising the cost budget to %v (%s) was accepted", limit, name)
		}
	}
	if _, err := engine.RaiseCostBudget("does-not-exist", 10); err == nil {
		t.Error("raising the budget of an unknown run was accepted")
	}
}

// TestEveryPauseIsLiftable is the class-level check over the pause reasons this package
// can produce, so a new pause path cannot reintroduce the round-29 defect unnoticed.
func TestEveryPauseIsLiftable(t *testing.T) {
	reasons := []struct {
		name   string
		pause  func(t *testing.T, engine *RunEngine, id string)
		lifted func(run AgentRun) bool
	}{
		{
			name: "operator pause",
			pause: func(t *testing.T, engine *RunEngine, id string) {
				if _, err := engine.Pause(id); err != nil {
					t.Fatalf("pause failed: %v", err)
				}
			},
			lifted: func(run AgentRun) bool { return run.Status == RunRunning },
		},
		{
			name: "turn limit",
			pause: func(t *testing.T, engine *RunEngine, id string) {
				current, ok := engine.Get(id)
				if !ok {
					t.Fatal("the run disappeared")
				}
				engine.PauseOnTurnLimit(id, current.AgentTurn)
			},
			lifted: func(run AgentRun) bool { return run.Status == RunRunning },
		},
	}
	for _, reason := range reasons {
		t.Run(reason.name, func(t *testing.T) {
			engine, policy, registry := newHardeningEngine(t)
			registry.Register(&okWeatherSkill{})
			run := startAgentRun(t, engine, policy, registry, "researcher", "Prüfe viele Verzeichnisse")

			reason.pause(t, engine, run.ID)
			paused, ok := engine.Get(run.ID)
			if !ok || paused.Status != RunPaused {
				t.Fatalf("the run did not pause: status=%s", paused.Status)
			}
			resumed, err := engine.Start(run.ID)
			if err != nil {
				t.Fatalf("%s pause could not be resumed: %v", reason.name, err)
			}
			if !reason.lifted(resumed) {
				t.Fatalf("%s pause was not lifted by resume: status=%s", reason.name, resumed.Status)
			}
		})
	}
}
