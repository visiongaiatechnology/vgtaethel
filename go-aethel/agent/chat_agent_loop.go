package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/provider"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// driveChatAgentRun is the unguarded driving loop. It is called either by the
// guarded public entry point or, synchronously and already inside a supervised
// worker, by a delegation step.
func driveChatAgentRun(id string, liveOperator bool, runtime *agentState) {
	// A worker can only be started by a handler that had a runtime, but the check is
	// cheap and turns a nil dereference into a clean no-op.
	if runtime == nil || runtime.runs == nil {
		log.Printf("[AGENT WORKER] run %s cannot start: the agent runtime is not initialised", id)
		return
	}
	for {
		run, ok := runtime.runs.Get(id)
		if !ok || run.Status != RunRunning {
			return
		}
		if run.AgentTurn >= run.MaxAgentTurns {
			// Pause instead of hard-failing so the operator can review the
			// trace and resume the run with a higher turn budget if needed.
			runtime.runs.PauseOnTurnLimit(id, run.AgentTurn)
			return
		}

		progressed, stopped, err := executePendingChatSteps(run, runtime)
		if err != nil {
			// A tool fault is recovered inside the step engine and returned to
			// the model. Reaching this branch means a durable state invariant
			// broke, which is the only condition that still fails a run here.
			runtime.runs.FailAgent(id, err.Error())
			return
		}
		if stopped {
			return
		}
		if progressed {
			continue
		}
		if _, paused, budgetErr := runtime.runs.PauseForExhaustedBudget(id); budgetErr != nil {
			runtime.runs.FailAgent(id, budgetErr.Error())
			return
		} else if paused {
			return
		}

		run, _ = runtime.runs.Get(id)
		if _, beginErr := runtime.runs.BeginAgentInference(id); beginErr != nil {
			runtime.runs.FailAgent(id, beginErr.Error())
			return
		}
		result, continueRun := invokeAgentModelResilient(id, run, run.LiveOperator || liveOperator, runtime)
		if !continueRun {
			return
		}
		cost := result.CostUSD
		if !result.CostCalculated {
			cost = provider.CalculateInferenceCost(run.ModelID, result.InputTokens, result.OutputTokens, result.CachedTokens)
		}
		if cost > 0 || result.InputTokens > 0 || result.OutputTokens > 0 {
			_, costErr := runtime.runs.RecordInference(id, result.InputTokens, result.OutputTokens, result.CachedTokens, cost)
			if costErr != nil {
				runtime.runs.FailAgent(id, costErr.Error())
				return
			}
		}

		messages := append([]json.RawMessage(nil), run.AgentMessages...)
		for _, prelude := range result.PreludeMessages {
			messages = append(messages, append(json.RawMessage(nil), prelude...))
		}
		assistantMessage, err := marshalAssistantAgentMessage(result)
		if err != nil {
			runtime.runs.FailAgent(id, "Assistant response could not be persisted.")
			return
		}
		messages = append(messages, assistantMessage)
		if _, err := runtime.runs.UpdateAgentProgress(id, messages, run.AgentTurn+1, result.Text); err != nil {
			runtime.runs.FailAgent(id, err.Error())
			return
		}
		if len(result.ToolCalls) == 0 {
			text := strings.TrimSpace(result.Text)
			latest, _ := runtime.runs.Get(id)
			if rejection := agentCompletionRejection(latest, text); rejection != "" {
				if runtime.runs.RegisterCompletionRejection(id, rejection) {
					correction := buildCompletionCorrection(rejection)
					if _, appendErr := runtime.runs.AppendAgentCorrection(id, correction); appendErr != nil {
						runtime.runs.FailAgent(id, "Execution contract correction could not be persisted.")
						return
					}
					continue
				}
				// The correction budget is exhausted. The durable context is
				// preserved and the run is paused so nothing is silently lost.
				_, _ = runtime.runs.PauseWithReason(id, "completion_contract_paused",
					"Der Agent hat nach mehreren Korrekturversuchen kein verifiziertes Ergebnis geliefert. Grund: "+rejection+
						" Der vollständige Kontext bleibt erhalten; Resume setzt die Arbeit mit demselben Zustand fort.")
				return
			}
			_, err := runtime.runs.CompleteAgent(id, text, messages)
			if err != nil {
				runtime.runs.FailAgent(id, err.Error())
			}
			return
		}
		if _, err := runtime.runs.AppendAgentToolSteps(id, result.ToolCalls); err != nil {
			latest, _ := runtime.runs.Get(id)
			if latest.Status != RunPaused {
				runtime.runs.FailAgent(id, err.Error())
			}
			return
		}
	}
}

