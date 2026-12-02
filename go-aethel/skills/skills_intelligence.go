package skills

// STATUS: PLATIN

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

type IntelligenceStatusSkill struct{}

type GlobalWatchNexusContextSkill struct{}
type GlobalWatchNaturalHazardsContextSkill struct{}
type globalWatchNexusContextArgs struct {
	Limit int     `json:"limit"`
	Hours float64 `json:"hours"`
}

func (s *GlobalWatchNexusContextSkill) Name() string { return "global_watch_nexus_context" }
func (s *GlobalWatchNexusContextSkill) Description() string {
	return "Liest den autoritativen Nachrichtenkontext aus dem UNIFIED SharedIntelStore. Naturereignisse sind strikt ausgeschlossen; nur bei expliziter Frage das separate Naturgefahrenwerkzeug verwenden."
}
func (s *GlobalWatchNexusContextSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *GlobalWatchNexusContextSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"limit": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 20},
		"hours": map[string]interface{}{"type": "number", "minimum": 1, "maximum": 720, "description": "Strict recency window; defaults to 24 hours."},
	}, "additionalProperties": false}
}
func (s *GlobalWatchNexusContextSkill) Execute(args json.RawMessage) (string, error) {
	var input globalWatchNexusContextArgs
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &input); err != nil {
			return "", errors.New("invalid nexus context arguments")
		}
	}
	if input.Hours == 0 {
		input.Hours = 24
	}
	if input.Hours < 1 || input.Hours > 720 {
		return "", errors.New("nexus context hours out of range")
	}
	// Criterion 1: exclusive unified model — same store as map/handlers/region_status.
	if intelligence.SharedIntelStore != nil {
		return intelligence.SharedIntelStore.LiveNexusContextWithin(input.Limit, input.Hours), nil
	}
	return "", errors.New("unified intelligence.SharedIntelStore unavailable — cannot invent parallel chat truth")
}

func (s *GlobalWatchNaturalHazardsContextSkill) Name() string {
	return "global_watch_natural_hazards_context"
}
func (s *GlobalWatchNaturalHazardsContextSkill) Description() string {
	return "Liest Erdbeben- und Vulkanereignisse aus dem isolierten Naturgefahrenkontext. Nur bei einer ausdruecklichen Operatorfrage zu Erdbeben, Vulkanen oder Naturgefahren verwenden."
}
func (s *GlobalWatchNaturalHazardsContextSkill) RiskLevel() security.RiskLevel {
	return security.RiskSafe
}
func (s *GlobalWatchNaturalHazardsContextSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"limit": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 20},
		"hours": map[string]interface{}{"type": "number", "minimum": 1, "maximum": 720},
	}, "additionalProperties": false}
}
func (s *GlobalWatchNaturalHazardsContextSkill) Execute(args json.RawMessage) (string, error) {
	var input globalWatchNexusContextArgs
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &input); err != nil {
			return "", errors.New("invalid natural hazards context arguments")
		}
	}
	if input.Hours == 0 {
		input.Hours = 24
	}
	if input.Hours < 1 || input.Hours > 720 {
		return "", errors.New("natural hazards context hours out of range")
	}
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("unified intelligence.SharedIntelStore unavailable")
	}
	return intelligence.SharedIntelStore.LiveNaturalHazardsContextWithin(input.Limit, input.Hours), nil
}

type GlobalWatchScheduleBriefingSkill struct{}
type globalWatchScheduleArgs struct {
	Enabled         bool `json:"enabled"`
	IntervalMinutes int  `json:"interval_minutes"`
}

func (s *GlobalWatchScheduleBriefingSkill) Name() string { return "global_watch_schedule_briefing" }
func (s *GlobalWatchScheduleBriefingSkill) Description() string {
	return "Aktiviert oder deaktiviert lokale, regelmaessige Global-Watch-Markdown-Berichte. Der Operator muss Intervall und Aktivierung explizit nennen; Berichte verlassen den Rechner nicht."
}
func (s *GlobalWatchScheduleBriefingSkill) RiskLevel() security.RiskLevel {
	return security.RiskModerate
}
func (s *GlobalWatchScheduleBriefingSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"enabled": map[string]interface{}{"type": "boolean"}, "interval_minutes": map[string]interface{}{"type": "integer", "minimum": 15, "maximum": 1440}}, "required": []string{"enabled", "interval_minutes"}, "additionalProperties": false}
}
func (s *GlobalWatchScheduleBriefingSkill) Execute(args json.RawMessage) (string, error) {
	var input globalWatchScheduleArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid global watch schedule arguments")
	}
	if state == nil || state.intelMonitor == nil {
		return "", errors.New("global watch monitor unavailable")
	}
	if err := state.intelMonitor.Configure(input.Enabled, input.IntervalMinutes); err != nil {
		return "", err
	}
	if input.Enabled {
		return fmt.Sprintf("Lokale Global-Watch-Berichte aktiviert: alle %d Minuten.", input.IntervalMinutes), nil
	}
	return "Lokale Global-Watch-Berichte deaktiviert.", nil
}

