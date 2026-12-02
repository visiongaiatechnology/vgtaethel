package skills

// STATUS: DIAMANT VGT SUPREME
//
// SHADOW OSINT — operator-facing agent surface.
//
// SHADOW is a separate intelligence domain: it collects public items from
// operator-configured sources, assesses them and stores sealed dossiers. Until
// now it was reachable only from the UI. These three tools give the chat agent
// the same authority as the SHADOW workspace, with the identical boundaries:
//
//   - shadow_osint_read     bounded, read-only projection of the sealed state
//   - shadow_osint_collect  one explicit, bounded collection cycle
//   - shadow_osint_analyze  one explicit analysis run through the chat pipeline
//
// The tools never expose source administration, prompt mutation, autonomy
// toggling or data deletion. Those remain operator-only UI actions, because a
// model must never silently widen its own collection scope or erase evidence.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go-aethel/osint"
	"go-aethel/security"
)

// ShadowReadLimits bound every projection returned to the model. The durable
// store stays complete; only the observation handed to the model is bounded.
const (
	shadowReadMaxReports = 3
	shadowReadMaxRegions = 24
	shadowReadMaxLinks   = 24
	shadowReadMaxBuffer  = 40
	shadowReadMaxSources = 40
	shadowReadMaxRunes   = 2000
)

// ShadowIntelSource is the bounded read surface of the SHADOW service. The
// interface is declared at the consumer so the tool stays testable without a
// live service.
type ShadowIntelSource interface {
	Status() osint.ShadowStatus
	Snapshot() osint.ShadowState
	Reports() []osint.ShadowReport
	LatestRegions() []osint.ShadowRegionAssessment
	LatestConflictLinks() []osint.ShadowConflictLink
}

// ShadowCollector is the bounded collection surface of the SHADOW service.
type ShadowCollector interface {
	Collect(ctx context.Context, sourceLimit int) (int, error)
}

// shadowAnalysisRunner performs one explicit SHADOW analysis. It is injected
// exactly once by the composition root, because a full analysis executes a
// provider inference through the HTTP chat pipeline, which this package must
// not import. A nil runner fails closed with an explicit operator instruction.
var (
	shadowAnalysisMu     sync.RWMutex
	shadowAnalysisRunner func(ctx context.Context, modelID string) (osint.ShadowReport, error)
)

// SetShadowAnalysisRunner wires the SHADOW analysis pipeline. It is idempotent
// and intended to be called from the composition root during startup.
func SetShadowAnalysisRunner(runner func(ctx context.Context, modelID string) (osint.ShadowReport, error)) {
	shadowAnalysisMu.Lock()
	defer shadowAnalysisMu.Unlock()
	shadowAnalysisRunner = runner
}

func runShadowAnalysis(ctx context.Context, modelID string) (osint.ShadowReport, error) {
	shadowAnalysisMu.RLock()
	runner := shadowAnalysisRunner
	shadowAnalysisMu.RUnlock()
	if runner == nil {
		return osint.ShadowReport{}, errors.New("SHADOW analysis pipeline is not wired in this runtime")
	}
	return runner(ctx, modelID)
}

// ── shadow_osint_read ───────────────────────────────────────────────

type ShadowReadSkill struct {
	Service ShadowIntelSource
}

type shadowReadArgs struct {
	View  string `json:"view"`
	Limit int    `json:"limit"`
}

func (s *ShadowReadSkill) Name() string { return "shadow_osint_read" }

func (s *ShadowReadSkill) Description() string {
	return "Liest den versiegelten SHADOW-OSINT-Zustand: status, buffer (aktuelle Rohmeldungen), reports (Dossiers), regions (Regionalbewertungen), sources (Quellenuebersicht). Nur bestaetigte, gespeicherte Daten; keine Analyse, kein Abruf."
}

func (s *ShadowReadSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }

func (s *ShadowReadSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"view": map[string]interface{}{
				"type":        "string",
				"enum":        []string{"status", "buffer", "reports", "regions", "sources"},
				"description": "status = Kennzahlen, buffer = unverarbeitete Rohmeldungen, reports = gespeicherte Dossiers, regions = Regionalbewertungen, sources = konfigurierte Quellen.",
			},
			"limit": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": shadowReadMaxBuffer},
		},
		"required":             []string{"view"},
		"additionalProperties": false,
	}
}

