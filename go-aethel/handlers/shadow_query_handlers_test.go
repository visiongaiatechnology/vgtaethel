package handlers

// STATUS: DIAMANT VGT SUPREME

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-aethel/osint"
	"go-aethel/security"
)

// newShadowQueryHandlerService writes a sealed SHADOW store and loads it through the
// production constructor, so the tests exercise the real sealed-file path instead of
// a private test hook.
func newShadowQueryHandlerService(t *testing.T) *osint.ShadowService {
	t.Helper()
	now := time.Now().UTC()
	newer := shadowQueryHandlerReport("report-new", "daily", now.Add(-10*time.Minute))
	older := shadowQueryHandlerReport("report-old", "batch", now.Add(-20*time.Hour))
	state := osint.ShadowState{
		Sources: []osint.ShadowSource{
			{ID: "src-a", Name: "Alpha Feed", Type: "rss", Domain: "military", Enabled: true, LastState: "healthy", LastFetch: now.Add(-time.Minute).Format(time.RFC3339)},
			{ID: "src-b", Name: "Beta Feed", Type: "rss", Domain: "cyber", Enabled: true, LastState: "error", LastError: "timeout"},
		},
		Buffer: []osint.ShadowIntelItem{
			{ID: "ev-1", SourceID: "src-a", SourceName: "Alpha Feed", Title: "Baltic exercise", Summary: "Naval movement reported", URL: "https://example.test/1", Domain: "military", PublishedAt: now.Add(-2 * time.Hour), CollectedAt: now.Add(-time.Hour)},
			{ID: "ev-2", SourceID: "src-b", SourceName: "Beta Feed", Title: "Ransomware wave", Summary: "Hospitals targeted", Domain: "cyber", PublishedAt: now.Add(-3 * time.Hour), CollectedAt: now.Add(-time.Hour), Processed: true},
			{ID: "ev-old", SourceID: "src-a", SourceName: "Alpha Feed", Title: "Old intercept", Summary: "Outside the intake window", Domain: "military", PublishedAt: now.Add(-30 * time.Hour), CollectedAt: now.Add(-25 * time.Hour)},
		},
		Reports:       []osint.ShadowReport{newer, older},
		LastCollectAt: now.Add(-time.Minute),
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "shadow.enc")
	if err := security.WriteSealedFile(path, data); err != nil {
		t.Fatal(err)
	}
	return osint.NewShadowService(path)
}

func shadowQueryHandlerReport(id, kind string, createdAt time.Time) osint.ShadowReport {
	return osint.ShadowReport{
		ID: id, Kind: kind, ThreatLevel: "HIGH", CreatedAt: createdAt,
		Summary:       osint.ShadowText("Evidence-bound strategic assessment for the handler surface."),
		ContentSHA256: "sha256-" + id,
		EvidenceIDs:   osint.ShadowStringList{"ev-1", "ev-missing"},
		Regions: []osint.ShadowRegionAssessment{{
			RegionID: "BALTIC", RegionName: "Baltic Arc", Latitude: 56, Longitude: 22,
			SecurityScore: 20, ConflictLevel: "WAR", Confidence: 80, Trend: "DETERIORATING",
			EvidenceIDs: []string{"ev-1"}, Assessment: "Evidence-bound assessment of the Baltic arc.",
		}, {
			RegionID: "SAHEL", RegionName: "Sahel Belt", Latitude: 15, Longitude: 0,
			SecurityScore: 55, ConflictLevel: "TENSION", Confidence: 60, Trend: "STABLE",
			EvidenceIDs: []string{"ev-missing"}, Assessment: "Assessment whose evidence aged out of the buffer.",
		}},
		ConflictLinks: []osint.ShadowConflictLink{{
			AttackerName: "Actor A", TargetName: "Actor B", AttackerLatitude: 55, AttackerLongitude: 37,
			TargetLatitude: 50, TargetLongitude: 30, Action: "STRIKE", Confidence: 75,
			EvidenceIDs: []string{"ev-1"}, Assessment: "Strike vector bound to retained evidence.",
		}, {
			AttackerName: "Actor C", TargetName: "Actor D", AttackerLatitude: 40, AttackerLongitude: 40,
			TargetLatitude: 45, TargetLongitude: 45, Action: "CYBER_ATTACK", Confidence: 60,
			EvidenceIDs: []string{"ev-missing"}, Assessment: "Cyber vector whose evidence no longer resolves.",
		}},
	}
}

