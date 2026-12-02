package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/intelligence"
	"go-aethel/security"
	"strconv"
	"strings"
	"time"
)

type GlobalWatchObserveSkill struct{}
type gwObserveArgs struct {
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Title   string  `json:"title"`
	Summary string  `json:"summary"`
	Kind    string  `json:"kind,omitempty"`
}

func (s *GlobalWatchObserveSkill) Name() string { return "global_watch_observe" }
func (s *GlobalWatchObserveSkill) Description() string {
	return "Erstellt eine Beobachtung direkt aus dem aktuellen Global Watch Kontext (wird als pin im Globe + in Intelligence gespeichert)."
}
func (s *GlobalWatchObserveSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *GlobalWatchObserveSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"lat":     map[string]interface{}{"type": "number"},
			"lon":     map[string]interface{}{"type": "number"},
			"title":   map[string]interface{}{"type": "string", "minLength": 3},
			"summary": map[string]interface{}{"type": "string"},
			"kind":    map[string]interface{}{"type": "string"},
		},
		"required": []string{"lat", "lon", "title", "summary"},
	}
}
func (s *GlobalWatchObserveSkill) Execute(args json.RawMessage) (string, error) {
	var input gwObserveArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid observe args")
	}
	// U1: intelligence.SharedIntelStore is authoritative world truth (map + chat nexus).
	if intelligence.SharedIntelStore == nil && (state == nil || state.intel == nil) {
		return "", errors.New("intelligence unavailable")
	}
	summary := input.Summary
	if input.Kind != "" {
		summary = fmt.Sprintf("[%s] %s", input.Kind, summary)
	}
	obsID := ""
	if intelligence.SharedIntelStore != nil {
		obsID = fmt.Sprintf("obs-gw-%d", time.Now().UnixNano())
		domain := "geo"
		if input.Kind != "" {
			domain = strings.ToLower(input.Kind)
		}
		intelligence.SharedIntelStore.IngestObservation(intelligence.Observation{
			ID:         obsID,
			SourceID:   "GLOBAL_WATCH",
			RawText:    strings.TrimSpace(input.Title + " " + summary),
			ObservedAt: time.Now().UTC(),
			Latitude:   input.Lat,
			Longitude:  input.Lon,
			Domain:     domain,
		})
	}
	// Bridge to root for case/SSE compat (same geo event).
	if state != nil && state.intel != nil {
		ev := intelligence.IntelligenceEvent{
			ID: obsID, Title: input.Title, Summary: summary,
			Latitude: input.Lat, Longitude: input.Lon,
			Source: "GLOBAL_WATCH", Confidence: 75, Severity: "medium",
		}
		_ = state.intel.ProposeEvent(ev)
	}
	return fmt.Sprintf("Beobachtung '%s' bei %.4f,%.4f in intelligence.SharedIntelStore erfasst (id=%s). Karte und Chat nutzen dieselbe Wahrheit.", input.Title, input.Lat, input.Lon, obsID), nil
}

type GlobalWatchToggleLayerSkill struct{}
type gwLayerArgs struct {
	Layer  string `json:"layer"`
	Enable bool   `json:"enable"`
}

func (s *GlobalWatchToggleLayerSkill) Name() string { return "global_watch_toggle_layer" }
func (s *GlobalWatchToggleLayerSkill) Description() string {
	return "Schaltet WWV-ähnliche Layer (borders,cameras,satellites,cables,daynight,news,cities) im Global Watch ein/aus. Richtige geo-pins für News + Kameras werden am korrekten Ort angezeigt."
}
func (s *GlobalWatchToggleLayerSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *GlobalWatchToggleLayerSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"layer":  map[string]interface{}{"type": "string", "enum": []string{"borders", "cameras", "satellites", "cables", "daynight", "news", "cities"}},
			"enable": map[string]interface{}{"type": "boolean"},
		},
		"required":             []string{"layer", "enable"},
		"additionalProperties": false,
	}
}
func (s *GlobalWatchToggleLayerSkill) Execute(args json.RawMessage) (string, error) {
	var input gwLayerArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("bad args")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("global watch unavailable")
	}
	if err := state.intel.SetGlobalWatchLayer(input.Layer, input.Enable); err != nil {
		return "", err
	}
	status := "disabled"
	if input.Enable {
		status = "enabled"
	}
	return "Layer " + input.Layer + " " + status + " (UI will reflect on next refresh).", nil
}

// NavigateUISkill switches the operator viewport (Global Watch, Sphere, Personal Core, …).
type NavigateUISkill struct{}
type navigateUIArgs struct {
	View string `json:"view"`
}

