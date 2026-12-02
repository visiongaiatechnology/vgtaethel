package agent

// WAITING-PLAN FLOW IN THE RUN ENGINE
//
// The known gap this file closes: `plan_propose` was policy-approved and stored a
// plan, but the run that proposed it simply continued to the next step. The
// operator's plan review was a separate decision that nothing connected back to the
// run — approving a plan marked a document and resumed nothing.
//
// The flow implemented here is:
//
//	step returns plan_pending_approval
//	  -> the run is parked in RunWaitingPlan, the step in StepWaitingPlan
//	  -> the plan step is NOT verified and the run does not advance
//	  -> the plan↔run↔step link is persisted on both sides
//	operator approves the plan
//	  -> ResumePlan validates the exact waiting relation, verifies the step
//	     exactly once, clears the wait, sets RunRunning and persists
//	  -> the chat driver is woken (bounded) and continues with the plan observation
//	     as the tool result the model was owed
//	operator rejects the plan
//	  -> RejectPlan fails the run with the operator's reason; no further tool runs
//
// Recovery: RestorePlanLinks rebuilds the relation from persisted state at startup,
// repairs missing links, and resolves decisions that were persisted while the
// application was down. A rejected or expired decision fails the run; an approved
// decision pauses it for an explicit operator resume, because no detatched model
// call is started during boot.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go-aethel/security"
)

// Sentinel errors for the waiting-plan flow. Handlers map these to HTTP statuses;
// callers must use errors.Is rather than matching text.
var (
	// ErrRunNotWaitingPlan means the run is not parked for a plan review. It is the
	// answer for a duplicate resume, a resume of a run that already continued, and a
	// resume of a run that was never parked in the first place.
	ErrRunNotWaitingPlan = errors.New("run is not waiting for a plan review")
	// ErrRunPlanMismatch means the run is parked, but for a different plan.
	ErrRunPlanMismatch = errors.New("run is waiting for a different plan")
	// ErrRunInvalidID means the run id does not satisfy the bounded resource id
	// format. The engine never scans for a run by a malformed id.
	ErrRunInvalidID = errors.New("invalid run id")
)

// SetPlanStore wires the durable plan store into the engine. It is called once at
// startup with the same instance the plan_propose skill and the operator API use.
func (e *RunEngine) SetPlanStore(store *PlanStore) {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.planStore = store
	e.mu.Unlock()
}

// planStoreRef reads the wired store under the state lock.
func (e *RunEngine) planStoreRef() *PlanStore {
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.planStore
}

// planPendingFromStep recognises the structured observation that parks a run. The
// status constant is shared with the skill, so the tool and the engine cannot drift
// on the marker.
func planPendingFromStep(step RunStep, result string) (string, bool) {
	if step.Kind != RunStepTool || step.ToolName != planProposeToolName {
		return "", false
	}
	var observation struct {
		Status string `json:"status"`
		PlanID string `json:"plan_id"`
	}
	if err := json.Unmarshal([]byte(result), &observation); err != nil {
		return "", false
	}
	if observation.Status != PlanPendingApprovalStatus {
		return "", false
	}
	if validatePlanID(observation.PlanID) != nil {
		return "", false
	}
	return observation.PlanID, true
}

