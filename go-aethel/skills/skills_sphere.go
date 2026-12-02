// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/skills/skills_sphere.go
// Purpose: AI Agent Tool Definitions for the Sphere apps that are not the Writer —
// Trip Planner, Master Planner, Research Desk and universal Send To.
//
// The Writer tools live in skills_sphere_document.go: they write the canonical
// document engine and carry their own HTML allowlist, which is enough code to
// keep this module inside the 500-line rule.

package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"go-aethel/security"
	"go-aethel/sphere"
	"go-aethel/sphere/planner"
	"go-aethel/sphere/research"
	"go-aethel/sphere/travel"
)

// SphereManageTripSkill allows the AI to create or update persistent Trip objects.
type SphereManageTripSkill struct {
	TravelEngine *travel.Engine
}

type sphereManageTripArgs struct {
	Title          string   `json:"title"`
	Destination    string   `json:"destination"`
	Destinations   []string `json:"destinations,omitempty"`
	StartDate      string   `json:"start_date,omitempty"`
	EndDate        string   `json:"end_date,omitempty"`
	BudgetTotalEUR float64  `json:"budget_total_eur,omitempty"`
	Notes          string   `json:"notes,omitempty"`
}

func (s *SphereManageTripSkill) Name() string { return "sphere_manage_trip" }
func (s *SphereManageTripSkill) Description() string {
	return "Erstellt oder aktualisiert eine strukturierte Reise in Sphere Trip Planner (Ziele, Reisedaten, Budget, Notizen)."
}
func (s *SphereManageTripSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereManageTripSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"title":            map[string]interface{}{"type": "string", "description": "Titel der Reise, z.B. 'Reise Japan 2027'."},
			"destination":      map[string]interface{}{"type": "string", "description": "Hauptreiseziel, z.B. 'Tokyo, Japan'."},
			"destinations":     map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "Weitere Stationen."},
			"start_date":       map[string]interface{}{"type": "string", "description": "Startdatum YYYY-MM-DD."},
			"end_date":         map[string]interface{}{"type": "string", "description": "Enddatum YYYY-MM-DD."},
			"budget_total_eur": map[string]interface{}{"type": "number", "description": "Gesamtbudget in Euro."},
			"notes":            map[string]interface{}{"type": "string", "description": "Notizen oder Vorlieben."},
		},
		"required":             []string{"title", "destination"},
		"additionalProperties": false,
	}
}

func (s *SphereManageTripSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereManageTripArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Reise-Anfrage")
	}

	trip := &sphere.TripObject{
		Title:          input.Title,
		Destination:    input.Destination,
		Destinations:   input.Destinations,
		StartDate:      input.StartDate,
		EndDate:        input.EndDate,
		BudgetTotalEUR: input.BudgetTotalEUR,
		Notes:          input.Notes,
	}

	if s.TravelEngine == nil {
		return "", errors.New("Sphere-Reise-Engine nicht verfügbar; die Reise wurde nicht gespeichert")
	}
	created, err := s.TravelEngine.CreateTrip(trip)
	if err != nil {
		return "", err
	}
	security.LogKernelActivity("SPHERE_TRIP_CREATED", created.ID, "SUCCESS")
	return fmt.Sprintf("Reise '%s' (%s, %d Tage, Budget €%.2f) erfolgreich in Sphere Trip Planner angelegt.", created.Title, created.Destination, created.DurationDays, created.BudgetTotalEUR), nil
}

// SphereManagePlanSkill allows the AI to create or update plans with milestones.
type SphereManagePlanSkill struct {
	PlannerEngine *planner.Engine
}

type sphereManagePlanArgs struct {
	Title      string   `json:"title"`
	Objective  string   `json:"objective"`
	TargetDate string   `json:"target_date,omitempty"`
	Milestones []string `json:"milestones,omitempty"`
}

func (s *SphereManagePlanSkill) Name() string { return "sphere_manage_plan" }
func (s *SphereManagePlanSkill) Description() string {
	return "Erstellt einen übergeordneten Plan mit Meilensteinen im Sphere Master Planner."
}
func (s *SphereManagePlanSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereManagePlanSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"title":       map[string]interface{}{"type": "string", "description": "Titel des Plans."},
			"objective":   map[string]interface{}{"type": "string", "description": "Hauptziel des Plans."},
			"target_date": map[string]interface{}{"type": "string", "description": "Zieldatum YYYY-MM-DD."},
			"milestones":  map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "description": "Liste von Meilensteinen."},
		},
		"required":             []string{"title", "objective"},
		"additionalProperties": false,
	}
}

func (s *SphereManagePlanSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereManagePlanArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Plan-Anfrage")
	}

	plan := &sphere.PlanObject{
		Title:      input.Title,
		Objective:  input.Objective,
		TargetDate: input.TargetDate,
	}
	for i, m := range input.Milestones {
		plan.Milestones = append(plan.Milestones, sphere.PlanMilestone{
			ID:        fmt.Sprintf("M%d", i+1),
			Title:     m,
			Completed: false,
			Order:     i + 1,
		})
	}

	if s.PlannerEngine == nil {
		return "", errors.New("Sphere-Planer-Engine nicht verfügbar; der Plan wurde nicht gespeichert")
	}
	created, err := s.PlannerEngine.CreatePlan(plan)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Plan '%s' mit %d Meilensteinen erfolgreich im Master Planner registriert.", created.Title, len(created.Milestones)), nil
}

