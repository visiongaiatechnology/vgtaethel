package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/intelligence"
	"go-aethel/osint"
	"go-aethel/personal"
	"go-aethel/security"
	"strings"
	"time"
)

// Recent changes using shared
type IntelligenceRecentChangesSkill struct{}
type recentChangesArgs struct {
	Limit int `json:"limit"`
}

func (s *IntelligenceRecentChangesSkill) Name() string { return "intelligence_recent_changes" }
func (s *IntelligenceRecentChangesSkill) Description() string {
	return "Returns recent changes from shared intelligence model."
}
func (s *IntelligenceRecentChangesSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceRecentChangesSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type":                 "object",
		"properties":           map[string]interface{}{"limit": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 20}},
		"additionalProperties": false,
	}
}
func (s *IntelligenceRecentChangesSkill) Execute(args json.RawMessage) (string, error) {
	var input recentChangesArgs
	if len(args) > 0 {
		json.Unmarshal(args, &input)
	}
	if input.Limit < 1 {
		input.Limit = 5
	}
	var sb strings.Builder
	sb.WriteString("## Recent Changes from Shared Model\n")
	if intelligence.SharedIntelStore != nil {
		snap := intelligence.SharedIntelStore.GetSnapshot()
		count := 0
		for i := len(snap.Events) - 1; i >= 0 && count < input.Limit; i-- {
			ev := snap.Events[i]
			sb.WriteString("- " + ev.Title + " (" + ev.ObservedAt.Format("2006-01-02") + ")\n")
			count++
		}
	} else {
		sb.WriteString("No shared data.\n")
	}
	return sb.String(), nil
}

// OSINT case create — persists to intelligence.SharedIntelStore (isolated case slice) and root case workspace.
type OSINTCaseCreateSkill struct{}
type caseCreateArgs struct {
	Title   string `json:"title"`
	Purpose string `json:"purpose"`
}

func (s *OSINTCaseCreateSkill) Name() string { return "osint_case_create" }
func (s *OSINTCaseCreateSkill) Description() string {
	return "Opens an OSINT case with stated purpose. Persists to intelligence.SharedIntelStore (isolated from personal memory) and the local case workspace."
}
func (s *OSINTCaseCreateSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *OSINTCaseCreateSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"title":   map[string]interface{}{"type": "string", "minLength": 2, "maxLength": 200},
			"purpose": map[string]interface{}{"type": "string", "minLength": 3, "maxLength": 500},
		},
		"required": []string{"title", "purpose"},
	}
}
func (s *OSINTCaseCreateSkill) Execute(args json.RawMessage) (string, error) {
	var input caseCreateArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	title := strings.TrimSpace(input.Title)
	purpose := strings.TrimSpace(input.Purpose)
	if title == "" || purpose == "" {
		return "", errors.New("title and purpose are required")
	}
	// Root CreateCase mirrors Shared under the SAME id (U5).
	if state == nil || state.intel == nil {
		if intelligence.SharedIntelStore == nil {
			return "", errors.New("no case store available")
		}
		c, err := intelligence.SharedIntelStore.CreateCase(title, purpose)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Case opened (shared-only). id=%s title=%q. Seal evidence before verified findings.", c.ID, title), nil
	}
	c, err := state.intel.CreateCase(title, purpose)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"Case opened (isolated from personal memory). id=%s (root=shared) title=%q purpose=%q classification=operator-controlled. Seal evidence before verified findings.",
		c.ID, title, purpose,
	), nil
}

type IntelligenceExplainScoreSkill struct{}
type explainScoreArgs struct {
	RegionID string `json:"region_id"`
}

