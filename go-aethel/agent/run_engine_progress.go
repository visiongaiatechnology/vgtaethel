package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PauseForExhaustedBudget is called immediately before provider inference. A
// completed provider response is never discarded merely because it crossed a
// budget boundary.
func (e *RunEngine) PauseForExhaustedBudget(id string) (AgentRun, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, false, errors.New("run not found")
	}
	exhausted := run.Continuity.TokenBudget.Exhausted || run.SpentUSD > run.CostBudgetUSD
	if !exhausted || run.Status != RunRunning {
		return cloneRun(run), false, nil
	}
	run.Status = RunPaused
	run.Continuity.Phase = PhasePaused
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "budget_paused", "Run paused before an additional provider inference.", "")
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		return AgentRun{}, false, err
	}
	return cloneRun(run), true, nil
}

func (e *RunEngine) AppendAgentToolSteps(id string, calls []AgentToolCall) (AgentRun, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	if !isConversationalAgentMode(run.Mode) || run.Status != RunRunning {
		return AgentRun{}, errors.New("chat agent run is not active")
	}
	profile := e.profiles[run.ProfileID]
	stepBudget := run.MaxSteps
	if stepBudget <= 0 {
		// A run persisted before the budget moved onto the run itself.
		stepBudget = profile.MaxSteps
	}
	if len(run.Steps)+len(calls) > stepBudget {
		// Exhausting the step budget is a resource decision, not a failure: the
		// operator reviews the trace and decides whether to continue. Resume raises
		// the allowance, because a pause the operator cannot lift is a dead end
		// dressed up as a decision.
		run.Status = RunPaused
		run.Continuity.Phase = PhasePaused
		run.UpdatedAt = time.Now().UTC()
		run.Trace = appendRunTrace(run.Trace, "step_budget_paused",
			fmt.Sprintf("Run reached its %d-step budget. Resume to continue with %d more steps, or cancel to discard.", stepBudget, stepBudgetExtension), "")
		e.runs[id] = run
		if saveErr := e.saveLocked(); saveErr != nil {
			return AgentRun{}, saveErr
		}
		return cloneRun(run), errors.New("agent profile step limit reached")
	}
	for _, call := range calls {
		if call.ID == "" || call.Name == "" || len(call.Arguments) == 0 || !json.Valid(call.Arguments) {
			return AgentRun{}, errors.New("invalid agent tool call")
		}
		if err := run.Continuity.registerAction(call.Name, call.Arguments); err != nil {
			// The loop guard fires here, but a repeated call is not a termination:
			// it becomes a durable, already-verified observation so the model reads
			// exactly why the call did nothing and what to do instead. Pausing
			// instead would end the turn before the model could react.
			fault, _ := asToolFault(err)
			if fault == nil {
				fault = &toolFault{class: FaultRepeatedAction, recoverable: true, detail: ClampRunDetail(err.Error())}
			}
			now := time.Now().UTC()
			step := RunStep{ID: fmt.Sprintf("step_%02d", len(run.Steps)+1), Kind: RunStepTool, Title: "Tool: " + call.Name, ToolName: call.Name, ToolCallID: call.ID, ToolArgs: append(json.RawMessage(nil), call.Arguments...), MaxAttempts: 1}
			step.IdempotencyKey = stepIdempotencyKey(step)
			step.Status = StepVerified
			step.Error = ClampRunDetail(fault.detail)
			step.Result = ClampRunDetail(renderToolFaultObservation(step, fault))
			step.StartedAt, step.FinishedAt = now, now
			step.CheckpointHash = stepCheckpointHash(step)
			run.Steps = append(run.Steps, step)
			run.ConsecutiveToolFailures++
			run.Trace = appendRunTrace(run.Trace, "tool_fault", string(fault.class)+": "+fault.detail, step.ID)
			continue
		}
		duplicate := false
		for _, existing := range run.Steps {
			if existing.ToolCallID == call.ID {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		step := RunStep{ID: fmt.Sprintf("step_%02d", len(run.Steps)+1), Kind: RunStepTool, Title: "Tool: " + call.Name, Status: StepPending, ToolName: call.Name, ToolCallID: call.ID, ToolArgs: append(json.RawMessage(nil), call.Arguments...), MaxAttempts: 3, RetryBackoff: time.Second}
		step.IdempotencyKey = stepIdempotencyKey(step)
		run.Steps = append(run.Steps, step)
		run.Trace = appendRunTrace(run.Trace, "tool_planned", call.Name, step.ID)
	}
	run.Continuity.Phase = PhaseExecuting
	run.UpdatedAt = time.Now().UTC()
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}

func (e *RunEngine) UpdateAgentProgress(id string, messages []json.RawMessage, turn int, assistantText string) (AgentRun, error) {
	e.mu.Lock()
	// The unlock is deferred so every early return below stays correct, and is
	// suppressed on the success path where the write happens after release.
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	if !isConversationalAgentMode(run.Mode) {
		return AgentRun{}, errors.New("run is not a chat agent")
	}
	run.AgentMessages = durableAgentMessages(run, messages)
	run.AgentTurn = turn
	if strings.TrimSpace(assistantText) != "" {
		run.FinalReport = ClampRunDetail(assistantText)
	}
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "model_turn", fmt.Sprintf("Agent model turn %d completed.", turn), "")
	e.runs[id] = run
	// This runs on every model turn. Encoding happens under the lock; the sealed
	// write happens after it is released, so a concurrent reader (the Run Center,
	// the coder health check, a delegated parent polling its child) never waits
	// for the disk.
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr != nil {
		return AgentRun{}, encodeErr
	}
	e.mu.Unlock()
	unlocked = true
	if err := e.persist(data, revision); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}

// BeginAgentInference publishes an operator-facing lifecycle event before the
// provider request starts. It contains no private chain-of-thought content.
func (e *RunEngine) BeginAgentInference(id string) (AgentRun, error) {
	e.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	if run.Status != RunRunning || !isConversationalAgentMode(run.Mode) {
		return AgentRun{}, errors.New("run is not available for inference")
	}
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "model_started", fmt.Sprintf("Model turn %d is analyzing repository evidence and selecting the next verifiable action.", run.AgentTurn+1), "")
	run.Continuity.Phase = PhasePlanning
	e.runs[id] = run
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr != nil {
		return AgentRun{}, encodeErr
	}
	e.mu.Unlock()
	unlocked = true
	if err := e.persist(data, revision); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}

