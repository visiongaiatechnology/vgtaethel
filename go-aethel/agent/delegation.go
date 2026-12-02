package agent

// STATUS: DIAMANT VGT SUPREME
//
// BOUNDED SUB-AGENT DELEGATION
//
// A single agent that must research, collect and analyse at once spends most of
// its context on coordination. Delegation gives the orchestrator one explicit
// mechanism to hand a self-contained sub-objective to a worker with its own
// narrower authority, its own budget and its own durable trace — and to receive
// that worker's report as an ordinary tool observation.
//
// The delegation is deliberately constrained so it can never become an
// unbounded fan-out or a privilege escalation:
//
//   - one level only: a delegated child can never delegate again
//   - at most maximumDelegatedChildren children per parent
//   - the child profile must come from the closed delegation set below, and its
//     capabilities are enforced by the ordinary least-privilege profile check
//   - the child has its own turn budget and its own cost budget
//   - the child runs through the exact same self-healing lifecycle, so a child
//     fault pauses the child without breaking the parent
//
// The tool is synchronous: the parent waits for the child's verified report.
// That keeps the parent's execution chain linear and reproducible, and it means
// the child's result is real evidence in the parent's own run, not a promise.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"go-aethel/security"
)

// DelegationToolName is the reserved tool name intercepted by the run engine.
const DelegationToolName = "delegate_objective"

// delegatableProfiles is the closed set of least-privilege profiles a sub-agent
// may hold. The operator profile is deliberately absent: a sub-agent never
// inherits host control, messaging or secret use from its parent.
var delegatableProfiles = map[string]bool{
	"analyst":               true,
	"collector":             true,
	"researcher":            true,
	"case_worker":           true,
	"global_watch_operator": true,
}

// DelegateObjectiveSkill carries the schema of the delegation tool. Execution is
// performed by the run engine, which is the only layer that knows the parent
// run, its budget and its remaining delegation allowance. Calling the skill
// directly fails closed.
type DelegateObjectiveSkill struct{}

type delegateObjectiveArgs struct {
	Objective string `json:"objective"`
	ProfileID string `json:"profile_id"`
	Title     string `json:"title"`
}

func (s *DelegateObjectiveSkill) Name() string { return DelegationToolName }

func (s *DelegateObjectiveSkill) Description() string {
	return "Delegiert genau ein abgeschlossenes Teilziel an einen Unteragenten mit eigenem, engerem Faehigkeitsprofil und eigenem Budget. Der Unteragent arbeitet denselben selbstheilenden Lebenszyklus und liefert einen verifizierten Bericht zurueck. Nur fuer Teilziele verwenden, die ohne den restlichen Kontext eigenstaendig bearbeitbar sind."
}

func (s *DelegateObjectiveSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }

func (s *DelegateObjectiveSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"objective":  map[string]interface{}{"type": "string", "maxLength": 4000, "description": "Vollstaendiges, eigenstaendig bearbeitbares Teilziel."},
			"profile_id": map[string]interface{}{"type": "string", "enum": []string{"analyst", "collector", "researcher", "case_worker", "global_watch_operator"}, "description": "Faehigkeitsprofil des Unteragenten."},
			"title":      map[string]interface{}{"type": "string", "maxLength": 300, "description": "Kurzer, operatorlesbarer Titel des Teilauftrags."},
		},
		"required":             []string{"objective", "profile_id"},
		"additionalProperties": false,
	}
}

// Execute fails closed. Delegation is only valid inside a durable run.
func (s *DelegateObjectiveSkill) Execute(json.RawMessage) (string, error) {
	return "", errors.New("delegation must run through the agent run engine")
}

// delegationRequest is the validated, normalized delegation input.
type delegationRequest struct {
	Objective string
	ProfileID string
	Title     string
}

func parseDelegationRequest(step RunStep, engine *RunEngine) (delegationRequest, error) {
	var args delegateObjectiveArgs
	if err := json.Unmarshal(step.ToolArgs, &args); err != nil {
		return delegationRequest{}, newToolFault(FaultToolFailed, true, "invalid delegation arguments")
	}
	objective := strings.TrimSpace(args.Objective)
	if len([]rune(objective)) < 8 || len([]rune(objective)) > 4000 {
		return delegationRequest{}, newToolFault(FaultToolFailed, true, "a delegated objective must contain between 8 and 4000 characters")
	}
	profileID := strings.TrimSpace(args.ProfileID)
	if !delegatableProfiles[profileID] {
		return delegationRequest{}, newToolFault(FaultToolFailed, true,
			fmt.Sprintf("profile %q is not permitted for a delegated sub-agent", profileID))
	}
	if _, exists := engine.profiles[profileID]; !exists {
		return delegationRequest{}, newToolFault(FaultToolFailed, true, "the requested sub-agent profile is not registered")
	}
	title := strings.TrimSpace(args.Title)
	if title == "" {
		title = "Delegiert: " + firstLine(objective)
	}
	if len([]rune(title)) > 300 {
		title = string([]rune(title)[:300])
	}
	return delegationRequest{Objective: objective, ProfileID: profileID, Title: title}, nil
}