// maximumTransientInferenceAttempts bounds automatic provider retries for one
// model turn. Every attempt keeps the durable context; only the last one pauses.
const maximumTransientInferenceAttempts = 3

var transientInferenceBackoff = []time.Duration{2 * time.Second, 6 * time.Second, 12 * time.Second}

// inferenceFailureClass separates a recoverable transport fault from a
// configuration fault that no retry can resolve.
type inferenceFailureClass int

const (
	inferenceFailureNone inferenceFailureClass = iota
	inferenceFailureTransient
	inferenceFailureFatal
)

var providerStatusCodePattern = regexp.MustCompile(`API ERROR (\d{3})`)

// classifyInferenceFailure is deterministic and side-effect free.
func classifyInferenceFailure(err error) inferenceFailureClass {
	if err == nil {
		return inferenceFailureNone
	}
	message := err.Error()
	if match := providerStatusCodePattern.FindStringSubmatch(message); len(match) == 2 {
		if status, convErr := strconv.Atoi(match[1]); convErr == nil {
			switch {
			case status == 408, status == 409, status == 425, status == 429, status >= 500:
				return inferenceFailureTransient
			default:
				return inferenceFailureFatal
			}
		}
	}
	lower := strings.ToLower(message)
	for _, marker := range []string{
		"key nicht konfiguriert", "kein api-schlüssel", "kein api-schluessel",
		"provider registry unavailable", "invalid json body", "method not allowed",
		"provider is not available",
	} {
		if strings.Contains(lower, marker) {
			return inferenceFailureFatal
		}
	}
	// Malformed tool calls, stream breaks, cut connections, timeouts and empty
	// orchestration results are all recoverable by repeating the turn.
	return inferenceFailureTransient
}

// invokeAgentModelResilient runs one model turn with bounded, backed-off
// retries and a liveness heartbeat. It never discards durable agent state: a
// fault it cannot resolve pauses the run instead of failing it.
func invokeAgentModelResilient(id string, run AgentRun, liveOperator bool, runtime *agentState) (agentInferenceResult, bool) {
	var lastErr error
	for attempt := 0; attempt <= maximumTransientInferenceAttempts; attempt++ {
		current, ok := runtime.runs.Get(id)
		if !ok || current.Status != RunRunning {
			return agentInferenceResult{}, false
		}
		stopHeartbeat := runtime.runs.StartHeartbeat(id)
		result := invokeAgentModel(current, liveOperator)
		stopHeartbeat()
		if result.Err == nil {
			return result, true
		}
		// A failed attempt may already have consumed provider tokens (a stream
		// break happens after partial generation). Account them so a retry chain
		// cannot hide real spend from the operator budget.
		if result.InputTokens > 0 || result.OutputTokens > 0 || result.CostUSD > 0 {
			cost := result.CostUSD
			if !result.CostCalculated {
				cost = provider.CalculateInferenceCost(current.ModelID, result.InputTokens, result.OutputTokens, result.CachedTokens)
			}
			_, _ = runtime.runs.RecordInference(id, result.InputTokens, result.OutputTokens, result.CachedTokens, cost)
		}
		lastErr = result.Err
		if classifyInferenceFailure(result.Err) == inferenceFailureFatal {
			break
		}
		if attempt == maximumTransientInferenceAttempts {
			break
		}
		backoff := transientInferenceBackoff[min(attempt, len(transientInferenceBackoff)-1)]
		runtime.runs.RecordTraceEvent(id, "inference_retry",
			fmt.Sprintf("Provider turn failed (%s). Retrying in %s.", ClampRunDetail(result.Err.Error()), backoff))
		// The wait must observe a cancelled or paused run. Sleeping the full backoff
		// kept a worker alive for seconds after the operator had stopped it: wasted
		// work, and the goroutine outlived the run it belonged to.
		if !waitForRetryWindow(runtime.runs, id, backoff) {
			return agentInferenceResult{}, false
		}
		if latest, exists := runtime.runs.Get(id); !exists || latest.Status != RunRunning {
			return agentInferenceResult{}, false
		}
		// A malformed native tool call is corrected before the retry so the
		// model does not repeat the identical invalid output.
		if strings.Contains(strings.ToLower(result.Err.Error()), "invalid tool call") {
			_, _ = runtime.runs.AppendAgentCorrection(id,
				"TOOL_CALL_PROTOCOL_ERROR: The previous assistant message contained a tool call whose arguments were not valid JSON. Emit the next native tool call with strictly valid JSON arguments, or answer without a tool call.")
		}
	}
	if lastErr == nil {
		return agentInferenceResult{}, false
	}
	_, _ = runtime.runs.PauseWithReason(id, "provider_unavailable",
		"Der Modell-Provider war nach "+strconv.Itoa(maximumTransientInferenceAttempts+1)+
			" Versuchen nicht erreichbar: "+ClampRunDetail(lastErr.Error())+
			" Der vollständige Agentenkontext bleibt erhalten; Resume wiederholt genau diesen Modellzug.")
	return agentInferenceResult{}, false
}

