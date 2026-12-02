package handlers

// STATUS: DIAMANT VGT SUPREME

// Read-only SHADOW query, dossier detail, derived-state cache and provenance
// export surface.
//
// These endpoints are registered separately from the pre-existing
// /v1/shadow/ dispatcher because they are strictly additive: they add structured
// filtering, pagination, evidence/source provenance and a bounded derived-state
// cache without touching the write or analysis routes. Every response carries an
// explicit authority label so an unassessed intercept can never be read as an
// assessed dossier (or vice versa).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go-aethel/intelligence"
	"go-aethel/osint"
)

// RegisterShadowQueryRoutes wires the additive SHADOW read surface onto mux.
func RegisterShadowQueryRoutes(mux *http.ServeMux) {
	if mux == nil {
		return
	}
	mux.HandleFunc("/v1/shadow/query/regions", handleShadowQueryRegions)
	mux.HandleFunc("/v1/shadow/query/links", handleShadowQueryLinks)
	mux.HandleFunc("/v1/shadow/query/items", handleShadowQueryItems)
	mux.HandleFunc("/v1/shadow/query/reports", handleShadowQueryReports)
	mux.HandleFunc("/v1/shadow/query/cache", handleShadowQueryCache)
	mux.HandleFunc("/v1/shadow/report", handleShadowReportDetail)
	mux.HandleFunc("/v1/shadow/export/report", handleShadowReportExport)
	mux.HandleFunc("/v1/shadow/export/links", handleShadowLinksExport)
}

func shadowQueryService(w http.ResponseWriter) *osint.ShadowService {
	if shadowService == nil {
		intelligence.WriteIntelJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "SHADOW mode unavailable"})
		return nil
	}
	return shadowService
}

func shadowQueryGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet {
		return true
	}
	shadowMethodNotAllowed(w)
	return false
}

func shadowQueryReject(w http.ResponseWriter, err error) {
	intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

func writeShadowQueryJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// shadowWindowDurations are the only relative windows the query surface accepts.
// A relative window keeps the caller from inventing time arithmetic over RFC3339
// strings, and the resulting absolute window is echoed in the response meta.
var shadowWindowDurations = map[string]time.Duration{
	"1h":  time.Hour,
	"6h":  6 * time.Hour,
	"12h": 12 * time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
	"30d": 30 * 24 * time.Hour,
	"90d": 90 * 24 * time.Hour,
	"all": 0,
}

func shadowQueryOptionalInt(values url.Values, name string) (*int, error) {
	raw := strings.TrimSpace(values.Get(name))
	if raw == "" {
		return nil, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid SHADOW query parameter %s", name)
	}
	return &value, nil
}

func shadowQueryBool(values url.Values, name string) (bool, error) {
	raw := strings.ToLower(strings.TrimSpace(values.Get(name)))
	switch raw {
	case "", "0", "false", "no", "off":
		return false, nil
	case "1", "true", "yes", "on":
		return true, nil
	default:
		return false, fmt.Errorf("invalid SHADOW query parameter %s", name)
	}
}

// parseShadowQuery translates the raw HTTP query into the validated service filter.
// Window and explicit since/until are mutually exclusive so the applied window is
// unambiguous in the echoed meta.
func parseShadowQuery(r *http.Request, defaultLimit, maxLimit int, defaultScope string) (osint.ShadowQuery, error) {
	values := r.URL.Query()
	scope := strings.TrimSpace(values.Get("scope"))
	if scope == "" {
		scope = defaultScope
	}
	query := osint.ShadowQuery{Limit: defaultLimit, Scope: scope, Sort: values.Get("sort")}
	if query.Limit < 1 {
		query.Limit = osint.ShadowQueryDefaultLimit
	}
	if raw := strings.TrimSpace(values.Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > maxLimit {
			return query, fmt.Errorf("SHADOW query limit must be between 1 and %d", maxLimit)
		}
		query.Limit = limit
	}
	if raw := strings.TrimSpace(values.Get("offset")); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err != nil {
			return query, fmt.Errorf("invalid SHADOW query parameter offset")
		}
		query.Offset = offset
	}
	window := strings.ToLower(strings.TrimSpace(values.Get("window")))
	if window != "" {
		duration, ok := shadowWindowDurations[window]
		if !ok {
			return query, fmt.Errorf("unsupported SHADOW query window %q", window)
		}
		if duration > 0 {
			if strings.TrimSpace(values.Get("since")) != "" {
				return query, fmt.Errorf("SHADOW query window and since are mutually exclusive")
			}
			query.Since = time.Now().UTC().Add(-duration)
		}
	}
	if raw := strings.TrimSpace(values.Get("since")); raw != "" {
		stamp, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return query, fmt.Errorf("invalid SHADOW query parameter since: expected RFC3339")
		}
		query.Since = stamp.UTC()
	}
	if raw := strings.TrimSpace(values.Get("until")); raw != "" {
		stamp, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return query, fmt.Errorf("invalid SHADOW query parameter until: expected RFC3339")
		}
		query.Until = stamp.UTC()
	}
	query.Region = values.Get("region")
	for _, raw := range values["conflict_level"] {
		for _, entry := range strings.Split(raw, ",") {
			if entry = strings.TrimSpace(entry); entry != "" {
				query.ConflictLevels = append(query.ConflictLevels, entry)
			}
		}
	}
	var err error
	if query.MinSecurity, err = shadowQueryOptionalInt(values, "min_security"); err != nil {
		return query, err
	}
	if query.MaxSecurity, err = shadowQueryOptionalInt(values, "max_security"); err != nil {
		return query, err
	}
	if query.MinConfidence, err = shadowQueryOptionalInt(values, "min_confidence"); err != nil {
		return query, err
	}
	if query.MaxConfidence, err = shadowQueryOptionalInt(values, "max_confidence"); err != nil {
		return query, err
	}
	if query.EvidenceOnly, err = shadowQueryBool(values, "evidence_only"); err != nil {
		return query, err
	}
	query.Actor = values.Get("actor")
	query.Target = values.Get("target")
	query.Action = values.Get("action")
	query.ReportID = values.Get("report_id")
	query.ReportKind = values.Get("kind")
	query.ThreatLevel = values.Get("threat_level")
	query.Source = values.Get("source")
	query.Domain = values.Get("domain")
	query.Status = values.Get("status")
	query.Search = values.Get("q")
	return osint.NormalizeShadowQuery(query)
}

