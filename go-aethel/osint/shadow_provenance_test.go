package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestShadowReportDetailProvenanceIsHonest(t *testing.T) {
	service, _ := shadowQueryFixture(t)
	detail, ok := service.ReportDetail("report-new")
	if !ok {
		t.Fatal("existing dossier was not found")
	}
	if detail.Report.ID != "report-new" || detail.Provenance.ReportID != "report-new" {
		t.Fatalf("detail did not carry the report identity: %+v", detail.Provenance)
	}
	if detail.Provenance.Evidence.Total != 2 || detail.Provenance.Evidence.Resolved != 1 || detail.Provenance.Evidence.Unresolved != 1 {
		t.Fatalf("evidence status is wrong: %+v", detail.Provenance.Evidence)
	}
	if !strings.Contains(detail.Provenance.Evidence.Note, "1 of 2") {
		t.Fatalf("unresolved evidence is not named: %q", detail.Provenance.Evidence.Note)
	}
	var unresolved bool
	for _, ref := range detail.Provenance.Evidence.Items {
		if ref.ID == "ev-missing" && ref.Status == ShadowEvidenceUnresolved && ref.Reason != "" {
			unresolved = true
		}
	}
	if !unresolved {
		t.Fatal("unresolved evidence identifier has no explicit status/reason")
	}
	if len(detail.Provenance.Sources) != 1 || detail.Provenance.Sources[0].Name != "Alpha Feed" || !detail.Provenance.Sources[0].Enabled {
		t.Fatalf("source provenance is wrong: %+v", detail.Provenance.Sources)
	}
	if len(detail.Provenance.Caveats) < 3 || !strings.Contains(detail.Provenance.Integrity, "content_sha256") {
		t.Fatalf("caveats/integrity missing: %+v", detail.Provenance.Caveats)
	}
	if _, ok := service.ReportDetail("does-not-exist"); ok {
		t.Fatal("unknown dossier was reported as found")
	}
	if _, ok := service.ReportDetail(""); ok {
		t.Fatal("empty dossier id was reported as found")
	}
}

func TestShadowReportAndLinkExportsCarryProvenance(t *testing.T) {
	service, _ := shadowQueryFixture(t)

	reportExport, ok := service.ExportReport("report-new")
	if !ok {
		t.Fatal("report export failed")
	}
	if reportExport.Generator != ShadowExportGenerator || reportExport.Authority != ShadowAuthorityAssessments {
		t.Fatalf("export identity is missing: %+v", reportExport)
	}
	markdown := ShadowReportExportMarkdown(reportExport)
	for _, marker := range []string{"PROVENANCE EXPORT", "Evidence Provenance", "Collector Source Status", "ev-missing", "unresolved", "Integrity and Caveats", "Alpha Feed"} {
		if !strings.Contains(markdown, marker) {
			t.Errorf("report markdown export missing %q", marker)
		}
	}

	linkExport, err := service.ExportLinks(ShadowQuery{Action: "STRIKE"})
	if err != nil {
		t.Fatal(err)
	}
	if linkExport.Total != 1 || len(linkExport.Links) != 1 {
		t.Fatalf("link export filter failed: %+v", linkExport)
	}
	if linkExport.Links[0].Evidence.Resolved != 1 || len(linkExport.Links[0].Sources) != 1 {
		t.Fatalf("link export provenance missing: %+v", linkExport.Links[0])
	}
	linkMarkdown := ShadowLinkExportMarkdown(linkExport)
	for _, marker := range []string{"DIRECTED CONFLICT VECTORS", "PROVENANCE EXPORT", "Actor A", "Evidence:", "Data Gaps and Caveats"} {
		if !strings.Contains(linkMarkdown, marker) {
			t.Errorf("link markdown export missing %q", marker)
		}
	}
	if _, err := service.ExportLinks(ShadowQuery{Status: "unread"}); err == nil {
		t.Fatal("invalid export filter was accepted")
	}
}

func TestShadowCacheStatusIsDerivedAndMarkedAsCacheHit(t *testing.T) {
	service, _ := shadowQueryFixture(t)
	first := service.CacheStatus()
	if first.FromCache {
		t.Fatal("the first cache-status call cannot be a cache hit")
	}
	if first.Authority != ShadowAuthorityDerived || first.StateFingerprint == "" {
		t.Fatalf("derived status is missing its authority/fingerprint: %+v", first)
	}
	if first.Sources.Total != 2 || first.Sources.Enabled != 1 || first.Sources.Healthy != 1 || first.Sources.Erroring != 1 || first.Sources.NeverFetched != 1 {
		t.Fatalf("source health counters are wrong: %+v", first.Sources)
	}
	if first.Buffer.Total != 3 || first.Buffer.Pending != 1 || first.Buffer.Processed != 1 || first.Buffer.Stale != 1 {
		t.Fatalf("buffer health counters are wrong: %+v", first.Buffer)
	}
	if first.Reports.Total != 2 || first.Reports.ByKind["daily"] != 1 || first.Reports.ByThreat["HIGH"] != 2 {
		t.Fatalf("report counters are wrong: %+v", first.Reports)
	}
	if first.Reports.EvidenceRecords != 4 || first.Reports.EvidenceResolved != 2 || first.Reports.EvidenceUnresolved != 2 {
		t.Fatalf("evidence coverage counters are wrong: %+v", first.Reports)
	}
	if len(first.DataGaps) == 0 {
		t.Fatal("unresolved evidence and erroring sources must surface as data gaps")
	}

	second := service.CacheStatus()
	if !second.FromCache || !second.GeneratedAt.Equal(first.GeneratedAt) {
		t.Fatalf("second call must reuse the memoised snapshot: first=%s second=%s from_cache=%t", first.GeneratedAt, second.GeneratedAt, second.FromCache)
	}
	if !first.ExpiresAt.After(first.GeneratedAt) || first.TTLSeconds <= 0 {
		t.Fatalf("cache validity is not expressed: %+v", first)
	}
}

func TestShadowCacheStatusOnEmptyStateNamesWhatIsUnavailable(t *testing.T) {
	service := NewShadowService(filepath.Join(t.TempDir(), "shadow.enc"))
	status := service.CacheStatus()
	if status.Reports.Total != 0 || status.Buffer.Total != 0 {
		t.Fatalf("a fresh store must report empty counters: %+v", status)
	}
	joined := strings.Join(status.DataGaps, " ")
	if !strings.Contains(joined, "interception buffer is empty") || !strings.Contains(joined, "No sealed dossier exists") {
		t.Fatalf("empty state does not name its unavailable data: %v", status.DataGaps)
	}
}