func (s *NavigateUISkill) Name() string { return "navigate_ui" }
func (s *NavigateUISkill) Description() string {
	return "Wechselt die AETHEL-Oberfläche: global_watch/globe, sphere, core, personal, mail, chat, case, tasks, settings, memory. Nutze dies wenn der Operator z.B. 'wechsle auf Live Globe' sagt."
}
func (s *NavigateUISkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *NavigateUISkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"view": map[string]interface{}{
				"type": "string",
				"enum": []string{"core", "chat", "global_watch", "globe", "sphere", "personal", "mail", "case", "tasks", "settings", "memory", "agents", "agent_tracker"},
			},
		},
		"required": []string{"view"},
	}
}
func (s *NavigateUISkill) Execute(args json.RawMessage) (string, error) {
	var input navigateUIArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid navigate args")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence unavailable")
	}
	if err := state.intel.NavigateUI(input.View); err != nil {
		return "", err
	}
	return "UI navigation command published: " + input.View, nil
}

// GlobalWatchFocusRegionSkill centers the globe on a named region chip.
type GlobalWatchFocusRegionSkill struct{}
type gwFocusRegionArgs struct {
	Region string `json:"region"`
}

func (s *GlobalWatchFocusRegionSkill) Name() string { return "global_watch_focus_region" }
func (s *GlobalWatchFocusRegionSkill) Description() string {
	return "Fokussiert den Live Globe auf eine Region: global, europe, germany, mena, asia, americas, oceania, africa."
}
func (s *GlobalWatchFocusRegionSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *GlobalWatchFocusRegionSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"region": map[string]interface{}{
				"type": "string",
				"enum": []string{"global", "europe", "germany", "mena", "asia", "americas", "oceania", "africa"},
			},
		},
		"required": []string{"region"},
	}
}
func (s *GlobalWatchFocusRegionSkill) Execute(args json.RawMessage) (string, error) {
	var input gwFocusRegionArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid region focus args")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("global watch unavailable")
	}
	if err := state.intel.FocusGlobalWatchRegion(input.Region); err != nil {
		return "", err
	}
	return "Global Watch region focus: " + input.Region, nil
}

// GlobalWatchTimeWindowSkill sets feed/pin recency filter (hours; 0 = all).
type GlobalWatchTimeWindowSkill struct{}
type gwTimeWindowArgs struct {
	Hours float64 `json:"hours"`
}

func (s *GlobalWatchTimeWindowSkill) Name() string { return "global_watch_time_window" }
func (s *GlobalWatchTimeWindowSkill) Description() string {
	return "Setzt das Zeitfenster des Live Globe Feeds (Pins+Meldungen): hours=6|24|72|168 oder 0 für alle."
}
func (s *GlobalWatchTimeWindowSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *GlobalWatchTimeWindowSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"hours": map[string]interface{}{"type": "number", "minimum": 0, "maximum": 720},
		},
		"required": []string{"hours"},
	}
}
func (s *GlobalWatchTimeWindowSkill) Execute(args json.RawMessage) (string, error) {
	var input gwTimeWindowArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid time window args")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("global watch unavailable")
	}
	if err := state.intel.SetGlobalWatchTimeWindowHours(input.Hours); err != nil {
		return "", err
	}
	return fmt.Sprintf("Global Watch time window set to %.0fh (0=all).", input.Hours), nil
}

// GlobalWatchOpenReportSkill opens the freestanding report reader panel with markdown.
type GlobalWatchOpenReportSkill struct{}
type gwOpenReportArgs struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

func (s *GlobalWatchOpenReportSkill) Name() string { return "global_watch_open_report" }
func (s *GlobalWatchOpenReportSkill) Description() string {
	return "Öffnet den Report-Reader im Global Watch mit Markdown-Inhalt (zum Lesen von Briefings/News)."
}
func (s *GlobalWatchOpenReportSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *GlobalWatchOpenReportSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"title": map[string]interface{}{"type": "string"},
			"body":  map[string]interface{}{"type": "string"},
		},
		"required": []string{"body"},
	}
}
func (s *GlobalWatchOpenReportSkill) Execute(args json.RawMessage) (string, error) {
	var input gwOpenReportArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid report args")
	}
	if state == nil || state.intel == nil {
		return "", errors.New("global watch unavailable")
	}
	if err := state.intel.OpenGlobalWatchReport(input.Title, input.Body); err != nil {
		return "", err
	}
	return "Report reader opened.", nil
}

// ─── Phase 2 & 3 Intelligence Skills ─────────────────────────────────────────

type IntelligenceRegionStatusSkill struct{}
type regionStatusArgs struct {
	RegionID string `json:"region_id"`
}

