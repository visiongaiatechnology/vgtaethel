package intelligence

import (
	"fmt"
	"strings"
	"time"
)

// --- Additional accessors & explainers for handler / skills / UI (exclusive use of shared model) ---

func (s *Store) GetRiskScores() map[string]RiskScore {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[string]RiskScore, len(s.state.RiskScores))
	for k, v := range s.state.RiskScores {
		cp[k] = v
	}
	return cp
}

func (s *Store) GetAlerts() []Alert {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make([]Alert, len(s.state.Alerts))
	copy(cp, s.state.Alerts)
	return cp
}

func (s *Store) GetAlert(id string) (Alert, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id = strings.TrimSpace(id)
	for _, alert := range s.state.Alerts {
		if alert.ID == id {
			return alert, true
		}
	}
	return Alert{}, false
}

func (s *Store) SetAlertAIAssessment(id string, assessment AlertAIAssessment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = strings.TrimSpace(id)
	assessment.Status = "unverified"
	assessment.EvaluatedAt = assessment.EvaluatedAt.UTC()
	if assessment.EvaluatedAt.IsZero() {
		assessment.EvaluatedAt = time.Now().UTC()
	}
	for index := range s.state.Alerts {
		if s.state.Alerts[index].ID != id {
			continue
		}
		copyAssessment := assessment
		s.state.Alerts[index].AIAssessment = &copyAssessment
		s.state.Audits = append(s.state.Audits, AuditEvent{
			At: time.Now().UTC(), Action: "alert.ai_assessed", Actor: assessment.ModelID, Detail: id,
		})
		return s.save()
	}
	return fmt.Errorf("alert not found")
}

// AcknowledgeAlert marks an alert as seen by the operator (prevents alert spam re-surface).
func (s *Store) AcknowledgeAlert(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = strings.TrimSpace(id)
	for i := range s.state.Alerts {
		if s.state.Alerts[i].ID == id {
			s.state.Alerts[i].Acknowledged = true
			s.state.Audits = append(s.state.Audits, AuditEvent{
				At: time.Now().UTC(), Action: "alert.acknowledged", Actor: "operator", Detail: id,
			})
			_ = s.save()
			return nil
		}
	}
	return fmt.Errorf("alert not found")
}

func (s *Store) GetSources() []Source {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make([]Source, len(s.state.Sources))
	copy(cp, s.state.Sources)
	return cp
}

func (s *Store) GetAudits(limit int) []AuditEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > len(s.state.Audits) {
		limit = len(s.state.Audits)
	}
	cp := make([]AuditEvent, limit)
	copy(cp, s.state.Audits[len(s.state.Audits)-limit:])
	return cp
}

