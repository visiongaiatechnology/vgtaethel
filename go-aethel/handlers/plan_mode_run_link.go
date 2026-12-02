package handlers

// PLAN REVIEW DECIDES THE LINKED RUN
//
// Approving or rejecting a plan is an operator decision about a run: the plan was
// proposed by one tool step of one run, and the run is parked until that decision
// exists. These helpers are the wiring between the durable plan record and the run
// engine:
//
//	approve -> RunEngine.ResumePlan (verify the parked step exactly once, continue)
//	reject  -> RunEngine.RejectPlan (fail the run with the operator's reason)
//	expired -> the linked run is failed instead of waiting for an unreviewable plan
//
// The resolution order is the plan-side link first and the run-side wait second, so
// a crash that lost the plan-side write does not make the run unreachable. Authorization
// is unchanged: these helpers run inside the existing operator endpoints, behind the
// same API auth gate as every /v1 path, and add no second gate.

import (
	"log"

	"go-aethel/agent"
)

// planRunOutcome is the operator-visible result of acting on the run linked to a plan.
// It is attached to the approval/rejection response so the caller can see that the run
// really continued (or why it did not) without a second request.
type planRunOutcome struct {
	RunID   string `json:"run_id"`
	Status  string `json:"status,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Resumed bool   `json:"resumed"`
	Error   string `json:"error,omitempty"`
}

func currentRunsEngine() *agent.RunEngine {
	if state == nil {
		return nil
	}
	return state.runs
}

// resolveWaitingRunForPlan returns the run that is parked for this exact plan.
func resolveWaitingRunForPlan(plan agent.Plan) (agent.AgentRun, bool) {
	engine := currentRunsEngine()
	if engine == nil {
		return agent.AgentRun{}, false
	}
	if plan.RunID != "" {
		if run, ok := engine.Get(plan.RunID); ok &&
			run.Status == agent.RunWaitingPlan && run.WaitingPlanID == plan.ID {
			return run, true
		}
	}
	// The plan-side link may be missing after a fault or a crash. The run side is
	// authoritative for the wait, so the plan is still actionable.
	return engine.FindWaitingPlan(plan.ID)
}

// recoverApprovedPlan handles the crash window between "approval persisted" and "run
// resumed". It returns the already-approved plan only when the linked run is still
// parked for it; every other duplicate approval stays the documented 409 conflict.
func recoverApprovedPlan(store *agent.PlanStore, planID string) (agent.Plan, error) {
	plan, found, err := store.Get(planID)
	if err != nil {
		return agent.Plan{}, err
	}
	if !found {
		return agent.Plan{}, agent.ErrPlanNotFound
	}
	if plan.Status != agent.PlanStatusApproved {
		return agent.Plan{}, agent.ErrPlanNotPending
	}
	if _, waiting := resolveWaitingRunForPlan(plan); !waiting {
		return agent.Plan{}, agent.ErrPlanNotPending
	}
	return plan, nil
}

// resumeRunForApprovedPlan resumes the run parked for an approved plan and wakes the
// chat driver when the run is conversational. It returns nil when the plan is not
// linked to a waiting run (a plan proposed through the tool endpoint has none).
func resumeRunForApprovedPlan(plan agent.Plan) *planRunOutcome {
	engine := currentRunsEngine()
	if engine == nil {
		return nil
	}
	run, waiting := resolveWaitingRunForPlan(plan)
	if !waiting {
		return nil
	}
	resumed, err := engine.ResumePlan(run.ID, plan.ID)
	if err != nil {
		log.Printf("[PLAN] run %s was not resumed for plan %s: %v", run.ID, plan.ID, err)
		return &planRunOutcome{RunID: run.ID, Status: string(run.Status), Error: err.Error()}
	}
	wakeChatRun(resumed)
	return &planRunOutcome{RunID: resumed.ID, Status: string(resumed.Status), Mode: resumed.Mode, Resumed: true}
}

// rejectRunForRejectedPlan terminates the run parked for a rejected plan. No further
// tool runs; the operator's reason is the run's failure reason.
func rejectRunForRejectedPlan(plan agent.Plan) *planRunOutcome {
	engine := currentRunsEngine()
	if engine == nil {
		return nil
	}
	run, waiting := resolveWaitingRunForPlan(plan)
	if !waiting {
		return nil
	}
	failed, err := engine.RejectPlan(run.ID, plan.ID, plan.RejectionReason)
	if err != nil {
		log.Printf("[PLAN] run %s was not failed for rejected plan %s: %v", run.ID, plan.ID, err)
		return &planRunOutcome{RunID: run.ID, Status: string(run.Status), Error: err.Error()}
	}
	return &planRunOutcome{RunID: failed.ID, Status: string(failed.Status), Mode: failed.Mode}
}

// failRunLinkedToExpiredPlan resolves the dead end of a plan that can no longer be
// reviewed: the run is failed with that reason instead of waiting for a decision the
// endpoint refuses to accept.
func failRunLinkedToExpiredPlan(store *agent.PlanStore, planID string) {
	if store == nil || planID == "" {
		return
	}
	plan, found, err := store.Get(planID)
	if err != nil || !found || plan.Status != agent.PlanStatusExpired {
		return
	}
	engine := currentRunsEngine()
	if engine == nil {
		return
	}
	run, waiting := resolveWaitingRunForPlan(plan)
	if !waiting {
		return
	}
	if _, failErr := engine.RejectPlan(run.ID, plan.ID,
		"the plan proposal expired before review; the agent must propose a fresh plan"); failErr != nil {
		log.Printf("[PLAN] run %s was not failed for expired plan %s: %v", run.ID, plan.ID, failErr)
	}
}

// wakeChatRun continues a conversational run whose durable state already says
// RunRunning. RequestChatAgentWake covers a worker that is still finishing its last
// pass; otherwise exactly one new worker is started. Both paths are bounded: at most
// one goroutine per run, and the registry guarantees it.
func wakeChatRun(run agent.AgentRun) {
	if !agent.IsConversationalRunMode(run.Mode) {
		return
	}
	if agent.RequestChatAgentWake(run.ID) {
		return
	}
	go agent.DriveChatAgentRun(run.ID, run.LiveOperator)
}
