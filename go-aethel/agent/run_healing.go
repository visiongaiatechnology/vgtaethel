// STATUS: DIAMANT VGT SUPREME
package agent

// SELF-HEALING EXECUTION CONTRACT
//
// A tool fault is an observation, not a termination. The run engine used to fail
// a run on the first tool error, which meant one unreadable directory or one
// hallucinated tool name destroyed an otherwise recoverable objective — and the
// operator saw the task abort midway with no path forward. DSH draws the same
// line: a fault becomes an observation the model can act on, and only a genuine
// authority denial fails closed.
//
// The distinction is explicit and enforced here:
//
//   - recoverable: the tool ran and reported a problem, or the name was unknown.
//     The fault is written into the step result, counted against a streak, and
//     handed back to the model as its next observation.
//   - fail closed: policy blocked the call, the profile lacks the capability, or
//     an operator-scripted (declarative) step failed. Those are authority
//     decisions, not environmental ones, and retrying them would be wrong.
//
// A streak exists so a model that keeps retrying a broken tool pauses the run for
// operator review instead of burning its whole budget in a loop.

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// maximumAgentTurns bounds one conversational run's model turns. The operator
	// can resume to extend it, which is recorded in TurnBudgetExtensions.
	maximumAgentTurns = 128
	// turnBudgetExtension is how many turns an operator resume grants.
	turnBudgetExtension = 24
	// maximumConsecutiveAgentToolFailures is the streak that pauses a run. It is
	// deliberately above a handful so ordinary exploration is never interrupted.
	maximumConsecutiveAgentToolFailures = 6
	// maximumCompletionRejections bounds how often the completion contract may
	// send an unfinished answer back before the run parks for review.
	maximumCompletionRejections = 6
	// maximumDelegatedChildren bounds the fan-out of one parent run.
	maximumDelegatedChildren = 3
	// maximumDelegatedTurns bounds a sub-agent's own turn budget.
	maximumDelegatedTurns = 12
	// delegatedRunBudgetUSD bounds a sub-agent's cost independently of its parent.
	delegatedRunBudgetUSD = 0.75
	// heartbeatInterval keeps the liveness marker fresh. It must stay well below
	// the shortest watchdog that reads it.
	heartbeatInterval = 15 * time.Second
)

// toolFaultClass names the reason a tool call did not produce a usable result.
type toolFaultClass string

const (
	// FaultPolicyBlocked: the policy engine refused the call.
	FaultPolicyBlocked toolFaultClass = "policy_blocked"
	// FaultCapabilityDenied: the run's profile does not hold the capability.
	FaultCapabilityDenied toolFaultClass = "capability_denied"
	// FaultApprovalRequired: the call needs a signed operator approval.
	FaultApprovalRequired toolFaultClass = "approval_required"
	// FaultToolUnknown: the model named a tool that is not registered.
	FaultToolUnknown toolFaultClass = "tool_unknown"
	// FaultInvalidArguments: the model's call did not satisfy the tool's declared schema. It
	// never reached the tool, so retrying with corrected arguments is the expected repair.
	FaultInvalidArguments toolFaultClass = "invalid_arguments"
	// FaultToolFailed: the tool ran and reported an error.
	FaultToolFailed toolFaultClass = "tool_failed"
	// FaultPostconditionFailed: the result did not contain the expected marker.
	FaultPostconditionFailed toolFaultClass = "postcondition_failed"
	// FaultRepeatedAction: the same call was already executed without progress.
	FaultRepeatedAction toolFaultClass = "repeated_action"
)

// toolFault is the structured reason a tool call failed. It implements error so
// it can travel the ordinary error path and still be classified at the boundary.
type toolFault struct {
	class       toolFaultClass
	recoverable bool
	detail      string
}

func (f *toolFault) Error() string {
	if f == nil {
		return "tool fault"
	}
	return string(f.class) + ": " + f.detail
}

func newToolFault(class toolFaultClass, recoverable bool, detail string) error {
	return &toolFault{class: class, recoverable: recoverable, detail: ClampRunDetail(detail)}
}

// asToolFault extracts a structured fault from an error chain.
func asToolFault(err error) (*toolFault, bool) {
	var fault *toolFault
	if errors.As(err, &fault) {
		return fault, fault != nil
	}
	return nil, false
}