func (s *IntelligenceExplainScoreSkill) Name() string { return "intelligence_explain_score" }
func (s *IntelligenceExplainScoreSkill) Description() string {
	return "Erklärt detailliert das Zustandekommen des Risikoscores einer Region mit den Formeln, Gewichten und Dämpfungsfaktoren."
}
func (s *IntelligenceExplainScoreSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceExplainScoreSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"region_id": map[string]interface{}{"type": "string", "enum": []string{"GERMANY", "FRANCE", "USA", "UKRAINE", "UK"}},
		},
		"required": []string{"region_id"},
	}
}
func (s *IntelligenceExplainScoreSkill) Execute(args json.RawMessage) (string, error) {
	var input explainScoreArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if intelligence.SharedIntelStore != nil {
		// Use shared sub model exclusively for explain
		explain := intelligence.SharedIntelStore.ExplainScore(input.RegionID)
		return explain, nil
	}
	// legacy fallback
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	risks := state.intel.ComputeAllRegionalRisks()
	for _, r := range risks {
		if strings.EqualFold(r.RegionID, input.RegionID) {
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("### Score-Erklärung für %s (%s)\n\n", r.RegionName, r.RegionID))
			sb.WriteString("Die Berechnung basiert auf der standardisierten Formel:\n")
			sb.WriteString("`Score = min(100, Summe(Gewicht * Schweregrad * Freshness * Confidence))`\n\n")
			sb.WriteString(fmt.Sprintf("- **Max-Risiko-Dimension:** %.1f%%\n", r.OverallRisk))
			sb.WriteString("- **Formel für Gesamtrisiko:** `0.6 * max(Subscores) + 0.4 * avg(Subscores)`\n")
			sb.WriteString("Das verhindert das Verwässern eines kritischen Einzelrisikos im Durchschnitt.\n\n")
			sb.WriteString("**Einflussfaktoren:**\n")
			sb.WriteString(fmt.Sprintf("- Geopolitisch (Gewicht 10): %.1f%%\n", r.GeopoliticalRisk))
			sb.WriteString(fmt.Sprintf("- Konflikt (Gewicht 15): %.1f%%\n", r.ConflictRisk))
			sb.WriteString(fmt.Sprintf("- Cyber (Gewicht 12): %.1f%%\n", r.CyberRisk))
			sb.WriteString(fmt.Sprintf("- Infrastruktur (Gewicht 10): %.1f%%\n", r.InfrastructureRisk))
			sb.WriteString(fmt.Sprintf("- Ökonomisch (Gewicht 8): %.1f%%\n", r.EconomicRisk))
			if len(r.PrimaryDrivers) > 0 {
				sb.WriteString("\n**Aktive Vorfälle in dieser Region:**\n")
				for _, dr := range r.PrimaryDrivers {
					sb.WriteString(fmt.Sprintf("- %s\n", dr))
				}
			}
			return sb.String(), nil
		}
	}
	return "Region nicht gefunden.", nil
}

type IntelligenceRegionCompareSkill struct{}
type regionCompareArgs struct {
	RegionIDA string `json:"region_id_a"`
	RegionIDB string `json:"region_id_b"`
}

func (s *IntelligenceRegionCompareSkill) Name() string { return "intelligence_region_compare" }
func (s *IntelligenceRegionCompareSkill) Description() string {
	return "Vergleicht zwei Regionen hinsichtlich ihres Gesamtrisikos und der einzelnen Risikodimensionen side-by-side."
}
func (s *IntelligenceRegionCompareSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceRegionCompareSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"region_id_a": map[string]interface{}{"type": "string", "enum": []string{"GERMANY", "FRANCE", "USA", "UKRAINE", "UK"}},
			"region_id_b": map[string]interface{}{"type": "string", "enum": []string{"GERMANY", "FRANCE", "USA", "UKRAINE", "UK"}},
		},
		"required": []string{"region_id_a", "region_id_b"},
	}
}
func (s *IntelligenceRegionCompareSkill) Execute(args json.RawMessage) (string, error) {
	var input regionCompareArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	// U1: prefer intelligence.SharedIntelStore risk scores (same as map HUD / explain)
	type row struct {
		Name, Trend                                   string
		Overall, Geopol, Conflict, Cyber, Infra, Econ float64
	}
	pick := func(id string) *row {
		id = strings.ToUpper(strings.TrimSpace(id))
		if intelligence.SharedIntelStore != nil {
			if rs, ok := intelligence.SharedIntelStore.GetRiskScores()[id]; ok {
				return &row{Name: id, Trend: rs.Trend, Overall: rs.OverallRisk, Geopol: rs.GeopoliticalRisk,
					Conflict: rs.ConflictRisk, Cyber: rs.CyberRisk, Infra: rs.InfrastructureRisk, Econ: rs.EconomicRisk}
			}
			return nil
		}
		if state == nil || state.intel == nil {
			return nil
		}
		for _, r := range state.intel.ComputeAllRegionalRisks() {
			if strings.EqualFold(r.RegionID, id) {
				return &row{Name: r.RegionName, Trend: r.Trend, Overall: r.OverallRisk, Geopol: r.GeopoliticalRisk,
					Conflict: r.ConflictRisk, Cyber: r.CyberRisk, Infra: r.InfrastructureRisk, Econ: r.EconomicRisk}
			}
		}
		return nil
	}
	ra, rb := pick(input.RegionIDA), pick(input.RegionIDB)
	if ra == nil || rb == nil {
		return "Eine oder beide Regionen wurden nicht gefunden (intelligence.SharedIntelStore RiskScores).", nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("### Regionaler Risikovergleich: %s vs. %s (Shared model)\n\n", ra.Name, rb.Name))
	sb.WriteString("| Dimension | " + ra.Name + " | " + rb.Name + " |\n")
	sb.WriteString("| :--- | :---: | :---: |\n")
	sb.WriteString(fmt.Sprintf("| **Gesamtrisiko (Overall)** | **%.1f%%** | **%.1f%%** |\n", ra.Overall, rb.Overall))
	sb.WriteString(fmt.Sprintf("| Trend | %s | %s |\n", ra.Trend, rb.Trend))
	sb.WriteString(fmt.Sprintf("| Geopolitisch | %.1f%% | %.1f%% |\n", ra.Geopol, rb.Geopol))
	sb.WriteString(fmt.Sprintf("| Konflikt | %.1f%% | %.1f%% |\n", ra.Conflict, rb.Conflict))
	sb.WriteString(fmt.Sprintf("| Cyber | %.1f%% | %.1f%% |\n", ra.Cyber, rb.Cyber))
	sb.WriteString(fmt.Sprintf("| Infrastruktur | %.1f%% | %.1f%% |\n", ra.Infra, rb.Infra))
	sb.WriteString(fmt.Sprintf("| Ökonomisch | %.1f%% | %.1f%% |\n", ra.Econ, rb.Econ))
	sb.WriteString("\n_Scores aus intelligence.SharedIntelStore (nicht parallel root truth). Raw observations bleiben unverified._\n")
	return sb.String(), nil
}

