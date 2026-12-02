package handlers

import (
	"encoding/json"
	"go-aethel/agent"
	"net/http"
)

func HandleChatAgentRuns(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request agent.ChatAgentStartRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "Invalid chat agent request", http.StatusBadRequest)
		return
	}
	request.ProfileID = agent.ResolveChatAgentProfile(request)
	if request.SphereActive {
		request.SystemPrompt += agent.SphereWorkspaceDirectives
	}
	if request.Mode == "vgt_code" {
		request.SystemPrompt += agent.VGTCodeWorkspaceDirectives
	}
	if selected, changed := state.providers.SelectAvailable(request.ModelID, state, false, request.LiveOperatorActive); changed {
		request.ModelID = selected.ID
	}
	if request.OrchestratorModelID == "" {
		request.OrchestratorModelID = request.ModelID
	}
	requiresOrchestrator := agent.RequiresChatOrchestrator(request)
	if requiresOrchestrator {
		if selected, changed := state.providers.SelectAvailable(request.OrchestratorModelID, state, true, request.LiveOperatorActive); changed {
			request.OrchestratorModelID = selected.ID
		}
	} else {
		request.OrchestratorModelID = request.ModelID
	}
	spec, _, err := state.providers.ValidateChat(request.ModelID, request.SystemPrompt, request.Messages, false, request.LiveOperatorActive)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if requiresOrchestrator {
		if _, orchestratorTools, orchestratorErr := state.providers.ValidateChat(request.OrchestratorModelID, request.SystemPrompt, request.Messages, true, request.LiveOperatorActive); orchestratorErr != nil || !orchestratorTools {
			http.Error(w, "orchestrator model is not verified for tool-capable runs", http.StatusBadRequest)
			return
		}
	}
	if request.CostBudgetUSD <= 0 {
		request.CostBudgetUSD = spec.DefaultRunBudget
	}
	runMode := "chat_agent"
	if request.Mode == "agent_team" || request.Mode == "vgt_code" {
		runMode = request.Mode
	}
	run, err := state.runs.Create(agent.CreateRunRequest{
		Objective: request.Objective, ProfileID: request.ProfileID, ModelID: request.ModelID, OrchestratorModelID: request.OrchestratorModelID,
		Mode: runMode, LiveOperator: request.LiveOperatorActive, SphereActive: request.SphereActive, SystemPrompt: request.SystemPrompt, AgentMessages: request.Messages,
		MaxAgentTurns: request.MaxAgentTurns, CostBudgetUSD: request.CostBudgetUSD, ReasoningEffort: request.ReasoningEffort,
		Steps: []agent.RunStep{{Kind: agent.RunStepPlan, Title: "Agentenziel und Ausführungsrahmen validieren"}},
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	run, err = state.runs.Start(run.ID)
	if err != nil {
		http.Error(w, "Run could not start", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(run)
	go agent.DriveChatAgentRun(run.ID, request.LiveOperatorActive)
}