// SphereResearchCaptureSkill allows the AI to capture research snippets into the Research Desk.
type SphereResearchCaptureSkill struct {
	ResearchEngine *research.Engine
}

type sphereResearchCaptureArgs struct {
	ProjectID     string `json:"project_id,omitempty"`
	Title         string `json:"title"`
	SourceURL     string `json:"source_url,omitempty"`
	SourceTitle   string `json:"source_title,omitempty"`
	ExtractedText string `json:"extracted_text"`
	KeyTakeaway   string `json:"key_takeaway,omitempty"`
	Provenance    string `json:"provenance,omitempty"`
}

func (s *SphereResearchCaptureSkill) Name() string { return "sphere_research_capture" }
func (s *SphereResearchCaptureSkill) Description() string {
	return "Speichert ein Recherche-Ergebnis, Zitat oder Beweisstück mit Herkunftsnachweis im Sphere Research Desk."
}
func (s *SphereResearchCaptureSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereResearchCaptureSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"project_id":     map[string]interface{}{"type": "string", "description": "Optionale Projekt-ID."},
			"title":          map[string]interface{}{"type": "string", "description": "Titel des Auszugs."},
			"source_url":     map[string]interface{}{"type": "string", "description": "URL der Quelle."},
			"source_title":   map[string]interface{}{"type": "string", "description": "Name oder Titel der Quelle."},
			"extracted_text": map[string]interface{}{"type": "string", "description": "Der extrahierte Text oder das Zitat."},
			"key_takeaway":   map[string]interface{}{"type": "string", "description": "Kernaussage."},
			"provenance":     map[string]interface{}{"type": "string", "description": "Herkunft, z.B. 'Aethel Web Browser'."},
		},
		"required":             []string{"title", "extracted_text"},
		"additionalProperties": false,
	}
}

func (s *SphereResearchCaptureSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereResearchCaptureArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Recherche-Anfrage")
	}

	if s.ResearchEngine == nil {
		return "", errors.New("Sphere-Research-Engine nicht verfügbar; das Recherche-Element wurde nicht gespeichert")
	}
	item, err := s.ResearchEngine.AddClip(input.ProjectID, input.Title, input.SourceURL, input.SourceTitle, input.ExtractedText, input.KeyTakeaway, input.Provenance)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Recherche-Element '%s' (ID: %s) erfolgreich im Research Desk gesichert.", item.Title, item.ID), nil
}

// SphereSendToSkill executes universal cross-app entity transfers.
type SphereSendToSkill struct {
	Service *sphere.Service
}

type sphereSendToArgs struct {
	SourceApp string `json:"source_app"`
	TargetApp string `json:"target_app"`
	Title     string `json:"title"`
	Content   string `json:"content"`
	ObjectID  string `json:"object_id,omitempty"`
}

func (s *SphereSendToSkill) Name() string { return "sphere_send_to" }
func (s *SphereSendToSkill) Description() string {
	return "Überträgt ein Objekt zwischen Sphere-Anwendungen (z.B. Browser-Artikel -> Writer / Research / Trip, Mail -> Task / Trip)."
}
func (s *SphereSendToSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereSendToSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"source_app": map[string]interface{}{"type": "string", "description": "Quell-Anwendung, z.B. 'browser', 'mail', 'global_watch'."},
			"target_app": map[string]interface{}{"type": "string", "enum": []string{"writer", "research", "trip", "task"}, "description": "Ziel-Anwendung."},
			"title":      map[string]interface{}{"type": "string", "description": "Titel des Elements."},
			"content":    map[string]interface{}{"type": "string", "description": "Inhalt des Elements."},
			"object_id":  map[string]interface{}{"type": "string", "description": "Optionale Ziel-Objekt-ID (z.B. Trip-ID)."},
		},
		"required":             []string{"source_app", "target_app", "title", "content"},
		"additionalProperties": false,
	}
}

func (s *SphereSendToSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereSendToArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Send-To Anfrage")
	}

	payload := &sphere.SendToPayload{
		SourceApp:  input.SourceApp,
		TargetApp:  input.TargetApp,
		Title:      input.Title,
		Content:    input.Content,
		ObjectID:   input.ObjectID,
		ObjectType: sphere.TypeDocument,
	}

	if s.Service == nil {
		return "", errors.New("Sphere-Service nicht verfügbar; das Objekt wurde nicht übertragen")
	}
	obj, err := s.Service.DispatchSendTo(payload)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Erfolgreich von %s an %s übertragen (Objekt-ID: %s).", input.SourceApp, input.TargetApp, obj.ID), nil
}