func firstLine(value string) string {
	if index := strings.IndexAny(value, "\r\n"); index >= 0 {
		value = value[:index]
	}
	value = strings.TrimSpace(value)
	if len([]rune(value)) > 120 {
		return string([]rune(value)[:120]) + "…"
	}
	return value
}

// executeDelegationStep creates one bounded child run, drives it to a terminal
// state and returns its verified report as the parent's tool observation.
func executeDelegationStep(engine *RunEngine, parent AgentRun, step RunStep) (string, bool, error) {
	request, err := parseDelegationRequest(step, engine)
	if err != nil {
		return "", false, err
	}
	if parent.DelegationDepth >= 1 {
		return "", false, newToolFault(FaultToolFailed, true,
			"a delegated sub-agent cannot delegate further; complete the sub-objective directly")
	}
	if len(parent.DelegatedRunIDs) >= maximumDelegatedChildren {
		return "", false, newToolFault(FaultToolFailed, true,
			fmt.Sprintf("this run already delegated %d sub-objectives", maximumDelegatedChildren))
	}
	modelID := resolveRuntimeModel(parent.OrchestratorModelID, true, false)
	if modelID == "" {
		modelID = resolveRuntimeModel(parent.ModelID, true, false)
	}
	if strings.TrimSpace(modelID) == "" {
		return "", false, newToolFault(FaultToolFailed, true, "no configured model is available for a sub-agent")
	}
	budget := parent.CostBudgetUSD - parent.SpentUSD
	if budget <= 0 || budget > delegatedRunBudgetUSD {
		budget = delegatedRunBudgetUSD
	}
	objective := request.Objective + "\n\nDELEGATED SUB-OBJECTIVE. The supervising agent has already scoped this work. Complete only this sub-objective, verify every effect with a tool result and return the concrete result. Do not request operator interaction."
	message, marshalErr := json.Marshal(map[string]string{"role": "user", "content": objective})
	if marshalErr != nil {
		return "", false, newToolFault(FaultToolFailed, true, "the delegated objective could not be prepared")
	}
	child, createErr := engine.Create(CreateRunRequest{
		Objective:           objective,
		ProfileID:           request.ProfileID,
		ModelID:             modelID,
		OrchestratorModelID: modelID,
		ReasoningEffort:     parent.ReasoningEffort,
		Mode:                "chat_agent",
		LiveOperator:        parent.LiveOperator,
		SphereActive:        parent.SphereActive,
		SystemPrompt:        parent.SystemPrompt,
		AgentMessages:       []json.RawMessage{message},
		MaxAgentTurns:       maximumDelegatedTurns,
		CostBudgetUSD:       budget,
		TimeoutSeconds:      900,
		Steps:               []RunStep{{Kind: RunStepPlan, Title: "Delegiertes Teilziel validieren"}},
	})
	if createErr != nil {
		return "", false, newToolFault(FaultToolFailed, true, "the sub-agent run could not be created: "+createErr.Error())
	}
	engine.LinkDelegatedRun(parent.ID, child.ID)
	if _, startErr := engine.Start(child.ID); startErr != nil {
		return "", false, newToolFault(FaultToolFailed, true, "the sub-agent run could not be started")
	}
	engine.RecordTraceEvent(child.ID, "delegation_accepted",
		fmt.Sprintf("Teilauftrag %q uebernommen durch Profil %s (Elternlauf %s).", request.Title, request.ProfileID, parent.ID))

	// The child drives through the same supervised loop as any other run. It is
	// started here as a goroutine so the parent's wait stays cancellable; the
	// parent then blocks until the child reaches a terminal state or its
	// wall-clock budget expires.
	childDone := make(chan struct{})
	go func() {
		defer close(childDone)
		security.ProtectBackgroundTask("agent.delegated_run", func() {
			DriveChatAgentRun(child.ID, parent.LiveOperator)
		})
	}()

	// The wait observes three things, not two.
	//
	// Waiting only on the child and the clock left a real gap: the child runs in its
	// own goroutine, so a parent that was cancelled while waiting simply stopped
	// looking, and the child kept running with nobody left to collect its result.
	// That is an orphan, and it is invisible from the parent because the parent is
	// already gone.
	//
	// The third case checks the parent. If the parent reached a terminal state or
	// disappeared, the child is cancelled before this returns.
	timer := time.NewTimer(delegatedRunTimeout)
	defer timer.Stop()
	parentWatch := time.NewTicker(500 * time.Millisecond)
	defer parentWatch.Stop()

waitForChild:
	for {
		select {
		case <-childDone:
			break waitForChild
		case <-timer.C:
			if _, err := engine.Cancel(child.ID); err != nil {
				log.Printf("[DELEGATION] Sub-Agent %s konnte nach Budgetueberschreitung nicht abgebrochen werden: %v", child.ID, err)
			}
			return "", false, newToolFault(FaultToolFailed, true, "the sub-agent exceeded its wall-clock budget and was cancelled")
		case <-parentWatch.C:
			parentNow, stillThere := engine.Get(parent.ID)
			if !stillThere || isTerminalRunStatus(parentNow.Status) {
				// The child is torn down because its supervisor is gone. A failure here
				// is reported rather than discarded: an uncancelled child is an orphan,
				// and an orphan that nothing records is the defect this guard closes.
				if _, err := engine.Cancel(child.ID); err != nil {
					log.Printf("[DELEGATION] Sub-Agent %s konnte nach Ende des Aufsichtslaufs nicht abgebrochen werden: %v", child.ID, err)
				}
				return "", false, newToolFault(FaultToolFailed, true,
					"the supervising run ended while the sub-agent was working; the sub-agent was cancelled")
			}
		}
	}

	final, ok := engine.Get(child.ID)
	if !ok {
		return "", false, newToolFault(FaultToolFailed, true, "the sub-agent run disappeared")
	}
	report, reportErr := renderDelegationReport(request, final)
	return report, false, reportErr
}