// ExplainScore returns a human-readable why-this-score string using PrimaryDrivers + data.
// Never labels raw observations as verified facts.
func (s *Store) ExplainScore(regionID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rs, ok := s.state.RiskScores[regionID]
	if !ok {
		return "No risk score computed for region " + regionID + " yet. Ingest observations with geo in the region first."
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## Why is this score this high?\nRegion %s OverallRisk=%.1f%% (trend %s, conf %d%%)\n", regionID, rs.OverallRisk, rs.Trend, rs.Confidence))
	if rs.EvaluationSource != "" {
		b.WriteString(fmt.Sprintf("Evaluation source: %s", rs.EvaluationSource))
		if rs.AIModelID != "" {
			b.WriteString(" · model " + rs.AIModelID)
		}
		if !rs.AIEvaluatedAt.IsZero() {
			b.WriteString(fmt.Sprintf(" · evaluated %s", rs.AIEvaluatedAt.UTC().Format(time.RFC3339)))
		}
		if !rs.NextRefreshAt.IsZero() {
			b.WriteString(fmt.Sprintf(" · next AI refresh %s", rs.NextRefreshAt.UTC().Format(time.RFC3339)))
		}
		b.WriteString("\n")
	}
	if strings.TrimSpace(rs.AINarrative) != "" {
		b.WriteString("### KI-Lagebewertung\n")
		b.WriteString(strings.TrimSpace(rs.AINarrative))
		b.WriteString("\n\n")
	}
	b.WriteString(fmt.Sprintf("Primary drivers: %v\n", rs.PrimaryDrivers))
	if len(rs.PrimaryDrivers) == 0 {
		b.WriteString("Primary drivers: (none — no high-severity fresh signals)\n")
	}
	b.WriteString("Contributing dimensions (selected): ")
	b.WriteString(fmt.Sprintf("Geopol=%.0f Conflict=%.0f Cyber=%.0f Infra=%.0f Econ=%.0f Energy=%.0f\n",
		rs.GeopoliticalRisk, rs.ConflictRisk, rs.CyberRisk, rs.InfrastructureRisk, rs.EconomicRisk, rs.EnergyRisk))
	b.WriteString(fmt.Sprintf("Data freshness ~%.0f%%. MissingData: %v\n", rs.DataFreshness, rs.MissingData))
	if rs.EvaluationSource == "ai" || rs.EvaluationSource == "hybrid" {
		b.WriteString("AI scores are model inferences over current Global Watch data; cache TTL 5h. Raw observations remain UNVERIFIED.\n")
	} else {
		b.WriteString("Formula: OverallRisk = 0.6*max(dims) + 0.4*avg(dims); per-event weight * severity * e^(-λ·hours) * confidence.\n")
	}
	b.WriteString("Layer note: score is DERIVED (inference). Raw observations feeding it remain UNVERIFIED.\n")
	b.WriteString("Evidence: see EvidenceIDs on related Alerts/Assessments; source trust tier factors confidence.\n")
	return b.String()
}

// ApplyAIRegionalRiskScores writes AI (or fallback) regional scores into the shared store.
func (s *Store) ApplyAIRegionalRiskScores(scores map[string]RiskScore) {
	if s == nil || len(scores) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.RiskScores == nil {
		s.state.RiskScores = make(map[string]RiskScore)
	}
	for id, rs := range scores {
		id = strings.ToUpper(strings.TrimSpace(id))
		if id == "" {
			continue
		}
		s.state.RiskScores[id] = rs
		s.publish("risk.changed", id, map[string]any{
			"region_id":   id,
			"new_score":   rs.OverallRisk,
			"source":      rs.EvaluationSource,
			"last_update": rs.LastUpdated,
		})
	}
}

// AIRegionalRisksFresh reports whether a successful AI/hybrid regional evaluation
// is still within TTL. Pure "deterministic" fallbacks never count as AI-fresh,
// so a later configured Groq/DeepSeek key can retry instead of waiting 5h.
func (s *Store) AIRegionalRisksFresh(ttl time.Duration) (fresh bool, evaluatedAt time.Time) {
	if s == nil {
		return false, time.Time{}
	}
	if ttl <= 0 {
		ttl = RegionalAIRiskTTL
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var newest time.Time
	count := 0
	for _, rs := range s.state.RiskScores {
		if rs.EvaluationSource != "ai" && rs.EvaluationSource != "hybrid" {
			continue
		}
		if rs.AIEvaluatedAt.IsZero() {
			continue
		}
		count++
		if rs.AIEvaluatedAt.After(newest) {
			newest = rs.AIEvaluatedAt
		}
	}
	if count == 0 || newest.IsZero() {
		return false, time.Time{}
	}
	return time.Since(newest) < ttl, newest
}

// QueryRegionSecurity answers the §19 operator query style (e.g. security developments in Germany last 24h)
// using ONLY the shared store: sources, observations, classified events, evidence, risk explain, uncertainties, change window.
func (s *Store) QueryRegionSecurity(regionID string, hours float64) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if hours <= 0 {
		hours = 24
	}
	now := time.Now().UTC()
	var b strings.Builder
	b.WriteString(fmt.Sprintf("# Security developments — %s (last %.0fh)\n\n", regionID, hours))
	b.WriteString("**Unified model only** — no parallel chat truth.\n\n")

	// Select region events via polygon match on shared Events
	var regionEvents []Event
	var priorEvents []Event
	for _, ev := range s.state.Events {
		matched := s.regions.MatchPoint(ev.Latitude, ev.Longitude)
		inRegion := false
		for _, r := range matched {
			if strings.EqualFold(r.ID, regionID) || strings.Contains(strings.ToUpper(r.ID), strings.ToUpper(regionID)) {
				inRegion = true
				break
			}
		}
		if !inRegion && strings.EqualFold(regionID, "GERMANY") {
			// also accept BERLIN as Germany context
			for _, r := range matched {
				if r.ID == "BERLIN" || r.ID == "GERMANY" {
					inRegion = true
					break
				}
			}
		}
		if !inRegion {
			continue
		}
		dt := now.Sub(ev.ObservedAt).Hours()
		if dt < 0 {
			dt = 0
		}
		if dt <= hours {
			regionEvents = append(regionEvents, ev)
		} else if dt <= hours*2 {
			priorEvents = append(priorEvents, ev)
		}
	}

	b.WriteString("## Sources selected\n")
	for i, src := range s.state.Sources {
		if i > 6 {
			break
		}
		b.WriteString(fmt.Sprintf("- %s type=%s trust_tier=%d status=%s\n", src.ID, src.SourceType, src.TrustTier, src.AvailabilityStatus))
	}
	if len(s.state.Sources) == 0 {
		b.WriteString("- (no sources registered yet)\n")
	}

	b.WriteString("\n## RAW OBSERVATIONS (unreviewed source claims)\n")
	rawN := 0
	for _, o := range s.state.Observations {
		matched := s.regions.MatchPoint(o.Latitude, o.Longitude)
		ok := false
		for _, r := range matched {
			if strings.EqualFold(r.ID, regionID) || r.ID == "GERMANY" || r.ID == "BERLIN" {
				if strings.EqualFold(regionID, "GERMANY") || strings.EqualFold(r.ID, regionID) {
					ok = true
					break
				}
			}
		}
		if !ok {
			continue
		}
		dt := now.Sub(o.ObservedAt).Hours()
		if dt < 0 {
			dt = 0
		}
		if dt > hours {
			continue
		}
		b.WriteString(fmt.Sprintf("- [%s] src=%s — %s\n", o.ID, o.SourceID, safeTitle(o.RawText)))
		rawN++
	}
	if rawN == 0 {
		b.WriteString("- No raw observations in window for this region.\n")
	}

	b.WriteString("\n## CLASSIFIED EVENTS (INFERENCE — Assessment status=unverified unless reviewed)\n")
	if len(regionEvents) == 0 {
		b.WriteString("- No classified events in window.\n")
	}
	for _, ev := range regionEvents {
		b.WriteString(fmt.Sprintf("- %s | domain=%s sev=%s conf=%d%% | %s\n", ev.ID, ev.Domain, ev.Severity, ev.Confidence, safeTitle(ev.Title)))
	}

	b.WriteString("\n## Change vs prior window\n")
	b.WriteString(fmt.Sprintf("- Events in last %.0fh: %d\n", hours, len(regionEvents)))
	b.WriteString(fmt.Sprintf("- Events in prior %.0fh window: %d\n", hours, len(priorEvents)))
	if len(regionEvents) > len(priorEvents) {
		b.WriteString("- Delta: more activity than prior window (increase).\n")
	} else if len(regionEvents) < len(priorEvents) {
		b.WriteString("- Delta: less activity than prior window (decrease).\n")
	} else {
		b.WriteString("- Delta: similar volume to prior window.\n")
	}

	b.WriteString("\n## Evidence references\n")
	evN := 0
	for _, e := range s.state.Evidence {
		if evN >= 8 {
			break
		}
		b.WriteString(fmt.Sprintf("- %s status=%s src=%s — %s\n", e.ID, e.ValidationStatus, e.SourceID, safeTitle(e.Excerpt)))
		evN++
	}
	if evN == 0 {
		b.WriteString("- No evidence sealed yet.\n")
	}

	b.WriteString("\n## Regional risk (explainable)\n")
	if rs, ok := s.state.RiskScores[regionID]; ok {
		b.WriteString(fmt.Sprintf("OverallRisk=%.1f%% trend=%s conf=%d%% drivers=%v missing=%v freshness=%.0f%%\n",
			rs.OverallRisk, rs.Trend, rs.Confidence, rs.PrimaryDrivers, rs.MissingData, rs.DataFreshness))
	} else if rs, ok := s.state.RiskScores["GERMANY"]; ok && strings.EqualFold(regionID, "GERMANY") {
		b.WriteString(fmt.Sprintf("OverallRisk=%.1f%% trend=%s conf=%d%% drivers=%v missing=%v freshness=%.0f%%\n",
			rs.OverallRisk, rs.Trend, rs.Confidence, rs.PrimaryDrivers, rs.MissingData, rs.DataFreshness))
	} else {
		b.WriteString("No RiskScore for region yet.\n")
	}

	b.WriteString("\n## Uncertainties\n")
	b.WriteString("- Observations are raw; Assessments start as unverified.\n")
	b.WriteString("- Single-source items lack corroboration.\n")
	b.WriteString("- Missing multi-domain coverage may understate or overstate risk.\n")
	b.WriteString("- Map pins and chat answers use this same store snapshot.\n")
	return b.String()
}

// GetAlertRules returns a copy of stored alert rules.
func (s *Store) GetAlertRules() []AlertRule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make([]AlertRule, len(s.state.AlertRules))
	copy(cp, s.state.AlertRules)
	return cp
}