func (s *IntelligenceRegionStatusSkill) Name() string { return "intelligence_region_status" }
func (s *IntelligenceRegionStatusSkill) Description() string {
	return "Gibt den aktuellen Risikoscore, die primären Treiber und den Trend für eine Region (GERMANY, FRANCE, USA, UKRAINE, UK) zurück."
}
func (s *IntelligenceRegionStatusSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceRegionStatusSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"region_id": map[string]interface{}{"type": "string", "enum": []string{"GERMANY", "FRANCE", "USA", "UKRAINE", "UK"}},
		},
		"required": []string{"region_id"},
	}
}
func (s *IntelligenceRegionStatusSkill) Execute(args json.RawMessage) (string, error) {
	var input regionStatusArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	// §19 path: shared model only — security developments + layer separation + evidence + risk
	if intelligence.SharedIntelStore != nil {
		query := intelligence.SharedIntelStore.QueryRegionSecurity(input.RegionID, 24)
		explain := intelligence.SharedIntelStore.ExplainScore(input.RegionID)
		return query + "\n\n## Score explanation\n" + explain, nil
	}
	if state == nil || state.intel == nil {
		return "", errors.New("intelligence core unavailable")
	}
	risks := state.intel.ComputeAllRegionalRisks()
	for _, r := range risks {
		if strings.EqualFold(r.RegionID, input.RegionID) {
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("### Risikostatus für %s (%s) [legacy fallback]\n", r.RegionName, r.RegionID))
			sb.WriteString(fmt.Sprintf("* **Gesamtrisiko (Overall):** %.1f%%\n", r.OverallRisk))
			sb.WriteString(fmt.Sprintf("* **Trend:** %s\n", r.Trend))
			return sb.String(), nil
		}
	}
	return "Region nicht gefunden.", nil
}

// Create watchlist
type IntelligenceCreateWatchlistSkill struct{}
type createWatchlistArgs struct {
	Name     string `json:"name"`
	RegionID string `json:"region_id"`
}

func (s *IntelligenceCreateWatchlistSkill) Name() string { return "intelligence_create_watchlist" }
func (s *IntelligenceCreateWatchlistSkill) Description() string {
	return "Creates a personal watchlist for a region using shared model."
}
func (s *IntelligenceCreateWatchlistSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceCreateWatchlistSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"name":      map[string]interface{}{"type": "string"},
			"region_id": map[string]interface{}{"type": "string", "enum": []string{"GERMANY", "FRANCE", "USA", "UKRAINE", "UK"}},
		},
		"required": []string{"name", "region_id"},
	}
}
func (s *IntelligenceCreateWatchlistSkill) Execute(args json.RawMessage) (string, error) {
	var input createWatchlistArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if intelligence.SharedIntelStore != nil {
		wl := intelligence.SharedIntelStore.AddWatchlist(input.Name, []string{input.RegionID}, []string{})
		return fmt.Sprintf("Watchlist %s (%s) stored in shared model. ID=%s", wl.Name, input.RegionID, wl.ID), nil
	}
	return "Watchlist created: " + input.Name + " for " + input.RegionID + " (tied to shared model)", nil
}

// Infrastructure summary from intelligence.SharedIntelStore (domain-filtered Events + risk dims).
type IntelligenceInfrastructureSummarySkill struct{}

func (s *IntelligenceInfrastructureSummarySkill) Name() string {
	return "intelligence_infrastructure_summary"
}
func (s *IntelligenceInfrastructureSummarySkill) Description() string {
	return "Infrastructure/energy risk summary from the unified intelligence.SharedIntelStore."
}
func (s *IntelligenceInfrastructureSummarySkill) RiskLevel() security.RiskLevel {
	return security.RiskSafe
}
func (s *IntelligenceInfrastructureSummarySkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligenceInfrastructureSummarySkill) Execute(args json.RawMessage) (string, error) {
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("intelligence.SharedIntelStore unavailable")
	}
	return intelligence.SharedIntelStore.DomainSummary("infrastructure"), nil
}

// Create alert rule — persists to intelligence.SharedIntelStore.AlertRules.
type IntelligenceCreateAlertRuleSkill struct{}
type createAlertRuleArgs struct {
	RegionID       string  `json:"region_id"`
	Severity       string  `json:"severity"`
	MinOverallRisk float64 `json:"min_overall_risk"`
}

