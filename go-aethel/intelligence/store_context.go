package intelligence

import (
	"fmt"
	"strings"
	"time"

	"go-aethel/security"
)

// StartProactiveLoop runs EvaluateAlertRules on an interval (local-only, no external I/O).
func (s *Store) StartProactiveLoop(interval time.Duration) {
	if interval < 30*time.Second {
		interval = 2 * time.Minute
	}
	go security.ProtectBackgroundWorker("intelligence.proactive_loop", func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for range t.C {
			security.ProtectBackgroundTask("intelligence.evaluate_alert_rules", func() {
				_ = s.EvaluateAlertRules()
			})
		}
	})
}

// SourceHealth returns simple health for registered sources (used by skill)
func (s *Store) SourceHealth() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h := map[string]any{"total_sources": len(s.state.Sources), "last_fetch": ""}
	if len(s.state.Sources) > 0 {
		h["last_fetch"] = s.state.Sources[len(s.state.Sources)-1].FetchedAt.Format(time.RFC3339)
		h["trust_summary"] = "default tier 2 (local approved)"
	}
	h["status"] = "healthy-local"
	return h
}

// LiveNexusContext is the authoritative chat/world-event context from the UNIFIED store only.
// Criterion 1: no parallel chat truth. Criterion 2: RAW / INFERENCE / VERIFIED labels always visible.
func (s *Store) LiveNexusContext(limit int) string {
	return s.LiveNexusContextWithin(limit, 24)
}

// LiveNexusContextWithin applies a strict event-time window. Missing, future
// and stale timestamps never enter a "latest" intelligence answer.
func (s *Store) LiveNexusContextWithin(limit int, hours float64) string {
	return s.liveNexusContextWithin(limit, hours, false)
}

// LiveNaturalHazardsContextWithin is isolated from the ordinary news context
// and is exposed only through an explicit natural-hazards tool.
func (s *Store) LiveNaturalHazardsContextWithin(limit int, hours float64) string {
	return s.liveNexusContextWithin(limit, hours, true)
}

