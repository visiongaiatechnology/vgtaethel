package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"fmt"
	"strings"
	"time"
)

// ShadowReportExport is the provenance-carrying report export document (JSON) and
// the input to the Markdown renderer.
type ShadowReportExport struct {
	GeneratedAt time.Time              `json:"generated_at"`
	Generator   string                 `json:"generator"`
	Authority   string                 `json:"authority"`
	Notice      string                 `json:"notice"`
	Report      ShadowReport           `json:"report"`
	Provenance  ShadowReportProvenance `json:"provenance"`
}

// ExportReport builds the provenance-rich export for one sealed dossier.
func (s *ShadowService) ExportReport(reportID string) (ShadowReportExport, bool) {
	detail, ok := s.ReportDetail(reportID)
	if !ok {
		return ShadowReportExport{}, false
	}
	return ShadowReportExport{
		GeneratedAt: time.Now().UTC(),
		Generator:   ShadowExportGenerator,
		Authority:   detail.Provenance.Authority,
		Notice:      "Read-only export of the sealed dossier payload and its evidence/source provenance. Values are reproduced verbatim; no severity, probability or success is extrapolated by the exporter.",
		Report:      detail.Report,
		Provenance:  detail.Provenance,
	}, true
}

// ShadowLinkExportRow is a conflict vector plus per-vector provenance.
type ShadowLinkExportRow struct {
	ShadowLinkRow
	Evidence ShadowEvidenceStatus `json:"evidence"`
	Sources  []ShadowSourceRef    `json:"sources"`
}

// ShadowLinkExport is the provenance-carrying directed-vector export document.
type ShadowLinkExport struct {
	GeneratedAt time.Time             `json:"generated_at"`
	Generator   string                `json:"generator"`
	Authority   string                `json:"authority"`
	Notice      string                `json:"notice"`
	Total       int                   `json:"total"`
	Limit       int                   `json:"limit"`
	Offset      int                   `json:"offset"`
	HasMore     bool                  `json:"has_more"`
	Scope       string                `json:"scope"`
	Sort        string                `json:"sort"`
	Since       *time.Time            `json:"since,omitempty"`
	Until       *time.Time            `json:"until,omitempty"`
	DataGaps    []string              `json:"data_gaps,omitempty"`
	Links       []ShadowLinkExportRow `json:"links"`
}