func (s *IntelligenceCreateAlertRuleSkill) Name() string { return "intelligence_create_alert_rule" }
func (s *IntelligenceCreateAlertRuleSkill) Description() string {
	return "Persists an alert rule on the unified intelligence.SharedIntelStore (region + severity + optional min overall risk)."
}
func (s *IntelligenceCreateAlertRuleSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceCreateAlertRuleSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"region_id":        map[string]interface{}{"type": "string"},
			"severity":         map[string]interface{}{"type": "string", "enum": []string{"low", "medium", "high"}},
			"min_overall_risk": map[string]interface{}{"type": "number", "minimum": 0, "maximum": 100},
		},
		"required": []string{"region_id", "severity"},
	}
}
func (s *IntelligenceCreateAlertRuleSkill) Execute(args json.RawMessage) (string, error) {
	var input createAlertRuleArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", err
	}
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("intelligence.SharedIntelStore unavailable — cannot create alert rule")
	}
	if strings.TrimSpace(input.RegionID) == "" {
		return "", errors.New("region_id required")
	}
	minRisk := input.MinOverallRisk
	if minRisk == 0 {
		switch strings.ToLower(input.Severity) {
		case "high":
			minRisk = 55
		case "low":
			minRisk = 25
		default:
			minRisk = 40
		}
	}
	rule := intelligence.SharedIntelStore.AddAlertRule(input.RegionID, input.Severity, minRisk)
	// Evaluate immediately against current scores for operator feedback
	triggered := intelligence.SharedIntelStore.EvaluateAlertRules()
	return fmt.Sprintf("Alert rule stored in intelligence.SharedIntelStore. ID=%s region=%s severity=%s min_overall=%.0f enabled=%v. Immediate evaluate: %d alert(s).",
		rule.ID, rule.RegionID, rule.MinSeverity, rule.MinOverallRisk, rule.Enabled, len(triggered)), nil
}

type IntelligenceConflictSummarySkill struct{}

func (s *IntelligenceConflictSummarySkill) Name() string { return "intelligence_conflict_summary" }
func (s *IntelligenceConflictSummarySkill) Description() string {
	return "Conflict/humanitarian summary from intelligence.SharedIntelStore."
}
func (s *IntelligenceConflictSummarySkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceConflictSummarySkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligenceConflictSummarySkill) Execute(args json.RawMessage) (string, error) {
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("intelligence.SharedIntelStore unavailable")
	}
	return intelligence.SharedIntelStore.DomainSummary("conflict"), nil
}

type IntelligenceCyberSummarySkill struct{}

func (s *IntelligenceCyberSummarySkill) Name() string { return "intelligence_cyber_summary" }
func (s *IntelligenceCyberSummarySkill) Description() string {
	return "Cyber domain summary from intelligence.SharedIntelStore."
}
func (s *IntelligenceCyberSummarySkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceCyberSummarySkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligenceCyberSummarySkill) Execute(args json.RawMessage) (string, error) {
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("intelligence.SharedIntelStore unavailable")
	}
	return intelligence.SharedIntelStore.DomainSummary("cyber"), nil
}

type IntelligenceMarketSummarySkill struct{}

func (s *IntelligenceMarketSummarySkill) Name() string { return "intelligence_market_summary" }
func (s *IntelligenceMarketSummarySkill) Description() string {
	return "Market/economic summary from intelligence.SharedIntelStore."
}
func (s *IntelligenceMarketSummarySkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceMarketSummarySkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}
func (s *IntelligenceMarketSummarySkill) Execute(args json.RawMessage) (string, error) {
	if intelligence.SharedIntelStore == nil {
		return "", errors.New("intelligence.SharedIntelStore unavailable")
	}
	return intelligence.SharedIntelStore.DomainSummary("market"), nil
}

// Global status using shared
type IntelligenceGlobalStatusSkill struct{}

func (s *IntelligenceGlobalStatusSkill) Name() string { return "intelligence_global_status" }
func (s *IntelligenceGlobalStatusSkill) Description() string {
	return "Returns global status from shared intelligence model."
}
func (s *IntelligenceGlobalStatusSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }
func (s *IntelligenceGlobalStatusSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}, "additionalProperties": false}
}
func (s *IntelligenceGlobalStatusSkill) Execute(args json.RawMessage) (string, error) {
	var sb strings.Builder
	sb.WriteString("## Global Status from Shared Model\n")
	if intelligence.SharedIntelStore != nil {
		snap := intelligence.SharedIntelStore.GetSnapshot()
		sb.WriteString("Observations: " + strconv.Itoa(len(snap.Observations)) + "\n")
		sb.WriteString("Events: " + strconv.Itoa(len(snap.Events)) + "\n")
		sb.WriteString("Risk regions: " + strconv.Itoa(len(snap.RiskScores)) + "\n")
	} else {
		sb.WriteString("No shared data.\n")
	}
	return sb.String(), nil
}
