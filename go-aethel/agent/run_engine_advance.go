package agent

import (
	"errors"
	"fmt"
	"go-aethel/security"
	"go-aethel/skills"
	"strings"
	"time"
)

// Advance executes at most one durable step. The caller can safely invoke it
// repeatedly; pause, cancellation and approval always take effect between steps.
func (e *RunEngine) Advance(id string, policy *security.PolicyEngine, registry *skills.SkillRegistry) (AgentRun, error) {
	e.mu.Lock()
	run, ok := e.runs[id]
	if !ok {
		e.mu.Unlock()
		return AgentRun{}, errors.New("run not found")
	}
	if run.Status != RunRunning {
		e.mu.Unlock()
		return cloneRun(run), fmt.Errorf("run is not active: %s", run.Status)
	}
	if !run.DeadlineAt.IsZero() && !time.Now().UTC().Before(run.DeadlineAt) {
		now := time.Now().UTC()
		run.Status = RunFailed
		run.FailureReason = "run deadline exceeded"
		run.CompletedAt = &now
		run.UpdatedAt = now
		run.Trace = appendRunTrace(run.Trace, "deadline_exceeded", run.FailureReason, "")
		e.runs[id] = run
		data, revision, encodeErr := e.encodeLocked()
		e.mu.Unlock()
		if encodeErr != nil {
			return cloneRun(run), encodeErr
		}
		return cloneRun(run), e.persist(data, revision)
	}
	if e.advancing[id] {
		e.mu.Unlock()
		return cloneRun(run), errors.New("run step is already advancing")
	}
	profile := e.profiles[run.ProfileID]
	nextIndex := -1
	for i := range run.Steps {
		if run.Steps[i].Status == StepPending || run.Steps[i].Status == StepWaitingApproval {
			nextIndex = i
			break
		}
	}
	if nextIndex == -1 {
		now := time.Now().UTC()
		run.Status = RunCompleted
		run.CompletedAt = &now
		run.UpdatedAt = now
		run.Trace = appendRunTrace(run.Trace, "completed", "All steps verified.", "")
		run.Continuity.finalize(run, true)
		e.runs[id] = run
		data, revision, encodeErr := e.encodeLocked()
		e.mu.Unlock()
		if encodeErr != nil {
			return cloneRun(run), encodeErr
		}
		return cloneRun(run), e.persist(data, revision)
	}
	step := run.Steps[nextIndex]
	for _, completedStep := range run.Steps {
		if completedStep.ID != step.ID && completedStep.Status == StepVerified && completedStep.IdempotencyKey != "" && completedStep.IdempotencyKey == step.IdempotencyKey {
			now := time.Now().UTC()
			step.Status = StepVerified
			step.Result = completedStep.Result
			step.EvidenceBefore = completedStep.EvidenceBefore
			step.EvidenceAfter = completedStep.EvidenceAfter
			step.EvidenceChanged = completedStep.EvidenceChanged
			step.CheckpointHash = completedStep.CheckpointHash
			step.StartedAt, step.FinishedAt = now, now
			run.Steps[nextIndex] = step
			run.Trace = appendRunTrace(run.Trace, "step_idempotent_replay", "Reused verified result for identical idempotency key.", step.ID)
			run.UpdatedAt = now
			e.runs[id] = run
			data, revision, encodeErr := e.encodeLocked()
			e.mu.Unlock()
			if encodeErr != nil {
				return cloneRun(run), encodeErr
			}
			return cloneRun(run), e.persist(data, revision)
		}
	}
	if step.Status == StepWaitingApproval {
		run.Status = RunWaitingApproval
		run.ApprovalStepID = step.ID
		run.UpdatedAt = time.Now().UTC()
		run.Trace = appendRunTrace(run.Trace, "waiting_approval", "Tool step requires a signed operator approval.", step.ID)
		e.runs[id] = run
		data, revision, encodeErr := e.encodeLocked()
		e.mu.Unlock()
		if encodeErr != nil {
			return cloneRun(run), encodeErr
		}
		return cloneRun(run), e.persist(data, revision)
	}
	step.Status = StepRunning
	step.StartedAt = time.Now().UTC()
	run.Steps[nextIndex] = step
	run.UpdatedAt = step.StartedAt
	run.Trace = appendRunTrace(run.Trace, "step_started", step.Title, step.ID)
	e.runs[id] = run
	e.advancing[id] = true
	// This save fires on every tool call, so it must not hold the state lock
	// across the write: while a step starts, the Run Center and every parent
	// polling a delegated child still need to read the engine.
	startData, startRevision, startErr := e.encodeLocked()
	if startErr != nil {
		delete(e.advancing, id)
		e.mu.Unlock()
		return AgentRun{}, startErr
	}
	e.mu.Unlock()
	if err := e.persist(startData, startRevision); err != nil {
		// The step is marked running in memory but its start is not durable. Clear
		// the in-flight guard so the run is not left permanently un-advanceable.
		e.mu.Lock()
		delete(e.advancing, id)
		e.mu.Unlock()
		return AgentRun{}, err
	}
	// Execute outside the run lock. The final update re-reads the run so a
	// concurrent pause/cancel cannot be overwritten by a stale snapshot.
	evidenceBefore := evidenceBeforeForStep(step)
	result, waitingApproval, executionErr := executeRunStep(step, run, profile, policy, registry, e)
	attempts := 1
	for executionErr != nil && step.RetrySafe && !isRecoverableReadScopeError(&step, executionErr) && attempts < step.MaxAttempts {
		timer := time.NewTimer(step.RetryBackoff)
		<-timer.C
		e.mu.RLock()
		latest, exists := e.runs[id]
		continueRun := exists && latest.Status == RunRunning && (latest.DeadlineAt.IsZero() || time.Now().UTC().Before(latest.DeadlineAt))
		e.mu.RUnlock()
		if !continueRun {
			break
		}
		attempts++
		result, waitingApproval, executionErr = executeRunStep(step, run, profile, policy, registry, e)
		if waitingApproval {
			break
		}
	}
	evidenceAfter := ""
	if !waitingApproval {
		evidenceAfter = evidenceAfterForStep(step, result)
	} else {
		evidenceBefore = ""
	}

	e.mu.Lock()
	// The unlock stays deferred so every early return below remains correct, and
	// is suppressed on the success path where the write happens after release.
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	delete(e.advancing, id)
	run, ok = e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run removed during execution")
	}
	current := &run.Steps[nextIndex]
	if run.Status == RunCancelled || run.Status == RunPaused {
		current.Status = StepPending
		current.StartedAt = time.Time{}
		run.Trace = appendRunTrace(run.Trace, "step_deferred", "Step result discarded because operator changed run state.", current.ID)
		run.UpdatedAt = time.Now().UTC()
		e.runs[id] = run
		data, revision, encodeErr := e.encodeLocked()
		if encodeErr != nil {
			return cloneRun(run), encodeErr
		}
		e.mu.Unlock()
		unlocked = true
		return cloneRun(run), e.persist(data, revision)
	}
	current.FinishedAt = time.Now().UTC()
	current.Attempts += attempts
	current.EvidenceBefore = evidenceBefore
	current.EvidenceAfter = evidenceAfter
	current.EvidenceChanged = evidenceBefore != "" && evidenceAfter != "" && evidenceBefore != evidenceAfter
	// The plan id is kept for the post-persist reconciliation; it is only set when
	// this step parked the run for operator plan review.
	parkedPlanID := ""
	if waitingApproval {
		current.Status = StepWaitingApproval
		current.Result = ""
		run.Status = RunWaitingApproval
		run.ApprovalStepID = current.ID
		run.Trace = appendRunTrace(run.Trace, "approval_requested", result, current.ID)
	} else if planID, planPending := planPendingFromStep(*current, result); planPending {
		// The tool ran and produced a plan, but the plan review is a separate
		// operator decision. Parking the run here is what prevents the model from
		// executing the plan it just wrote: the step stays StepWaitingPlan (not
		// verified) and no further step is selected until ResumePlan.
		current.Status = StepWaitingPlan
		current.Result = ClampRunDetail(result)
		current.Error = ""
		parkedPlanID = planID
		run.Status = RunWaitingPlan
		run.WaitingPlanID = planID
		run.WaitingPlanStepID = current.ID
		run.ToolCalls++
		run.Continuity.Phase = PhasePlanning
		run.Trace = appendRunTrace(run.Trace, "waiting_plan",
			"Plan "+planID+" is pending operator review. The run is parked; no further step runs until the plan is approved or rejected.",
			current.ID)
	} else if executionErr != nil && isRecoverableReadScopeError(current, executionErr) {
		// A read outside the jail is not an execution failure: the agent needs
		// the real, bounded result in its context so it can request a read mount
		// and continue. Writes and every other failure remain fail-closed.
		current.Status = StepVerified
		current.Error = ClampRunDetail(executionErr.Error())
		current.Result = ClampRunDetail("TOOL_ERROR: " + current.Error + "\nRECOVERY: Request fs_mount_folder with access 'read' for this exact existing folder, then retry the original source inspection tool. Do not attempt a write operation outside the VGT workspace.")
		run.ToolCalls++
		run.Trace = appendRunTrace(run.Trace, "tool_recoverable_scope_error", current.Error, current.ID)
	} else if executionErr != nil {
		// A tool fault is an observation, not a termination. The model receives
		// the classified reason and a concrete recovery path, and the streak is
		// counted so a blind retry loop parks the run instead of burning the
		// budget. Only authority denials and operator-scripted steps fail closed.
		fault := classifyToolError(*current, executionErr)
		if fault.recoverable {
			current.Status = StepVerified
			current.Error = ClampRunDetail(fault.detail)
			// A tool that produced real output before failing keeps that output
			// ahead of the envelope. A delegated sub-run, for example, returns its
			// full report and only then reports that the sub-objective was parked;
			// discarding the report would hide which child run needs attention.
			envelope := renderToolFaultObservation(*current, fault)
			if strings.TrimSpace(result) != "" {
				current.Result = ClampRunDetail(result + "\n\n" + envelope)
			} else {
				current.Result = ClampRunDetail(envelope)
			}
			current.CheckpointHash = stepCheckpointHash(*current)
			run.ToolCalls++
			run.ConsecutiveToolFailures++
			run.Trace = appendRunTrace(run.Trace, "tool_fault", string(fault.class)+": "+fault.detail, current.ID)
			if run.ConsecutiveToolFailures >= maximumConsecutiveAgentToolFailures {
				run.Status = RunPaused
				run.Continuity.Phase = PhasePaused
				run.Trace = appendRunTrace(run.Trace, "tool_fault_budget_paused",
					fmt.Sprintf("%d recoverable tool faults in a row. Resume to continue, or cancel to discard.", run.ConsecutiveToolFailures), "")
			}
		} else {
			current.Status = StepFailed
			current.Error = ClampRunDetail(fault.detail)
			run.Status = RunFailed
			run.FailureReason = current.Error
			completed := current.FinishedAt
			run.CompletedAt = &completed
			run.Trace = appendRunTrace(run.Trace, "step_failed", current.Error, current.ID)
			run.DeadLetters = append(run.DeadLetters, DeadLetter{StepID: current.ID, IdempotencyKey: current.IdempotencyKey, Attempts: current.Attempts, Error: current.Error, FailedAt: current.FinishedAt})
		}
	} else {
		current.Status = StepVerified
		current.Result = ClampRunDetail(result)
		if validationErr := validateStepOutput(*current); validationErr != nil {
			current.Status = StepFailed
			current.Error = ClampRunDetail(validationErr.Error())
			run.Status = RunFailed
			run.FailureReason = current.Error
			completed := current.FinishedAt
			run.CompletedAt = &completed
			run.DeadLetters = append(run.DeadLetters, DeadLetter{StepID: current.ID, IdempotencyKey: current.IdempotencyKey, Attempts: current.Attempts, Error: current.Error, FailedAt: current.FinishedAt})
			run.Trace = appendRunTrace(run.Trace, "postcondition_failed", current.Error, current.ID)
		} else {
			current.CheckpointHash = stepCheckpointHash(*current)
		}
		if current.Kind == RunStepTool {
			run.ToolCalls++
		}
		if current.Status == StepVerified {
			run.Trace = appendRunTrace(run.Trace, "step_verified", current.Title, current.ID)
			run.Continuity.Phase = PhaseVerifying
			run.Continuity.addEvidence(*current)
			// A verified success proves the environment and the approach are
			// working again, so the fault streak starts over and the recovery is
			// recorded — an operator reading the trace must see that the run
			// recovered rather than merely that it faulted.
			if run.ConsecutiveToolFailures > 0 {
				run.Trace = appendRunTrace(run.Trace, "tool_fault_recovered",
					fmt.Sprintf("Verified success after %d consecutive tool fault(s).", run.ConsecutiveToolFailures), current.ID)
			}
			run.ConsecutiveToolFailures = 0
		}
	}
	run.UpdatedAt = time.Now().UTC()
	e.runs[id] = run
	// One Advance is one tool call, which is the unit of work in a coding run.
	// Encoding under the lock and writing after release keeps the run list
	// readable while steps execute.
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr != nil {
		return AgentRun{}, encodeErr
	}
	e.mu.Unlock()
	unlocked = true
	if err := e.persist(data, revision); err != nil {
		return AgentRun{}, err
	}
	if parkedPlanID != "" {
		// The run is durably parked. Link the plan and reconcile a decision the
		// operator may already have made; the returned run is the freshest state.
		return e.bindWaitingPlanAfterAdvance(run.ID, parkedPlanID, current.ID), nil
	}
	return cloneRun(run), nil
}
