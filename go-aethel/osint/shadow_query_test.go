package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// shadowQueryFixture builds a deterministic sealed state: two dossiers, three
// intercepts (one processed, one stale) and two sources (one erroring, one healthy).
func shadowQueryFixture(t *testing.T) (*ShadowService, time.Time) {
	t.Helper()
	service := NewShadowService(filepath.Join(t.TempDir(), "shadow.enc"))
	now := time.Now().UTC()
	newer := shadowQueryReport("report-new", "daily", now.Add(-10*time.Minute))
	older := shadowQueryReport("report-old", "batch", now.Add(-20*time.Hour))
	older.Regions = []ShadowRegionAssessment{{
		RegionID: "BALTIC", RegionName: "Baltic Arc", Latitude: 56, Longitude: 22,
		SecurityScore: 70, ConflictLevel: "STABLE", Confidence: 55, Trend: "IMPROVING",
		EvidenceIDs: []string{"ev-1"}, Assessment: "Older, calmer assessment of the same region.",
	}}
	older.ConflictLinks = []ShadowConflictLink{{
		AttackerName: "Actor A", TargetName: "Actor B", AttackerLatitude: 55, AttackerLongitude: 37,
		TargetLatitude: 50, TargetLongitude: 30, Action: "STRIKE", Confidence: 65,
		EvidenceIDs: []string{"ev-1"}, Assessment: "Older strike assessment repeated for dedupe coverage.",
	}, {
		AttackerName: "Actor E", TargetName: "Actor F", AttackerLatitude: 10, AttackerLongitude: 10,
		TargetLatitude: 20, TargetLongitude: 20, Action: "BLOCKADE", Confidence: 40,
		EvidenceIDs: []string{"ev-2"}, Assessment: "Blockade assessment present only in the older dossier.",
	}}
	service.mu.Lock()
	defer service.mu.Unlock()
	service.state.Sources = []ShadowSource{
		{ID: "src-a", Name: "Alpha Feed", Type: "rss", Domain: "military", Enabled: true, LastState: "healthy", LastFetch: now.Add(-time.Minute).Format(time.RFC3339)},
		{ID: "src-b", Name: "Beta Feed", Type: "rss", Domain: "cyber", Enabled: false, LastState: "error", LastError: "timeout"},
	}
	service.state.Buffer = []ShadowIntelItem{
		{ID: "ev-1", SourceID: "src-a", SourceName: "Alpha Feed", Title: "Baltic exercise", Summary: "Naval movement reported", URL: "https://example.test/1", Domain: "military", PublishedAt: now.Add(-2 * time.Hour), CollectedAt: now.Add(-time.Hour)},
		{ID: "ev-2", SourceID: "src-b", SourceName: "Beta Feed", Title: "Ransomware wave", Summary: "Hospitals targeted", Domain: "cyber", PublishedAt: now.Add(-3 * time.Hour), CollectedAt: now.Add(-time.Hour), Processed: true},
		{ID: "ev-old", SourceID: "src-a", SourceName: "Alpha Feed", Title: "Old intercept", Summary: "Outside the intake window", Domain: "military", PublishedAt: now.Add(-30 * time.Hour), CollectedAt: now.Add(-25 * time.Hour)},
	}
	service.state.Reports = []ShadowReport{newer, older}
	service.state.LastCollectAt = now.Add(-time.Minute)
	return service, now
}

