package agent

// STATUS: DIAMANT VGT SUPREME
//
// Contract tests for the `plan_propose` skill: name/risk/schema, fail-closed
// behaviour without a store, and the structured observation the model receives.

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
)

func newPlanProposeSkill(t *testing.T) (*PlanProposeSkill, *PlanStore) {
	t.Helper()
	store := NewPlanStore(filepath.Join(t.TempDir(), "agent_plans.json"))
	if err := store.Fault(); err != nil {
		t.Fatalf("plan store fault: %v", err)
	}
	return &PlanProposeSkill{Store: store}, store
}

func planProposeArgs(objective, planMarkdown string) json.RawMessage {
	encoded, _ := json.Marshal(PlanProposeArgs{Objective: objective, PlanMarkdown: planMarkdown})
	return encoded
}

func TestPlanProposeSkillContract(t *testing.T) {
	skill := &PlanProposeSkill{}
	if skill.Name() != "plan_propose" {
		t.Fatalf("tool name = %q", skill.Name())
	}
	if skill.RiskLevel() != security.RiskModerate {
		t.Fatalf("risk level = %s, want Moderate (approval-gated, never auto-approved in interactive mode)", skill.RiskLevel())
	}
	if description := strings.TrimSpace(skill.Description()); len(description) < 40 {
		t.Fatalf("description is too thin for the model: %q", description)
	}
	parameters := skill.Parameters()
	if parameters["type"] != "object" {
		t.Fatalf("schema type = %v", parameters["type"])
	}
	properties, ok := parameters["properties"].(map[string]interface{})
	if !ok {
		t.Fatal("schema has no properties object")
	}
	for _, field := range []string{"objective", "plan_markdown"} {
		property, exists := properties[field]
		if !exists {
			t.Fatalf("schema does not declare %q", field)
		}
		propertyObject, ok := property.(map[string]interface{})
		if !ok || propertyObject["type"] != "string" {
			t.Fatalf("schema field %q is not a string", field)
		}
	}
	// The published schema must accept exactly the arguments the skill accepts.
	if err := ValidateToolArguments(parameters, planProposeArgs("Ziel", validTestPlanMarkdown("Schema"))); err != nil {
		t.Fatalf("valid arguments rejected by the schema validator: %v", err)
	}
	if err := ValidateToolArguments(parameters, json.RawMessage(`{"objective":"Ziel"}`)); err == nil {
		t.Fatal("schema validator accepted a proposal without plan_markdown")
	}
	if err := ValidateToolArguments(parameters, json.RawMessage(`{"objective":42,"plan_markdown":"# X"}`)); err == nil {
		t.Fatal("schema validator accepted a non-string objective")
	}
	if err := ValidateToolArguments(parameters, json.RawMessage(`{"objective":"Ziel","plan_markdown":"`+strings.Repeat("x", 40)+`"}`)); err == nil {
		t.Fatal("schema validator accepted a plan below minLength")
	}
}

func TestPlanProposeSkillRecordsPendingPlanAndWaitsForOperator(t *testing.T) {
	skill, store := newPlanProposeSkill(t)
	result, err := skill.Execute(planProposeArgs("Deployment vorbereiten", validTestPlanMarkdown("Deployment")))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var observation PlanProposeResult
	if err := json.Unmarshal([]byte(result), &observation); err != nil {
		t.Fatalf("tool result is not the documented JSON observation: %v (%q)", err, result)
	}
	if observation.Status != "plan_pending_approval" {
		t.Fatalf("observation status = %q", observation.Status)
	}
	if observation.PlanStatus != PlanStatusPending {
		t.Fatalf("observation plan status = %q", observation.PlanStatus)
	}
	if observation.Headline != PlanProposalHeadline || !strings.Contains(observation.Headline, "PLAN ZUR FREIGABE") {
		t.Fatalf("observation headline = %q", observation.Headline)
	}
	if !strings.HasPrefix(observation.PlanID, "plan-") {
		t.Fatalf("observation plan id = %q", observation.PlanID)
	}
	if !strings.Contains(observation.Instruction, "Freigabe") || !strings.Contains(observation.Instruction, "Operator") {
		t.Fatalf("observation does not instruct the model to wait for operator approval: %q", observation.Instruction)
	}

	stored, found, err := store.Get(observation.PlanID)
	if err != nil || !found {
		t.Fatalf("stored plan not found: found=%v err=%v", found, err)
	}
	if stored.Status != PlanStatusPending {
		t.Fatalf("stored plan status = %q, want pending", stored.Status)
	}
	if stored.Objective != "Deployment vorbereiten" {
		t.Fatalf("stored objective = %q", stored.Objective)
	}
	if stored.PlanMarkdown != validTestPlanMarkdown("Deployment") {
		t.Fatal("stored markdown does not match the proposal")
	}
}

func TestPlanProposeSkillFailsClosed(t *testing.T) {
	var nilStore *PlanProposeSkill
	if _, err := nilStore.Execute(planProposeArgs("Ziel", validTestPlanMarkdown("Nil"))); err == nil {
		t.Fatal("a skill without a store reported success")
	}
	emptySkill := &PlanProposeSkill{}
	if _, err := emptySkill.Execute(planProposeArgs("Ziel", validTestPlanMarkdown("Leer"))); err == nil {
		t.Fatal("a skill with a nil store reported success")
	}

	skill, store := newPlanProposeSkill(t)
	if _, err := skill.Execute(json.RawMessage(`not-json`)); err == nil {
		t.Fatal("invalid JSON arguments were accepted")
	}
	if _, err := skill.Execute(planProposeArgs("", validTestPlanMarkdown("Ohne Ziel"))); !errors.Is(err, ErrPlanInvalidObjective) {
		t.Fatalf("empty objective = %v, want ErrPlanInvalidObjective", err)
	}
	if _, err := skill.Execute(json.RawMessage(`{"objective":"Ziel","plan_markdown":"` + strings.Repeat("x", 300) + `"}`)); !errors.Is(err, ErrPlanInvalidMarkdown) {
		t.Fatalf("plan without heading = %v, want ErrPlanInvalidMarkdown", err)
	}
	if _, err := skill.Execute(json.RawMessage(`{"objective":"Ziel","plan_markdown":"# Titel\n\n` + strings.Repeat("x", 150) + `\u0000"}`)); !errors.Is(err, ErrPlanInvalidMarkdown) {
		t.Fatalf("plan with NUL = %v, want ErrPlanInvalidMarkdown", err)
	}
	if planStoreCount(store) != 0 {
		t.Fatal("a rejected proposal was persisted")
	}
}
