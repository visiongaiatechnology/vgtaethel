package agent

// PLAN ↔ RUN LINK
//
// A plan proposed by an agent tool step belongs to exactly one run and to exactly
// one step of that run. The operator approval must wake *that* run, not merely mark
// a document approved, so the relation is durable on both sides:
//
//	plan.run_id / plan.step_id  — this file
//	run.waiting_plan_id / run.waiting_plan_step_id — run_engine_plan.go
//
// The link is stored on the plan because the plan is the record the operator
// reviews; the run side is the authority for "is this run parked". Binding is
// deliberately usable after the review decision: the two stores are written in a
// fixed order (run first, plan second), and a crash between the writes leaves a
// parked run with an unlinked or already-reviewed plan. A later approval, resume or
// restart reconciliation binds the link without changing a decision that was
// already made.

import (
	"fmt"
	"strings"

	"go-aethel/security"
)

// BindRun records that planID belongs to runID/stepID.
//
// It is idempotent for the identical link, refuses a conflicting one, and is safe
// to call after the plan was reviewed. That last property is what makes the crash
// window between "approve persisted" and "run resumed" repairable instead of a
// dead end.
func (s *PlanStore) BindRun(planID, runID, stepID string) (Plan, error) {
	if s == nil {
		return Plan{}, ErrPlanStoreUnavailable
	}
	if err := validatePlanID(planID); err != nil {
		return Plan{}, err
	}
	runID = strings.TrimSpace(runID)
	stepID = strings.TrimSpace(stepID)
	if !security.SafeResourceIDPattern.MatchString(runID) || !security.SafeResourceIDPattern.MatchString(stepID) {
		return Plan{}, fmt.Errorf("%w: run %q step %q", ErrPlanInvalidRunLink, runID, stepID)
	}
	s.mu.Lock()
	if err := s.readyLocked(); err != nil {
		s.mu.Unlock()
		return Plan{}, err
	}
	index := s.indexLocked(planID)
	if index < 0 {
		s.mu.Unlock()
		return Plan{}, ErrPlanNotFound
	}
	plan := s.plans[index]
	if plan.RunID == runID && plan.StepID == stepID {
		// Same link: a retry after a successful write, not a change.
		s.mu.Unlock()
		return plan, nil
	}
	if plan.RunID != "" || plan.StepID != "" {
		s.mu.Unlock()
		return Plan{}, fmt.Errorf("%w: plan %q already belongs to run %q", ErrPlanRunLinkConflict, planID, plan.RunID)
	}
	now := s.now().UTC()
	s.plans[index].RunID = runID
	s.plans[index].StepID = stepID
	s.plans[index].UpdatedAt = now
	updated := s.plans[index]
	snapshot, revision := s.snapshotLocked()
	s.mu.Unlock()
	if err := s.persist(snapshot, revision); err != nil {
		return Plan{}, err
	}
	return updated, nil
}