func shadowQueryReport(id, kind string, createdAt time.Time) ShadowReport {
	return ShadowReport{
		ID: id, Kind: kind, ThreatLevel: "HIGH", CreatedAt: createdAt,
		Summary:       ShadowText(strings.Repeat("Evidence-bound strategic assessment. ", 40)),
		ContentSHA256: "sha256-" + id,
		EvidenceIDs:   ShadowStringList{"ev-1", "ev-missing"},
		Regions: []ShadowRegionAssessment{{
			RegionID: "BALTIC", RegionName: "Baltic Arc", Latitude: 56, Longitude: 22,
			SecurityScore: 20, ConflictLevel: "WAR", Confidence: 80, Trend: "DETERIORATING",
			EvidenceIDs: []string{"ev-1"}, Assessment: "Newest evidence-bound assessment of the Baltic arc.",
		}, {
			RegionID: "SAHEL", RegionName: "Sahel Belt", Latitude: 15, Longitude: 0,
			SecurityScore: 55, ConflictLevel: "TENSION", Confidence: 60, Trend: "STABLE",
			EvidenceIDs: []string{"ev-missing"}, Assessment: "Assessment whose only evidence has aged out of the buffer.",
		}},
		ConflictLinks: []ShadowConflictLink{{
			AttackerName: "Actor A", TargetName: "Actor B", AttackerLatitude: 55, AttackerLongitude: 37,
			TargetLatitude: 50, TargetLongitude: 30, Action: "STRIKE", Confidence: 75,
			EvidenceIDs: []string{"ev-1"}, Assessment: "Newest strike assessment bound to retained evidence.",
		}, {
			AttackerName: "Actor C", TargetName: "Actor D", AttackerLatitude: 40, AttackerLongitude: 40,
			TargetLatitude: 45, TargetLongitude: 45, Action: "CYBER_ATTACK", Confidence: 60,
			EvidenceIDs: []string{"ev-missing"}, Assessment: "Cyber vector whose evidence identifier no longer resolves.",
		}},
		Forecasts: []ShadowForecast{{
			Sector: "MILITARY", Horizon: "72h", Direction: "ESCALATION", Probability: 70,
			Prediction: "Elevated activity remains plausible.", EvidenceIDs: []string{"ev-1"},
		}},
		MarketSnapshot: []ShadowMarketPoint{{
			Symbol: "BRENT", Name: "Brent", Category: "commodity", Currency: "USD",
			Price: 81.5, ObservedAt: createdAt, Source: "Market Pulse",
		}},
	}
}

