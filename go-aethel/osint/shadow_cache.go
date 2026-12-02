package osint

// STATUS: DIAMANT VGT SUPREME

// Derived state cache for the SHADOW telemetry surface.
//
// The endpoint does not own data. It recomputes a bounded summary from the sealed
// state and memoises it for a few seconds, because the operator UI polls it and a
// 5000-item buffer plus 365 dossiers do not need to be re-aggregated every 5s. A
// cache hit is reported as such: generated_at/expires_at are part of the payload, so
// the UI can never present a memoised summary as a fresh read.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// ShadowCacheTTL is deliberately short. It exists to coalesce polling, not to hide
// state changes.
const ShadowCacheTTL = 5 * time.Second

type ShadowSourceHealth struct {
	Total        int `json:"total"`
	Enabled      int `json:"enabled"`
	Healthy      int `json:"healthy"`
	Erroring     int `json:"erroring"`
	NeverFetched int `json:"never_fetched"`
}

type ShadowBufferHealth struct {
	Total          int       `json:"total"`
	Pending        int       `json:"pending"`
	Processed      int       `json:"processed"`
	Stale          int       `json:"stale"`
	Newest         time.Time `json:"newest,omitempty"`
	Oldest         time.Time `json:"oldest,omitempty"`
	IntakeHours    int       `json:"intake_window_hours"`
	RetentionLimit int       `json:"retention_limit"`
}

type ShadowReportHealth struct {
	Total                 int            `json:"total"`
	ByKind                map[string]int `json:"by_kind"`
	ByThreat              map[string]int `json:"by_threat"`
	Newest                time.Time      `json:"newest,omitempty"`
	Oldest                time.Time      `json:"oldest,omitempty"`
	EvidenceRecords       int            `json:"evidence_records"`
	EvidenceResolved      int            `json:"evidence_resolved"`
	EvidenceUnresolved    int            `json:"evidence_unresolved"`
	ReportsWithUnresolved int            `json:"reports_with_unresolved_evidence"`
}

// ShadowCacheStatus is the derived, bounded view of the sealed SHADOW state.
type ShadowCacheStatus struct {
	GeneratedAt      time.Time          `json:"generated_at"`
	ExpiresAt        time.Time          `json:"expires_at"`
	TTLSeconds       int                `json:"ttl_seconds"`
	FromCache        bool               `json:"from_cache"`
	Authority        string             `json:"authority"`
	Scope            string             `json:"scope"`
	StateFingerprint string             `json:"state_fingerprint"`
	Sources          ShadowSourceHealth `json:"sources"`
	Buffer           ShadowBufferHealth `json:"buffer"`
	Reports          ShadowReportHealth `json:"reports"`
	DataGaps         []string           `json:"data_gaps,omitempty"`
}

// CacheStatus returns the derived state summary, memoised for ShadowCacheTTL.
func (s *ShadowService) CacheStatus() ShadowCacheStatus {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	now := time.Now().UTC()
	ttl := s.cacheTTL
	if ttl <= 0 {
		ttl = ShadowCacheTTL
	}
	if !s.cacheAt.IsZero() && now.Sub(s.cacheAt) < ttl {
		cached := s.cacheValue
		cached.FromCache = true
		return cached
	}

	s.mu.RLock()
	value := shadowComputeCacheStatus(s.state, s.lastAnalysisAt, now)
	s.mu.RUnlock()
	value.GeneratedAt = now
	value.ExpiresAt = now.Add(ttl)
	value.TTLSeconds = int(ttl / time.Second)
	value.FromCache = false
	s.cacheAt, s.cacheTTL, s.cacheValue = now, ttl, value
	return value
}

