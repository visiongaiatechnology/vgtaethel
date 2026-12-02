package agent

import (
	"encoding/json"
	"strings"
)

// ResolveChatAgentProfile chooses the profile a chat request runs under.
//
// It is not enough to choose the profile whose domain matches the words. The capability
// catalog turns an objective's intents into mandatory, verified effects, and a profile
// that does not hold the capability behind one of those effects can never satisfy it —
// the run has an objective it is structurally unable to complete and ends without
// finishing the task.
//
// The concrete case that exposed this: "halte diese Beobachtung fest" maps to
// global_watch_observe, which needs intelligence.write. Global Watch questions resolve to
// global_watch_operator, which is deliberately read-only, so the mandatory effect was
// unreachable for the profile the request had just been routed to. The domain match was
// right and the authority did not follow it.
func ResolveChatAgentProfile(request ChatAgentStartRequest) string {
	profile := resolveChatAgentProfileDomain(request)
	// Every route the prompt will offer has to be executable by the chosen profile, not
	// only the mandatory effects: the model follows the routes it is shown, and a
	// capability denial fails the run.
	routes := CapabilityRoutes(request.Objective, request.SphereActive)
	if len(routes) == 0 {
		return profile
	}
	if satisfiable, _, _ := profileCanSatisfyEffects(profile, routes); satisfiable {
		return profile
	}
	// The cross-domain runtime holds the widest authority, so it is the fallback that can
	// honour an effect the domain profile cannot. If even it cannot, the original choice
	// stands: silently changing it would only move the failure.
	if satisfiable, _, _ := profileCanSatisfyEffects("aethel_runtime", routes); satisfiable {
		return "aethel_runtime"
	}
	return profile
}

// resolveChatAgentProfileDomain maps a request onto the profile whose domain it names.
func resolveChatAgentProfileDomain(request ChatAgentStartRequest) string {
	if request.Mode == "vgt_code" {
		return "developer"
	}
	if request.SphereActive {
		return "sphere_workspace"
	}
	if request.LiveOperatorActive {
		return "browser_operator"
	}
	if objectiveRequestsShadowControl(request.Objective) {
		// SHADOW control needs the cross-domain runtime profile: the read-only
		// situational profile must not collect from sources or seal a dossier.
		return "aethel_runtime"
	}
	if requestHasGlobalWatchContext(request) {
		return "global_watch_operator"
	}
	if objectiveNeedsDeveloperProfile(request.Objective) || request.Mode == "agent_team" {
		return "developer"
	}
	return "aethel_runtime"
}

func RequiresChatOrchestrator(request ChatAgentStartRequest) bool {
	if request.Mode == "vgt_code" {
		return true
	}
	continuity := newContinuityState(request.Objective, request.SphereActive)
	probe := AgentRun{Objective: request.Objective, ProfileID: ResolveChatAgentProfile(request), SphereActive: request.SphereActive}
	return shouldUseOrchestrator(continuity.Tier, request.Objective, requiredExecutionEffects(probe))
}

func invokeAgentModel(run AgentRun, liveOperator bool) agentInferenceResult {
	orchestratorModel := strings.TrimSpace(run.OrchestratorModelID)
	if orchestratorModel == "" {
		orchestratorModel = run.ModelID
	}
	baseMessages := compactAgentContext(run, run.AgentMessages)
	if run.AgentTurn == 0 && shouldUseOrchestrator(run.Continuity.Tier, run.Objective, run.Continuity.ExpectedEffects) {
		if !needsDomainDraft(run) {
			result := invokeAgentModelStage(run, orchestratorModel, baseMessages, agentSystemContract(run), true, liveOperator)
			applyAgentFallbacks(&result, run)
			return result
		}
		draft := invokeAgentModelStage(run, run.ModelID, baseMessages, run.SystemPrompt+domainModelContract, false, liveOperator)
		if draft.Err != nil {
			return draft
		}
		envelope, err := json.Marshal(map[string]interface{}{
			"operator_objective": run.Objective,
			"domain_draft":       strings.TrimSpace(draft.Text),
			"sphere_active":      run.SphereActive,
			"required_effects":   requiredExecutionEffects(run),
		})
		if err != nil {
			return agentInferenceResult{Err: err}
		}
		messages := append([]json.RawMessage(nil), baseMessages...)
		orchestrationMessage, err := json.Marshal(map[string]string{"role": "user", "content": "AETHEL_EXECUTION_ENVELOPE\n" + string(envelope)})
		if err != nil {
			return agentInferenceResult{Err: err}
		}
		messages = append(messages, orchestrationMessage)
		result := invokeAgentModelStage(run, orchestratorModel, messages, agentSystemContract(run), run.Mode == "vgt_code" || shouldEnableAgentTools(run.Objective) || len(requiredExecutionEffects(run)) > 0, liveOperator)
		result.PreludeMessages = []json.RawMessage{orchestrationMessage}
		mergeInferenceAccounting(&result, draft)
		if len(result.ToolCalls) == 0 && strings.TrimSpace(result.Text) == "" && strings.TrimSpace(draft.Text) != "" && len(requiredExecutionEffects(run)) == 0 {
			result.Text = draft.Text
		}
		applyAgentFallbacks(&result, run)
		return result
	}
	if run.AgentTurn == 0 {
		result := invokeAgentModelStage(run, run.ModelID, baseMessages, run.SystemPrompt+domainModelContract, false, liveOperator)
		applyAgentFallbacks(&result, run)
		return result
	}
	result := invokeAgentModelStage(run, orchestratorModel, baseMessages, agentSystemContract(run), run.Mode == "vgt_code" || shouldEnableAgentTools(run.Objective) || len(requiredExecutionEffects(run)) > 0, liveOperator)
	applyAgentFallbacks(&result, run)
	return result
}

func needsDomainDraft(run AgentRun) bool {
	objective := normalizeAgentObjective(run.Objective)
	if objectiveNeedsDeveloperProfile(objective) || run.Mode == "agent_team" || run.Mode == "vgt_code" {
		return true
	}
	if run.SphereActive && containsAny(objective, "writer", "gedicht", "geschichte", "dokument", "artikel", "schreib", "autor") {
		return true
	}
	return run.Continuity.Tier == CognitiveAssisted || run.Continuity.Tier == CognitiveExtended
}

func mergeInferenceAccounting(target *agentInferenceResult, additional agentInferenceResult) {
	if target == nil {
		return
	}
	target.InputTokens += additional.InputTokens
	target.OutputTokens += additional.OutputTokens
	target.CachedTokens += additional.CachedTokens
	target.CostUSD += additional.CostUSD
	target.CostCalculated = target.CostCalculated && additional.CostCalculated
}
