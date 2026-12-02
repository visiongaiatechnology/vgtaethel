package osint

// STATUS: DIAMANT VGT SUPREME

// Bounded, structured read queries over the sealed SHADOW state.
//
// The SHADOW workspace used to expose only "everything" endpoints: the whole
// dossier archive, the whole retained interception buffer. That is fine while the
// store is small and unusable once it is not (365 dossiers, 5000 intercepts). The
// query layer adds explicit windows, filters and pagination WITHOUT inventing a
// single value: every row is copied from a sealed dossier or a collected intercept
// and carries its provenance (report id, source id, evidence resolution counts).
//
// Authority is separated per surface:
//   - regions/links are model inference from sealed dossiers (ai_evidence_bound),
//   - items are unassessed collector output (unassessed_collected_intel),
//   - report summaries are sealed dossier projections.
// A caller can therefore never mistake one for the other.

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	// ShadowQueryDefaultLimit and ShadowQueryMaxLimit bound every list response so a
	// single request can never stream the complete retained state.
	ShadowQueryDefaultLimit = 50
	ShadowQueryMaxLimit     = 200
	// ShadowQueryMaxOffset bounds offset pagination; beyond that a caller must tighten
	// the window instead of paging through the whole archive.
	ShadowQueryMaxOffset = 1 << 20
	// ShadowSummaryPreviewRunes bounds the summary preview in a report list row. The
	// full record is available through the report detail endpoint.
	ShadowSummaryPreviewRunes = 700
)

const (
	ShadowScopeLatest  = "latest"
	ShadowScopeHistory = "history"

	ShadowSortNewest = "newest"
	ShadowSortOldest = "oldest"

	ShadowItemStatusAll       = "all"
	ShadowItemStatusPending   = "pending"
	ShadowItemStatusProcessed = "processed"
	ShadowItemStatusStale     = "stale"

	// Authority labels state what a response actually is. They are part of the wire
	// contract because the UI renders them verbatim.
	ShadowAuthorityAssessments = "ai_evidence_bound_dossiers"
	ShadowAuthorityIntercepts  = "unassessed_collected_intel"
	ShadowAuthorityDossiers    = "sealed_shadow_dossiers"
	ShadowAuthorityDerived     = "derived_from_sealed_shadow_state"
)

var (
	shadowConflictLevelSet = map[string]bool{"STABLE": true, "TENSION": true, "ESCALATION": true, "WAR": true}
	shadowThreatLevelSet   = map[string]bool{"LOW": true, "MEDIUM": true, "HIGH": true, "CRITICAL": true}
	shadowReportKindSet    = map[string]bool{"batch": true, "daily": true}
)

// ShadowQuery is the validated read filter shared by the structured SHADOW query
// surface. Pointers distinguish "no bound" from a legitimate zero (a region can
// have security 0). Zero time values mean unbounded.
type ShadowQuery struct {
	Limit  int
	Offset int
	Since  time.Time
	Until  time.Time
	Scope  string
	Sort   string

	Region         string
	ConflictLevels []string
	MinSecurity    *int
	MaxSecurity    *int
	MinConfidence  *int
	MaxConfidence  *int
	EvidenceOnly   bool

	Actor  string
	Target string
	Action string

	ReportID    string
	ReportKind  string
	ThreatLevel string

	Source string
	Domain string
	Status string
	Search string
}