func shadowComputeCacheStatus(state ShadowState, lastAnalysisAt, now time.Time) ShadowCacheStatus {
	status := ShadowCacheStatus{
		Authority: ShadowAuthorityDerived,
		Scope:     "Counts describe only the currently retained, sealed SHADOW state; they are not a completeness claim about source coverage.",
		Reports: ShadowReportHealth{
			ByKind:   make(map[string]int, 2),
			ByThreat: make(map[string]int, 4),
		},
	}
	for _, source := range state.Sources {
		status.Sources.Total++
		if source.Enabled {
			status.Sources.Enabled++
		}
		if source.LastState == "healthy" {
			status.Sources.Healthy++
		}
		if source.LastError != "" || source.LastState == "error" {
			status.Sources.Erroring++
		}
		if strings.TrimSpace(source.LastFetch) == "" {
			status.Sources.NeverFetched++
		}
	}
	index := newShadowEvidenceIndex(state.Buffer, state.Sources)
	for _, item := range state.Buffer {
		status.Buffer.Total++
		switch {
		case item.Processed:
			status.Buffer.Processed++
		case !isFreshShadowItem(item, now):
			status.Buffer.Stale++
		default:
			status.Buffer.Pending++
		}
		stamp := shadowItemTimestamp(item)
		if stamp.IsZero() {
			continue
		}
		if status.Buffer.Newest.IsZero() || stamp.After(status.Buffer.Newest) {
			status.Buffer.Newest = stamp
		}
		if status.Buffer.Oldest.IsZero() || stamp.Before(status.Buffer.Oldest) {
			status.Buffer.Oldest = stamp
		}
	}
	status.Buffer.IntakeHours = int(ShadowIntelMaxAge / time.Hour)
	status.Buffer.RetentionLimit = 5000

	for _, report := range state.Reports {
		status.Reports.Total++
		status.Reports.ByKind[report.Kind]++
		status.Reports.ByThreat[report.ThreatLevel]++
		if status.Reports.Newest.IsZero() || report.CreatedAt.After(status.Reports.Newest) {
			status.Reports.Newest = report.CreatedAt.UTC()
		}
		if status.Reports.Oldest.IsZero() || report.CreatedAt.Before(status.Reports.Oldest) {
			status.Reports.Oldest = report.CreatedAt.UTC()
		}
		unresolved := 0
		seen := make(map[string]bool, len(report.EvidenceIDs))
		for _, id := range report.EvidenceIDs {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			status.Reports.EvidenceRecords++
			if _, ok := index.items[id]; ok {
				status.Reports.EvidenceResolved++
			} else {
				status.Reports.EvidenceUnresolved++
				unresolved++
			}
		}
		if unresolved > 0 {
			status.Reports.ReportsWithUnresolved++
		}
	}

	if status.Buffer.Total == 0 {
		status.DataGaps = append(status.DataGaps, "The retained interception buffer is empty; evidence identifiers cannot be resolved and probe coverage is unknown.")
	}
	if status.Reports.Total == 0 {
		status.DataGaps = append(status.DataGaps, "No sealed dossier exists yet; AI-derived counters and evidence coverage are unavailable until a batch or daily analysis succeeds.")
	}
	if status.Reports.Total > 0 && status.Reports.EvidenceRecords == 0 {
		status.DataGaps = append(status.DataGaps, "Sealed dossiers carry no evidence identifiers; provenance cannot be established from the current state.")
	}
	if status.Reports.EvidenceUnresolved > 0 {
		status.DataGaps = append(status.DataGaps, fmt.Sprintf(
			"%d evidence reference(s) across %d dossier(s) are not present in the retained buffer and stayed unresolved.",
			status.Reports.EvidenceUnresolved, status.Reports.ReportsWithUnresolved))
	}
	if status.Sources.NeverFetched > 0 {
		status.DataGaps = append(status.DataGaps, fmt.Sprintf("%d source(s) have never been fetched; their coverage is unknown, not empty.", status.Sources.NeverFetched))
	}
	if status.Sources.Erroring > 0 {
		status.DataGaps = append(status.DataGaps, fmt.Sprintf("%d source(s) currently report a collection error.", status.Sources.Erroring))
	}
	if status.Reports.Total > 0 && !status.Reports.Newest.IsZero() {
		if age := now.Sub(status.Reports.Newest); age > 48*time.Hour {
			status.DataGaps = append(status.DataGaps, fmt.Sprintf("The newest sealed dossier is %d hour(s) old; the assessment view is not current.", int(age.Hours())))
		}
	}
	status.StateFingerprint = shadowStateFingerprint(state, lastAnalysisAt)
	return status
}

func shadowStateFingerprint(state ShadowState, lastAnalysisAt time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "buffer=%d;collect=%s;analysis=%s;",
		len(state.Buffer), state.LastCollectAt.UTC().Format(time.RFC3339Nano), lastAnalysisAt.UTC().Format(time.RFC3339Nano))
	for _, source := range state.Sources {
		fmt.Fprintf(&b, "s:%s:%s:%s:%s;", source.ID, source.LastState, source.LastError, source.LastFetch)
	}
	for _, report := range state.Reports {
		fmt.Fprintf(&b, "r:%s:%s;", report.ID, report.ContentSHA256)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}