// classifyToolError maps an execution error onto a fault. An error that already
// carries a fault keeps its class; anything else is an environmental failure and
// therefore recoverable, because the model can choose a different approach.
func classifyToolError(step RunStep, err error) *toolFault {
	if fault, ok := asToolFault(err); ok {
		return fault
	}
	return &toolFault{
		class:       FaultToolFailed,
		recoverable: isAgentIssuedStep(step),
		detail:      ClampRunDetail(err.Error()),
	}
}

// isAgentIssuedStep reports whether a step was created from a model tool call
// rather than written into the run by the operator. Only agent-issued steps carry
// a tool call id; a declarative step is an instruction, and a failing instruction
// must stay fail-closed instead of being handed back to the model as a hint.
func isAgentIssuedStep(step RunStep) bool {
	return step.Kind == RunStepTool && step.ToolCallID != ""
}

// recoveryHint tells the model what to do about a fault. A repeated action gets
// its own hint, because the generic advice to re-evaluate is exactly what the
// model already failed to do.
func recoveryHint(class toolFaultClass) string {
	switch class {
	case FaultRepeatedAction:
		return "recovery: This exact call already ran and did not change anything. Choose a different tool, different arguments, or conclude with the evidence you already have."
	case FaultToolUnknown:
		return "recovery: That tool name does not exist. Use only tool names from the provided tool list, or answer from the evidence you already have."
	case FaultInvalidArguments:
		return "recovery: The tool was NOT executed because its arguments did not match the declared schema. Read the field named in detail, correct exactly that field, and call the same tool again with valid arguments."
	case FaultApprovalRequired:
		return "recovery: The call needs operator approval. Continue with work that does not require it, or report what is blocked."
	case FaultPolicyBlocked, FaultCapabilityDenied:
		return "recovery: This run's authority does not cover that action. Continue within the granted scope and report the blocked intent."
	case FaultPostconditionFailed:
		return "recovery: The result did not contain the expected marker. Re-read the source or verify with a different tool before concluding."
	default:
		return "recovery: Re-evaluate the approach. Retry once with corrected arguments, use a different tool, or report what could not be completed."
	}
}

// renderToolFaultObservation turns a fault into the text the model reads next.
// It is deliberately explicit about the class and the recovery, so a model that
// is retrying blindly has the information to stop.
func renderToolFaultObservation(step RunStep, fault *toolFault) string {
	recoverable := "yes"
	if !fault.recoverable {
		recoverable = "no"
	}
	return fmt.Sprintf("TOOL_ERROR\nfault_class: %s\nrecoverable: %s\ntool: %s\ndetail: %s\n%s",
		fault.class, recoverable, firstNonEmptyString(step.ToolName, string(step.Kind)), fault.detail, recoveryHint(fault.class))
}

// ────────────────────────────────────────────────────────────────────
// Liveness
//
// A long inference is not a stalled one. The coder watchdog used to cancel a run
// that had simply been thinking for eight minutes, because the only signal it had
// was the last state write. The heartbeat is that missing signal.
// ────────────────────────────────────────────────────────────────────

// Touch refreshes the liveness marker without changing the run's status or its
// durable timestamps. A heartbeat is a sign of life, not a state transition: it
// must never move UpdatedAt, or every watchdog and every "last activity" display
// would report activity that did not happen.
func (e *RunEngine) Touch(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, ok := e.runs[id]
	if !ok {
		return
	}
	run.HeartbeatAt = time.Now().UTC()
	e.runs[id] = run
}

// Liveness returns the newest progress signal for a run.
func (e *RunEngine) Liveness(id string) time.Time {
	e.mu.RLock()
	defer e.mu.RUnlock()
	run, ok := e.runs[id]
	if !ok {
		return time.Time{}
	}
	latest := run.HeartbeatAt
	if run.UpdatedAt.After(latest) {
		latest = run.UpdatedAt
	}
	return latest
}

// StartHeartbeat keeps a run's liveness marker fresh until the returned stop
// function is called. It is idempotent: calling stop more than once is safe.
func (e *RunEngine) StartHeartbeat(id string) func() {
	done := make(chan struct{})
	var once sync.Once
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				e.Touch(id)
			}
		}
	}()
	return func() { once.Do(func() { close(done) }) }
}

// ────────────────────────────────────────────────────────────────────
// Durable recovery surfaces
// ────────────────────────────────────────────────────────────────────