func (s *ShadowReadSkill) Execute(args json.RawMessage) (string, error) {
	if s == nil || s.Service == nil {
		return "", errors.New("SHADOW mode unavailable")
	}
	var input shadowReadArgs
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &input); err != nil {
			return "", errors.New("invalid SHADOW read arguments")
		}
	}
	view := strings.ToLower(strings.TrimSpace(input.View))
	if view == "" {
		view = "status"
	}
	if input.Limit <= 0 || input.Limit > shadowReadMaxBuffer {
		input.Limit = 12
	}
	switch view {
	case "status":
		return encodeShadowObservation(map[string]interface{}{
			"authority": "sealed_shadow_state",
			"status":    s.Service.Status(),
		})
	case "buffer":
		snapshot := s.Service.Snapshot()
		items := shadowBufferWindow(snapshot.Buffer, input.Limit)
		return encodeShadowObservation(map[string]interface{}{
			"authority":       "raw_observation",
			"interpretation":  "Unverarbeitete Rohmeldungen. Keine Bewertung, keine Verifikation.",
			"intake_window_h": int(osint.ShadowIntelMaxAge / time.Hour),
			"count":           len(items),
			"items":           items,
		})
	case "reports":
		reports := s.Service.Reports()
		if len(reports) > shadowReadMaxReports {
			reports = reports[len(reports)-shadowReadMaxReports:]
		}
		projected := make([]map[string]interface{}, 0, len(reports))
		for _, report := range reports {
			projected = append(projected, projectShadowReport(report, input.Limit))
		}
		return encodeShadowObservation(map[string]interface{}{
			"authority":      "sealed_shadow_dossier",
			"interpretation": "Bewertung des Analyse-Modells auf Basis der zum Analysezeitpunkt vorliegenden Rohmeldungen.",
			"count":          len(projected),
			"reports":        projected,
		})
	case "regions":
		regions := s.Service.LatestRegions()
		if len(regions) > shadowReadMaxRegions {
			regions = regions[:shadowReadMaxRegions]
		}
		links := s.Service.LatestConflictLinks()
		if len(links) > shadowReadMaxLinks {
			links = links[:shadowReadMaxLinks]
		}
		return encodeShadowObservation(map[string]interface{}{
			"authority":       "sealed_shadow_dossier",
			"regions":         regions,
			"conflict_links":  links,
			"evidence_policy": "Jede Aussage traegt Evidence-IDs des zugrunde liegenden Dossiers.",
		})
	case "sources":
		snapshot := s.Service.Snapshot()
		sources := snapshot.Sources
		if len(sources) > shadowReadMaxSources {
			sources = sources[:shadowReadMaxSources]
		}
		return encodeShadowObservation(map[string]interface{}{
			"authority":           "operator_configuration",
			"count":               len(sources),
			"last_collection_at":  snapshot.LastCollectAt,
			"autonomy_enabled":    snapshot.AutonomyEnabled,
			"autonomy_model_id":   snapshot.AutonomyModelID,
			"sources":             sources,
			"administration_hint": "Quellen, Analyse-Prompt, Autonomie und Datenloeschung sind ausschliesslich Operator-Aktionen im SHADOW-Workspace.",
		})
	default:
		return "", errors.New("unsupported SHADOW read view")
	}
}

// ── shadow_osint_collect ────────────────────────────────────────────

type ShadowCollectSkill struct {
	Service ShadowCollector
}

type shadowCollectArgs struct {
	SourceLimit int `json:"source_limit"`
}

func (s *ShadowCollectSkill) Name() string { return "shadow_osint_collect" }

func (s *ShadowCollectSkill) Description() string {
	return "Fuehrt genau einen begrenzten SHADOW-Erfassungslauf ueber die freigegebenen Quellen aus und meldet die Anzahl neu aufgenommener Rohmeldungen. Aendert keine Quellen und startet keine Analyse."
}

func (s *ShadowCollectSkill) RiskLevel() security.RiskLevel { return security.RiskLow }

func (s *ShadowCollectSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"source_limit": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 24, "description": "Maximale Anzahl Quellen fuer diesen Lauf; Standard 8."},
		},
		"additionalProperties": false,
	}
}

func (s *ShadowCollectSkill) Execute(args json.RawMessage) (string, error) {
	if s == nil || s.Service == nil {
		return "", errors.New("SHADOW mode unavailable")
	}
	var input shadowCollectArgs
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &input); err != nil {
			return "", errors.New("invalid SHADOW collection arguments")
		}
	}
	sourceLimit := input.SourceLimit
	if sourceLimit <= 0 {
		sourceLimit = 8
	}
	if sourceLimit > 24 {
		return "", errors.New("SHADOW source limit is outside the safety boundary")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	added, err := s.Service.Collect(ctx, sourceLimit)
	if err != nil {
		return "", fmt.Errorf("SHADOW collection failed: %w", err)
	}
	return encodeShadowObservation(map[string]interface{}{
		"authority":      "collection_result",
		"interpretation": "Neue Rohmeldungen sind unbearbeitete Beobachtungen und noch nicht bewertet.",
		"added":          added,
		"source_limit":   sourceLimit,
	})
}

