package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

func (s *ShadowService) LatestRegions() []ShadowRegionAssessment {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.state.Reports) == 0 {
		return []ShadowRegionAssessment{}
	}
	result := append([]ShadowRegionAssessment(nil), s.state.Reports[0].Regions...)
	sort.Slice(result, func(i, j int) bool { return result[i].SecurityScore < result[j].SecurityScore })
	return result
}

func (s *ShadowService) LatestConflictLinks() []ShadowConflictLink {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.state.Reports) == 0 {
		return []ShadowConflictLink{}
	}
	return append([]ShadowConflictLink(nil), s.state.Reports[0].ConflictLinks...)
}

func (s *ShadowService) Reports() []ShadowReport {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := append([]ShadowReport(nil), s.state.Reports...)
	return result
}

func (s *ShadowService) RecentContextReports(limit int) []ShadowReport {
	if limit < 1 || limit > ShadowContextDossiers {
		limit = ShadowContextDossiers
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]ShadowReport, 0, limit)
	seen := make(map[string]bool, limit)
	appendKind := func(kind string) {
		for _, report := range s.state.Reports {
			if len(result) == limit {
				return
			}
			if report.Kind != kind || seen[report.ID] {
				continue
			}
			seen[report.ID] = true
			result = append(result, report)
		}
	}
	appendKind("daily")
	appendKind("batch")
	return result
}

func (s *ShadowService) ReportsForDay(day time.Time) []ShadowReport {
	s.mu.RLock()
	defer s.mu.RUnlock()
	year, month, date := day.Date()
	result := make([]ShadowReport, 0)
	for _, report := range s.state.Reports {
		y, m, d := report.CreatedAt.In(day.Location()).Date()
		if y == year && m == month && d == date && report.Kind == "batch" {
			result = append(result, report)
		}
	}
	return result
}

func (s *ShadowService) SaveDailyReport(report ShadowReport) (ShadowReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	allowed := make(map[string]bool, len(s.state.Buffer))
	for _, item := range s.state.Buffer {
		allowed[item.ID] = true
	}
	if err := validateShadowReport(&report, allowed); err != nil {
		return ShadowReport{}, err
	}
	report.ID = fmt.Sprintf("shadow-daily-%d", time.Now().UTC().UnixNano())
	report.Kind = "daily"
	report.CreatedAt = time.Now().UTC()
	content, _ := json.Marshal(report)
	sum := sha256.Sum256(content)
	report.ContentSHA256 = hex.EncodeToString(sum[:])
	previousReports := append([]ShadowReport(nil), s.state.Reports...)
	s.state.Reports = append([]ShadowReport{report}, s.state.Reports...)
	if len(s.state.Reports) > 365 {
		s.state.Reports = s.state.Reports[:365]
	}
	if err := s.saveLocked(); err != nil {
		s.state.Reports = previousReports
		return ShadowReport{}, err
	}
	return report, nil
}