// buildCompletionCorrection turns a deterministic rejection reason into the
// operator-channel instruction that the model must satisfy next.
func buildCompletionCorrection(reason string) string {
	return "EXECUTION CONTRACT REJECTED. " + reason +
		" Continue the same objective now: perform the next required native tool call, verify its real result, and only then report. " +
		"Never return a generic completion sentence, a promise of future work, or an intermediate status update as the final answer."
}

func executePendingChatSteps(run AgentRun, runtime *agentState) (progressed, stopped bool, err error) {
	// A tool step that was verified outside this loop still owes the model its tool
	// result. The operator's plan approval is exactly that case: ResumePlan verifies
	// the parked plan step, and the next provider request must answer that tool call
	// or the provider rejects the conversation. Reconciliation is idempotent, so it
	// also repairs a run resumed after a restart.
	delivered, deliverErr := deliverMissingToolResults(run, runtime)
	if deliverErr != nil {
		return false, false, deliverErr
	}
	if delivered {
		return true, false, nil
	}
	for _, step := range run.Steps {
		if step.Status != StepPending && step.Status != StepWaitingApproval && step.Status != StepWaitingPlan {
			continue
		}
		if step.Status == StepWaitingApproval || step.Status == StepWaitingPlan {
			return false, true, nil
		}
		updated, advanceErr := runtime.runs.Advance(run.ID, runtime.policy, runtime.skills)
		if advanceErr != nil {
			return false, false, advanceErr
		}
		if updated.Status == RunWaitingApproval || updated.Status == RunWaitingPlan || updated.Status == RunPaused {
			return true, true, nil
		}
		if updated.Status == RunFailed {
			return true, true, errors.New(updated.FailureReason)
		}
		if step.Kind == RunStepTool {
			completed := findRunStep(updated, step.ID)
			if completed == nil {
				return true, false, errors.New("tool step disappeared from the durable run state")
			}
			// A verified step carries either a real tool result or a
			// self-healing fault envelope. A failed agent step is still fed
			// back so the model never loses the observation channel and the
			// provider never sees an unanswered assistant tool call.
			if completed.Status != StepVerified && completed.Status != StepFailed {
				return true, false, errors.New("tool step did not produce a durable result")
			}
			content := completed.Result
			if completed.Status == StepFailed {
				content = "TOOL_ERROR\ntool: " + completed.ToolName + "\ndetail: " + completed.Error +
					"\nrecovery: Adapt the next action. Never repeat the identical failing call."
			} else {
				// Bound oversized results before they become context (spill pattern). The full
				// result remains in the durable run state for the UI.
				content = boundToolOutput(run.ID, completed.ToolName, completed.ID, content).Content
			}
			messages := append([]json.RawMessage(nil), updated.AgentMessages...)
			if !hasToolResult(messages, completed.ToolCallID) {
				toolMessage, marshalErr := json.Marshal(map[string]interface{}{"role": "tool", "tool_call_id": completed.ToolCallID, "name": completed.ToolName, "content": content})
				if marshalErr != nil {
					return true, false, marshalErr
				}
				messages = append(messages, toolMessage)
				if _, updateErr := runtime.runs.UpdateAgentProgress(run.ID, messages, updated.AgentTurn, ""); updateErr != nil {
					return true, false, updateErr
				}
			}
		}
		return true, false, nil
	}
	return false, false, nil
}