func handleShadowQueryRegions(w http.ResponseWriter, r *http.Request) {
	if !shadowQueryGET(w, r) {
		return
	}
	service := shadowQueryService(w)
	if service == nil {
		return
	}
	query, err := parseShadowQuery(r, osint.ShadowQueryDefaultLimit, osint.ShadowQueryMaxLimit, osint.ShadowScopeLatest)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	result, err := service.QueryRegions(query)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	writeShadowQueryJSON(w, http.StatusOK, result)
}

func handleShadowQueryLinks(w http.ResponseWriter, r *http.Request) {
	if !shadowQueryGET(w, r) {
		return
	}
	service := shadowQueryService(w)
	if service == nil {
		return
	}
	query, err := parseShadowQuery(r, osint.ShadowQueryDefaultLimit, osint.ShadowQueryMaxLimit, osint.ShadowScopeLatest)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	result, err := service.QueryLinks(query)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	writeShadowQueryJSON(w, http.StatusOK, result)
}

func handleShadowQueryItems(w http.ResponseWriter, r *http.Request) {
	if !shadowQueryGET(w, r) {
		return
	}
	service := shadowQueryService(w)
	if service == nil {
		return
	}
	query, err := parseShadowQuery(r, osint.ShadowQueryDefaultLimit, osint.ShadowQueryMaxLimit, osint.ShadowScopeLatest)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	result, err := service.QueryItems(query)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	writeShadowQueryJSON(w, http.StatusOK, result)
}

func handleShadowQueryReports(w http.ResponseWriter, r *http.Request) {
	if !shadowQueryGET(w, r) {
		return
	}
	service := shadowQueryService(w)
	if service == nil {
		return
	}
	query, err := parseShadowQuery(r, osint.ShadowQueryDefaultLimit, osint.ShadowQueryMaxLimit, osint.ShadowScopeHistory)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	result, err := service.QueryReports(query)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	writeShadowQueryJSON(w, http.StatusOK, result)
}

func handleShadowQueryCache(w http.ResponseWriter, r *http.Request) {
	if !shadowQueryGET(w, r) {
		return
	}
	service := shadowQueryService(w)
	if service == nil {
		return
	}
	writeShadowQueryJSON(w, http.StatusOK, service.CacheStatus())
}

func handleShadowReportDetail(w http.ResponseWriter, r *http.Request) {
	if !shadowQueryGET(w, r) {
		return
	}
	service := shadowQueryService(w)
	if service == nil {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, "SHADOW dossier id required", http.StatusBadRequest)
		return
	}
	detail, ok := service.ReportDetail(id)
	if !ok {
		intelligence.WriteIntelJSON(w, http.StatusNotFound, map[string]string{"error": "SHADOW dossier not found"})
		return
	}
	writeShadowQueryJSON(w, http.StatusOK, detail)
}

func shadowExportFormat(values url.Values) (string, error) {
	format := strings.ToLower(strings.TrimSpace(values.Get("format")))
	if format == "" {
		return "json", nil
	}
	if format != "json" && format != "markdown" && format != "md" {
		return "", fmt.Errorf("unsupported SHADOW export format %q", format)
	}
	if format == "md" {
		format = "markdown"
	}
	return format, nil
}

func handleShadowReportExport(w http.ResponseWriter, r *http.Request) {
	if !shadowQueryGET(w, r) {
		return
	}
	service := shadowQueryService(w)
	if service == nil {
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, "SHADOW dossier id required", http.StatusBadRequest)
		return
	}
	format, err := shadowExportFormat(r.URL.Query())
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	export, ok := service.ExportReport(id)
	if !ok {
		intelligence.WriteIntelJSON(w, http.StatusNotFound, map[string]string{"error": "SHADOW dossier not found"})
		return
	}
	filename := "shadow-" + strconv.FormatInt(export.Report.CreatedAt.Unix(), 10) + "-provenance"
	if format == "markdown" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.md"`)
		_, _ = w.Write([]byte(osint.ShadowReportExportMarkdown(export)))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.json"`)
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(export)
}

func handleShadowLinksExport(w http.ResponseWriter, r *http.Request) {
	if !shadowQueryGET(w, r) {
		return
	}
	service := shadowQueryService(w)
	if service == nil {
		return
	}
	query, err := parseShadowQuery(r, osint.ShadowQueryDefaultLimit, osint.ShadowQueryMaxLimit, osint.ShadowScopeLatest)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	format, err := shadowExportFormat(r.URL.Query())
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	export, err := service.ExportLinks(query)
	if err != nil {
		shadowQueryReject(w, err)
		return
	}
	filename := "shadow-links-provenance"
	if format == "markdown" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.md"`)
		_, _ = w.Write([]byte(osint.ShadowLinkExportMarkdown(export)))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`.json"`)
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(export)
}
