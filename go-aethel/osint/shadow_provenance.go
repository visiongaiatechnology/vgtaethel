package osint

// STATUS: DIAMANT VGT SUPREME

// Evidence and source provenance for sealed SHADOW dossiers.
//
// A dossier lists evidence identifiers, and those identifiers only mean something
// while the corresponding intercept is retained. The buffer is bounded (rolling 24h
// intake, newest 5000 items), so an identifier can age out. That case is reported as
// UNRESOLVED with the reason — never silently dropped and never replaced by a
// plausible-looking value. The same rule applies to the source registry: a source
// that was deleted after collection is shown as "not in registry", not as healthy.

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	ShadowEvidenceResolved   = "resolved"
	ShadowEvidenceUnresolved = "unresolved"

	ShadowExportGenerator = "VGT AETHEL // SHADOW OSINT"
)

// shadowEvidenceIndex is the read-only lookup built once per query: intercept id to
// retained item, source id to registry entry.
type shadowEvidenceIndex struct {
	items   map[string]ShadowIntelItem
	sources map[string]ShadowSource
}

func newShadowEvidenceIndex(buffer []ShadowIntelItem, sources []ShadowSource) shadowEvidenceIndex {
	index := shadowEvidenceIndex{
		items:   make(map[string]ShadowIntelItem, len(buffer)),
		sources: make(map[string]ShadowSource, len(sources)),
	}
	for _, item := range buffer {
		index.items[item.ID] = item
	}
	for _, source := range sources {
		index.sources[source.ID] = source
	}
	return index
}

func (index shadowEvidenceIndex) counts(ids []string) ShadowEvidenceCount {
	count := ShadowEvidenceCount{Total: len(ids)}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if _, ok := index.items[id]; ok {
			count.Resolved++
		} else {
			count.Unresolved++
		}
	}
	return count
}

func (index shadowEvidenceIndex) sourceNames(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		item, ok := index.items[id]
		if !ok {
			continue
		}
		name := strings.TrimSpace(item.SourceName)
		if name == "" {
			name = strings.TrimSpace(item.SourceID)
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ShadowEvidenceRef is one evidence identifier resolved against the retained buffer.
type ShadowEvidenceRef struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	Title    string `json:"title,omitempty"`
	SourceID string `json:"source_id,omitempty"`
	// SourceName is the collector name captured with the intercept, even when the
	// source has since been removed from the registry.
	SourceName       string     `json:"source_name,omitempty"`
	Domain           string     `json:"domain,omitempty"`
	URL              string     `json:"url,omitempty"`
	PublishedAt      *time.Time `json:"published_at,omitempty"`
	CollectedAt      *time.Time `json:"collected_at,omitempty"`
	Processed        bool       `json:"processed"`
	Fresh            bool       `json:"fresh"`
	SourceInRegistry bool       `json:"source_in_registry"`
	SourceEnabled    bool       `json:"source_enabled"`
	SourceState      string     `json:"source_state,omitempty"`
	SourceLastError  string     `json:"source_last_error,omitempty"`
	SourceNote       string     `json:"source_note,omitempty"`
}

// ShadowEvidenceStatus is the complete, honest evidence picture of one dossier.
type ShadowEvidenceStatus struct {
	Total      int                 `json:"total"`
	Resolved   int                 `json:"resolved"`
	Unresolved int                 `json:"unresolved"`
	Items      []ShadowEvidenceRef `json:"items"`
	Note       string              `json:"note"`
}

// ShadowSourceRef is one collector source referenced by resolved evidence.
type ShadowSourceRef struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	Type            string `json:"type,omitempty"`
	Domain          string `json:"domain,omitempty"`
	Enabled         bool   `json:"enabled"`
	InRegistry      bool   `json:"in_registry"`
	ReferencedItems int    `json:"referenced_items"`
	LastState       string `json:"last_state,omitempty"`
	LastError       string `json:"last_error,omitempty"`
	LastFetch       string `json:"last_fetch,omitempty"`
	Note            string `json:"note,omitempty"`
}

// ShadowReportProvenance binds a dossier to its evidence and collector sources.
type ShadowReportProvenance struct {
	ReportID      string               `json:"report_id"`
	Kind          string               `json:"kind"`
	CreatedAt     time.Time            `json:"created_at"`
	ContentSHA256 string               `json:"content_sha256,omitempty"`
	Authority     string               `json:"authority"`
	Evidence      ShadowEvidenceStatus `json:"evidence"`
	Sources       []ShadowSourceRef    `json:"sources"`
	Integrity     string               `json:"integrity"`
	Caveats       []string             `json:"caveats"`
}

// ShadowReportDetail is the full dossier plus its provenance. This is the only
// surface that returns the complete prose sections of a sealed report.
type ShadowReportDetail struct {
	Report     ShadowReport           `json:"report"`
	Provenance ShadowReportProvenance `json:"provenance"`
}