func shadowQueryTestMux(t *testing.T) *http.ServeMux {
	t.Helper()
	service := newShadowQueryHandlerService(t)
	previous := shadowService
	shadowService = service
	t.Cleanup(func() { shadowService = previous })
	mux := http.NewServeMux()
	RegisterShadowQueryRoutes(mux)
	return mux
}

func shadowQueryRequest(mux http.Handler, method, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder
}

func TestShadowQueryRoutesReturnFilteredBoundedResults(t *testing.T) {
	mux := shadowQueryTestMux(t)

	regions := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/regions?conflict_level=WAR&window=24h")
	if regions.Code != http.StatusOK {
		t.Fatalf("region query returned %d: %s", regions.Code, regions.Body.String())
	}
	var regionResult osint.ShadowRegionQueryResult
	if err := json.Unmarshal(regions.Body.Bytes(), &regionResult); err != nil {
		t.Fatal(err)
	}
	if len(regionResult.Regions) != 1 || regionResult.Regions[0].RegionID != "BALTIC" {
		t.Fatalf("conflict-level filter failed: %+v", regionResult.Regions)
	}
	if regionResult.Meta.Authority != osint.ShadowAuthorityAssessments || regionResult.Meta.Since == nil {
		t.Fatalf("query meta is not honest about its window/authority: %+v", regionResult.Meta)
	}

	page := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/regions?limit=1")
	var pageResult osint.ShadowRegionQueryResult
	if err := json.Unmarshal(page.Body.Bytes(), &pageResult); err != nil {
		t.Fatal(err)
	}
	if len(pageResult.Regions) != 1 || !pageResult.Meta.HasMore || pageResult.Meta.Total != 2 {
		t.Fatalf("pagination meta is wrong: %+v", pageResult.Meta)
	}

	links := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/links?actor=Actor%20A&action=STRIKE")
	var linkResult osint.ShadowLinkQueryResult
	if err := json.Unmarshal(links.Body.Bytes(), &linkResult); err != nil {
		t.Fatal(err)
	}
	if len(linkResult.Links) != 1 || linkResult.Links[0].ReportID != "report-new" {
		t.Fatalf("link query lost provenance: %+v", linkResult.Links)
	}

	items := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/items?status=pending&limit=1")
	if items.Code != http.StatusOK {
		t.Fatalf("intercept query returned %d: %s", items.Code, items.Body.String())
	}
	var itemResult osint.ShadowItemQueryResult
	if err := json.Unmarshal(items.Body.Bytes(), &itemResult); err != nil {
		t.Fatal(err)
	}
	if len(itemResult.Items) != 1 || itemResult.Items[0].Status != osint.ShadowItemStatusPending {
		t.Fatalf("intercept status filter failed: %+v", itemResult.Items)
	}
	if itemResult.Meta.Authority != osint.ShadowAuthorityIntercepts {
		t.Fatalf("unassessed intercepts must carry their own authority: %q", itemResult.Meta.Authority)
	}

	reports := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/reports")
	if reports.Code != http.StatusOK {
		t.Fatalf("report archive returned %d: %s", reports.Code, reports.Body.String())
	}
	var reportResult osint.ShadowReportQueryResult
	if err := json.Unmarshal(reports.Body.Bytes(), &reportResult); err != nil {
		t.Fatal(err)
	}
	if len(reportResult.Reports) != 2 || reportResult.Meta.Scope != osint.ShadowScopeHistory {
		t.Fatalf("archive default scope must be history: %+v", reportResult.Meta)
	}

	cache := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/cache")
	if cache.Code != http.StatusOK {
		t.Fatalf("cache status returned %d: %s", cache.Code, cache.Body.String())
	}
	var cacheStatus osint.ShadowCacheStatus
	if err := json.Unmarshal(cache.Body.Bytes(), &cacheStatus); err != nil {
		t.Fatal(err)
	}
	if cacheStatus.Reports.Total != 2 || cacheStatus.Authority != osint.ShadowAuthorityDerived || cacheStatus.StateFingerprint == "" {
		t.Fatalf("derived cache status is incomplete: %+v", cacheStatus)
	}
	second := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/cache")
	_ = json.Unmarshal(second.Body.Bytes(), &cacheStatus)
	if !cacheStatus.FromCache {
		t.Fatal("the second cache-status request must be answered from the short-lived memo")
	}
}