// ExportLinks exports the filtered, evidence-bound directed conflict vectors with
// their per-vector evidence and source provenance.
func (s *ShadowService) ExportLinks(query ShadowQuery) (ShadowLinkExport, error) {
	query, err := NormalizeShadowQuery(query)
	if err != nil {
		return ShadowLinkExport{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now().UTC()
	index := newShadowEvidenceIndex(s.state.Buffer, s.state.Sources)
	rows := shadowLinkRows(s.state.Reports, query, index)
	page := shadowPaginate(rows, query)
	export := ShadowLinkExport{
		GeneratedAt: now, Generator: ShadowExportGenerator, Authority: ShadowAuthorityAssessments,
		Notice: "Read-only export of evidence-bound directed conflict vectors. Each row names the sealed dossier and the evidence identifiers it was derived from; unresolved identifiers are marked, not omitted.",
		Total:  len(rows), Limit: query.Limit, Offset: query.Offset, HasMore: query.Offset+len(page) < len(rows),
		Scope: query.Scope, Sort: query.Sort,
		Links: make([]ShadowLinkExportRow, 0, len(page)),
	}
	if !query.Since.IsZero() {
		since := query.Since
		export.Since = &since
	}
	if !query.Until.IsZero() {
		until := query.Until
		export.Until = &until
	}
	for _, row := range page {
		evidence := shadowEvidenceStatus(row.EvidenceIDs, index, now)
		export.Links = append(export.Links, ShadowLinkExportRow{
			ShadowLinkRow: row,
			Evidence:      evidence,
			Sources:       shadowSourceRefs(evidence, index),
		})
	}
	export.DataGaps = shadowAssessmentDataGaps(len(s.state.Reports), query, len(rows))
	export.DataGaps = append(export.DataGaps, "The export is a projection of the currently retained sealed state, not a completeness claim about the underlying source coverage.")
	return export, nil
}

func shadowMarkdownCell(value string) string {
	value = strings.ReplaceAll(value, "\r\n", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.ReplaceAll(value, "|", "\\|")
	return strings.TrimSpace(value)
}

// ShadowReportExportMarkdown renders the report export as Markdown with an explicit
// evidence/source provenance section. Sections that are absent stay absent; nothing
// is filled in.
func ShadowReportExportMarkdown(export ShadowReportExport) string {
	report := export.Report
	var b strings.Builder
	b.WriteString("# SHADOW INTELLIGENCE DOSSIER // PROVENANCE EXPORT\n\n")
	fmt.Fprintf(&b, "**Generated:** %s  \n", export.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "**Generator:** %s  \n", export.Generator)
	fmt.Fprintf(&b, "**Authority:** %s  \n", export.Authority)
	fmt.Fprintf(&b, "**Report ID:** %s  \n", report.ID)
	fmt.Fprintf(&b, "**Kind:** %s  \n", report.Kind)
	fmt.Fprintf(&b, "**Created:** %s  \n", report.CreatedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "**Threat level (model assessment):** %s  \n", report.ThreatLevel)
	fmt.Fprintf(&b, "**Items analyzed:** %d  \n", report.ItemsAnalyzed)
	fmt.Fprintf(&b, "**SHA-256:** `%s`\n\n", report.ContentSHA256)
	fmt.Fprintf(&b, "> %s\n\n", export.Notice)
	b.WriteString("## Executive Summary\n\n")
	if text := strings.TrimSpace(string(report.Summary)); text != "" {
		b.WriteString(text + "\n\n")
	} else {
		b.WriteString("_No summary section was recorded in this dossier._\n\n")
	}
	sections := []struct {
		title string
		value ShadowText
	}{
		{"Tactical Situation", report.Situation},
		{"Cui Bono", report.CuiBono},
		{"Strategic Reality", report.StrategicReality},
		{"Divergences", report.Divergences},
		{"Confirmed Vectors", report.ConfirmedVectors},
	}
	for _, section := range sections {
		text := strings.TrimSpace(string(section.value))
		if text == "" {
			continue
		}
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", section.title, text)
	}
	b.WriteString("## Regional Assessments (model inference)\n\n")
	if len(report.Regions) == 0 {
		b.WriteString("_The dossier contains no regional assessment._\n\n")
	}
	for _, region := range report.Regions {
		fmt.Fprintf(&b, "- **%s** (%s) security=%d/100 confidence=%d%% conflict=%s trend=%s — %s\n",
			shadowMarkdownCell(region.RegionName), shadowMarkdownCell(region.RegionID), region.SecurityScore,
			region.Confidence, region.ConflictLevel, region.Trend, shadowMarkdownCell(string(region.Assessment)))
	}
	b.WriteString("\n## Directed Conflict Vectors (model inference)\n\n")
	if len(report.ConflictLinks) == 0 {
		b.WriteString("_The dossier contains no directed conflict vector._\n\n")
	}
	for _, link := range report.ConflictLinks {
		fmt.Fprintf(&b, "- **%s → %s** action=%s confidence=%d%% — %s\n",
			shadowMarkdownCell(link.AttackerName), shadowMarkdownCell(link.TargetName), link.Action,
			link.Confidence, shadowMarkdownCell(string(link.Assessment)))
	}
	b.WriteString("\n## 72h Forecast Matrix (scenario, not certainty)\n\n")
	if len(report.Forecasts) == 0 {
		b.WriteString("_The dossier contains no forecast entry._\n\n")
	}
	for _, forecast := range report.Forecasts {
		fmt.Fprintf(&b, "- **%s / %s / %s** probability=%d%% instruments=%s — %s\n",
			shadowMarkdownCell(forecast.Sector), shadowMarkdownCell(forecast.Horizon), shadowMarkdownCell(forecast.Direction),
			forecast.Probability, shadowMarkdownCell(strings.Join([]string(forecast.Instruments), ", ")),
			shadowMarkdownCell(string(forecast.Prediction)))
	}
	b.WriteString("\n## Market Pulse (captured at analysis time)\n\n")
	if len(report.MarketSnapshot) == 0 {
		b.WriteString("_No market pulse snapshot was captured for this dossier._\n\n")
	}
	for _, point := range report.MarketSnapshot {
		fmt.Fprintf(&b, "- **%s** %.6f %s change24h=%+.2f%% observed=%s source=%s\n",
			point.Symbol, point.Price, point.Currency, point.Change24H, point.ObservedAt.Format(time.RFC3339), shadowMarkdownCell(point.Source))
	}
	b.WriteString("\n## Evidence Provenance\n\n")
	fmt.Fprintf(&b, "**%s**\n\n", export.Provenance.Evidence.Note)
	b.WriteString("| Evidence ID | Status | Source | Collected | Title / reason |\n|---|---|---|---|---|\n")
	for _, ref := range export.Provenance.Evidence.Items {
		source := ref.SourceName
		if source == "" {
			source = ref.SourceID
		}
		detail := ref.Title
		if ref.Status == ShadowEvidenceUnresolved {
			detail = ref.Reason
		}
		detail = shadowMarkdownCell(detail)
		if ref.URL != "" {
			detail = fmt.Sprintf("[%s](%s)", detail, ref.URL)
		}
		collected := ""
		if ref.CollectedAt != nil {
			collected = ref.CollectedAt.Format(time.RFC3339)
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s |\n", shadowMarkdownCell(ref.ID), ref.Status, shadowMarkdownCell(source), collected, detail)
	}
	b.WriteString("\n## Collector Source Status\n\n")
	if len(export.Provenance.Sources) == 0 {
		b.WriteString("_No collector source could be resolved for this dossier's evidence; source status is unavailable._\n\n")
	}
	for _, source := range export.Provenance.Sources {
		state := source.LastState
		if state == "" {
			state = "never fetched"
		}
		fmt.Fprintf(&b, "- **%s** (%s, %s): enabled=%t, last state=%s, referenced items=%d",
			shadowMarkdownCell(source.Name), shadowMarkdownCell(source.Type), shadowMarkdownCell(source.Domain),
			source.Enabled, state, source.ReferencedItems)
		if source.LastError != "" {
			fmt.Fprintf(&b, ", last error=%s", shadowMarkdownCell(source.LastError))
		}
		if !source.InRegistry {
			b.WriteString(" — _no longer in the source registry_")
		}
		b.WriteString("\n")
	}
	b.WriteString("\n## Integrity and Caveats\n\n")
	fmt.Fprintf(&b, "**Integrity:** %s\n\n", export.Provenance.Integrity)
	for _, caveat := range export.Provenance.Caveats {
		fmt.Fprintf(&b, "- %s\n", caveat)
	}
	return b.String()
}

// ShadowLinkExportMarkdown renders the directed-vector export with per-vector
// evidence provenance.
func ShadowLinkExportMarkdown(export ShadowLinkExport) string {
	var b strings.Builder
	b.WriteString("# SHADOW DIRECTED CONFLICT VECTORS // PROVENANCE EXPORT\n\n")
	fmt.Fprintf(&b, "**Generated:** %s  \n", export.GeneratedAt.Format(time.RFC3339))
	fmt.Fprintf(&b, "**Generator:** %s  \n", export.Generator)
	fmt.Fprintf(&b, "**Authority:** %s  \n", export.Authority)
	fmt.Fprintf(&b, "**Scope:** %s // sort=%s  \n", export.Scope, export.Sort)
	if export.Since != nil || export.Until != nil {
		since, until := "unbounded", "now"
		if export.Since != nil {
			since = export.Since.Format(time.RFC3339)
		}
		if export.Until != nil {
			until = export.Until.Format(time.RFC3339)
		}
		fmt.Fprintf(&b, "**Window:** %s → %s  \n", since, until)
	}
	fmt.Fprintf(&b, "**Rows:** %d of %d (limit=%d offset=%d, has_more=%t)\n\n", len(export.Links), export.Total, export.Limit, export.Offset, export.HasMore)
	fmt.Fprintf(&b, "> %s\n\n", export.Notice)
	if len(export.Links) == 0 {
		b.WriteString("_No directed conflict vector matches the active filter and window._\n\n")
	}
	for index, row := range export.Links {
		fmt.Fprintf(&b, "## %d. %s → %s // %s\n\n", index+1, shadowMarkdownCell(row.AttackerName), shadowMarkdownCell(row.TargetName), row.Action)
		fmt.Fprintf(&b, "- Confidence: %d%% (model assessment)  \n", row.Confidence)
		fmt.Fprintf(&b, "- Report: `%s` (%s, created %s)  \n", row.ReportID, row.ReportKind, row.ReportCreatedAt.Format(time.RFC3339))
		fmt.Fprintf(&b, "- Coordinates: attacker %f/%f → target %f/%f  \n",
			row.AttackerLatitude, row.AttackerLongitude, row.TargetLatitude, row.TargetLongitude)
		fmt.Fprintf(&b, "- Assessment: %s  \n", shadowMarkdownCell(string(row.Assessment)))
		fmt.Fprintf(&b, "- Evidence: %s\n\n", row.Evidence.Note)
		for _, ref := range row.Evidence.Items {
			source := ref.SourceName
			if source == "" {
				source = ref.SourceID
			}
			detail := ref.Title
			if ref.Status == ShadowEvidenceUnresolved {
				detail = ref.Reason
			}
			fmt.Fprintf(&b, "  - `%s` [%s] %s — %s\n", shadowMarkdownCell(ref.ID), ref.Status, shadowMarkdownCell(source), shadowMarkdownCell(detail))
		}
		if len(row.Sources) > 0 {
			b.WriteString("\n")
			for _, source := range row.Sources {
				state := source.LastState
				if state == "" {
					state = "never fetched"
				}
				fmt.Fprintf(&b, "  - Source **%s** (%s): enabled=%t, last state=%s\n", shadowMarkdownCell(source.Name), shadowMarkdownCell(source.Domain), source.Enabled, state)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("## Data Gaps and Caveats\n\n")
	for _, gap := range export.DataGaps {
		fmt.Fprintf(&b, "- %s\n", gap)
	}
	if len(export.DataGaps) == 0 {
		b.WriteString("- No data gap was recorded for this export.\n")
	}
	return b.String()
}
