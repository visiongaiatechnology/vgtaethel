package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/intelligence"
	"go-aethel/osint"
	"go-aethel/security"
	"strings"
	"time"
)

func (s *OSINTTimelineGenerateSkill) Execute(args json.RawMessage) (string, error) {
	var input osintTimelineArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	return state.intel.CaseTimeline(strings.TrimSpace(input.CaseID))
}

// OSINTReportGenerateSkill — structured case report.
type OSINTReportGenerateSkill struct{}
type osintReportArgs struct {
	CaseID string `json:"case_id"`
}

func (s *OSINTReportGenerateSkill) Name() string { return "osint_report_generate" }
func (s *OSINTReportGenerateSkill) Description() string {
	return "Erzeugt einen Case-Report (Evidence, Entities, Relations) aus dem lokalen Case-Graph."
}
func (s *OSINTReportGenerateSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *OSINTReportGenerateSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"case_id": map[string]interface{}{"type": "string", "minLength": 3},
		},
		"required": []string{"case_id"},
	}
}
func (s *OSINTReportGenerateSkill) Execute(args json.RawMessage) (string, error) {
	var input osintReportArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	return state.intel.CaseReport(strings.TrimSpace(input.CaseID))
}

// IntelligenceIdentityStatusSkill — technical continuity, not consciousness.
type IntelligenceIdentityStatusSkill struct{}

func (s *IntelligenceIdentityStatusSkill) Name() string { return "intelligence_identity_status" }
func (s *IntelligenceIdentityStatusSkill) Description() string {
	return "Liefert IdentityProfile Continuity (last warn, pending alerts, capabilities). Kein Bewusstseins-Claim."
}
func (s *IntelligenceIdentityStatusSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceIdentityStatusSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligenceIdentityStatusSkill) Execute(_ json.RawMessage) (string, error) {
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("intelligence.SharedIntelStore unavailable")
	}
	id := intelligence.SharedIntelStore.IdentitySnapshot()
	snap := intelligence.SharedIntelStore.GetSnapshot()
	var b strings.Builder
	b.WriteString("### AETHEL Identity (technical continuity)\n\n")
	b.WriteString(fmt.Sprintf("- Name: %s · Version: %s\n", id.Name, id.Version))
	b.WriteString(fmt.Sprintf("- Last warned: %s\n", id.LastWarnedAt.Format(time.RFC3339)))
	b.WriteString(fmt.Sprintf("- Pending alert IDs: %d\n", len(id.PendingAlertIDs)))
	b.WriteString(fmt.Sprintf("- Sources: %d · Events: %d · Cases (shared): %d · Agent actions: %d\n",
		len(snap.Sources), len(snap.Events), len(snap.Cases), len(snap.AgentActions)))
	if len(id.CapabilityNotes) > 0 {
		b.WriteString("- Capabilities: " + strings.Join(id.CapabilityNotes, ", ") + "\n")
	}
	b.WriteString("\n_Note: This is operational continuity metadata, not agency or consciousness._\n")
	return b.String(), nil
}

// IntelligenceSetAssessmentStatusSkill — operator verification layer.
type IntelligenceSetAssessmentStatusSkill struct{}
type assessmentStatusArgs struct {
	AssessmentID string `json:"assessment_id"`
	Status       string `json:"status"`
	Reviewer     string `json:"reviewer"`
}

func (s *IntelligenceSetAssessmentStatusSkill) Name() string {
	return "intelligence_set_assessment_status"
}
func (s *IntelligenceSetAssessmentStatusSkill) Description() string {
	return "Setzt Assessment-Status (verified|disputed|rejected|corroborated|unverified). Nur Operator — nie auto aus LLM-Plausibilität."
}
func (s *IntelligenceSetAssessmentStatusSkill) RiskLevel() security.RiskLevel {
	return security.RiskModerate
}
func (s *IntelligenceSetAssessmentStatusSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"assessment_id": map[string]interface{}{"type": "string"},
			"status":        map[string]interface{}{"type": "string", "enum": []string{"verified", "disputed", "rejected", "corroborated", "unverified", "hypothesis"}},
			"reviewer":      map[string]interface{}{"type": "string"},
		},
		"required": []string{"assessment_id", "status"},
	}
}
func (s *IntelligenceSetAssessmentStatusSkill) Execute(args json.RawMessage) (string, error) {
	var input assessmentStatusArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("intelligence.SharedIntelStore unavailable")
	}
	if err := intelligence.SharedIntelStore.SetAssessmentStatus(strings.TrimSpace(input.AssessmentID), input.Status, input.Reviewer); err != nil {
		return "", err
	}
	return fmt.Sprintf("Assessment %s status set to %s (operator review).", input.AssessmentID, input.Status), nil
}

// IntelligenceConnectorFetchSkill — U6 connector Fetch → Shared Ingest (explicit operator path).
type IntelligenceConnectorFetchSkill struct{}
type connectorFetchArgs struct {
	Name string `json:"name"`
}

func (s *IntelligenceConnectorFetchSkill) Name() string { return "intelligence_connector_fetch" }
func (s *IntelligenceConnectorFetchSkill) Description() string {
	return "Führt Fetch() auf einem registrierten Connector aus (default builtin-rss) und ingested Observations in den intelligence.SharedIntelStore. Keine erfundenen Quellen."
}
func (s *IntelligenceConnectorFetchSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *IntelligenceConnectorFetchSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name": map[string]interface{}{"type": "string", "description": "Connector registry name (default builtin-rss)"},
		},
	}
}
func (s *IntelligenceConnectorFetchSkill) Execute(args json.RawMessage) (string, error) {
	var input connectorFetchArgs
	_ = json.Unmarshal(args, &input)
	fetched, ingested, err := osint.RunConnectorFetchIngest(input.Name)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Connector fetch complete. name=%s fetched=%d ingested=%d (intelligence.SharedIntelStore). Layers remain RAW until assessment/review.",
		strings.TrimSpace(input.Name), fetched, ingested), nil
}