func findRunStep(run AgentRun, id string) *RunStep {
	for index := range run.Steps {
		if run.Steps[index].ID == id {
			return &run.Steps[index]
		}
	}
	return nil
}

// deliverMissingToolResults appends the result of every durable tool step that the
// conversation does not answer yet. A step becomes verified outside the driving loop
// when the operator approves a parked plan (ResumePlan) or when a run is resumed from
// a paused state after such a verification; in both cases the model must receive the
// tool result before it is asked to continue. The check is idempotent: a call id that
// already has a tool message is left untouched.
func deliverMissingToolResults(run AgentRun, runtime *agentState) (bool, error) {
	messages := append([]json.RawMessage(nil), run.AgentMessages...)
	delivered := false
	for _, step := range run.Steps {
		if step.Kind != RunStepTool || step.ToolCallID == "" {
			continue
		}
		if step.Status != StepVerified && step.Status != StepFailed {
			continue
		}
		if hasToolResult(messages, step.ToolCallID) {
			continue
		}
		content := step.Result
		if step.Status == StepFailed {
			content = "TOOL_ERROR\ntool: " + step.ToolName + "\ndetail: " + step.Error +
				"\nrecovery: Adapt the next action. Never repeat the identical failing call."
		} else {
			content = boundToolOutput(run.ID, step.ToolName, step.ID, content).Content
		}
		toolMessage, err := json.Marshal(map[string]interface{}{
			"role": "tool", "tool_call_id": step.ToolCallID, "name": step.ToolName, "content": content,
		})
		if err != nil {
			return false, err
		}
		messages = append(messages, toolMessage)
		delivered = true
	}
	if !delivered {
		return false, nil
	}
	if _, err := runtime.runs.UpdateAgentProgress(run.ID, messages, run.AgentTurn, ""); err != nil {
		return false, err
	}
	return true, nil
}

func hasToolResult(messages []json.RawMessage, callID string) bool {
	for _, raw := range messages {
		var message map[string]interface{}
		if json.Unmarshal(raw, &message) == nil && message["role"] == "tool" && message["tool_call_id"] == callID {
			return true
		}
	}
	return false
}

func marshalAssistantAgentMessage(result agentInferenceResult) (json.RawMessage, error) {
	message := map[string]interface{}{"role": "assistant", "content": result.Text}
	if result.Thinking != "" {
		message["reasoning_content"] = result.Thinking
	}
	if len(result.ToolCalls) > 0 {
		calls := make([]map[string]interface{}, 0, len(result.ToolCalls))
		for _, call := range result.ToolCalls {
			calls = append(calls, map[string]interface{}{"id": call.ID, "type": "function", "function": map[string]interface{}{"name": call.Name, "arguments": string(call.Arguments)}})
		}
		message["tool_calls"] = calls
	}
	return json.Marshal(message)
}

// waitForRetryWindow waits out a transient-inference backoff while remaining
// responsive to the operator. It returns false as soon as the run is no longer
// running, so a cancelled or paused run releases its worker immediately instead of
// after the full backoff.
func waitForRetryWindow(engine *RunEngine, id string, window time.Duration) bool {
	if engine == nil {
		return false
	}
	const pollInterval = 100 * time.Millisecond
	deadline := time.Now().Add(window)
	for {
		if latest, exists := engine.Get(id); !exists || latest.Status != RunRunning {
			return false
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return true
		}
		if remaining > pollInterval {
			remaining = pollInterval
		}
		time.Sleep(remaining)
	}
}
