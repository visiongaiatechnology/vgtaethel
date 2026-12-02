package agent

import (
	"errors"
	"fmt"
	"go-aethel/security"
	"time"
)

func (e *RunEngine) Get(id string) (AgentRun, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	run, ok := e.runs[id]
	return cloneRun(run), ok
}

func (e *RunEngine) PendingApproval(id string) (RunStep, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	run, ok := e.runs[id]
	if !ok || run.Status != RunWaitingApproval || run.ApprovalStepID == "" {
		return RunStep{}, false
	}
	for _, step := range run.Steps {
		if step.ID == run.ApprovalStepID && step.Status == StepWaitingApproval {
			return step, true
		}
	}
	return RunStep{}, false
}

func (e *RunEngine) Approve(id, token string, approvals *security.ApprovalManager, policy *security.PolicyEngine) (AgentRun, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	if run.Status != RunWaitingApproval || run.ApprovalStepID == "" {
		return AgentRun{}, errors.New("run is not waiting for approval")
	}
	stepIndex := -1
	for index := range run.Steps {
		if run.Steps[index].ID == run.ApprovalStepID && run.Steps[index].Status == StepWaitingApproval {
			stepIndex = index
			break
		}
	}
	if stepIndex < 0 {
		return AgentRun{}, errors.New("approval step not found")
	}
	step := &run.Steps[stepIndex]
	allowed, decision, report := policy.Evaluate(step.ToolName, string(step.ToolArgs), false)
	if allowed || decision != "needs_approval" {
		return AgentRun{}, errors.New("approval target policy state changed")
	}
	if err := approvals.Consume(token, step.ToolName, string(step.ToolArgs), report.Capability, id); err != nil {
		return AgentRun{}, err
	}
	// The operator has just acted on the run. If the clock ran out while it waited for
	// them, approving would otherwise walk straight into a terminal deadline failure.
	extendRunDeadline(&run)
	step.Status = StepPending
	step.ApprovalGranted = true
	step.StartedAt = time.Time{}
	step.FinishedAt = time.Time{}
	run.Status = RunRunning
	run.ApprovalStepID = ""
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "approval_consumed", "Operator approved exact pending action once.", step.ID)
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}

func (e *RunEngine) transition(id string, allowed map[RunStatus]bool, next RunStatus, event, detail string) (AgentRun, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	if !allowed[run.Status] {
		return AgentRun{}, fmt.Errorf("run cannot transition from %s to %s", run.Status, next)
	}
	run.Status = next
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, event, detail, "")
	if next == RunCompleted || next == RunCancelled || next == RunFailed {
		completed := run.UpdatedAt
		run.CompletedAt = &completed
	}
	switch next {
	case RunPaused:
		run.Continuity.Phase = PhasePaused
	case RunCancelled, RunFailed:
		run.Continuity.finalize(run, false)
	case RunCompleted:
		run.Continuity.finalize(run, true)
	}
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}