// NormalizeShadowQuery validates boundaries and canonicalises spellings. It is
// idempotent so both the HTTP layer and the service can call it safely.
func NormalizeShadowQuery(query ShadowQuery) (ShadowQuery, error) {
	if query.Limit == 0 {
		query.Limit = ShadowQueryDefaultLimit
	}
	if query.Limit < 1 || query.Limit > ShadowQueryMaxLimit {
		return query, fmt.Errorf("SHADOW query limit must be between 1 and %d", ShadowQueryMaxLimit)
	}
	if query.Offset < 0 || query.Offset > ShadowQueryMaxOffset {
		return query, fmt.Errorf("SHADOW query offset must be between 0 and %d", ShadowQueryMaxOffset)
	}
	if !query.Since.IsZero() && !query.Until.IsZero() && !query.Until.After(query.Since) {
		return query, errors.New("SHADOW query window is empty: until must be after since")
	}
	query.Sort = strings.ToLower(strings.TrimSpace(query.Sort))
	if query.Sort == "" {
		query.Sort = ShadowSortNewest
	}
	if query.Sort != ShadowSortNewest && query.Sort != ShadowSortOldest {
		return query, fmt.Errorf("unsupported SHADOW query sort %q", query.Sort)
	}
	query.Scope = strings.ToLower(strings.TrimSpace(query.Scope))
	if query.Scope == "" {
		if !query.Since.IsZero() || !query.Until.IsZero() {
			query.Scope = ShadowScopeHistory
		} else {
			query.Scope = ShadowScopeLatest
		}
	}
	if query.Scope != ShadowScopeLatest && query.Scope != ShadowScopeHistory {
		return query, fmt.Errorf("unsupported SHADOW query scope %q", query.Scope)
	}
	levels := make([]string, 0, len(query.ConflictLevels))
	for _, level := range query.ConflictLevels {
		level = strings.ToUpper(strings.TrimSpace(level))
		if level == "" {
			continue
		}
		if !shadowConflictLevelSet[level] {
			return query, fmt.Errorf("invalid SHADOW conflict level %q", level)
		}
		levels = append(levels, level)
	}
	query.ConflictLevels = levels
	query.ReportKind = strings.ToLower(strings.TrimSpace(query.ReportKind))
	if query.ReportKind != "" && !shadowReportKindSet[query.ReportKind] {
		return query, fmt.Errorf("invalid SHADOW dossier kind %q", query.ReportKind)
	}
	query.ThreatLevel = strings.ToUpper(strings.TrimSpace(query.ThreatLevel))
	if query.ThreatLevel != "" && !shadowThreatLevelSet[query.ThreatLevel] {
		return query, fmt.Errorf("invalid SHADOW threat level %q", query.ThreatLevel)
	}
	query.Status = strings.ToLower(strings.TrimSpace(query.Status))
	if query.Status != "" && query.Status != ShadowItemStatusAll && query.Status != ShadowItemStatusPending &&
		query.Status != ShadowItemStatusProcessed && query.Status != ShadowItemStatusStale {
		return query, fmt.Errorf("invalid SHADOW intercept status %q", query.Status)
	}
	for name, value := range map[string]*int{
		"min_confidence": query.MinConfidence, "max_confidence": query.MaxConfidence,
		"min_security": query.MinSecurity, "max_security": query.MaxSecurity,
	} {
		if value == nil {
			continue
		}
		if *value < 0 || *value > 100 {
			return query, fmt.Errorf("SHADOW query %s must be between 0 and 100", name)
		}
	}
	if query.MinConfidence != nil && query.MaxConfidence != nil && *query.MinConfidence > *query.MaxConfidence {
		return query, errors.New("SHADOW query confidence range is inverted")
	}
	if query.MinSecurity != nil && query.MaxSecurity != nil && *query.MinSecurity > *query.MaxSecurity {
		return query, errors.New("SHADOW query security range is inverted")
	}
	query.Region = boundedShadowQueryText(query.Region, 160)
	query.Actor = boundedShadowQueryText(query.Actor, 160)
	query.Target = boundedShadowQueryText(query.Target, 160)
	query.Action = strings.ToUpper(boundedShadowQueryText(query.Action, 64))
	query.ReportID = boundedShadowQueryText(query.ReportID, 200)
	query.Source = boundedShadowQueryText(query.Source, 200)
	query.Domain = strings.ToLower(boundedShadowQueryText(query.Domain, 80))
	query.Search = boundedShadowQueryText(query.Search, 200)
	return query, nil
}

func boundedShadowQueryText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > limit {
		value = string([]rune(value)[:limit])
	}
	return value
}

// ShadowQueryMeta accompanies every query response. It states what was applied and
// how the rows were obtained, so an empty result is diagnosable instead of silent.
type ShadowQueryMeta struct {
	Total       int        `json:"total"`
	Limit       int        `json:"limit"`
	Offset      int        `json:"offset"`
	HasMore     bool       `json:"has_more"`
	Scope       string     `json:"scope,omitempty"`
	Sort        string     `json:"sort"`
	Since       *time.Time `json:"since,omitempty"`
	Until       *time.Time `json:"until,omitempty"`
	GeneratedAt time.Time  `json:"generated_at"`
	Authority   string     `json:"authority"`
	DataGaps    []string   `json:"data_gaps,omitempty"`
}

// ShadowEvidenceCount is the cheap per-row provenance: how many of a row's evidence
// identifiers still resolve against the retained interception buffer.
type ShadowEvidenceCount struct {
	Total      int `json:"total"`
	Resolved   int `json:"resolved"`
	Unresolved int `json:"unresolved"`
}

// ShadowRegionRow is a sealed regional assessment plus its dossier provenance.
type ShadowRegionRow struct {
	ShadowRegionAssessment
	ReportID        string              `json:"report_id"`
	ReportKind      string              `json:"report_kind"`
	ReportCreatedAt time.Time           `json:"report_created_at"`
	Evidence        ShadowEvidenceCount `json:"evidence"`
}

// ShadowLinkRow is a sealed directed conflict vector plus its dossier provenance.
type ShadowLinkRow struct {
	ShadowConflictLink
	ReportID        string              `json:"report_id"`
	ReportKind      string              `json:"report_kind"`
	ReportCreatedAt time.Time           `json:"report_created_at"`
	Evidence        ShadowEvidenceCount `json:"evidence"`
}

// ShadowItemRow is one retained intercept. It is unassessed collector output; the
// row carries the collector source's current health so the UI does not present a
// dead feed's last title as a live observation.
type ShadowItemRow struct {
	ShadowIntelItem
	Status           string `json:"status"`
	Fresh            bool   `json:"fresh"`
	SourceInRegistry bool   `json:"source_in_registry"`
	SourceEnabled    bool   `json:"source_enabled"`
	SourceState      string `json:"source_state,omitempty"`
	SourceLastError  string `json:"source_last_error,omitempty"`
	SourceLastFetch  string `json:"source_last_fetch,omitempty"`
	SourceNote       string `json:"source_note,omitempty"`
}