type IntelligenceProposeObservationSkill struct{}
type intelligenceObservationArgs struct {
	Title      string  `json:"title"`
	Summary    string  `json:"summary"`
	Source     string  `json:"source"`
	SourceURL  string  `json:"source_url"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
	Confidence int     `json:"confidence"`
	Severity   string  `json:"severity"`
}

func (s *IntelligenceProposeObservationSkill) Name() string {
	return "intelligence_propose_observation"
}
func (s *IntelligenceProposeObservationSkill) Description() string {
	return "Erstellt einen lokalen, unverifizierten Beobachtungsvorschlag für Global Watch. Verwende nur klar benannte Quellen; dies erzeugt keinen Case und keine externe Aktion."
}
func (s *IntelligenceProposeObservationSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *IntelligenceProposeObservationSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"title": map[string]interface{}{"type": "string", "minLength": 3, "maxLength": 160}, "summary": map[string]interface{}{"type": "string", "maxLength": 480}, "source": map[string]interface{}{"type": "string", "minLength": 2, "maxLength": 120}, "source_url": map[string]interface{}{"type": "string", "maxLength": 1024}, "latitude": map[string]interface{}{"type": "number", "minimum": -90, "maximum": 90}, "longitude": map[string]interface{}{"type": "number", "minimum": -180, "maximum": 180}, "confidence": map[string]interface{}{"type": "integer", "minimum": 0, "maximum": 100}, "severity": map[string]interface{}{"type": "string", "enum": []string{"low", "medium", "high"}}}, "required": []string{"title", "source", "confidence", "severity"}, "additionalProperties": false}
}
func (s *IntelligenceProposeObservationSkill) Execute(args json.RawMessage) (string, error) {
	var input intelligenceObservationArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid observation arguments")
	}
	// Prefer unified intelligence.SharedIntelStore so chat-proposed signals appear on the same model as the map.
	if intelligence.SharedIntelStore != nil {
		obsID := fmt.Sprintf("obs-propose-%d", time.Now().UnixNano())
		raw := strings.TrimSpace(input.Title)
		if strings.TrimSpace(input.Summary) != "" {
			raw = raw + " " + strings.TrimSpace(input.Summary)
		}
		intelligence.SharedIntelStore.IngestObservation(intelligence.Observation{
			ID:         obsID,
			SourceID:   "operator-" + strings.ReplaceAll(strings.TrimSpace(input.Source), " ", "_"),
			RawText:    raw,
			ObservedAt: time.Now().UTC(),
			Latitude:   input.Latitude,
			Longitude:  input.Longitude,
			Domain:     "geo",
		})
		return "Beobachtung als RAW Observation im Unified intelligence.SharedIntelStore aufgenommen (Assessment unverified). Gleiches Modell wie Karte/Alerts.", nil
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	event := intelligence.IntelligenceEvent{Title: input.Title, Summary: input.Summary, Source: input.Source, SourceURL: input.SourceURL, Latitude: input.Latitude, Longitude: input.Longitude, Confidence: input.Confidence, Severity: input.Severity}
	if err := state.intel.ProposeEvent(event); err != nil {
		if err == intelligence.ErrDuplicateObservation {
			return "Diese Beobachtung ist bereits im Global-Watch-Feed vorhanden.", nil
		}
		return "", err
	}
	return "Beobachtungsvorschlag im Global Watch erstellt. Der Status ist proposed und erfordert eine menschliche Prüfung.", nil
}

func (s *IntelligenceStatusSkill) Name() string { return "intelligence_status" }
func (s *IntelligenceStatusSkill) Description() string {
	return "Liest den lokalen Zustand von Global Watch: Events, Cases und Datenschutzmodus. Nutze dies vor jeder OSINT-Analyse."
}

type IntelligenceAddEntitySkill struct{}
type intelligenceEntityArgs struct {
	CaseID     string `json:"case_id"`
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	Confidence int    `json:"confidence"`
}

func (s *IntelligenceAddEntitySkill) Name() string { return "intelligence_add_entity" }
func (s *IntelligenceAddEntitySkill) Description() string {
	return "Erfasst eine Case-lokale Entitaet aus belegtem Kontext. Personen werden sofort fallbezogen pseudonymisiert; keine Rohidentitaet wird gespeichert."
}
func (s *IntelligenceAddEntitySkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *IntelligenceAddEntitySkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"case_id": map[string]interface{}{"type": "string"}, "label": map[string]interface{}{"type": "string", "minLength": 1, "maxLength": 160}, "kind": map[string]interface{}{"type": "string", "enum": []string{"person", "organisation", "location", "asset", "event"}}, "confidence": map[string]interface{}{"type": "integer", "minimum": 0, "maximum": 100}}, "required": []string{"case_id", "label", "kind", "confidence"}, "additionalProperties": false}
}
func (s *IntelligenceAddEntitySkill) Execute(args json.RawMessage) (string, error) {
	var input intelligenceEntityArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid entity arguments")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	entity, err := state.intel.AddEntity(input.CaseID, input.Label, input.Kind, input.Confidence)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Entitaet %s (%s, %d%%) im Case gespeichert.", entity.Label, entity.Kind, entity.Confidence), nil
}

type IntelligenceLinkEntitiesSkill struct{}
type intelligenceRelationArgs struct {
	CaseID     string `json:"case_id"`
	From       string `json:"from_entity_id"`
	To         string `json:"to_entity_id"`
	Relation   string `json:"relation"`
	EvidenceID string `json:"evidence_id"`
	Confidence int    `json:"confidence"`
}

func (s *IntelligenceLinkEntitiesSkill) Name() string { return "intelligence_link_entities" }
func (s *IntelligenceLinkEntitiesSkill) Description() string {
	return "Verknuepft zwei Case-Entitaeten ausschliesslich ueber eine bereits versiegelte Evidence-ID. Hypothesen ohne Evidenz duerfen nicht verknuepft werden."
}
func (s *IntelligenceLinkEntitiesSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *IntelligenceLinkEntitiesSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"case_id": map[string]interface{}{"type": "string"}, "from_entity_id": map[string]interface{}{"type": "string"}, "to_entity_id": map[string]interface{}{"type": "string"}, "relation": map[string]interface{}{"type": "string", "minLength": 2, "maxLength": 100}, "evidence_id": map[string]interface{}{"type": "string"}, "confidence": map[string]interface{}{"type": "integer", "minimum": 0, "maximum": 100}}, "required": []string{"case_id", "from_entity_id", "to_entity_id", "relation", "evidence_id", "confidence"}, "additionalProperties": false}
}
func (s *IntelligenceLinkEntitiesSkill) Execute(args json.RawMessage) (string, error) {
	var input intelligenceRelationArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid relation arguments")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	relation, err := state.intel.LinkEntities(input.CaseID, input.From, input.To, input.Relation, input.EvidenceID, input.Confidence)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Evidenzgebundene Beziehung %s -> %s (%s, %d%%) gespeichert.", relation.From, relation.To, relation.Type, relation.Confidence), nil
}
func (s *IntelligenceStatusSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceStatusSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligenceStatusSkill) Execute(_ json.RawMessage) (string, error) {
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	d := state.intel.Snapshot()
	return fmt.Sprintf("Global Watch ist local-first aktiv: %d Beobachtungen, %d Cases, Revision %d. Raw PII ist deaktiviert.", len(d.Events), len(d.Cases), d.Revision), nil
}

type IntelligenceCollectSkill struct{}
type intelligenceCollectArgs struct {
	SourceID string `json:"source_id"`
}

func (s *IntelligenceCollectSkill) Name() string { return "intelligence_collect_source" }
func (s *IntelligenceCollectSkill) Description() string {
	return "Aktualisiert einen registrierten, kuratierten Intelligence-Feed. Akzeptiert nur source_id aus der Source Registry, niemals URLs."
}
func (s *IntelligenceCollectSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *IntelligenceCollectSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"source_id": map[string]interface{}{"type": "string", "enum": []string{"tagesschau-world", "dw-world", "usgs-earthquakes"}, "description": "ID der registrierten Quelle"}}, "required": []string{"source_id"}, "additionalProperties": false}
}
func (s *IntelligenceCollectSkill) Execute(args json.RawMessage) (string, error) {
	var input intelligenceCollectArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid source collection arguments")
	}
	if state == nil || state.intelSources == nil {
		return "", errors.New("source registry unavailable")
	}
	count, err := state.intelSources.Collect(strings.TrimSpace(input.SourceID))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Quelle %s aktualisiert: %d Beobachtungsvorschläge erstellt.", input.SourceID, count), nil
}

type IntelligenceCreateCaseSkill struct{}
type intelligenceCreateCaseArgs struct {
	Title   string `json:"title"`
	Purpose string `json:"purpose"`
}

func (s *IntelligenceCreateCaseSkill) Name() string { return "intelligence_create_case" }
func (s *IntelligenceCreateCaseSkill) Description() string {
	return "Eröffnet einen lokalen Evidence-Case. Erfordert einen konkreten legitimen Analysezweck und erzeugt noch keine externe Aktion."
}
func (s *IntelligenceCreateCaseSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *IntelligenceCreateCaseSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"title": map[string]interface{}{"type": "string", "minLength": 3, "maxLength": 160}, "purpose": map[string]interface{}{"type": "string", "minLength": 8, "maxLength": 500}}, "required": []string{"title", "purpose"}, "additionalProperties": false}
}
func (s *IntelligenceCreateCaseSkill) Execute(args json.RawMessage) (string, error) {
	var input intelligenceCreateCaseArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid case arguments")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	c, err := state.intel.CreateCase(input.Title, input.Purpose)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Case %s erstellt: %s. Der Case ist operator-controlled und enthält noch keine Evidenz.", c.ID, c.Title), nil
}

// ─── OSINT specific skills for GLOBAL WATCH control ──────────────────────────

type OSINTAddCustomFeedSkill struct{}
type osintAddFeedArgs struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	URL    string `json:"url"`
	Domain string `json:"domain"`
}

func (s *OSINTAddCustomFeedSkill) Name() string { return "osint_add_custom_feed" }
func (s *OSINTAddCustomFeedSkill) Description() string {
	return "Fügt eine eigene RSS-, Atom- oder öffentliche Telegram-Quelle hinzu. Telegram verwendet ausschließlich https://t.me/s/Kanalname. Domain: general|geo|cyber|economic|humanitarian."
}
func (s *OSINTAddCustomFeedSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *OSINTAddCustomFeedSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"name": map[string]interface{}{"type": "string"}, "type": map[string]interface{}{"type": "string", "enum": []string{"rss", "atom", "telegram"}}, "url": map[string]interface{}{"type": "string"}, "domain": map[string]interface{}{"type": "string", "enum": []string{"general", "geo", "cyber", "economic", "humanitarian"}}}, "required": []string{"name", "url"}, "additionalProperties": false}
}
func (s *OSINTAddCustomFeedSkill) Execute(args json.RawMessage) (string, error) {
	var input osintAddFeedArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid feed args")
	}
	if state == nil || state.osint == nil {
		return "", errors.New("osint engine unavailable")
	}
	collectorType := strings.ToLower(strings.TrimSpace(input.Type))
	if collectorType == "" {
		collectorType = "rss"
	}
	cfg := osint.OSINTCollectorConfig{Name: input.Name, Type: collectorType, URL: input.URL, Domain: intelligence.OSINTDomain(input.Domain), Enabled: true, Priority: 3}
	if err := state.osint.AddCollector(cfg); err != nil {
		return "", err
	}
	return fmt.Sprintf("Eigene Quelle '%s' hinzugefügt und aktiviert.", input.Name), nil
}

type OSINTSetBriefingPromptSkill struct{}
type osintPromptArgs struct {
	Prompt string `json:"prompt"`
}

func (s *OSINTSetBriefingPromptSkill) Name() string { return "osint_set_briefing_prompt" }
func (s *OSINTSetBriefingPromptSkill) Description() string {
	return "Passt den System-Prompt für AI OSINT Lagebriefings dauerhaft an. Vollständige Kontrolle über Analyse-Stil."
}
func (s *OSINTSetBriefingPromptSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *OSINTSetBriefingPromptSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"prompt": map[string]interface{}{"type": "string", "minLength": 20}}, "required": []string{"prompt"}, "additionalProperties": false}
}
func (s *OSINTSetBriefingPromptSkill) Execute(args json.RawMessage) (string, error) {
	var input osintPromptArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid prompt args")
	}
	p := strings.TrimSpace(input.Prompt)
	if len([]rune(p)) < 20 || len([]rune(p)) > 12000 {
		return "", errors.New("prompt must be between 20 and 12000 characters")
	}
	if err := osint.PersistOSINTBriefingPrompt(osint.OSINTBriefingPromptFile, p); err != nil {
		return "", err
	}
	return "OSINT Briefing Prompt wurde dauerhaft aktualisiert.", nil
}

// IntelligenceRequestReIDSkill - allows operator via AI or UI to request re-id (gated + audited by design)
type IntelligenceRequestReIDSkill struct{}
type reidArgs struct {
	CaseID  string `json:"case_id"`
	Purpose string `json:"purpose"`
}

func (s *IntelligenceRequestReIDSkill) Name() string { return "intelligence_request_reid" }
func (s *IntelligenceRequestReIDSkill) Description() string {
	return "Beantragt Re-Identifizierung für einen Case (Policy Gate + Audit). Wird nur protokolliert; echte Re-ID erfordert explizite Operator-Freigabe."
}
func (s *IntelligenceRequestReIDSkill) RiskLevel() security.RiskLevel { return security.RiskHigh }
func (s *IntelligenceRequestReIDSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"case_id": map[string]interface{}{"type": "string"}, "purpose": map[string]interface{}{"type": "string", "minLength": 10}}, "required": []string{"case_id", "purpose"}, "additionalProperties": false}
}
func (s *IntelligenceRequestReIDSkill) Execute(args json.RawMessage) (string, error) {
	var input reidArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid reid args")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence unavailable")
	}
	req, err := state.intel.RequestReID(strings.TrimSpace(input.CaseID), strings.TrimSpace(input.Purpose), "operator")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"Re-ID request stored (audited). request_id=%s status=%s case=%s. Raw PII recovery remains not_eligible (HMAC aliases only). Dual-control: two different approvers via POST /v1/intelligence/cases/{id}/reid action=approve.",
		req.ID, req.Status, input.CaseID,
	), nil
}

// IntelligenceApproveReIDSkill — second half of dual-control unlock (alias metadata window only).
type IntelligenceApproveReIDSkill struct{}
type reidApproveArgs struct {
	CaseID    string `json:"case_id"`
	RequestID string `json:"request_id"`
	Approver  string `json:"approver"`
}

func (s *IntelligenceApproveReIDSkill) Name() string { return "intelligence_approve_reid" }
func (s *IntelligenceApproveReIDSkill) Description() string {
	return "Erste oder zweite Freigabe eines Re-ID Requests (Dual-Control). Zweite Freigabe öffnet 30min Alias-Metadaten-Fenster — keine Roh-PII."
}
func (s *IntelligenceApproveReIDSkill) RiskLevel() security.RiskLevel { return security.RiskHigh }
func (s *IntelligenceApproveReIDSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"case_id":    map[string]interface{}{"type": "string"},
			"request_id": map[string]interface{}{"type": "string"},
			"approver":   map[string]interface{}{"type": "string", "minLength": 2, "maxLength": 80},
		},
		"required": []string{"case_id", "request_id", "approver"}, "additionalProperties": false,
	}
}
func (s *IntelligenceApproveReIDSkill) Execute(args json.RawMessage) (string, error) {
	var input reidApproveArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid reid approve args")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence unavailable")
	}
	req, err := state.intel.ApproveReID(strings.TrimSpace(input.CaseID), strings.TrimSpace(input.RequestID), strings.TrimSpace(input.Approver))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Re-ID approval applied. request_id=%s status=%s unlocked=%v expires=%s. reidentification raw PII remains not_eligible.",
		req.ID, req.Status, req.Unlocked, req.ExpiresAt.Format(time.RFC3339)), nil
}

// ─── Global Watch control skills (Aethel as sovereign "WWV" operator) ────────

type GlobalWatchFocusSkill struct{}
type gwFocusArgs struct {
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Label string  `json:"label,omitempty"`
	Zoom  float64 `json:"zoom,omitempty"`
}

func (s *GlobalWatchFocusSkill) Name() string { return "global_watch_focus" }
func (s *GlobalWatchFocusSkill) Description() string {
	return "Setzt den Fokus der Global Watch Karte (Globe) auf eine Koordinate. Die KI kann so den Operator auf relevante Lagen lenken."
}
func (s *GlobalWatchFocusSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *GlobalWatchFocusSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"lat":   map[string]interface{}{"type": "number", "minimum": -90, "maximum": 90},
			"lon":   map[string]interface{}{"type": "number", "minimum": -180, "maximum": 180},
			"label": map[string]interface{}{"type": "string"},
			"zoom":  map[string]interface{}{"type": "number", "minimum": 0.5, "maximum": 3},
		},
		"required": []string{"lat", "lon"},
	}
}
func (s *GlobalWatchFocusSkill) Execute(args json.RawMessage) (string, error) {
	var input gwFocusArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid focus args")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("global watch unavailable")
	}
	if input.Zoom == 0 {
		input.Zoom = 1
	}
	if err := state.intel.FocusGlobalWatch(input.Lat, input.Lon, input.Zoom, input.Label); err != nil {
		return "", err
	}
	return fmt.Sprintf("Global Watch focus auf %.4f, %.4f gesetzt (Label: %s).", input.Lat, input.Lon, input.Label), nil
}