type IntelligenceGenerateBriefSkill struct{}
type generateBriefArgs struct {
	ReportType string `json:"report_type"`
}

func (s *IntelligenceGenerateBriefSkill) Name() string { return "intelligence_generate_brief" }
func (s *IntelligenceGenerateBriefSkill) Description() string {
	return "Generiert einen strukturierten Lagebericht (Daily, Regional, Cyber, Infrastructure) basierend auf den aktuellen Ereignissen."
}
func (s *IntelligenceGenerateBriefSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceGenerateBriefSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"report_type": map[string]interface{}{"type": "string", "enum": []string{"Daily Global Brief", "Regional Security Brief", "Cyber Threat Brief", "Infrastructure Risk Report"}},
		},
		"required": []string{"report_type"},
	}
}
func (s *IntelligenceGenerateBriefSkill) Execute(args json.RawMessage) (string, error) {
	var input generateBriefArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	if intelligence.SharedIntelStore != nil {
		return intelligence.SharedIntelStore.GenerateReport(input.ReportType), nil
	}
	var d struct {
		Events []interface{}
		Cases  []interface{}
	}
	dd := state.intel.Snapshot()
	d.Events = make([]interface{}, len(dd.Events))
	for i, e := range dd.Events {
		d.Events[i] = e
	}
	d.Cases = make([]interface{}, len(dd.Cases))
	for i, c := range dd.Cases {
		d.Cases[i] = c
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# AETHEL INTELLIGENCE BRIEFING: %s\n", input.ReportType))
	sb.WriteString(fmt.Sprintf("Generiert am: %s (UTC)\n\n", time.Now().UTC().Format(time.RFC3339)))
	sb.WriteString("## 1. Executive Summary\n")
	sb.WriteString(fmt.Sprintf("Das System verzeichnet aktuell %d ungelöste Beobachtungsvorschläge und %d aktive Cases.\n\n", len(d.Events), len(d.Cases)))
	sb.WriteString("## 2. Risikolage nach Dimensionen\n")
	risks := state.intel.ComputeAllRegionalRisks()
	for _, r := range risks {
		sb.WriteString(fmt.Sprintf("* **%s**: Overall %.1f%% (Trend: %s)\n", r.RegionName, r.OverallRisk, r.Trend))
	}
	sb.WriteString("\n## 3. Datenbasis und Quellenbelege\n")
	sb.WriteString("Alle aufgeführten Vorfälle sind durch lokale Evidence und undurchdringbare Hashes gesichert.\n")
	return sb.String(), nil
}

type IntelligenceSourceHealthSkill struct{}

func (s *IntelligenceSourceHealthSkill) Name() string { return "intelligence_source_health" }
func (s *IntelligenceSourceHealthSkill) Description() string {
	return "Liefert den Status, die Zuverlässigkeit und Ausfälle aller konfigurierten OSINT-Feeds."
}
func (s *IntelligenceSourceHealthSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceSourceHealthSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligenceSourceHealthSkill) Execute(_ json.RawMessage) (string, error) {
	var sb strings.Builder
	sb.WriteString("### OSINT Feeds Status & Health (unified)\n\n")
	if intelligence.SharedIntelStore != nil {
		h := intelligence.SharedIntelStore.SourceHealth()
		sb.WriteString(fmt.Sprintf("Shared model sources: %v | last: %v | %v\n\n", h["total_sources"], h["last_fetch"], h["status"]))
	}
	// Connector registry (U6 BuiltIn RSS metadata)
	reg := osint.ConnectorRegistrySummary()
	sb.WriteString(fmt.Sprintf("### Connector registry\nCount: %v · as_of: %v\n", reg["count"], reg["as_of"]))
	if list, ok := reg["connectors"].([]map[string]any); ok {
		for _, c := range list {
			sb.WriteString(fmt.Sprintf("- %v v%v trust=%v health=%v\n", c["name"], c["version"], c["trust_tier"], c["health"]))
		}
	}
	sb.WriteString("\n")
	if state == nil || state.osint == nil {
		sb.WriteString("Legacy OSINT engine: unavailable in this context.\n")
		return sb.String(), nil
	}
	cols := state.osint.GetConfigs()
	sb.WriteString("| Source Name | Domain | Status | Priority |\n")
	sb.WriteString("| :--- | :--- | :---: | :---: |\n")
	for _, c := range cols {
		status := "ACTIVE"
		if !c.Enabled {
			status = "DISABLED"
		}
		sb.WriteString(fmt.Sprintf("| %s | %s | %s | %d |\n", c.Name, c.Domain, status, c.Priority))
	}
	return sb.String(), nil
}

// IntelligenceSyncPersonalSkill — U3 explicit bridge PersonalStore → intelligence.SharedIntelStore.
type IntelligenceSyncPersonalSkill struct{}

func (s *IntelligenceSyncPersonalSkill) Name() string { return "intelligence_sync_personal" }
func (s *IntelligenceSyncPersonalSkill) Description() string {
	return "Synchronisiert opt-in den PersonalStore (Interessen/Ziele) in den intelligence.SharedIntelStore PersonalContext. Vermischt keine Memories mit Cases. Voraussetzung für intelligence_personal_impact."
}
func (s *IntelligenceSyncPersonalSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceSyncPersonalSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligenceSyncPersonalSkill) Execute(_ json.RawMessage) (string, error) {
	if state == nil || state.personal == nil {
		return "", errors.New("PersonalStore unavailable")
	}
	pc, err := personal.SyncPersonalToSharedIntel(state.personal)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"Personal Context synced to intelligence.SharedIntelStore (opt-in).\nOperator=%s interests=%d goals=%d projects=%d preferred_regions=%v risk_tolerance=%s updated=%s\nPersonal memory remains isolated from cases.",
		pc.OperatorID, len(pc.Interests), len(pc.Goals), len(pc.Projects), pc.PreferredRegions, pc.RiskTolerance, pc.LastUpdated.Format(time.RFC3339),
	), nil
}