func TestShadowDossierDetailCarriesEvidenceAndSourceStatus(t *testing.T) {
	mux := shadowQueryTestMux(t)
	response := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/report?id=report-new")
	if response.Code != http.StatusOK {
		t.Fatalf("dossier detail returned %d: %s", response.Code, response.Body.String())
	}
	var detail osint.ShadowReportDetail
	if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Report.ID != "report-new" || detail.Provenance.ReportID != "report-new" {
		t.Fatalf("wrong dossier detail: %+v", detail.Provenance)
	}
	if detail.Provenance.Evidence.Unresolved != 1 || len(detail.Provenance.Sources) == 0 {
		t.Fatalf("provenance is incomplete: %+v", detail.Provenance)
	}
	if len(detail.Provenance.Caveats) == 0 {
		t.Fatal("dossier detail carries no explicit caveats")
	}

	if missing := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/report?id=unknown"); missing.Code != http.StatusNotFound {
		t.Fatalf("unknown dossier returned %d, want 404", missing.Code)
	}
	if noID := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/report"); noID.Code != http.StatusBadRequest {
		t.Fatalf("missing dossier id returned %d, want 400", noID.Code)
	}
}

func TestShadowQueryParameterValidation(t *testing.T) {
	mux := shadowQueryTestMux(t)
	cases := []string{
		"/v1/shadow/query/regions?limit=0",
		"/v1/shadow/query/regions?limit=9999",
		"/v1/shadow/query/regions?conflict_level=SUNNY",
		"/v1/shadow/query/regions?window=42y",
		"/v1/shadow/query/regions?since=yesterday",
		"/v1/shadow/query/regions?since=" + time.Now().UTC().Format(time.RFC3339) + "&until=" + time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		"/v1/shadow/query/regions?min_confidence=101",
		"/v1/shadow/query/regions?min_confidence=80&max_confidence=20",
		"/v1/shadow/query/items?status=unread",
		"/v1/shadow/query/items?offset=-1",
		"/v1/shadow/query/items?evidence_only=maybe",
		"/v1/shadow/query/reports?kind=weekly",
		"/v1/shadow/query/reports?threat_level=SEVERE",
	}
	for _, target := range cases {
		response := shadowQueryRequest(mux, http.MethodGet, target)
		if response.Code != http.StatusBadRequest {
			t.Errorf("%s returned %d, want 400: %s", target, response.Code, response.Body.String())
		}
	}
	windowConflict := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/regions?window=24h&since="+time.Now().UTC().Add(-time.Hour).Format(time.RFC3339))
	if windowConflict.Code != http.StatusBadRequest {
		t.Errorf("window plus since returned %d, want 400", windowConflict.Code)
	}
}

func TestShadowQueryRoutesRejectNonGET(t *testing.T) {
	mux := shadowQueryTestMux(t)
	for _, target := range []string{
		"/v1/shadow/query/regions", "/v1/shadow/query/links", "/v1/shadow/query/items",
		"/v1/shadow/query/reports", "/v1/shadow/query/cache", "/v1/shadow/report",
		"/v1/shadow/export/report", "/v1/shadow/export/links",
	} {
		response := shadowQueryRequest(mux, http.MethodPost, target)
		if response.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s returned %d, want 405", target, response.Code)
		}
	}
}