func shadowEvidenceStatus(ids []string, index shadowEvidenceIndex, now time.Time) ShadowEvidenceStatus {
	status := ShadowEvidenceStatus{Total: len(ids), Items: make([]ShadowEvidenceRef, 0, len(ids))}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ref := ShadowEvidenceRef{ID: id}
		item, ok := index.items[id]
		if !ok {
			ref.Status = ShadowEvidenceUnresolved
			ref.Reason = "identifier is not present in the retained interception buffer; it cannot be re-verified from the current state"
			status.Unresolved++
			status.Items = append(status.Items, ref)
			continue
		}
		ref.Status = ShadowEvidenceResolved
		status.Resolved++
		ref.Title = item.Title
		ref.SourceID = item.SourceID
		ref.SourceName = item.SourceName
		ref.Domain = item.Domain
		ref.URL = item.URL
		if !item.PublishedAt.IsZero() {
			published := item.PublishedAt.UTC()
			ref.PublishedAt = &published
		}
		if !item.CollectedAt.IsZero() {
			collected := item.CollectedAt.UTC()
			ref.CollectedAt = &collected
		}
		ref.Processed = item.Processed
		ref.Fresh = isFreshShadowItem(item, now)
		source, known := index.sources[item.SourceID]
		ref.SourceInRegistry = known
		if known {
			ref.SourceEnabled = source.Enabled
			ref.SourceState = source.LastState
			ref.SourceLastError = source.LastError
		} else {
			ref.SourceState = "unknown"
			ref.SourceNote = "source is not in the current source registry; collection state unavailable"
		}
		status.Items = append(status.Items, ref)
	}
	switch {
	case status.Total == 0:
		status.Note = "No evidence identifiers are recorded for this dossier."
	case status.Unresolved > 0:
		status.Note = fmt.Sprintf("%d of %d evidence identifiers do not resolve against the retained interception buffer.", status.Unresolved, status.Total)
	default:
		status.Note = fmt.Sprintf("All %d evidence identifiers resolve against the retained interception buffer.", status.Total)
	}
	return status
}

func shadowSourceRefs(evidence ShadowEvidenceStatus, index shadowEvidenceIndex) []ShadowSourceRef {
	referenced := make(map[string]int, len(evidence.Items))
	names := make(map[string]string, len(evidence.Items))
	for _, ref := range evidence.Items {
		if ref.Status != ShadowEvidenceResolved || ref.SourceID == "" {
			continue
		}
		referenced[ref.SourceID]++
		if _, exists := names[ref.SourceID]; !exists {
			names[ref.SourceID] = ref.SourceName
		}
	}
	ids := make([]string, 0, len(referenced))
	for id := range referenced {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	refs := make([]ShadowSourceRef, 0, len(ids))
	for _, id := range ids {
		source, known := index.sources[id]
		ref := ShadowSourceRef{ID: id, ReferencedItems: referenced[id], InRegistry: known}
		if known {
			ref.Name, ref.Type, ref.Domain = source.Name, source.Type, source.Domain
			ref.Enabled, ref.LastState, ref.LastError, ref.LastFetch = source.Enabled, source.LastState, source.LastError, source.LastFetch
		} else {
			ref.Name = names[id]
			if strings.TrimSpace(ref.Name) == "" {
				ref.Name = id
			}
			ref.Note = "source is not in the current source registry; only the collector name captured with the intercept is available"
		}
		refs = append(refs, ref)
	}
	return refs
}

func shadowReportProvenance(report ShadowReport, index shadowEvidenceIndex, now time.Time) ShadowReportProvenance {
	evidence := shadowEvidenceStatus(append([]string(nil), report.EvidenceIDs...), index, now)
	provenance := ShadowReportProvenance{
		ReportID: report.ID, Kind: report.Kind, CreatedAt: report.CreatedAt,
		ContentSHA256: report.ContentSHA256, Authority: ShadowAuthorityAssessments,
		Evidence: evidence, Sources: shadowSourceRefs(evidence, index),
		Integrity: "content_sha256 is recorded at seal time over the report payload; recompute it to detect later modification",
	}
	if provenance.ContentSHA256 == "" {
		provenance.Integrity = "no content hash is recorded for this dossier (sealed before hashing was introduced); integrity cannot be verified from the stored record"
	}
	provenance.Caveats = []string{
		"SHADOW dossier content is model inference bound to the batch evidence listed here; it is not a confirmed factual record.",
		"Evidence identifiers resolve only against the retained interception buffer (rolling 24h intake, newest 5000 items); anything outside that window cannot be re-verified from the current state.",
	}
	if evidence.Unresolved > 0 {
		provenance.Caveats = append(provenance.Caveats, fmt.Sprintf(
			"%d of %d evidence identifiers are unresolved; the claims that cite them cannot be independently re-checked from the retained state.",
			evidence.Unresolved, evidence.Total))
	}
	for _, source := range provenance.Sources {
		if !source.InRegistry && source.Note != "" {
			provenance.Caveats = append(provenance.Caveats, fmt.Sprintf(
				"Source %q is no longer in the source registry; its last collection state is unavailable.", source.Name))
		}
	}
	if len(report.MarketSnapshot) > 0 {
		provenance.Caveats = append(provenance.Caveats, "Market pulse values are provider quotes captured at analysis time, not live prices.")
	} else {
		provenance.Caveats = append(provenance.Caveats, "No market pulse snapshot was captured for this dossier; market context is absent, not zero.")
	}
	if report.Kind == "daily" {
		provenance.Caveats = append(provenance.Caveats, "This daily dossier is a meta-synthesis over earlier batch dossiers; its evidence identifiers may predate the retained buffer.")
	}
	return provenance
}

// ReportDetail returns one full sealed dossier with its evidence/source provenance.
func (s *ShadowService) ReportDetail(reportID string) (ShadowReportDetail, bool) {
	reportID = strings.TrimSpace(reportID)
	if reportID == "" || len(reportID) > 200 {
		return ShadowReportDetail{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	index := newShadowEvidenceIndex(s.state.Buffer, s.state.Sources)
	now := time.Now().UTC()
	for _, report := range s.state.Reports {
		if report.ID != reportID {
			continue
		}
		return ShadowReportDetail{
			Report:     report,
			Provenance: shadowReportProvenance(report, index, now),
		}, true
	}
	return ShadowReportDetail{}, false
}