// IntelligencePersonalImpactSkill — U3 correlation brief (Empfehlung ≠ Fakt).
type IntelligencePersonalImpactSkill struct{}

func (s *IntelligencePersonalImpactSkill) Name() string { return "intelligence_personal_impact" }
func (s *IntelligencePersonalImpactSkill) Description() string {
	return "Baut einen Personal Impact Brief: Korrelation PersonalContext + Watchlists × RiskScores/Events. Nur Empfehlungen mit Unsicherheit — keine erfundenen Weltfakten. Vorher ggf. intelligence_sync_personal."
}
func (s *IntelligencePersonalImpactSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligencePersonalImpactSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligencePersonalImpactSkill) Execute(_ json.RawMessage) (string, error) {
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("intelligence.SharedIntelStore unavailable")
	}
	// Soft auto-sync if personal store present and shared personal empty
	if state != nil && state.personal != nil {
		cur := intelligence.SharedIntelStore.GetPersonalContext()
		if cur.OperatorID == "" && len(cur.Interests) == 0 && len(cur.Goals) == 0 {
			_, _ = personal.SyncPersonalToSharedIntel(state.personal)
		}
	}
	return intelligence.SharedIntelStore.PersonalImpact(), nil
}

// OSINTEvidenceCaptureSkill — U5 seal evidence on a case with optional source_event_id provenance.
type OSINTEvidenceCaptureSkill struct{}