func (s *Store) liveNexusContextWithin(limit int, hours float64, naturalHazardsOnly bool) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit < 1 {
		limit = 1
	}
	if limit > 20 {
		limit = 20
	}
	if hours < 1 || hours > 720 {
		hours = 24
	}
	now := time.Now().UTC()
	cutoff := now.Add(-time.Duration(hours * float64(time.Hour)))
	inWindow := func(timestamp time.Time) bool {
		return !timestamp.IsZero() && !timestamp.Before(cutoff) && !timestamp.After(now.Add(10*time.Minute))
	}
	include := func(source, title, summary string) bool {
		isHazard := DetectNaturalHazard(source, title, summary) != ""
		if naturalHazardsOnly {
			return isHazard
		}
		return !isHazard
	}
	windowObservations := 0
	windowEvents := 0
	windowAssessments := 0
	windowAlerts := 0
	windowRisks := 0
	for _, observation := range s.state.Observations {
		if inWindow(observation.ObservedAt) && include(observation.SourceID, observation.RawText, "") {
			windowObservations++
		}
	}
	for _, event := range s.state.Events {
		if inWindow(event.ObservedAt) && include(event.SourceID, event.Title, event.Summary) {
			windowEvents++
		}
	}
	for _, assessment := range s.state.Assessments {
		if inWindow(assessment.CreatedAt) && include("", assessment.Statement, strings.Join(assessment.EvidenceIDs, " ")) {
			windowAssessments++
		}
	}
	for _, alert := range s.state.Alerts {
		if !alert.Acknowledged && inWindow(alert.CreatedAt) && include("", alert.Reason, alert.Region) {
			windowAlerts++
		}
	}
	for _, risk := range s.state.RiskScores {
		if inWindow(risk.LastUpdated) && include("", strings.Join(risk.PrimaryDrivers, " "), strings.Join(risk.MissingData, " ")) {
			windowRisks++
		}
	}
	var b strings.Builder
	if naturalHazardsOnly {
		b.WriteString("UNIFIED NATURAL HAZARDS CONTEXT (explicit operator request; SharedIntelStore only)\n")
	} else {
		b.WriteString("UNIFIED NEWS INTELLIGENCE CONTEXT (natural hazards excluded; SharedIntelStore only)\n")
	}
	b.WriteString("Layers: RAW OBSERVATION | INFERENCE (unverified classification) | VERIFIED FINDING (operator/evidence only)\n")
	b.WriteString(fmt.Sprintf("Strict event-time window: %.0fh | generated_at=%s\n", hours, now.Format(time.RFC3339)))
	b.WriteString(fmt.Sprintf("Registered sources: %d | Window raw observations: %d | Window classified events: %d | Window assessments: %d | Active window alerts: %d | Fresh risk regions: %d\n\n",
		len(s.state.Sources), windowObservations, windowEvents, windowAssessments, windowAlerts, windowRisks))

	b.WriteString("## RAW OBSERVATIONS (unreviewed claims captured from sources)\n")
	rawN := 0
	for i := len(s.state.Observations) - 1; i >= 0 && rawN < limit; i-- {
		o := s.state.Observations[i]
		if !inWindow(o.ObservedAt) || !include(o.SourceID, o.RawText, "") {
			continue
		}
		b.WriteString(fmt.Sprintf("- [RAW][%s] src=%s @ %.2f,%.2f — %s\n", o.ID, o.SourceID, o.Latitude, o.Longitude, safeTitle(o.RawText)))
		rawN++
	}
	if rawN == 0 {
		b.WriteString("- (none)\n")
	}

	b.WriteString("\n## INFERENCE / CLASSIFIED EVENTS (Assessment status=unverified unless reviewed)\n")
	evN := 0
	for i := len(s.state.Events) - 1; i >= 0 && evN < limit; i-- {
		e := s.state.Events[i]
		if !inWindow(e.ObservedAt) || !include(e.SourceID, e.Title, e.Summary) {
			continue
		}
		b.WriteString(fmt.Sprintf("- [INFERENCE][%s] domain=%s sev=%s conf=%d%% — %s\n", e.ID, e.Domain, e.Severity, e.Confidence, safeTitle(e.Title)))
		evN++
	}
	if evN == 0 {
		b.WriteString("- (none)\n")
	}

	b.WriteString("\n## ASSESSMENTS (explicit status — never auto-verified from LLM plausibility)\n")
	asN := 0
	for i := len(s.state.Assessments) - 1; i >= 0 && asN < limit; i-- {
		a := s.state.Assessments[i]
		if !inWindow(a.CreatedAt) || !include("", a.Statement, strings.Join(a.EvidenceIDs, " ")) {
			continue
		}
		b.WriteString(fmt.Sprintf("- [ASSESSMENT][%s] status=%s conf=%d%% evidence=%v — %s\n", a.ID, a.Status, a.Confidence, a.EvidenceIDs, a.Statement))
		asN++
	}
	if asN == 0 {
		b.WriteString("- (none)\n")
	}

	b.WriteString("\n## VERIFIED FINDINGS\n")
	verifiedN := 0
	for _, a := range s.state.Assessments {
		if inWindow(a.CreatedAt) && include("", a.Statement, strings.Join(a.EvidenceIDs, " ")) && (a.Status == "verified" || a.Status == "corroborated") {
			b.WriteString(fmt.Sprintf("- [VERIFIED][%s] status=%s — %s\n", a.ID, a.Status, a.Statement))
			verifiedN++
		}
	}
	if verifiedN == 0 {
		b.WriteString("- none (operator/evidence review required; source claims and classifications remain unreviewed)\n")
	}

	b.WriteString("\n## ACTIVE ALERTS\n")
	alN := 0
	for i := len(s.state.Alerts) - 1; i >= 0 && alN < limit; i-- {
		a := s.state.Alerts[i]
		if a.Acknowledged || !inWindow(a.CreatedAt) || !include("", a.Reason, a.Region) {
			continue
		}
		b.WriteString(fmt.Sprintf("- [ALERT][%s] region=%s sev=%s conf=%d%% — %s\n", a.ID, a.Region, a.Severity, a.Confidence, safeTitle(a.Reason)))
		alN++
	}
	if alN == 0 {
		b.WriteString("- (none active)\n")
	}

	b.WriteString("\n## RISK SNAPSHOT (derived scores — inference, explain via intelligence_explain_score)\n")
	rsN := 0
	for id, rs := range s.state.RiskScores {
		if rsN >= 6 {
			break
		}
		if !inWindow(rs.LastUpdated) || !include("", strings.Join(rs.PrimaryDrivers, " "), strings.Join(rs.MissingData, " ")) {
			continue
		}
		b.WriteString(fmt.Sprintf("- [RISK][%s] overall=%.1f%% trend=%s drivers=%v missing=%v\n", id, rs.OverallRisk, rs.Trend, rs.PrimaryDrivers, rs.MissingData))
		rsN++
	}
	if rsN == 0 {
		b.WriteString("- (no regional scores yet)\n")
	}

	b.WriteString("\n## SOURCES (registry)\n")
	sourceN := 0
	for _, src := range s.state.Sources {
		if sourceN >= limit {
			break
		}
		if !include(src.ID, src.Name, src.SourceType) {
			continue
		}
		b.WriteString(fmt.Sprintf("- [SOURCE][%s] type=%s trust_tier=%d status=%s\n", src.ID, src.SourceType, src.TrustTier, src.AvailabilityStatus))
		sourceN++
	}
	if sourceN == 0 {
		b.WriteString("- (none)\n")
	}

	b.WriteString("\n**Provenance:** All rows come from SharedIntelStore (RSS→Observation→Ingest). News and natural hazards use isolated contexts. Do not invent sources or treat INFERENCE as VERIFIED.\n")
	return b.String()
}