// ReleaseAdvancing clears the in-flight guard for a run whose worker died. Without
// it a crashed worker left the run permanently un-advanceable.
func (e *RunEngine) ReleaseAdvancing(id string) {
	e.mu.Lock()
	delete(e.advancing, id)
	e.mu.Unlock()
}

// PauseWithReason parks a run for operator review while preserving everything it
// has already achieved. A pause is not a failure: the verified steps, the
// conversation and the trace all survive, and the operator can resume.
func (e *RunEngine) PauseWithReason(id, reason, detail string) (AgentRun, error) {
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
	if run.Status != RunRunning {
		return cloneRun(run), nil
	}
	run.Status = RunPaused
	run.Continuity.Phase = PhasePaused
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, firstNonEmptyString(reason, "paused"), ClampRunDetail(detail), "")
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

// RegisterCompletionRejection records that the completion contract refused an
// answer. It returns whether the run may still correct itself.
func (e *RunEngine) RegisterCompletionRejection(id, reason string) bool {
	e.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	run, ok := e.runs[id]
	if !ok {
		return false
	}
	run.Continuity.CompletionRejections++
	run.Continuity.Phase = PhaseVerifying
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "completion_rejected", ClampRunDetail(reason), "")
	e.runs[id] = run
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr == nil {
		e.mu.Unlock()
		unlocked = true
		_ = e.persist(data, revision)
	}
	return run.Continuity.CompletionRejections <= maximumCompletionRejections
}

// AppendAgentCorrection hands the model an operator-visible correction as the
// next user message, without discarding the conversation that produced the error.
func (e *RunEngine) AppendAgentCorrection(id, content string) (AgentRun, error) {
	message, err := marshalUserMessage(content)
	if err != nil {
		return AgentRun{}, err
	}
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
	if run.Status != RunRunning {
		return cloneRun(run), fmt.Errorf("run is not active: %s", run.Status)
	}
	run.AgentMessages = append(run.AgentMessages, message)
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "agent_correction", ClampRunDetail(content), "")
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

// RecordTraceEvent appends one operator-visible trace line.
func (e *RunEngine) RecordTraceEvent(id, event, detail string) {
	e.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	run, ok := e.runs[id]
	if !ok {
		return
	}
	run.Trace = appendRunTrace(run.Trace, event, ClampRunDetail(detail), "")
	run.UpdatedAt = time.Now().UTC()
	e.runs[id] = run
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr == nil {
		e.mu.Unlock()
		unlocked = true
		_ = e.persist(data, revision)
	}
}

// LinkDelegatedRun records the parent/child relation in both directions, so a
// sub-run is visible from the run that spawned it and a parent is visible from
// the sub-run.
func (e *RunEngine) LinkDelegatedRun(parentID, childID string) {
	e.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			e.mu.Unlock()
		}
	}()
	parent, ok := e.runs[parentID]
	if ok {
		already := false
		for _, existing := range parent.DelegatedRunIDs {
			if existing == childID {
				already = true
				break
			}
		}
		if !already {
			parent.DelegatedRunIDs = append(parent.DelegatedRunIDs, childID)
			parent.UpdatedAt = time.Now().UTC()
			e.runs[parentID] = parent
		}
	}
	child, ok := e.runs[childID]
	if ok {
		child.ParentRunID = parentID
		child.DelegationDepth = 1
		child.UpdatedAt = time.Now().UTC()
		e.runs[childID] = child
	}
	data, revision, encodeErr := e.encodeLocked()
	if encodeErr == nil {
		e.mu.Unlock()
		unlocked = true
		_ = e.persist(data, revision)
	}
}

// extendTurnBudget grants an operator resume more model turns than the run
// started with. Without this a run that paused on its turn limit could never make
// further progress, because resuming restored the same exhausted budget.
// runDeadlineExtension is how far an operator action pushes the run deadline forward.
const runDeadlineExtension = time.Hour

// extendRunDeadline pushes a run deadline forward when the operator acts on the run.
//
// The deadline exists to stop a runaway, not to put the operator on a clock. It was set
// once at creation and never moved, so a run that waited for an approval past its
// deadline was failed terminally by the very next Advance — the operator's approval was
// accepted, the step it unblocked was picked up, and the run died on the way in. All the
// work in the trace became unreachable, because a failed run cannot be resumed.
//
// Resuming and approving are both explicit operator decisions to keep going, so both
// grant the run another window. The extension is counted, so a run that keeps being
// revived is visible in the trace rather than silently immortal.
