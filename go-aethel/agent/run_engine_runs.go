package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/security"
	"sort"
	"strings"
	"time"
)

func (e *RunEngine) Profiles() []AgentProfile {
	e.mu.RLock()
	defer e.mu.RUnlock()
	result := make([]AgentProfile, 0, len(e.profiles))
	for _, profile := range e.profiles {
		profile.AllowedCapabilities = append([]security.Capability(nil), profile.AllowedCapabilities...)
		result = append(result, profile)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func (e *RunEngine) Create(input CreateRunRequest) (AgentRun, error) {
	objective := strings.TrimSpace(input.Objective)
	if len([]rune(objective)) < 3 || len([]rune(objective)) > 8000 {
		return AgentRun{}, errors.New("objective must contain between 3 and 8000 characters")
	}
	profileID := strings.TrimSpace(input.ProfileID)
	if profileID == "" {
		profileID = "developer"
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	profile, ok := e.profiles[profileID]
	if !ok {
		return AgentRun{}, errors.New("unknown agent profile")
	}
	if len(input.Steps) == 0 {
		input.Steps = []RunStep{
			{Kind: RunStepPlan, Title: "Arbeitsplan bestätigen"},
			{Kind: RunStepReport, Title: "Ergebnis berichten"},
		}
	}
	if len(input.Steps) > profile.MaxSteps {
		return AgentRun{}, fmt.Errorf("profile allows at most %d steps", profile.MaxSteps)
	}
	if input.CostBudgetUSD <= 0 {
		input.CostBudgetUSD = 2
	}
	if input.CostBudgetUSD > 1000 {
		return AgentRun{}, errors.New("run cost budget exceeds operator safety limit")
	}
	for index := range input.Steps {
		step := &input.Steps[index]
		if step.Kind != RunStepPlan && step.Kind != RunStepTool && step.Kind != RunStepVerification && step.Kind != RunStepReport {
			return AgentRun{}, errors.New("invalid run step kind")
		}
		if strings.TrimSpace(step.Title) == "" || len([]rune(step.Title)) > 300 {
			return AgentRun{}, errors.New("every run step needs a title up to 300 characters")
		}
		if step.Kind == RunStepTool {
			if strings.TrimSpace(step.ToolName) == "" || len(step.ToolArgs) == 0 || !json.Valid(step.ToolArgs) {
				return AgentRun{}, errors.New("tool steps need a valid tool name and JSON arguments")
			}
		}
		if len(step.OutputSchema) > 0 && !json.Valid(step.OutputSchema) {
			return AgentRun{}, errors.New("step output schema must be valid JSON")
		}
		if step.MaxAttempts == 0 {
			step.MaxAttempts = 3
		}
		if step.MaxAttempts < 1 || step.MaxAttempts > 8 {
			return AgentRun{}, errors.New("step retry limit is outside safety boundary")
		}
		if step.RetryBackoff == 0 {
			step.RetryBackoff = time.Second
		}
		if step.RetryBackoff < 0 || step.RetryBackoff > 5*time.Second {
			return AgentRun{}, errors.New("step retry backoff is outside safety boundary")
		}
		if step.CompensationTool != "" && (len(step.CompensationArgs) == 0 || !json.Valid(step.CompensationArgs)) {
			return AgentRun{}, errors.New("compensation requires valid JSON arguments")
		}
		step.ID = fmt.Sprintf("step_%02d", index+1)
		step.IdempotencyKey = stepIdempotencyKey(*step)
		step.Status = StepPending
	}
	id, err := newRunID()
	if err != nil {
		return AgentRun{}, err
	}
	now := time.Now().UTC()
	maxTurns := input.MaxAgentTurns
	if maxTurns <= 0 {
		maxTurns = 24
	}
	if maxTurns > 128 {
		return AgentRun{}, errors.New("agent turn limit exceeds safety boundary")
	}
	runMode := strings.TrimSpace(input.Mode)
	if runMode == "" {
		runMode = "chat_agent"
	}
	timeout := input.TimeoutSeconds
	if timeout == 0 {
		timeout = 3600
	}
	if timeout < 1 || timeout > 86400 {
		return AgentRun{}, errors.New("run timeout is outside safety boundary")
	}
	run := AgentRun{ID: id, Objective: objective, ProfileID: profileID, ModelID: strings.TrimSpace(input.ModelID), OrchestratorModelID: strings.TrimSpace(input.OrchestratorModelID), ReasoningEffort: strings.ToLower(strings.TrimSpace(input.ReasoningEffort)), Mode: runMode, LiveOperator: input.LiveOperator, SphereActive: input.SphereActive, SystemPrompt: input.SystemPrompt, AgentMessages: append([]json.RawMessage(nil), input.AgentMessages...), MaxAgentTurns: maxTurns, Status: RunQueued, Steps: input.Steps, CreatedAt: now, UpdatedAt: now, DeadlineAt: now.Add(time.Duration(timeout) * time.Second), CostBudgetUSD: input.CostBudgetUSD, Continuity: newContinuityState(objective, input.SphereActive), DeadLetters: []DeadLetter{}, Compensations: []CompensationRecord{}}
	run.MaxSteps = e.profiles[profileID].MaxSteps
	run.Continuity.ExpectedEffects = requiredExecutionEffects(run)
	if len(run.Continuity.ExpectedEffects) > 0 && run.Continuity.Tier == CognitiveDirect {
		run.Continuity.Tier = CognitiveOperational
		run.Continuity.TokenBudget = defaultTokenBudget(CognitiveOperational)
	}
	run.Trace = appendRunTrace(run.Trace, "created", "Persistent agent run created.", "")
	e.runs[run.ID] = run
	if err := e.saveLocked(); err != nil {
		delete(e.runs, run.ID)
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}

func (e *RunEngine) List() []AgentRun {
	e.mu.RLock()
	defer e.mu.RUnlock()
	result := make([]AgentRun, 0, len(e.runs))
	for _, run := range e.runs {
		result = append(result, cloneRun(run))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].UpdatedAt.After(result[j].UpdatedAt) })
	return result
}

func (e *RunEngine) RecordCost(id string, costUSD float64) (AgentRun, error) {
	run, err := e.RecordInference(id, 0, 0, 0, costUSD)
	if err != nil || run.SpentUSD <= run.CostBudgetUSD {
		return run, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	run = e.runs[id]
	run.Status = RunPaused
	run.Continuity.Phase = PhasePaused
	run.UpdatedAt = time.Now().UTC()
	run.Trace = appendRunTrace(run.Trace, "budget_paused", "Run exceeded its operator-defined cost budget.", "")
	e.runs[id] = run
	if err := e.saveLocked(); err != nil {
		return AgentRun{}, err
	}
	return cloneRun(run), nil
}

func (e *RunEngine) RecordInference(id string, inputTokens, outputTokens, cachedTokens int, costUSD float64) (AgentRun, error) {
	if costUSD < 0 {
		return AgentRun{}, errors.New("negative run cost is invalid")
	}
	if inputTokens < 0 || outputTokens < 0 || cachedTokens < 0 {
		return AgentRun{}, errors.New("negative token usage is invalid")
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
	if run.Status == RunCompleted || run.Status == RunCancelled || run.Status == RunFailed {
		return AgentRun{}, errors.New("terminal run cannot accept cost")
	}
	run.SpentUSD += costUSD
	run.EstimatedCost = run.SpentUSD
	tokenLimitReached := run.Continuity.recordUsage(inputTokens, outputTokens, cachedTokens)
	if run.SpentUSD > run.CostBudgetUSD || tokenLimitReached {
		run.Trace = appendRunTrace(run.Trace, "budget_exhausted", "The current response was retained; another inference requires operator review.", "")
	}
	run.UpdatedAt = time.Now().UTC()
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
