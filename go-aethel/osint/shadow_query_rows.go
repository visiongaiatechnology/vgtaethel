package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"fmt"
	"strings"
	"time"
)

func shadowRegionMatchesQuery(region ShadowRegionAssessment, query ShadowQuery) bool {
	if query.Region != "" && !shadowContainsFold(region.RegionID, query.Region) && !shadowContainsFold(region.RegionName, query.Region) {
		return false
	}
	if len(query.ConflictLevels) > 0 && !shadowStringInSet(region.ConflictLevel, query.ConflictLevels) {
		return false
	}
	if query.MinSecurity != nil && int(region.SecurityScore) < *query.MinSecurity {
		return false
	}
	if query.MaxSecurity != nil && int(region.SecurityScore) > *query.MaxSecurity {
		return false
	}
	if query.MinConfidence != nil && int(region.Confidence) < *query.MinConfidence {
		return false
	}
	if query.MaxConfidence != nil && int(region.Confidence) > *query.MaxConfidence {
		return false
	}
	if query.EvidenceOnly && len(region.EvidenceIDs) == 0 {
		return false
	}
	return true
}

func shadowRegionRows(reports []ShadowReport, query ShadowQuery, index shadowEvidenceIndex) []ShadowRegionRow {
	rows := make([]ShadowRegionRow, 0, 64)
	seen := make(map[string]bool, 64)
	for _, report := range shadowScopedReports(reports, query) {
		if !shadowReportMatchesQuery(report, query) {
			continue
		}
		for _, region := range report.Regions {
			if !shadowRegionMatchesQuery(region, query) {
				continue
			}
			key := strings.ToUpper(strings.TrimSpace(region.RegionID))
			if key == "" {
				key = strings.ToUpper(strings.TrimSpace(region.RegionName))
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			rows = append(rows, ShadowRegionRow{
				ShadowRegionAssessment: region,
				ReportID:               report.ID,
				ReportKind:             report.Kind,
				ReportCreatedAt:        report.CreatedAt,
				Evidence:               index.counts(region.EvidenceIDs),
			})
		}
	}
	shadowSortRows(rows, query, func(row ShadowRegionRow) time.Time { return row.ReportCreatedAt }, func(row ShadowRegionRow) string {
		return strings.ToUpper(row.RegionID) + "|" + row.RegionName
	})
	return rows
}

func shadowLinkMatchesQuery(link ShadowConflictLink, query ShadowQuery) bool {
	// "actor" matches either end of a directed vector: an operator filtering for one
	// actor expects both its outgoing and incoming vectors, and the row itself states
	// which side it is on.
	if query.Actor != "" && !shadowContainsFold(link.AttackerName, query.Actor) && !shadowContainsFold(link.TargetName, query.Actor) {
		return false
	}
	if query.Target != "" && !shadowContainsFold(link.TargetName, query.Target) {
		return false
	}
	if query.Action != "" && !strings.EqualFold(link.Action, query.Action) {
		return false
	}
	if query.MinConfidence != nil && int(link.Confidence) < *query.MinConfidence {
		return false
	}
	if query.MaxConfidence != nil && int(link.Confidence) > *query.MaxConfidence {
		return false
	}
	if query.EvidenceOnly && len(link.EvidenceIDs) == 0 {
		return false
	}
	return true
}

func shadowLinkRows(reports []ShadowReport, query ShadowQuery, index shadowEvidenceIndex) []ShadowLinkRow {
	rows := make([]ShadowLinkRow, 0, 64)
	seen := make(map[string]bool, 64)
	for _, report := range shadowScopedReports(reports, query) {
		if !shadowReportMatchesQuery(report, query) {
			continue
		}
		for _, link := range report.ConflictLinks {
			if !shadowLinkMatchesQuery(link, query) {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(link.AttackerName)) + "|" +
				strings.ToLower(strings.TrimSpace(link.TargetName)) + "|" + strings.ToUpper(strings.TrimSpace(link.Action))
			if seen[key] {
				continue
			}
			seen[key] = true
			rows = append(rows, ShadowLinkRow{
				ShadowConflictLink: link,
				ReportID:           report.ID,
				ReportKind:         report.Kind,
				ReportCreatedAt:    report.CreatedAt,
				Evidence:           index.counts(link.EvidenceIDs),
			})
		}
	}
	shadowSortRows(rows, query, func(row ShadowLinkRow) time.Time { return row.ReportCreatedAt }, func(row ShadowLinkRow) string {
		return strings.ToLower(row.AttackerName) + "|" + strings.ToLower(row.TargetName) + "|" + row.Action
	})
	return rows
}

func shadowItemRows(buffer []ShadowIntelItem, query ShadowQuery, now time.Time, index shadowEvidenceIndex) []ShadowItemRow {
	rows := make([]ShadowItemRow, 0, 128)
	for _, item := range buffer {
		if !shadowTimestampInWindow(shadowItemTimestamp(item), query) {
			continue
		}
		status := ShadowItemStatusPending
		if item.Processed {
			status = ShadowItemStatusProcessed
		} else if !isFreshShadowItem(item, now) {
			status = ShadowItemStatusStale
		}
		if query.Status != "" && query.Status != ShadowItemStatusAll && status != query.Status {
			continue
		}
		if query.Source != "" && !shadowContainsFold(item.SourceID, query.Source) && !shadowContainsFold(item.SourceName, query.Source) {
			continue
		}
		if query.Domain != "" && !strings.EqualFold(item.Domain, query.Domain) {
			continue
		}
		if query.Search != "" && !shadowContainsFold(item.Title, query.Search) && !shadowContainsFold(item.Summary, query.Search) && !shadowContainsFold(item.Domain, query.Search) {
			continue
		}
		source, known := index.sources[item.SourceID]
		row := ShadowItemRow{
			ShadowIntelItem:  item,
			Status:           status,
			Fresh:            isFreshShadowItem(item, now),
			SourceInRegistry: known,
		}
		if known {
			row.SourceEnabled = source.Enabled
			row.SourceState = source.LastState
			row.SourceLastError = source.LastError
			row.SourceLastFetch = source.LastFetch
		} else {
			row.SourceState = "unknown"
			row.SourceNote = "source is not in the current source registry; collection state unavailable"
		}
		rows = append(rows, row)
	}
	shadowSortRows(rows, query, func(row ShadowItemRow) time.Time { return shadowItemTimestamp(row.ShadowIntelItem) }, func(row ShadowItemRow) string {
		return row.ID
	})
	return rows
}

func shadowReportSummaries(reports []ShadowReport, query ShadowQuery, index shadowEvidenceIndex) []ShadowReportSummary {
	rows := make([]ShadowReportSummary, 0, len(reports))
	for _, report := range shadowScopedReports(reports, query) {
		if !shadowReportMatchesQuery(report, query) {
			continue
		}
		if query.Search != "" && !shadowContainsFold(report.ID, query.Search) && !shadowContainsFold(report.ThreatLevel, query.Search) &&
			!shadowContainsFold(string(report.Summary), query.Search) {
			continue
		}
		preview, truncated := truncateShadowRunes(strings.TrimSpace(string(report.Summary)), ShadowSummaryPreviewRunes)
		sources := index.sourceNames(report.EvidenceIDs)
		rows = append(rows, ShadowReportSummary{
			ID: report.ID, Kind: report.Kind, ThreatLevel: report.ThreatLevel, CreatedAt: report.CreatedAt,
			ItemsAnalyzed: report.ItemsAnalyzed, ContentSHA256: report.ContentSHA256,
			Summary: preview, SummaryTruncated: truncated,
			Regions: len(report.Regions), ConflictLinks: len(report.ConflictLinks),
			Forecasts: len(report.Forecasts), MarketPoints: len(report.MarketSnapshot),
			Evidence: index.counts(report.EvidenceIDs), SourceNames: sources,
		})
	}
	shadowSortRows(rows, query, func(row ShadowReportSummary) time.Time { return row.CreatedAt }, func(row ShadowReportSummary) string { return row.ID })
	return rows
}

func truncateShadowRunes(value string, limit int) (string, bool) {
	if limit < 1 {
		return "", value != ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value, false
	}
	return string(runes[:limit]), true
}

// QueryRegions returns evidence-bound regional assessments. In history scope the
// newest assessment per region within the window is returned; the row states which
// dossier it came from.
func (s *ShadowService) QueryRegions(query ShadowQuery) (ShadowRegionQueryResult, error) {
	query, err := NormalizeShadowQuery(query)
	if err != nil {
		return ShadowRegionQueryResult{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := newShadowEvidenceIndex(s.state.Buffer, s.state.Sources)
	rows := shadowRegionRows(s.state.Reports, query, index)
	page := shadowPaginate(rows, query)
	meta := newShadowQueryMeta(query, len(rows), len(page), ShadowAuthorityAssessments)
	meta.DataGaps = shadowAssessmentDataGaps(len(s.state.Reports), query, len(rows))
	if page == nil {
		page = []ShadowRegionRow{}
	}
	return ShadowRegionQueryResult{Regions: page, Meta: meta}, nil
}

// QueryLinks returns evidence-bound directed conflict vectors, deduplicated in
// history scope by attacker/target/action with the newest dossier winning.
func (s *ShadowService) QueryLinks(query ShadowQuery) (ShadowLinkQueryResult, error) {
	query, err := NormalizeShadowQuery(query)
	if err != nil {
		return ShadowLinkQueryResult{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := newShadowEvidenceIndex(s.state.Buffer, s.state.Sources)
	rows := shadowLinkRows(s.state.Reports, query, index)
	page := shadowPaginate(rows, query)
	meta := newShadowQueryMeta(query, len(rows), len(page), ShadowAuthorityAssessments)
	meta.DataGaps = shadowAssessmentDataGaps(len(s.state.Reports), query, len(rows))
	if page == nil {
		page = []ShadowLinkRow{}
	}
	return ShadowLinkQueryResult{Links: page, Meta: meta}, nil
}

func shadowAssessmentDataGaps(reportCount int, query ShadowQuery, total int) []string {
	gaps := []string{
		"Regional assessments and directed conflict vectors are model inference bound to batch evidence; they are not confirmed observations.",
		"Evidence counters resolve identifiers against the retained interception buffer; identifiers outside that buffer cannot be re-verified.",
	}
	if reportCount == 0 {
		gaps = append(gaps, "No sealed dossier exists yet; the tactical matrix stays empty until a batch analysis succeeds.")
	}
	if query.Scope == ShadowScopeLatest && reportCount > 0 && total == 0 {
		gaps = append(gaps, "The newest sealed dossier contains no row matching the active filters; switch the scope to history to include earlier dossiers.")
	}
	if query.Scope == ShadowScopeHistory && reportCount > 0 && total == 0 {
		gaps = append(gaps, "No sealed dossier in the selected window contains a row matching the active filters.")
	}
	if query.Scope == ShadowScopeHistory {
		gaps = append(gaps, "History scope returns the newest assessment per region or vector within the selected window; earlier dossiers may contain different assessments.")
	}
	return gaps
}

// QueryItems searches the retained, unassessed interception buffer. Status is
// derived from the item's own freshness and processed flag, never guessed.
func (s *ShadowService) QueryItems(query ShadowQuery) (ShadowItemQueryResult, error) {
	query, err := NormalizeShadowQuery(query)
	if err != nil {
		return ShadowItemQueryResult{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now().UTC()
	index := newShadowEvidenceIndex(s.state.Buffer, s.state.Sources)
	rows := shadowItemRows(s.state.Buffer, query, now, index)
	page := shadowPaginate(rows, query)
	meta := newShadowQueryMeta(query, len(rows), len(page), ShadowAuthorityIntercepts)
	meta.DataGaps = []string{
		"Intercepts are unassessed collector output: titles and summaries are feed content, not SHADOW assessments.",
		"The retained buffer holds at most the newest 5000 items; older intercepts are not queryable.",
	}
	if len(s.state.Buffer) == 0 {
		meta.DataGaps = append(meta.DataGaps, "The interception buffer is empty; run a collection cycle to populate it.")
	}
	if len(rows) == 0 {
		meta.DataGaps = append(meta.DataGaps, "No retained intercept matches the active filters and window.")
	}
	if page == nil {
		page = []ShadowItemRow{}
	}
	return ShadowItemQueryResult{Items: page, Meta: meta}, nil
}

// QueryReports returns bounded sealed-dossier summaries. The full record is served
// by ReportDetail; the list endpoint never streams every prose section.
func (s *ShadowService) QueryReports(query ShadowQuery) (ShadowReportQueryResult, error) {
	// The archive is a history surface: an unbounded archive query must not collapse
	// to the newest dossier the way a tactical "latest" query does.
	if query.ReportID == "" && strings.TrimSpace(query.Scope) == "" {
		query.Scope = ShadowScopeHistory
	}
	query, err := NormalizeShadowQuery(query)
	if err != nil {
		return ShadowReportQueryResult{}, err
	}
	if query.ReportID != "" {
		query.Limit = 1
		query.Offset = 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := newShadowEvidenceIndex(s.state.Buffer, s.state.Sources)
	rows := shadowReportSummaries(s.state.Reports, query, index)
	page := shadowPaginate(rows, query)
	meta := newShadowQueryMeta(query, len(rows), len(page), ShadowAuthorityDossiers)
	truncated := 0
	for entry := range page {
		if page[entry].SummaryTruncated {
			truncated++
		}
	}
	if len(s.state.Reports) == 0 {
		meta.DataGaps = append(meta.DataGaps, "No sealed dossier exists yet; the archive is empty until a batch or daily analysis succeeds.")
	}
	if len(rows) == 0 && len(s.state.Reports) > 0 {
		meta.DataGaps = append(meta.DataGaps, "No sealed dossier matches the active filters and window.")
	}
	if truncated > 0 {
		meta.DataGaps = append(meta.DataGaps, fmt.Sprintf("%d summary previews were truncated for transfer; open the dossier detail for the full record.", truncated))
	}
	if page == nil {
		page = []ShadowReportSummary{}
	}
	return ShadowReportQueryResult{Reports: page, Meta: meta}, nil
}