func TestShadowDossierProvenanceExports(t *testing.T) {
	mux := shadowQueryTestMux(t)

	jsonExport := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/export/report?id=report-new&format=json")
	if jsonExport.Code != http.StatusOK {
		t.Fatalf("report JSON export returned %d: %s", jsonExport.Code, jsonExport.Body.String())
	}
	if disposition := jsonExport.Header().Get("Content-Disposition"); !strings.Contains(disposition, "provenance.json") {
		t.Fatalf("report JSON export is not named as a download: %q", disposition)
	}
	var reportExport osint.ShadowReportExport
	if err := json.Unmarshal(jsonExport.Body.Bytes(), &reportExport); err != nil {
		t.Fatal(err)
	}
	if reportExport.Report.ID != "report-new" || reportExport.Provenance.Evidence.Unresolved != 1 || reportExport.Notice == "" {
		t.Fatalf("report export lost its provenance: %+v", reportExport)
	}

	markdownExport := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/export/report?id=report-new&format=markdown")
	if markdownExport.Code != http.StatusOK || !strings.Contains(markdownExport.Header().Get("Content-Type"), "text/markdown") {
		t.Fatalf("report Markdown export is wrong: %d %q", markdownExport.Code, markdownExport.Header().Get("Content-Type"))
	}
	for _, marker := range []string{"PROVENANCE EXPORT", "Evidence Provenance", "ev-missing", "unresolved", "Collector Source Status"} {
		if !strings.Contains(markdownExport.Body.String(), marker) {
			t.Errorf("report Markdown export missing %q", marker)
		}
	}

	if bad := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/export/report?id=report-new&format=xml"); bad.Code != http.StatusBadRequest {
		t.Fatalf("unsupported format returned %d, want 400", bad.Code)
	}
	if missing := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/export/report?id=unknown"); missing.Code != http.StatusNotFound {
		t.Fatalf("export of unknown dossier returned %d, want 404", missing.Code)
	}
	if noID := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/export/report"); noID.Code != http.StatusBadRequest {
		t.Fatalf("export without id returned %d, want 400", noID.Code)
	}

	linkMarkdown := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/export/links?action=STRIKE&format=markdown")
	if linkMarkdown.Code != http.StatusOK {
		t.Fatalf("links Markdown export returned %d: %s", linkMarkdown.Code, linkMarkdown.Body.String())
	}
	for _, marker := range []string{"DIRECTED CONFLICT VECTORS", "PROVENANCE EXPORT", "Actor A", "Data Gaps and Caveats"} {
		if !strings.Contains(linkMarkdown.Body.String(), marker) {
			t.Errorf("links Markdown export missing %q", marker)
		}
	}

	linkJSON := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/export/links?action=STRIKE&format=json")
	var linkExport osint.ShadowLinkExport
	if err := json.Unmarshal(linkJSON.Body.Bytes(), &linkExport); err != nil {
		t.Fatal(err)
	}
	if linkExport.Total != 1 || len(linkExport.Links) != 1 || linkExport.Links[0].Evidence.Resolved != 1 {
		t.Fatalf("links JSON export lost provenance: %+v", linkExport)
	}
}

func TestShadowQuerySurfaceFailsClosedWithoutService(t *testing.T) {
	previous := shadowService
	shadowService = nil
	t.Cleanup(func() { shadowService = previous })
	mux := http.NewServeMux()
	RegisterShadowQueryRoutes(mux)
	response := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/regions")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("query without a service returned %d, want 503", response.Code)
	}
	if !strings.Contains(response.Body.String(), "unavailable") {
		t.Fatalf("unavailable SHADOW service does not name the condition: %s", response.Body.String())
	}
}

func TestShadowQueryRoutesWinOverTheLegacyDispatcher(t *testing.T) {
	service := newShadowQueryHandlerService(t)
	previous := shadowService
	shadowService = service
	t.Cleanup(func() { shadowService = previous })
	legacyHits := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/shadow/", func(w http.ResponseWriter, r *http.Request) {
		legacyHits++
		http.Error(w, "legacy dispatcher", http.StatusTeapot)
	})
	RegisterShadowQueryRoutes(mux)

	if response := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/query/regions"); response.Code != http.StatusOK || legacyHits != 0 {
		t.Fatalf("the exact query route must win over the legacy prefix: code=%d legacyHits=%d", response.Code, legacyHits)
	}
	if response := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/status"); response.Code != http.StatusTeapot || legacyHits != 1 {
		t.Fatalf("the legacy dispatcher must keep serving its own paths: code=%d legacyHits=%d", response.Code, legacyHits)
	}
}

func TestRegisterShadowQueryRoutesIgnoresNilMux(t *testing.T) {
	RegisterShadowQueryRoutes(nil)
}

func TestShadowModelEndpointPersistsPreference(t *testing.T) {
	service := newShadowQueryHandlerService(t)
	previous := shadowService
	shadowService = service
	t.Cleanup(func() { shadowService = previous })

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/shadow/", handleShadow)

	putReq := httptest.NewRequest(http.MethodPut, "/v1/shadow/model", strings.NewReader(`{"model_id":"openai-native/gpt-6.2-sol"}`))
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /v1/shadow/model status=%d body=%s", putRec.Code, putRec.Body.String())
	}
	if got := service.PreferredModel(); got != "openai-native/gpt-6.2-sol" {
		t.Fatalf("PreferredModel=%q want openai-native/gpt-6.2-sol", got)
	}

	getRec := shadowQueryRequest(mux, http.MethodGet, "/v1/shadow/model")
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), "openai-native/gpt-6.2-sol") {
		t.Fatalf("GET /v1/shadow/model status=%d body=%s", getRec.Code, getRec.Body.String())
	}
}