// ── shadow_osint_analyze ────────────────────────────────────────────

type ShadowAnalyzeSkill struct{}

type shadowAnalyzeArgs struct {
	ModelID string `json:"model_id"`
}

func (s *ShadowAnalyzeSkill) Name() string { return "shadow_osint_analyze" }

func (s *ShadowAnalyzeSkill) Description() string {
	return "Startet genau einen SHADOW-Analyselauf ueber die aktuell anstehenden Rohmeldungen und speichert das resultierende Dossier versiegelt. Nur auf ausdrueckliche Operatoranweisung verwenden; erfordert mindestens die konfigurierte Mindestmenge an Meldungen."
}

func (s *ShadowAnalyzeSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }

func (s *ShadowAnalyzeSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"model_id": map[string]interface{}{"type": "string", "maxLength": 256, "description": "Optionales Analysemodell. Leer lassen, um das konfigurierte SHADOW-Analysemodell zu verwenden."},
		},
		"additionalProperties": false,
	}
}

func (s *ShadowAnalyzeSkill) Execute(args json.RawMessage) (string, error) {
	var input shadowAnalyzeArgs
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &input); err != nil {
			return "", errors.New("invalid SHADOW analysis arguments")
		}
	}
	modelID := strings.TrimSpace(input.ModelID)
	if len(modelID) > 256 || strings.ContainsAny(modelID, " \t\r\n\x00") {
		return "", errors.New("invalid SHADOW analysis model")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	report, err := runShadowAnalysis(ctx, modelID)
	if err != nil {
		return "", fmt.Errorf("SHADOW analysis failed: %w", err)
	}
	return encodeShadowObservation(map[string]interface{}{
		"authority":      "sealed_shadow_dossier",
		"interpretation": "Modellbewertung auf Basis der uebergebenen Rohmeldungen. Rohbeobachtung, Inferenz und bestaetigter Befund bleiben getrennt zu benennen.",
		"report":         projectShadowReport(report, 8),
	})
}

// ── projection helpers ──────────────────────────────────────────────

func projectShadowReport(report osint.ShadowReport, limit int) map[string]interface{} {
	if limit <= 0 || limit > shadowReadMaxRegions {
		limit = 12
	}
	regions := report.Regions
	if len(regions) > limit {
		regions = regions[:limit]
	}
	links := report.ConflictLinks
	if len(links) > limit {
		links = links[:limit]
	}
	forecasts := report.Forecasts
	if len(forecasts) > limit {
		forecasts = forecasts[:limit]
	}
	return map[string]interface{}{
		"id":                report.ID,
		"kind":              report.Kind,
		"threat_level":      report.ThreatLevel,
		"summary":           clampShadowText(string(report.Summary)),
		"situation":         clampShadowText(string(report.Situation)),
		"cui_bono":          clampShadowText(string(report.CuiBono)),
		"strategic_reality": clampShadowText(string(report.StrategicReality)),
		"divergences":       clampShadowText(string(report.Divergences)),
		"confirmed_vectors": clampShadowText(string(report.ConfirmedVectors)),
		"regions":           regions,
		"conflict_links":    links,
		"forecast_matrix":   forecasts,
		"evidence_ids":      report.EvidenceIDs,
		"items_analyzed":    report.ItemsAnalyzed,
		"created_at":        report.CreatedAt,
		"content_sha256":    report.ContentSHA256,
	}
}

func shadowBufferWindow(items []osint.ShadowIntelItem, limit int) []osint.ShadowIntelItem {
	if limit <= 0 || limit > shadowReadMaxBuffer {
		limit = 12
	}
	now := time.Now().UTC()
	result := make([]osint.ShadowIntelItem, 0, limit)
	for index := len(items) - 1; index >= 0 && len(result) < limit; index-- {
		item := items[index]
		if item.Processed {
			continue
		}
		stamp := item.PublishedAt
		if stamp.IsZero() {
			stamp = item.CollectedAt
		}
		if stamp.IsZero() || stamp.Before(now.Add(-osint.ShadowIntelMaxAge)) || stamp.After(now.Add(10*time.Minute)) {
			continue
		}
		item.Title = clampShadowText(item.Title)
		item.Summary = clampShadowText(item.Summary)
		result = append(result, item)
	}
	return result
}

func clampShadowText(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > shadowReadMaxRunes {
		return string(runes[:shadowReadMaxRunes]) + "…"
	}
	return value
}

func encodeShadowObservation(payload map[string]interface{}) (string, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", errors.New("SHADOW observation could not be encoded")
	}
	return string(encoded), nil
}