// FindWaitingPlan returns the run parked for planID.
//
// It is the repair path for a missing run↔plan link: approval must resume the run
// even if the plan document could not be updated before a crash or a store fault.
func (e *RunEngine) FindWaitingPlan(planID string) (AgentRun, bool) {
	if e == nil {
		return AgentRun{}, false
	}
	if validatePlanID(planID) != nil {
		return AgentRun{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, run := range e.runs {
		if run.Status != RunWaitingPlan || run.WaitingPlanID != planID {
			continue
		}
		return cloneRun(run), true
	}
	return AgentRun{}, false
}

// waitingPlanStepLocked validates the exact waiting relation and returns the index
// of the parked step. It is the single gate both ResumePlan and RejectPlan use, so
// "wrong run", "wrong plan" and "not waiting" can never be mistaken for a valid
// decision.
func waitingPlanStepLocked(run AgentRun, planID string) (int, error) {
	if run.Status != RunWaitingPlan {
		return -1, fmt.Errorf("%w: status is %s", ErrRunNotWaitingPlan, run.Status)
	}
	if run.WaitingPlanID != planID {
		return -1, fmt.Errorf("%w: waiting for plan %q", ErrRunPlanMismatch, run.WaitingPlanID)
	}
	for index := range run.Steps {
		if run.Steps[index].ID == run.WaitingPlanStepID && run.Steps[index].Status == StepWaitingPlan {
			return index, nil
		}
	}
	return -1, fmt.Errorf("%w: parked step %q is missing", ErrRunNotWaitingPlan, run.WaitingPlanStepID)
}

// validateWaitingPlanIDs bounds both ids before the engine touches its state.
func validateWaitingPlanIDs(runID, planID string) error {
	if !security.SafeResourceIDPattern.MatchString(strings.TrimSpace(runID)) {
		return fmt.Errorf("%w: %q", ErrRunInvalidID, runID)
	}
	if err := validatePlanID(planID); err != nil {
		return err
	}
	return nil
}

// ResumePlan atomically releases a run parked for planID after the operator
// approved that plan.
//
// The mutation happens under one state lock: validate the waiting relation, verify
// the parked step exactly once (checkpoint hash and evidence are recorded), clear
// the wait, extend the deadline the way every operator decision does, set
// RunRunning, trace, encode. The encode is written outside the lock and the plan
// link is repaired afterwards. A second call for the same plan is rejected with
// ErrRunNotWaitingPlan because the wait is already gone — resume happens exactly
// once, even when two approvals race.
func (e *RunEngine) ResumePlan(runID, planID string) (AgentRun, error) {
	if e == nil {
		return AgentRun{}, errors.New("run engine unavailable")
	}
	if err := validateWaitingPlanIDs(runID, planID); err != nil {
		return AgentRun{}, err
	}
	e.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	run, ok := e.runs[runID]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	stepIndex, err := waitingPlanStepLocked(run, planID)
	if err != nil {
		return AgentRun{}, err
	}
	now := time.Now().UTC()
	step := &run.Steps[stepIndex]
	step.Status = StepVerified
	step.Error = ""
	step.FinishedAt = now
	step.CheckpointHash = stepCheckpointHash(*step)
	extendRunDeadline(&run)
	run.Status = RunRunning
	run.WaitingPlanID = ""
	run.WaitingPlanStepID = ""
	run.Continuity.Phase = PhaseVerifying
	run.Continuity.addEvidence(*step)
	run.UpdatedAt = now
	run.Trace = appendRunTrace(run.Trace, "plan_resumed",
		"Operator approved plan "+planID+"; the parked plan step is verified and the run continues.", step.ID)
	e.runs[runID] = run
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr != nil {
		return AgentRun{}, encodeErr
	}
	e.mu.Unlock()
	unlocked = true
	if err := e.persist(data, revision); err != nil {
		return AgentRun{}, err
	}
	e.bindWaitingPlanLink(runID, planID, step.ID)
	return cloneRun(run), nil
}

// RejectPlan terminates a run parked for a plan the operator rejected, with the
// operator's reason. No further tool step runs: the run is failed and the parked
// step is recorded as failed, not silently discarded.
func (e *RunEngine) RejectPlan(runID, planID, reason string) (AgentRun, error) {
	return e.closeWaitingPlan(runID, planID, "plan_rejected",
		"Plan rejected by operator: "+strings.TrimSpace(reason))
}

// closeWaitingPlan is the one terminal transition for a parked run. ResumePlan is
// its non-terminal counterpart; every path that ends a plan review goes through
// here so the wait fields are always cleared and the parked step is always closed.
func (e *RunEngine) closeWaitingPlan(runID, planID, event, failureReason string) (AgentRun, error) {
	if e == nil {
		return AgentRun{}, errors.New("run engine unavailable")
	}
	if err := validateWaitingPlanIDs(runID, planID); err != nil {
		return AgentRun{}, err
	}
	e.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	run, ok := e.runs[runID]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	stepIndex, err := waitingPlanStepLocked(run, planID)
	if err != nil {
		return AgentRun{}, err
	}
	now := time.Now().UTC()
	reason := ClampRunDetail(firstNonEmptyString(failureReason, "the plan review ended the run"))
	step := &run.Steps[stepIndex]
	step.Status = StepFailed
	step.Error = reason
	step.FinishedAt = now
	run.Status = RunFailed
	run.FailureReason = reason
	run.CompletedAt = &now
	run.WaitingPlanID = ""
	run.WaitingPlanStepID = ""
	run.UpdatedAt = now
	run.Trace = appendRunTrace(run.Trace, event, reason, step.ID)
	run.Continuity.finalize(run, false)
	e.runs[runID] = run
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr != nil {
		return AgentRun{}, encodeErr
	}
	e.mu.Unlock()
	unlocked = true
	if err := e.persist(data, revision); err != nil {
		return AgentRun{}, err
	}
	e.bindWaitingPlanLink(runID, planID, step.ID)
	return cloneRun(run), nil
}

// bindWaitingPlanLink persists the plan side of the link after the run state is
// durable. It never changes the run state: a link that cannot be written leaves the
// run in its already-durable state, and approval can still find it through
// FindWaitingPlan. The failure is traced instead of discarded.
func (e *RunEngine) bindWaitingPlanLink(runID, planID, stepID string) {
	store := e.planStoreRef()
	if store == nil {
		return
	}
	if _, err := store.BindRun(planID, runID, stepID); err != nil {
		e.RecordTraceEvent(runID, "plan_link_failed",
			"The plan could not be linked to this run: "+err.Error()+". Approval still resumes the run through its waiting plan id.")
	}
}

// bindWaitingPlanAfterAdvance runs after a run was durably parked. It links the plan
// and reconciles a decision the operator may already have made in the small window
// between the tool call and the parked state becoming durable: an approved plan
// resumes the run immediately, a rejected plan fails it. The returned run is the
// freshest durable state, so the caller never reports a wait that no longer exists.
func (e *RunEngine) bindWaitingPlanAfterAdvance(runID, planID, stepID string) AgentRun {
	store := e.planStoreRef()
	if store != nil {
		plan, err := store.BindRun(planID, runID, stepID)
		switch {
		case err != nil:
			e.RecordTraceEvent(runID, "plan_link_failed",
				"The plan could not be linked to this run: "+err.Error()+". Approval still resumes the run through its waiting plan id.")
		case plan.Status == PlanStatusApproved:
			if _, resumeErr := e.ResumePlan(runID, planID); resumeErr != nil {
				e.RecordTraceEvent(runID, "plan_resume_deferred",
					"The plan was already approved when the run parked, but the resume could not be applied: "+resumeErr.Error())
			}
		case plan.Status == PlanStatusRejected:
			if _, rejectErr := e.RejectPlan(runID, planID,
				firstNonEmptyString(plan.RejectionReason, "operator rejected the plan")); rejectErr != nil {
				e.RecordTraceEvent(runID, "plan_rejection_deferred",
					"The plan was already rejected when the run parked, but the rejection could not be applied: "+rejectErr.Error())
			}
		}
	}
	latest, ok := e.Get(runID)
	if !ok {
		return AgentRun{}
	}
	return latest
}

// RestorePlanLinks rebuilds the plan↔run relation from persisted state at startup
// and resolves review decisions that were durable before the application went down.
//
// Rules, in order:
//   - the plan no longer exists / belongs to another run: the run cannot be resumed
//     from it, so it is failed with an explicit reason instead of waiting for ever;
//   - a missing plan-side link is repaired from the run side;
//   - an approved plan leaves the run paused for an explicit operator resume, because
//     starting a detached model call during boot is not something a repair pass may
//     decide;
//   - a rejected or expired plan fails the run with that reason.
func (e *RunEngine) RestorePlanLinks(store *PlanStore) error {
	if e == nil || store == nil {
		return nil
	}
	type parkedRun struct {
		id     string
		planID string
		stepID string
	}
	e.mu.RLock()
	parked := make([]parkedRun, 0)
	for _, run := range e.runs {
		if run.Status == RunWaitingPlan && run.WaitingPlanID != "" {
			parked = append(parked, parkedRun{id: run.ID, planID: run.WaitingPlanID, stepID: run.WaitingPlanStepID})
		}
	}
	e.mu.RUnlock()
	var failures []error
	for _, waiting := range parked {
		plan, found, err := store.Get(waiting.planID)
		if err != nil {
			failures = append(failures, fmt.Errorf("run %s: plan %s: %w", waiting.id, waiting.planID, err))
			continue
		}
		if !found {
			if _, closeErr := e.closeWaitingPlan(waiting.id, waiting.planID, "plan_missing_after_restart",
				"The linked plan no longer exists; the run cannot be resumed from it. Ask the agent to propose a new plan."); closeErr != nil {
				failures = append(failures, closeErr)
			}
			continue
		}
		if plan.RunID != "" && plan.RunID != waiting.id {
			if _, closeErr := e.closeWaitingPlan(waiting.id, waiting.planID, "plan_link_conflict",
				"The linked plan belongs to run "+plan.RunID+", not to this run; it cannot be reviewed for this run."); closeErr != nil {
				failures = append(failures, closeErr)
			}
			continue
		}
		if plan.RunID == "" {
			if _, bindErr := store.BindRun(waiting.planID, waiting.id, waiting.stepID); bindErr != nil {
				failures = append(failures, fmt.Errorf("run %s: %w", waiting.id, bindErr))
				continue
			}
		}
		switch plan.Status {
		case PlanStatusApproved:
			if _, resumeErr := e.resumeApprovedPlanAfterRestart(waiting.id, waiting.planID); resumeErr != nil {
				failures = append(failures, resumeErr)
			}
		case PlanStatusRejected:
			if _, rejectErr := e.RejectPlan(waiting.id, waiting.planID, plan.RejectionReason); rejectErr != nil {
				failures = append(failures, rejectErr)
			}
		case PlanStatusExpired:
			if _, closeErr := e.closeWaitingPlan(waiting.id, waiting.planID, "plan_expired_after_restart",
				"The plan proposal expired before review; the run cannot continue. Ask the agent to propose a fresh plan."); closeErr != nil {
				failures = append(failures, closeErr)
			}
		}
	}
	return errors.Join(failures...)
}

// resumeApprovedPlanAfterRestart applies an approval that was persisted before the
// application stopped. The step is verified and the wait cleared, but the run is left
// Paused: the operator resumes it explicitly, which is both honest (nothing runs at
// boot) and recoverable through the existing resume path.
func (e *RunEngine) resumeApprovedPlanAfterRestart(runID, planID string) (AgentRun, error) {
	e.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	run, ok := e.runs[runID]
	if !ok {
		return AgentRun{}, errors.New("run not found")
	}
	stepIndex, err := waitingPlanStepLocked(run, planID)
	if err != nil {
		return AgentRun{}, err
	}
	now := time.Now().UTC()
	step := &run.Steps[stepIndex]
	step.Status = StepVerified
	step.Error = ""
	step.FinishedAt = now
	step.CheckpointHash = stepCheckpointHash(*step)
	run.Status = RunPaused
	run.WaitingPlanID = ""
	run.WaitingPlanStepID = ""
	run.Continuity.Phase = PhasePaused
	run.Continuity.addEvidence(*step)
	run.UpdatedAt = now
	run.Trace = appendRunTrace(run.Trace, "plan_approved_after_restart",
		"Plan "+planID+" was approved before the application restarted. The plan step is verified; resume the run to continue.",
		step.ID)
	e.runs[runID] = run
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr != nil {
		return AgentRun{}, encodeErr
	}
	e.mu.Unlock()
	unlocked = true
	if err := e.persist(data, revision); err != nil {
		return AgentRun{}, err
	}
	e.bindWaitingPlanLink(runID, planID, step.ID)
	return cloneRun(run), nil
}