// ShadowReportSummary is the bounded archive row. The prose sections are NOT
// included; only a length-bounded summary preview and the structural counts.
type ShadowReportSummary struct {
	ID               string              `json:"id"`
	Kind             string              `json:"kind"`
	ThreatLevel      string              `json:"threat_level"`
	CreatedAt        time.Time           `json:"created_at"`
	ItemsAnalyzed    int                 `json:"items_analyzed"`
	ContentSHA256    string              `json:"content_sha256"`
	Summary          string              `json:"summary"`
	SummaryTruncated bool                `json:"summary_truncated"`
	Regions          int                 `json:"regions"`
	ConflictLinks    int                 `json:"conflict_links"`
	Forecasts        int                 `json:"forecast_matrix"`
	MarketPoints     int                 `json:"market_snapshot"`
	Evidence         ShadowEvidenceCount `json:"evidence"`
	SourceNames      []string            `json:"source_names,omitempty"`
}

type ShadowRegionQueryResult struct {
	Regions []ShadowRegionRow `json:"regions"`
	Meta    ShadowQueryMeta   `json:"meta"`
}

type ShadowLinkQueryResult struct {
	Links []ShadowLinkRow `json:"links"`
	Meta  ShadowQueryMeta `json:"meta"`
}

type ShadowItemQueryResult struct {
	Items []ShadowItemRow `json:"items"`
	Meta  ShadowQueryMeta `json:"meta"`
}

type ShadowReportQueryResult struct {
	Reports []ShadowReportSummary `json:"reports"`
	Meta    ShadowQueryMeta       `json:"meta"`
}

func newShadowQueryMeta(query ShadowQuery, total, returned int, authority string) ShadowQueryMeta {
	meta := ShadowQueryMeta{
		Total: total, Limit: query.Limit, Offset: query.Offset,
		HasMore: query.Offset+returned < total, Scope: query.Scope, Sort: query.Sort,
		GeneratedAt: time.Now().UTC(), Authority: authority,
	}
	if !query.Since.IsZero() {
		since := query.Since
		meta.Since = &since
	}
	if !query.Until.IsZero() {
		until := query.Until
		meta.Until = &until
	}
	return meta
}

func shadowPaginate[T any](items []T, query ShadowQuery) []T {
	if query.Offset >= len(items) {
		return []T{}
	}
	end := min(len(items), query.Offset+query.Limit)
	return items[query.Offset:end]
}

func shadowTimestampInWindow(stamp time.Time, query ShadowQuery) bool {
	if !query.Since.IsZero() && stamp.Before(query.Since) {
		return false
	}
	if !query.Until.IsZero() && stamp.After(query.Until) {
		return false
	}
	return true
}

func shadowItemTimestamp(item ShadowIntelItem) time.Time {
	if !item.PublishedAt.IsZero() {
		return item.PublishedAt.UTC()
	}
	return item.CollectedAt.UTC()
}

func shadowContainsFold(haystack, needle string) bool {
	needle = strings.ToLower(strings.TrimSpace(needle))
	if needle == "" {
		return true
	}
	return strings.Contains(strings.ToLower(haystack), needle)
}

func shadowStringInSet(value string, set []string) bool {
	for _, entry := range set {
		if strings.EqualFold(entry, value) {
			return true
		}
	}
	return false
}

func shadowReportMatchesQuery(report ShadowReport, query ShadowQuery) bool {
	if query.ReportKind != "" && !strings.EqualFold(report.Kind, query.ReportKind) {
		return false
	}
	if query.ThreatLevel != "" && !strings.EqualFold(report.ThreatLevel, query.ThreatLevel) {
		return false
	}
	return shadowTimestampInWindow(report.CreatedAt, query)
}

// shadowScopedReports selects which sealed dossiers a query may read. A specific
// report id wins, "latest" means exactly the newest sealed dossier, and "history"
// returns every retained dossier sorted newest-first.
func shadowScopedReports(reports []ShadowReport, query ShadowQuery) []ShadowReport {
	if query.ReportID != "" {
		for _, report := range reports {
			if report.ID == query.ReportID {
				return []ShadowReport{report}
			}
		}
		return nil
	}
	sorted := append([]ShadowReport(nil), reports...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].CreatedAt.After(sorted[j].CreatedAt) })
	if query.Scope == ShadowScopeLatest {
		if len(sorted) == 0 {
			return nil
		}
		return sorted[:1]
	}
	return sorted
}

func shadowSortRows[T any](rows []T, query ShadowQuery, stamp func(T) time.Time, key func(T) string) {
	sort.SliceStable(rows, func(i, j int) bool {
		left, right := stamp(rows[i]), stamp(rows[j])
		if left.Equal(right) {
			return key(rows[i]) < key(rows[j])
		}
		if query.Sort == ShadowSortOldest {
			return left.Before(right)
		}
		return left.After(right)
	})
}