// isTerminalRunStatus reports whether a run has stopped and will not resume on its own.
//
// It exists for the orphan guard above: a child must not outlive the run that is
// waiting for it, and the only way to know the supervisor is gone is to ask whether
// it reached one of these states.
func isTerminalRunStatus(status RunStatus) bool {
	switch status {
	case RunCompleted, RunFailed, RunCancelled:
		return true
	default:
		return false
	}
}

// delegatedRunTimeout bounds the wall clock of one delegated sub-objective.
const delegatedRunTimeout = 12 * time.Minute

func renderDelegationReport(request delegationRequest, child AgentRun) (string, error) {
	var builder strings.Builder
	builder.WriteString("DELEGATED_RESULT\n")
	builder.WriteString("title: ")
	builder.WriteString(request.Title)
	builder.WriteString("\nprofile: ")
	builder.WriteString(request.ProfileID)
	builder.WriteString("\nchild_run_id: ")
	builder.WriteString(child.ID)
	builder.WriteString("\nstatus: ")
	builder.WriteString(string(child.Status))
	builder.WriteString("\n")

	verified := 0
	for _, step := range child.Steps {
		if step.Kind == RunStepTool && step.Status == StepVerified && step.Error == "" {
			verified++
		}
	}
	builder.WriteString(fmt.Sprintf("verified_tool_effects: %d\n", verified))

	switch child.Status {
	case RunCompleted:
		builder.WriteString("\nreport:\n")
		builder.WriteString(ClampRunDetail(strings.TrimSpace(child.FinalReport)))
		return builder.String(), nil
	case RunFailed, RunCancelled:
		builder.WriteString("\nfailure: ")
		builder.WriteString(ClampRunDetail(firstNonEmptyString(child.FailureReason, "the sub-agent did not reach a verified result")))
		builder.WriteString("\nrecovery: Re-scope the sub-objective, choose a different profile, or complete the work directly in this run.")
		return builder.String(), newToolFault(FaultToolFailed, true,
			"the delegated sub-objective did not produce a verified result")
	default:
		// The child paused for operator review. Its context is durable and the
		// parent must not silently continue as if the work were done.
		builder.WriteString("\nstate: ")
		builder.WriteString(string(child.Continuity.Phase))
		builder.WriteString("\nrecovery: The sub-agent is parked for operator review. Continue the objective in this run without that partial result and report the parked sub-run id.")
		return builder.String(), newToolFault(FaultToolFailed, true,
			"the delegated sub-objective is parked for operator review")
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
