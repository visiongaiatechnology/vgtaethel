package agent

// STATUS: DIAMANT VGT SUPREME
//
// PLAN-MODE SKILL — `plan_propose`.
//
// The tool turns a model-proposed markdown plan into a durable, operator-reviewed
// record and returns a structured observation the model can act on. It is a
// deliberate first-class write tool rather than a prose instruction because a plan
// the operator cannot see and does not approve is just text in a transcript.
//
// Risk policy: the guard maps this tool to task.create / Moderate. In interactive
// mode the policy engine therefore returns needs_approval before the plan is even
// stored, and the plan review endpoint remains the second, explicit decision. The
// tool never executes anything from the plan; it only records the proposal.

import (
	"encoding/json"
	"fmt"

	"go-aethel/security"
)

// PlanProposalHeadline is the marker the operator surface and the model both see.
// It is a constant so the tool result, the frontend parser and the tests cannot
// drift.
const PlanProposalHeadline = "PLAN ZUR FREIGABE"

// PlanPendingApprovalStatus is the structured status the tool returns while the
// plan awaits operator review. The run engine recognises exactly this value to
// park the run in RunWaitingPlan instead of continuing to the next step.
const PlanPendingApprovalStatus = "plan_pending_approval"

// planProposeToolName is the tool name. The guard case, the capability catalog and
// the composition root all use this exact spelling through the skill itself.
const planProposeToolName = "plan_propose"

// PlanProposeSkill records an agent-proposed plan as pending operator review.
type PlanProposeSkill struct {
	// Store is optional at composition time: a nil store fails closed at execution
	// with an explicit message instead of making the whole tool surface
	// uncomposable. The run engine and the HTTP tool endpoint both surface the
	// error to the caller.
	Store *PlanStore
}

// PlanProposeArgs is the tool's argument object.
type PlanProposeArgs struct {
	Objective    string `json:"objective"`
	PlanMarkdown string `json:"plan_markdown"`
}

// PlanProposeResult is the structured observation returned to the agent. It is
// JSON so the plan-review surface can open the exact plan without re-parsing
// prose, and so the model receives an unambiguous instruction to wait.
type PlanProposeResult struct {
	Status      string `json:"status"`
	PlanID      string `json:"plan_id"`
	PlanStatus  string `json:"plan_status"`
	Headline    string `json:"headline"`
	Objective   string `json:"objective"`
	Instruction string `json:"instruction"`
}

func (s *PlanProposeSkill) Name() string { return planProposeToolName }

func (s *PlanProposeSkill) Description() string {
	return "Schlägt einen ausführlichen Ausführungsplan als Markdown-Entwurf vor. Der Plan wird gespeichert und erhält die Kennung plan_id; der Operator muss ihn im Plan-Review freigeben, bevor Schritte ausgeführt werden. Nach dem Aufruf keine schreibenden oder externen Aktionen beginnen, sondern auf die Freigabe warten."
}

func (s *PlanProposeSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }

func (s *PlanProposeSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"objective": map[string]interface{}{
				"type":        "string",
				"minLength":   1,
				"maxLength":   PlanObjectiveMaxChars,
				"description": "Das Ziel des Plans, in einem Satz (maximal 500 Zeichen).",
			},
			"plan_markdown": map[string]interface{}{
				"type":        "string",
				"minLength":   PlanMarkdownMinChars,
				"maxLength":   PlanMarkdownMaxChars,
				"description": "Der vollständige Plan als Markdown. Muss mit einer Überschrift (#) beginnen und 100 bis 20000 Zeichen enthalten.",
			},
		},
		"required":             []string{"objective", "plan_markdown"},
		"additionalProperties": false,
	}
}

// Execute validates the proposal, persists it as pending and returns the
// structured observation. Validation errors are returned as errors (the model
// receives a repair hint through the normal tool-fault path) and never create a
// partial record.
func (s *PlanProposeSkill) Execute(args json.RawMessage) (string, error) {
	if s == nil || s.Store == nil {
		return "", fmt.Errorf("plan store unavailable: plan_propose cannot record a proposal")
	}
	var input PlanProposeArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", fmt.Errorf("invalid plan_propose arguments: %w", err)
	}
	plan, err := s.Store.Create(input.Objective, input.PlanMarkdown)
	if err != nil {
		return "", fmt.Errorf("plan proposal rejected: %w", err)
	}
	result := PlanProposeResult{
		Status:     PlanPendingApprovalStatus,
		PlanID:     plan.ID,
		PlanStatus: plan.Status,
		Headline:   PlanProposalHeadline,
		Objective:  plan.Objective,
		Instruction: "Der Plan wurde gespeichert und wartet auf die Freigabe des Operators " +
			"im Plan-Review. Führe keinen Schritt dieses Plans aus, bevor der Operator ihn " +
			"freigegeben hat. Ist der Plan nicht freigegeben, warte auf die Anweisung des Operators " +
			"oder überarbeite den Plan.",
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return "", fmt.Errorf("encode plan proposal observation: %w", err)
	}
	return string(encoded), nil
}