func isConversationalAgentMode(mode string) bool {
	switch strings.TrimSpace(mode) {
	case "chat_agent", "agent_team", "vgt_code":
		return true
	default:
		return false
	}
}

func (e *RunEngine) CompleteAgent(id, report string, messages []json.RawMessage) (AgentRun, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	if run.Status != RunRunning {
		return AgentRun{}, errors.New("run is not active")
	}
	now := time.Now().UTC()
	run.Status = RunCompleted
	run.CompletedAt = &now
	run.UpdatedAt = now
	run.FinalReport = ClampRunDetail(report)
	run.AgentMessages = durableAgentMessages(run, messages)
	reportStep := RunStep{ID: fmt.Sprintf("step_%02d", len(run.Steps)+1), Kind: RunStepReport, Title: "Verifizierter Abschlussbericht", Status: StepVerified, Result: run.FinalReport, StartedAt: now, FinishedAt: now, MaxAttempts: 1, Attempts: 1}
	reportStep.IdempotencyKey = stepIdempotencyKey(reportStep)
	reportStep.EvidenceBefore = evidenceBeforeForStep(reportStep)
	reportStep.EvidenceAfter = evidenceAfterForStep(reportStep, reportStep.Result)
	reportStep.CheckpointHash = stepCheckpointHash(reportStep)
	run.Steps = append(run.Steps, reportStep)
	run.Trace = appendRunTrace(run.Trace, "completed", "Agent delivered final report.", "")
	run.Continuity.finalize(run, true)
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}

func (e *RunEngine) FailAgent(id, reason string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok || run.Status == RunCompleted || run.Status == RunCancelled {
		return
	}
	now := time.Now().UTC()
	run.Status = RunFailed
	run.FailureReason = ClampRunDetail(reason)
	run.CompletedAt = &now
	run.UpdatedAt = now
	run.Trace = appendRunTrace(run.Trace, "failed", run.FailureReason, "")
	run.Continuity.finalize(run, false)
	e.runs[id] = run
	_ = e.saveLocked()
}

// PauseOnTurnLimit suspends a run that exhausted its agent turn budget without
// failing it permanently. The operator can review the trace and resume.
func (e *RunEngine) PauseOnTurnLimit(id string, reachedTurn int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok || run.Status != RunRunning {
		return
	}
	run.Status = RunPaused
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "turn_limit_paused",
		fmt.Sprintf("Agent reached the %d-turn budget. Resume to continue or cancel to discard.", reachedTurn), "")
	e.runs[id] = run
	_ = e.saveLocked()
}
