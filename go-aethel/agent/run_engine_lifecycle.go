package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/security"
	"go-aethel/skills"
	"time"
)

func (e *RunEngine) Start(id string) (AgentRun, error) {
	// A spent cost budget is the one bound a resume must not lift on its own. The other
	// budgets measure the run's own resources; this one measures the operator's money,
	// and silently granting more of it would spend without their consent. The refusal
	// names the numbers and the remedy, so a legitimate pause does not read as a dead end.
	e.mu.RLock()
	if existing, ok := e.runs[id]; ok && existing.CostBudgetUSD > 0 && existing.SpentUSD > existing.CostBudgetUSD {
		spent, limit := existing.SpentUSD, existing.CostBudgetUSD
		e.mu.RUnlock()
		return AgentRun{}, fmt.Errorf(
			"run has spent $%.2f of its $%.2f cost budget. Raise the budget explicitly with "+
				"RaiseCostBudget to continue; resuming must not spend more of your money than you authorised",
			spent, limit)
	}
	e.mu.RUnlock()

	_, err := e.transition(id, map[RunStatus]bool{RunQueued: true, RunPaused: true}, RunRunning, "started", "Operator started or resumed run.")
	if err != nil {
		return AgentRun{}, err
	}
	e.mu.Lock()
	current := e.runs[id]
	current.Continuity.Phase = PhasePlanning
	// An operator resume is an explicit decision to spend more turns. Without this
	// the run would restart with the budget it already exhausted and pause again
	// immediately, which made resume useless for a turn-limited run.
	extendTurnBudget(&current)
	extendStepBudget(&current)
	extendTokenBudget(&current)
	extendRunDeadline(&current)
	current.UpdatedAt = time.Now().UTC()
	e.runs[id] = current
	err = e.saveLocked()
	e.mu.Unlock()
	if err != nil {
		return AgentRun{}, err
	}
	return cloneRun(current), nil
}

// RaiseCostBudget raises a run's spending limit at the operator's explicit request.
//
// It exists because the alternative to an explicit raise was a run that paused at its
// cost budget, reported itself resumable, and paused again immediately for ever. Raising
// automatically was not an option: that spends money the operator did not authorise. So
// the decision is theirs, taken once, and recorded.
func (e *RunEngine) RaiseCostBudget(id string, limitUSD float64) (AgentRun, error) {
	if limitUSD <= 0 {
		return AgentRun{}, errors.New("cost budget must be positive")
	}
	if limitUSD > maximumRunCostBudgetUSD {
		return AgentRun{}, fmt.Errorf("cost budget exceeds the safety boundary of $%.2f", maximumRunCostBudgetUSD)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	if limitUSD <= run.CostBudgetUSD {
		return AgentRun{}, fmt.Errorf("new budget $%.2f does not exceed the current $%.2f", limitUSD, run.CostBudgetUSD)
	}
	previous := run.CostBudgetUSD
	run.CostBudgetUSD = limitUSD
	run.CostBudgetExtensions++
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "cost_budget_raised",
		fmt.Sprintf("Operator raised the cost budget from $%.2f to $%.2f after $%.2f was spent.",
			previous, limitUSD, run.SpentUSD), "")
	e.runs[id] = run
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr != nil {
		return AgentRun{}, encodeErr
	}
	persisted := cloneRun(run)
	persistErr := func() error {
		return e.persist(data, revision)
	}()
	if persistErr != nil {
		return AgentRun{}, persistErr
	}
	return persisted, nil
}

func (e *RunEngine) Pause(id string) (AgentRun, error) {
	return e.transition(id, map[RunStatus]bool{RunQueued: true, RunRunning: true, RunWaitingApproval: true}, RunPaused, "paused", "Operator paused run.")
}

func (e *RunEngine) Cancel(id string) (AgentRun, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	if run.Status != RunQueued && run.Status != RunRunning && run.Status != RunWaitingApproval && run.Status != RunWaitingPlan && run.Status != RunPaused {
		return AgentRun{}, fmt.Errorf("run cannot transition from %s to %s", run.Status, RunCancelled)
	}
	for index := len(run.Steps) - 1; index >= 0; index-- {
		step := run.Steps[index]
		if step.Status == StepVerified && step.CompensationTool != "" {
			run.Compensations = append(run.Compensations, CompensationRecord{StepID: step.ID, ToolName: step.CompensationTool, ToolArgs: append(json.RawMessage(nil), step.CompensationArgs...), Status: "pending"})
		}
	}
	now := time.Now().UTC()
	if run.Status == RunWaitingPlan {
		// Cancelling ends the plan review wait: the parked step never executed the
		// plan, so it is closed as skipped and the run no longer claims to wait.
		for index := range run.Steps {
			if run.Steps[index].ID == run.WaitingPlanStepID && run.Steps[index].Status == StepWaitingPlan {
				run.Steps[index].Status = StepSkipped
				run.Steps[index].FinishedAt = now
			}
		}
		run.WaitingPlanID = ""
		run.WaitingPlanStepID = ""
		run.Trace = appendRunTrace(run.Trace, "plan_wait_cancelled",
			"Operator cancelled the run before the plan was reviewed; the parked plan step is skipped.", "")
	}
	run.Status = RunCancelled
	run.UpdatedAt = now
	run.CompletedAt = &now
	run.Trace = appendRunTrace(run.Trace, "cancelled", "Operator cancelled run; declared compensations were queued in reverse step order.", "")
	run.Continuity.finalize(run, false)
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}

func (e *RunEngine) Compensate(id string, policy *security.PolicyEngine, registry *skills.SkillRegistry) (AgentRun, error) {
	e.mu.Lock()
	run, ok := e.runs[id]
	if !ok {
		e.mu.Unlock()
		return AgentRun{}, errors.New("run not found")
	}
	if run.Status != RunCancelled && run.Status != RunFailed {
		e.mu.Unlock()
		return AgentRun{}, errors.New("only cancelled or failed runs can be compensated")
	}
	index := -1
	for candidate := range run.Compensations {
		if run.Compensations[candidate].Status == "pending" {
			index = candidate
			break
		}
	}
	if index < 0 {
		e.mu.Unlock()
		return cloneRun(run), nil
	}
	record := run.Compensations[index]
	run.Compensations[index].Status = "running"
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		e.mu.Unlock()
		return AgentRun{}, err
	}
	e.mu.Unlock()

	step := RunStep{ID: "compensate_" + record.StepID, Kind: RunStepTool, Title: "Compensate " + record.StepID, ToolName: record.ToolName, ToolArgs: record.ToolArgs, ApprovalGranted: false}
	result, waiting, executionErr := executeRunStep(step, run, e.profiles[run.ProfileID], policy, registry, e)
	e.mu.Lock()
	defer e.mu.Unlock()
	run = e.runs[id]
	if waiting {
		executionErr = errors.New("compensation requires a separate approved execution path")
	}
	if executionErr != nil {
		run.Compensations[index].Status = "failed"
		run.Compensations[index].Error = ClampRunDetail(executionErr.Error())
		run.Trace = appendRunTrace(run.Trace, "compensation_failed", run.Compensations[index].Error, record.StepID)
	} else {
		run.Compensations[index].Status = "completed"
		run.Compensations[index].Result = ClampRunDetail(result)
		run.Trace = appendRunTrace(run.Trace, "compensation_completed", record.ToolName, record.StepID)
	}
	run.UpdatedAt = time.Now().UTC()
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), executionErr
}