func TestShadowQueryRegionsFiltersDedupeAndEvidence(t *testing.T) {
	service, now := shadowQueryFixture(t)

	result, err := service.QueryRegions(ShadowQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Meta.Authority != ShadowAuthorityAssessments || result.Meta.Scope != ShadowScopeLatest {
		t.Fatalf("unexpected default meta: %+v", result.Meta)
	}
	if len(result.Regions) != 2 {
		t.Fatalf("latest scope must return the newest dossier's regions, got %d", len(result.Regions))
	}
	for _, row := range result.Regions {
		if row.ReportID != "report-new" || row.ReportKind != "daily" {
			t.Fatalf("region row lost its dossier provenance: %+v", row)
		}
		if row.RegionID == "BALTIC" {
			if row.Evidence.Total != 1 || row.Evidence.Resolved != 1 || row.Evidence.Unresolved != 0 {
				t.Fatalf("resolved evidence counted incorrectly: %+v", row.Evidence)
			}
		}
		if row.RegionID == "SAHEL" && row.Evidence.Unresolved != 1 {
			t.Fatalf("aged-out evidence was not reported as unresolved: %+v", row.Evidence)
		}
	}

	filtered, err := service.QueryRegions(ShadowQuery{ConflictLevels: []string{"war"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.Regions) != 1 || filtered.Regions[0].RegionID != "BALTIC" {
		t.Fatalf("conflict-level filter failed: %+v", filtered.Regions)
	}

	securityFloor := 50
	bySecurity, err := service.QueryRegions(ShadowQuery{MinSecurity: &securityFloor})
	if err != nil {
		t.Fatal(err)
	}
	if len(bySecurity.Regions) != 1 || bySecurity.Regions[0].RegionID != "SAHEL" {
		t.Fatalf("security floor filter failed: %+v", bySecurity.Regions)
	}

	history, err := service.QueryRegions(ShadowQuery{Scope: ShadowScopeHistory})
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Regions) != 2 {
		t.Fatalf("history scope must deduplicate per region, got %d rows", len(history.Regions))
	}
	if history.Regions[0].ReportID != "report-new" || int(history.Regions[0].SecurityScore) != 20 {
		t.Fatalf("history scope did not keep the newest assessment: %+v", history.Regions[0])
	}

	windowed, err := service.QueryRegions(ShadowQuery{Since: now.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if windowed.Meta.Scope != ShadowScopeHistory || windowed.Meta.Since == nil {
		t.Fatalf("time window was not applied and echoed: %+v", windowed.Meta)
	}
	if len(windowed.Regions) != 2 {
		t.Fatalf("one-hour window should include only the newest dossier's regions, got %d", len(windowed.Regions))
	}

	paged, err := service.QueryRegions(ShadowQuery{Scope: ShadowScopeHistory, Limit: 1, Offset: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(paged.Regions) != 1 || paged.Meta.Total != 2 || !paged.Meta.HasMore {
		t.Fatalf("pagination meta is wrong: %+v", paged.Meta)
	}
	second, err := service.QueryRegions(ShadowQuery{Scope: ShadowScopeHistory, Limit: 1, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if second.Meta.HasMore || len(second.Regions) != 1 {
		t.Fatalf("second page is wrong: meta=%+v rows=%d", second.Meta, len(second.Regions))
	}

	evidenceOnly, err := service.QueryRegions(ShadowQuery{EvidenceOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(evidenceOnly.Regions) != 2 {
		t.Fatalf("evidence-only filter must keep rows that list identifiers: %d", len(evidenceOnly.Regions))
	}

	emptyWindow, err := service.QueryRegions(ShadowQuery{Since: now.Add(-time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if len(emptyWindow.Regions) != 0 {
		t.Fatalf("a one-minute window must not contain a ten-minute-old dossier: %d", len(emptyWindow.Regions))
	}
	if !strings.Contains(strings.Join(emptyWindow.Meta.DataGaps, " "), "selected window") {
		t.Fatalf("empty window does not name the window as the reason: %v", emptyWindow.Meta.DataGaps)
	}
}

func TestShadowQueryLinksFiltersAndProvenance(t *testing.T) {
	service, _ := shadowQueryFixture(t)

	byAction, err := service.QueryLinks(ShadowQuery{Action: "cyber_attack"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byAction.Links) != 1 || byAction.Links[0].Action != "CYBER_ATTACK" {
		t.Fatalf("action filter failed: %+v", byAction.Links)
	}
	if byAction.Links[0].ReportID != "report-new" || byAction.Links[0].Evidence.Unresolved != 1 {
		t.Fatalf("link row lost provenance: %+v", byAction.Links[0])
	}

	byActor, err := service.QueryLinks(ShadowQuery{Actor: "actor b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byActor.Links) != 1 || byActor.Links[0].TargetName != "Actor B" {
		t.Fatalf("actor filter must match the target side too: %+v", byActor.Links)
	}

	confidenceFloor := 70
	byConfidence, err := service.QueryLinks(ShadowQuery{MinConfidence: &confidenceFloor})
	if err != nil {
		t.Fatal(err)
	}
	if len(byConfidence.Links) != 1 || byConfidence.Links[0].Confidence != 75 {
		t.Fatalf("confidence filter failed: %+v", byConfidence.Links)
	}

	history, err := service.QueryLinks(ShadowQuery{Scope: ShadowScopeHistory})
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Links) != 3 {
		t.Fatalf("history scope must deduplicate repeated vectors, got %d", len(history.Links))
	}
	if history.Links[0].ReportID != "report-new" {
		t.Fatalf("history dedupe did not keep the newest vector: %+v", history.Links[0])
	}
}

func TestShadowQueryItemsFiltersStatusAndPagination(t *testing.T) {
	service, _ := shadowQueryFixture(t)

	all, err := service.QueryItems(ShadowQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if all.Meta.Total != 3 || all.Meta.Authority != ShadowAuthorityIntercepts {
		t.Fatalf("unfiltered intercept query is wrong: %+v", all.Meta)
	}
	if all.Items[0].ID != "ev-1" {
		t.Fatalf("default sort must be newest first, got %q", all.Items[0].ID)
	}

	pending, err := service.QueryItems(ShadowQuery{Status: ShadowItemStatusPending})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending.Items) != 1 || pending.Items[0].ID != "ev-1" {
		t.Fatalf("pending status filter failed: %+v", pending.Items)
	}
	processed, err := service.QueryItems(ShadowQuery{Status: ShadowItemStatusProcessed})
	if err != nil {
		t.Fatal(err)
	}
	if len(processed.Items) != 1 || processed.Items[0].ID != "ev-2" {
		t.Fatalf("processed status filter failed: %+v", processed.Items)
	}
	stale, err := service.QueryItems(ShadowQuery{Status: ShadowItemStatusStale})
	if err != nil {
		t.Fatal(err)
	}
	if len(stale.Items) != 1 || stale.Items[0].ID != "ev-old" {
		t.Fatalf("stale status filter failed: %+v", stale.Items)
	}

	bySource, err := service.QueryItems(ShadowQuery{Source: "beta"})
	if err != nil {
		t.Fatal(err)
	}
	if len(bySource.Items) != 1 || bySource.Items[0].SourceState != "error" || bySource.Items[0].SourceEnabled {
		t.Fatalf("source filter or source health failed: %+v", bySource.Items)
	}

	search, err := service.QueryItems(ShadowQuery{Search: "ransomware"})
	if err != nil {
		t.Fatal(err)
	}
	if len(search.Items) != 1 || search.Items[0].ID != "ev-2" {
		t.Fatalf("text search failed: %+v", search.Items)
	}

	page, err := service.QueryItems(ShadowQuery{Limit: 1, Offset: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Meta.Total != 3 || !page.Meta.HasMore {
		t.Fatalf("intercept pagination is wrong: meta=%+v items=%d", page.Meta, len(page.Items))
	}

	if len(all.Meta.DataGaps) == 0 {
		t.Fatal("unassessed intercept responses must state their authority gap")
	}
}

func TestShadowQueryReportsBoundsSummariesAndFilters(t *testing.T) {
	service, _ := shadowQueryFixture(t)

	result, err := service.QueryReports(ShadowQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Meta.Total != 2 || len(result.Reports) != 2 {
		t.Fatalf("report archive query is wrong: meta=%+v rows=%d", result.Meta, len(result.Reports))
	}
	first := result.Reports[0]
	if !first.SummaryTruncated || len([]rune(first.Summary)) != ShadowSummaryPreviewRunes {
		t.Fatalf("summary preview was not bounded: truncated=%t runes=%d", first.SummaryTruncated, len([]rune(first.Summary)))
	}
	if first.Evidence.Total != 2 || first.Evidence.Unresolved != 1 {
		t.Fatalf("report evidence counts are wrong: %+v", first.Evidence)
	}
	if len(first.SourceNames) != 1 || first.SourceNames[0] != "Alpha Feed" {
		t.Fatalf("resolved source names are wrong: %v", first.SourceNames)
	}

	batch, err := service.QueryReports(ShadowQuery{ReportKind: "batch"})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Reports) != 1 || batch.Reports[0].ID != "report-old" {
		t.Fatalf("dossier kind filter failed: %+v", batch.Reports)
	}

	critical, err := service.QueryReports(ShadowQuery{ThreatLevel: "CRITICAL"})
	if err != nil {
		t.Fatal(err)
	}
	if len(critical.Reports) != 0 || len(critical.Meta.DataGaps) == 0 {
		t.Fatalf("empty filtered archive must explain itself: %+v", critical.Meta)
	}

	single, err := service.QueryReports(ShadowQuery{ReportID: "report-old", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(single.Reports) != 1 || single.Meta.Limit != 1 {
		t.Fatalf("report-id lookup is wrong: %+v", single.Meta)
	}
}

func TestNormalizeShadowQueryRejectsInvalidFilters(t *testing.T) {
	cases := []struct {
		name  string
		query ShadowQuery
	}{
		{"limit-too-large", ShadowQuery{Limit: ShadowQueryMaxLimit + 1}},
		{"negative-offset", ShadowQuery{Offset: -1}},
		{"bad-level", ShadowQuery{ConflictLevels: []string{"SUNNY"}}},
		{"bad-sort", ShadowQuery{Sort: "random"}},
		{"bad-scope", ShadowQuery{Scope: "sometimes"}},
		{"bad-status", ShadowQuery{Status: "unread"}},
		{"bad-kind", ShadowQuery{ReportKind: "weekly"}},
		{"bad-threat", ShadowQuery{ThreatLevel: "SEVERE"}},
		{"inverted-window", ShadowQuery{Since: time.Now(), Until: time.Now().Add(-time.Hour)}},
		{"inverted-confidence", ShadowQuery{MinConfidence: shadowTestInt(80), MaxConfidence: shadowTestInt(20)}},
		{"confidence-range", ShadowQuery{MinConfidence: shadowTestInt(101)}},
	}
	for _, testCase := range cases {
		if _, err := NormalizeShadowQuery(testCase.query); err == nil {
			t.Errorf("%s: invalid query was accepted", testCase.name)
		}
	}
	normalized, err := NormalizeShadowQuery(ShadowQuery{ConflictLevels: []string{" war ", "TENSION"}, Sort: "OLDEST"})
	if err != nil {
		t.Fatal(err)
	}
	if normalized.Sort != ShadowSortOldest || len(normalized.ConflictLevels) != 2 {
		t.Fatalf("normalization failed: %+v", normalized)
	}
	if normalized.Scope != ShadowScopeLatest {
		t.Fatalf("unbounded query must default to the latest dossier: %q", normalized.Scope)
	}
	windowed, err := NormalizeShadowQuery(ShadowQuery{Since: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if windowed.Scope != ShadowScopeHistory {
		t.Fatal("a time window without a scope must select history")
	}
}

func shadowTestInt(value int) *int { return &value }