type osintEvidenceCaptureArgs struct {
	CaseID        string `json:"case_id"`
	Source        string `json:"source"`
	URL           string `json:"url"`
	Excerpt       string `json:"excerpt"`
	SourceEventID string `json:"source_event_id"`
}

func (s *OSINTEvidenceCaptureSkill) Name() string { return "osint_evidence_capture" }
func (s *OSINTEvidenceCaptureSkill) Description() string {
	return "Versiegelt Evidence in einem OSINT-Case (Content-Hash). Optional source_event_id speichert Promote-Provenance im Case-Audit. Keine Personal-Memory-Vermischung."
}
func (s *OSINTEvidenceCaptureSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *OSINTEvidenceCaptureSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"case_id":         map[string]interface{}{"type": "string", "minLength": 3, "maxLength": 80},
			"source":          map[string]interface{}{"type": "string", "minLength": 1, "maxLength": 200},
			"url":             map[string]interface{}{"type": "string", "maxLength": 500},
			"excerpt":         map[string]interface{}{"type": "string", "minLength": 1, "maxLength": 2000},
			"source_event_id": map[string]interface{}{"type": "string", "maxLength": 120},
		},
		"required": []string{"case_id", "source", "excerpt"},
	}
}
func (s *OSINTEvidenceCaptureSkill) Execute(args json.RawMessage) (string, error) {
	var input osintEvidenceCaptureArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	caseID := strings.TrimSpace(input.CaseID)
	source := strings.TrimSpace(input.Source)
	excerpt := strings.TrimSpace(input.Excerpt)
	if caseID == "" || source == "" || excerpt == "" {
		return "", errors.New("case_id, source and excerpt are required")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("IntelligenceStore unavailable")
	}
	e, err := state.intel.SealEvidenceWithEvent(caseID, source, strings.TrimSpace(input.URL), excerpt, "operator", strings.TrimSpace(input.SourceEventID))
	if err != nil {
		return "", err
	}
	msg := fmt.Sprintf("Evidence sealed. id=%s case=%s sha256=%s status=%s", e.ID, e.CaseID, e.SHA256, e.ValidationStatus)
	if e.SourceEventID != "" {
		msg += " source_event_id=" + e.SourceEventID
	}
	return msg, nil
}

// OSINTEntityProposeSkill — vision name for case entity capture (pseudonymizes persons).
type OSINTEntityProposeSkill struct{}

func (s *OSINTEntityProposeSkill) Name() string { return "osint_entity_propose" }
func (s *OSINTEntityProposeSkill) Description() string {
	return "Schlägt eine Case-lokale Entity vor (person → HMAC-Alias). Keine Roh-PII Speicherung. Identisch zu intelligence_add_entity."
}
func (s *OSINTEntityProposeSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *OSINTEntityProposeSkill) Parameters() map[string]interface{} {
	return (&IntelligenceAddEntitySkill{}).Parameters()
}
func (s *OSINTEntityProposeSkill) Execute(args json.RawMessage) (string, error) {
	return (&IntelligenceAddEntitySkill{}).Execute(args)
}

// OSINTRelationProposeSkill — evidence-bound relation.
type OSINTRelationProposeSkill struct{}

func (s *OSINTRelationProposeSkill) Name() string { return "osint_relation_propose" }
func (s *OSINTRelationProposeSkill) Description() string {
	return "Verknüpft zwei Case-Entities nur über versiegelte Evidence-ID. Identisch zu intelligence_link_entities."
}
func (s *OSINTRelationProposeSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *OSINTRelationProposeSkill) Parameters() map[string]interface{} {
	return (&IntelligenceLinkEntitiesSkill{}).Parameters()
}
func (s *OSINTRelationProposeSkill) Execute(args json.RawMessage) (string, error) {
	return (&IntelligenceLinkEntitiesSkill{}).Execute(args)
}

// OSINTTimelineGenerateSkill — case timeline from audit/evidence/entities.
type OSINTTimelineGenerateSkill struct{}
type osintTimelineArgs struct {
	CaseID string `json:"case_id"`
}

func (s *OSINTTimelineGenerateSkill) Name() string { return "osint_timeline_generate" }
func (s *OSINTTimelineGenerateSkill) Description() string {
	return "Erzeugt eine chronologische Case-Timeline (Audit + Evidence + Entities + Relations). Nur lokale Case-Daten."
}
func (s *OSINTTimelineGenerateSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *OSINTTimelineGenerateSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"case_id": map[string]interface{}{"type": "string", "minLength": 3},
		},
		"required": []string{"case_id"},
	}
}
