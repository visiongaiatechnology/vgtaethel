package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"go-aethel/intelligence"
	"go-aethel/osint"
	"go-aethel/personal"
)

func HandleIntelligence(w http.ResponseWriter, r *http.Request) {
	if state == nil || state.intel == nil {
		intelligence.WriteIntelJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "intelligence core starting"})
		return
	}
	if handleAnalysisAPI(w, r) {
		return
	}
	switch {
	case r.URL.Path == "/v1/intelligence/schedule" && r.Method == http.MethodGet:
		if state.intelMonitor == nil {
			intelligence.WriteIntelJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "global watch monitor starting"})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, state.intelMonitor.Snapshot())
		return
	case r.URL.Path == "/v1/intelligence/schedule" && r.Method == http.MethodPost:
		if state.intelMonitor == nil {
			intelligence.WriteIntelJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "global watch monitor starting"})
			return
		}
		var req struct {
			Enabled         bool `json:"enabled"`
			IntervalMinutes int  `json:"interval_minutes"`
			RetentionDays   int  `json:"retention_days"`
			MaxReports      int  `json:"max_reports"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req) != nil {
			intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid schedule payload"})
			return
		}
		current := state.intelMonitor.Snapshot()
		if req.RetentionDays == 0 {
			req.RetentionDays = current.RetentionDays
		}
		if req.MaxReports == 0 {
			req.MaxReports = current.MaxReports
		}
		if err := state.intelMonitor.ConfigurePolicy(req.Enabled, req.IntervalMinutes, req.RetentionDays, req.MaxReports); err != nil {
			intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, state.intelMonitor.Snapshot())
		return
	case r.URL.Path == "/v1/intelligence/alerts" && r.Method == http.MethodGet:
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"alerts": state.intel.Alerts()})
		return
	case r.URL.Path == "/v1/intelligence/briefing" && r.Method == http.MethodGet:
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]string{"format": "markdown", "briefing": state.intel.Briefing()})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/reid") && r.Method == http.MethodGet:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		result, err := state.intel.ReIDStatus(parts[3])
		if err != nil {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, result)
		return
	case r.URL.Path == "/v1/intelligence/stream" && r.Method == http.MethodGet:
		serveIntelligenceStream(w, r)
	case r.URL.Path == "/v1/intelligence/correlations" && r.Method == http.MethodGet:
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"correlations": state.intel.Correlations()})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/report") && r.Method == http.MethodGet:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		report, err := state.intel.CaseReport(parts[3])
		if err != nil {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]string{"format": "markdown", "report": report})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/validate") && r.Method == http.MethodPost:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		var req struct {
			EvidenceID string `json:"evidence_id"`
			Decision   string `json:"decision"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "invalid validation payload"})
			return
		}
		e, err := state.intel.ValidateEvidence(parts[3], req.EvidenceID, "operator", req.Decision)
		if err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, e)
		return
	case r.URL.Path == "/v1/intelligence/sources" && r.Method == http.MethodGet:
		if state.intelSources == nil {
			intelligence.WriteIntelJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "source registry starting"})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"sources": state.intelSources.List()})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/sources/") && strings.HasSuffix(r.URL.Path, "/collect") && r.Method == http.MethodPost:
		if state.intelSources == nil {
			intelligence.WriteIntelJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "source registry starting"})
			return
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		count, err := state.intelSources.Collect(parts[3])
		if err != nil {
			intelligence.WriteIntelJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"source_id": parts[3], "observations_created": count})
		return
	case r.URL.Path == "/v1/intelligence/status" && r.Method == http.MethodGet:
		if intelligence.SharedIntelStore != nil {
			snap := intelligence.SharedIntelStore.GetSnapshot()
			intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{
				"mode":         "unified-shared-model",
				"event_bus":    "active",
				"observations": len(snap.Observations),
				"events":       len(snap.Events),
				"risk_regions": len(snap.RiskScores),
				"alerts":       len(snap.Alerts),
				"sources":      len(snap.Sources),
				"raw_pii":      false,
			})
			return
		}
		d := state.intel.Snapshot()
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"mode": "local-first", "event_bus": "active", "revision": d.Revision, "events": len(d.Events), "cases": len(d.Cases), "raw_pii": false, "external_collectors": "opt-in"})
	case r.URL.Path == "/v1/intelligence/risks" && r.Method == http.MethodGet:
		// AI regional evaluation (5h cache) for Global Watch HUD.
		handleRegionalRiskGET(w, r)
		return
	case r.URL.Path == "/v1/intelligence/alerts" && r.Method == http.MethodGet:
		if intelligence.SharedIntelStore != nil {
			intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"alerts": intelligence.SharedIntelStore.GetAlerts()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"alerts": state.intel.Alerts()})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/alerts/") && strings.HasSuffix(r.URL.Path, "/evaluate") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/intelligence/alerts/"), "/evaluate")
		handleAlertAIEvaluation(w, r, id)
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/alerts/") && strings.HasSuffix(r.URL.Path, "/ack") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/intelligence/alerts/"), "/ack")
		id = strings.Trim(id, "/")
		if intelligence.SharedIntelStore == nil {
			intelligence.WriteIntelJSON(w, 503, map[string]string{"error": "intelligence.SharedIntelStore unavailable"})
			return
		}
		if err := intelligence.SharedIntelStore.AcknowledgeAlert(id); err != nil {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"acknowledged": true, "id": id})
		return
	case r.URL.Path == "/v1/intelligence/sources" && r.Method == http.MethodGet:
		if intelligence.SharedIntelStore != nil {
			intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"sources": intelligence.SharedIntelStore.GetSources()})
			return
		}
		// fallback
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"sources": []string{}})
		return
	case r.URL.Path == "/v1/intelligence/briefing" && r.Method == http.MethodGet:
		if intelligence.SharedIntelStore != nil {
			intelligence.WriteIntelJSON(w, http.StatusOK, map[string]string{"format": "markdown", "briefing": intelligence.SharedIntelStore.GenerateReport("Global Brief")})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]string{"format": "markdown", "briefing": state.intel.Briefing()})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/explain/") && r.Method == http.MethodGet:
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v1/intelligence/explain/"), "/")
		region := "GERMANY"
		if len(parts) > 0 && parts[0] != "" {
			region = parts[0]
		}
		if intelligence.SharedIntelStore != nil {
			intelligence.WriteIntelJSON(w, http.StatusOK, map[string]string{"region": region, "explanation": intelligence.SharedIntelStore.ExplainScore(region)})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]string{"region": region, "explanation": "Shared store unavailable; using legacy."})
		return
	case r.URL.Path == "/v1/intelligence/events":
		handleIntelligenceEvents(w, r)
	case r.URL.Path == "/v1/intelligence/cases":
		handleIntelligenceCases(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && r.Method == http.MethodDelete:
		// DELETE /v1/intelligence/cases/{id} — reject nested paths
		rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/intelligence/cases/"), "/")
		if rest == "" || strings.Contains(rest, "/") {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "use DELETE /v1/intelligence/cases/{id}"})
			return
		}
		caseID := rest
		if err := state.intel.DeleteCase(caseID); err != nil {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		if intelligence.SharedIntelStore != nil {
			_ = intelligence.SharedIntelStore.DeleteCase(caseID)
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": caseID})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/evidence") && r.Method == http.MethodPost:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		var req struct {
			Source        string `json:"source"`
			URL           string `json:"url"`
			Excerpt       string `json:"excerpt"`
			SourceEventID string `json:"source_event_id"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req) != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "invalid evidence payload"})
			return
		}
		e, err := state.intel.SealEvidenceWithEvent(parts[3], req.Source, req.URL, req.Excerpt, "operator", req.SourceEventID)
		if err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, 201, e)
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/entities") && r.Method == http.MethodPost:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		var req struct {
			Label      string `json:"label"`
			Kind       string `json:"kind"`
			Confidence int    `json:"confidence"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "invalid entity payload"})
			return
		}
		ent, err := state.intel.AddEntity(parts[3], req.Label, req.Kind, req.Confidence)
		if err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, 201, ent)
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/relations") && r.Method == http.MethodPost:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		var req struct {
			From       string `json:"from_entity_id"`
			To         string `json:"to_entity_id"`
			Relation   string `json:"relation"`
			EvidenceID string `json:"evidence_id"`
			Confidence int    `json:"confidence"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req) != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "invalid relation payload"})
			return
		}
		rel, err := state.intel.LinkEntities(parts[3], req.From, req.To, req.Relation, req.EvidenceID, req.Confidence)
		if err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, 201, rel)
		return
	case r.URL.Path == "/v1/intelligence/risk" && r.Method == http.MethodGet:
		// AI regional evaluation (5h cache) — same path as /risks, array body for HUD.
		handleRegionalRiskGET(w, r)
		return
	case r.URL.Path == "/v1/intelligence/evaluation" && r.Method == http.MethodGet:
		writeEvaluationResponse(w, r)
		return
	case r.URL.Path == "/v1/intelligence/evaluation" && r.Method == http.MethodPost:
		writeEvaluationResponse(w, r)
		return
	case r.URL.Path == "/v1/intelligence/personal/context" && r.Method == http.MethodGet:
		// U3: read operator personal context mirrored into intelligence.SharedIntelStore
		if intelligence.SharedIntelStore == nil {
			intelligence.WriteIntelJSON(w, 503, map[string]string{"error": "intelligence.SharedIntelStore unavailable"})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"personal_context": intelligence.SharedIntelStore.GetPersonalContext()})
		return
	case r.URL.Path == "/v1/intelligence/personal/sync" && r.Method == http.MethodPost:
		// U3: explicit opt-in bridge PersonalStore → intelligence.SharedIntelStore.SetPersonalContext
		if intelligence.SharedIntelStore == nil {
			intelligence.WriteIntelJSON(w, 503, map[string]string{"error": "intelligence.SharedIntelStore unavailable"})
			return
		}
		if state == nil || state.personal == nil {
			intelligence.WriteIntelJSON(w, 503, map[string]string{"error": "PersonalStore unavailable"})
			return
		}
		pc := personal.BuildSharedPersonalContext(state.personal)
		intelligence.SharedIntelStore.SetPersonalContext(pc)
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{
			"synced":           true,
			"personal_context": intelligence.SharedIntelStore.GetPersonalContext(),
			"note":             "Personal memory is NOT mixed into cases. Correlation is opt-in for impact only.",
		})
		return
	case r.URL.Path == "/v1/intelligence/personal/impact" && r.Method == http.MethodGet:
		if intelligence.SharedIntelStore == nil {
			intelligence.WriteIntelJSON(w, 503, map[string]string{"error": "intelligence.SharedIntelStore unavailable"})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{
			"format":     "markdown",
			"brief":      intelligence.SharedIntelStore.PersonalImpact(),
			"disclaimer": "Empfehlungen ≠ Fakten. Only PersonalContext + World State correlation.",
		})
		return
	case r.URL.Path == "/v1/intelligence/identity" && r.Method == http.MethodGet:
		if intelligence.SharedIntelStore == nil {
			intelligence.WriteIntelJSON(w, 503, map[string]string{"error": "intelligence.SharedIntelStore unavailable"})
			return
		}
		id := intelligence.SharedIntelStore.IdentitySnapshot()
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{
			"identity": id,
			"note":     "Technical continuity only — not consciousness or agency claims.",
		})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/assessments/") && strings.HasSuffix(r.URL.Path, "/status") && r.Method == http.MethodPost:
		// POST /v1/intelligence/assessments/{id}/status
		rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v1/intelligence/assessments/"), "/")
		rest = strings.TrimSuffix(rest, "/status")
		rest = strings.Trim(rest, "/")
		if rest == "" || strings.Contains(rest, "/") {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "use POST /v1/intelligence/assessments/{id}/status"})
			return
		}
		if intelligence.SharedIntelStore == nil {
			intelligence.WriteIntelJSON(w, 503, map[string]string{"error": "intelligence.SharedIntelStore unavailable"})
			return
		}
		var req struct {
			Status   string `json:"status"`
			Reviewer string `json:"reviewer"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req) != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": "invalid status payload"})
			return
		}
		if err := intelligence.SharedIntelStore.SetAssessmentStatus(rest, req.Status, req.Reviewer); err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"updated": true, "id": rest, "status": req.Status})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/reid") && r.Method == http.MethodPost:
		handleIntelligenceReID(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/timeline") && r.Method == http.MethodGet:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		tl, err := state.intel.CaseTimeline(parts[3])
		if err != nil {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"format": "markdown", "timeline": tl})
		return
	case strings.HasPrefix(r.URL.Path, "/v1/intelligence/cases/") && strings.HasSuffix(r.URL.Path, "/report") && r.Method == http.MethodGet:
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 5 {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		rep, err := state.intel.CaseReport(parts[3])
		if err != nil {
			intelligence.WriteIntelJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"format": "markdown", "report": rep})
		return
	case r.URL.Path == "/v1/intelligence/connectors" && r.Method == http.MethodGet:
		intelligence.WriteIntelJSON(w, http.StatusOK, osint.ConnectorRegistrySummary())
		return
	case r.URL.Path == "/v1/intelligence/connectors/fetch" && r.Method == http.MethodPost:
		var req struct {
			Name string `json:"name"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req)
		fetched, ingested, err := osint.RunConnectorFetchIngest(req.Name)
		if err != nil {
			intelligence.WriteIntelJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{
			"fetched": fetched, "ingested": ingested, "connector": strings.TrimSpace(req.Name),
			"note": "Observations are RAW; assessments start unverified unless multi-source corroborated.",
		})
		return
	default:
		intelligence.WriteIntelJSON(w, 404, map[string]string{"error": "intelligence endpoint not found"})
	}
}

// writeEvaluationResponse keeps the AI evaluation dependency honest: without a registered
// model (fresh or isolated workspace) this is an unavailable optional service, not a server
// bug. It must answer 503 with a stable code instead of the previous 500, so the UI can show
// "AI evaluation unavailable" rather than "server error".
func writeEvaluationResponse(w http.ResponseWriter, r *http.Request) {
	eval, err := state.intel.UpdateEvaluation()
	if err != nil {
		writeEvaluationFailure(w, err)
		return
	}
	intelligence.WriteIntelJSON(w, http.StatusOK, eval)
}

// writeEvaluationFailure is the single status mapping for the optional AI evaluation
// dependency (unit-tested without a full handler state).
func writeEvaluationFailure(w http.ResponseWriter, err error) {
	intelligence.WriteIntelJSON(w, http.StatusServiceUnavailable, map[string]string{
		"error": err.Error(),
		"code":  "evaluation_unavailable",
	})
}
