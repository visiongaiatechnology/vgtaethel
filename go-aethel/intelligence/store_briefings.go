package intelligence

import (
	"fmt"
	"strings"
	"time"
)

// GenerateBrief is a basic report generator using the shared model data (for vertical + build out)
func (s *Store) GenerateBrief(regionID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var b strings.Builder
	b.WriteString("## Basic Brief for " + regionID + "\n\n")
	count := 0
	for _, ev := range s.state.Events {
		if ev.Latitude != 0 || ev.Longitude != 0 {
			b.WriteString("- " + ev.Title + ": " + ev.Summary + " (domain: " + ev.Domain + ")\n")
			count++
			if count > 5 {
				break
			}
		}
	}
	if count == 0 {
		b.WriteString("No recent geo events.\n")
	}
	return b.String()
}

// GenerateReport implements structured Lagebericht per spec (Executive Summary, Changes, Risks per dimension.
// Report types containing "personal" / "impact" route to PersonalImpact().
// Conflicts, Infra/Energy/Cyber, Watchlist impact, Uncertainties, Sources/Evidence, Recommendations as clearly labeled).
// Clearly separates:
// - Confirmed raw observations (raw text from source)
// - Derived inferences / classifications (Events, RiskScores with drivers)
// - Uncertainties explicitly listed.
func (s *Store) GenerateReport(reportType string) string {
	rt := strings.ToLower(strings.TrimSpace(reportType))
	if strings.Contains(rt, "personal") || strings.Contains(rt, "impact") {
		return s.PersonalImpact()
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var b strings.Builder
	now := time.Now().UTC()
	isNewsObservation := func(observation Observation) bool {
		return DetectNaturalHazard(observation.SourceID, observation.RawText, "") == ""
	}
	isNewsEvent := func(event Event) bool {
		return DetectNaturalHazard(event.SourceID, event.Title, event.Summary) == ""
	}
	isNewsAssessment := func(assessment Assessment) bool {
		return DetectNaturalHazard("", assessment.Statement, strings.Join(assessment.EvidenceIDs, " ")) == ""
	}
	isNewsRisk := func(risk RiskScore) bool {
		return DetectNaturalHazard("", strings.Join(risk.PrimaryDrivers, " "), strings.Join(risk.MissingData, " ")) == ""
	}
	newsObservations := 0
	newsEvents := 0
	newsAlerts := 0
	for _, observation := range s.state.Observations {
		if isNewsObservation(observation) {
			newsObservations++
		}
	}
	for _, event := range s.state.Events {
		if isNewsEvent(event) {
			newsEvents++
		}
	}
	for _, alert := range s.state.Alerts {
		if DetectNaturalHazard("", alert.Reason, alert.Region) == "" {
			newsAlerts++
		}
	}
	b.WriteString(fmt.Sprintf("# AETHEL %s\n\n", reportType))
	b.WriteString(fmt.Sprintf("Generated: %s (UTC)\n", now.Format(time.RFC3339)))
	b.WriteString("**SOVEREIGN LOCAL REPORT — NO EXTERNAL TRANSMISSION**\n\n")

	b.WriteString("## 1. Executive Summary\n")
	b.WriteString(fmt.Sprintf("Observations (raw): %d | Events (classified): %d | Regions tracked: %d | Active Alerts: %d\n\n",
		newsObservations, newsEvents, len(s.state.RiskScores), newsAlerts))

	// Layer separation (always visible in operator output)
	b.WriteString("## 1b. Layer separation (Observation vs Inference vs Verified)\n")
	b.WriteString("- **RAW OBSERVATIONS** (unreviewed claims captured from sources):\n")
	obsShown := 0
	for i := len(s.state.Observations) - 1; i >= 0 && obsShown < 5; i-- {
		o := s.state.Observations[i]
		if !isNewsObservation(o) {
			continue
		}
		b.WriteString(fmt.Sprintf("  - [%s] src=%s @ %.2f,%.2f — %s\n", o.ID, o.SourceID, o.Latitude, o.Longitude, safeTitle(o.RawText)))
		obsShown++
	}
	if obsShown == 0 {
		b.WriteString("  - (none)\n")
	}
	b.WriteString("- **INFERENCES / ASSESSMENTS** (rule-engine classification — status never auto-verified):\n")
	assessmentShown := 0
	for _, a := range s.state.Assessments {
		if assessmentShown >= 5 {
			break
		}
		if !isNewsAssessment(a) {
			continue
		}
		b.WriteString(fmt.Sprintf("  - [%s] status=%s conf=%d%% — %s (evidence: %v)\n", a.ID, a.Status, a.Confidence, a.Statement, a.EvidenceIDs))
		assessmentShown++
	}
	if assessmentShown == 0 {
		b.WriteString("  - (none)\n")
	}
	b.WriteString("- **VERIFIED FINDINGS**: none unless operator/evidence review sets Assessment.Status=verified.\n\n")

	// 2. Wichtigste Veränderungen
	b.WriteString("## 2. Wichtigste Veränderungen seit letztem Bericht (explicit 24h window + source quality)\n")
	recentCount := 0
	olderCount := 0
	for _, ev := range s.state.Events {
		if !isNewsEvent(ev) {
			continue
		}
		dt := now.Sub(ev.ObservedAt).Hours()
		if dt < 24 && dt >= 0 {
			recentCount++
			b.WriteString(fmt.Sprintf("- [NEW %s] %s (domain=%s, conf=%d%%, INFERENCE — unverified)\n", ev.ObservedAt.Format(time.RFC3339), safeTitle(ev.Summary), ev.Domain, ev.Confidence))
		} else if dt >= 24 {
			olderCount++
		}
	}
	b.WriteString(fmt.Sprintf("Summary: %d new classified events in last 24h, %d older for baseline.\n", recentCount, olderCount))
	if recentCount == 0 {
		b.WriteString("No significant changes in the last 24h window.\n")
	}
	b.WriteString("\n")

	// 3 Risk sections
	b.WriteString("## 3. Globale / Regionale Risikolage (multi-dimensional, erklärbar)\n")
	for id, rs := range s.state.RiskScores {
		if !isNewsRisk(rs) {
			continue
		}
		b.WriteString(fmt.Sprintf("**%s**: Overall=%.1f%% (trend=%s, conf=%d%%)\n", id, rs.OverallRisk, rs.Trend, rs.Confidence))
		b.WriteString(fmt.Sprintf("  Drivers: %v\n", rs.PrimaryDrivers))
		b.WriteString(fmt.Sprintf("  GeoPol=%.0f Conflict=%.0f Cyber=%.0f Infra=%.0f Econ=%.0f Energy=%.0f Supply=%.0f\n\n",
			rs.GeopoliticalRisk, rs.ConflictRisk, rs.CyberRisk, rs.InfrastructureRisk, rs.EconomicRisk, rs.EnergyRisk, rs.SupplyChainRisk))
	}
	if len(s.state.RiskScores) == 0 {
		b.WriteString("No regional risk scores computed yet.\n")
	}

	b.WriteString("## 4. Konflikte und Eskalationsindikatoren\n")
	conflictN := 0
	for _, ev := range s.state.Events {
		if !isNewsEvent(ev) {
			continue
		}
		if ev.Domain == "humanitarian" || ev.Severity == "high" {
			b.WriteString(fmt.Sprintf("- %s (sev=%s) @ %.1f,%.1f [INFERENCE]\n", safeTitle(ev.Title), ev.Severity, ev.Latitude, ev.Longitude))
			conflictN++
		}
	}
	if conflictN == 0 {
		b.WriteString("No high-severity/conflict-domain events in store.\n")
	}

	b.WriteString("\n## 5–10. Domain clusters (finance, energy/infra, cyber, supply, climate)\n")
	b.WriteString("(Derived from domain-tagged Events and dimension scores — all INFERENCE unless verified.)\n")
	for _, domain := range []string{"economic", "infrastructure", "cyber", "geo"} {
		n := 0
		for _, ev := range s.state.Events {
			if isNewsEvent(ev) && ev.Domain == domain {
				n++
			}
		}
		b.WriteString(fmt.Sprintf("- domain=%s event_count=%d\n", domain, n))
	}
	b.WriteString("\n")

	b.WriteString("## 11. Auswirkungen auf Operator-Watchlists (Personal Context + World State correlation)\n")
	impactCount := 0
	if len(s.state.Watchlists) > 0 {
		for _, wl := range s.state.Watchlists {
			b.WriteString(fmt.Sprintf("- Watchlist '%s' (regions: %v, keywords: %v)\n", wl.Name, wl.RegionIDs, wl.Keywords))
			for _, rid := range wl.RegionIDs {
				if rs, ok := s.state.RiskScores[rid]; ok {
					impactCount++
					b.WriteString(fmt.Sprintf("  → Current %s OverallRisk=%.1f%% (trend: %s). Primary drivers: %v.\n", rid, rs.OverallRisk, rs.Trend, rs.PrimaryDrivers))
					if rs.Trend == "up" && rs.OverallRisk > 40 {
						b.WriteString("     **HANDLUNGSBEDARF?** Rising risk on watched region. Review Evidence (recommendation, not fact).\n")
					}
				}
			}
		}
	}
	if impactCount == 0 {
		b.WriteString("No active watchlist-region overlaps with current RiskScores, or no Watchlists defined.\nUse intelligence_create_watchlist to link personal interests to regions.\n")
	}
	if s.state.Personal.OperatorID != "" {
		b.WriteString(fmt.Sprintf("Personal context last updated: %s. Risk tolerance: %s\n", s.state.Personal.LastUpdated.Format(time.RFC3339), s.state.Personal.RiskTolerance))
	}

	b.WriteString("\n## 12. Uncertainties / Unsicherheiten und Datenlücken\n")
	b.WriteString("- Raw Observations are unverified by definition (Assessment.Status starts as unverified).\n")
	b.WriteString("- Scores use defaults for missing signals; see MissingData per RiskScore.\n")
	b.WriteString("- No multi-source corroboration or operator verification yet.\n")
	b.WriteString("- Classifications are rule-engine inference, not confirmed facts.\n\n")

	b.WriteString("## 13. Quellen und Evidence\n")
	for i, src := range s.state.Sources {
		if i > 4 {
			break
		}
		if DetectNaturalHazard(src.ID, src.Name, src.SourceType) != "" {
			continue
		}
		b.WriteString(fmt.Sprintf("- %s (type=%s, trust=%d, fetched=%s)\n", src.ID, src.SourceType, src.TrustTier, src.FetchedAt.Format(time.RFC3339)))
	}
	for i, e := range s.state.Evidence {
		if i > 4 {
			break
		}
		if DetectNaturalHazard(e.SourceID, e.Excerpt, "") != "" {
			continue
		}
		b.WriteString(fmt.Sprintf("- Evidence %s src=%s status=%s coc=%s — %s\n", e.ID, e.SourceID, e.ValidationStatus, e.ChainOfCustodyID, safeTitle(e.Excerpt)))
	}
	b.WriteString(fmt.Sprintf("Raw news observations: %d | News events (classified): %d | Evidence: %d\n\n", newsObservations, newsEvents, len(s.state.Evidence)))

	b.WriteString("## 14. Empfohlene Beobachtungspunkte / Handlungsempfehlungen\n")
	b.WriteString("**Diese sind Empfehlungen, keine Fakten oder Anweisungen.**\n")
	b.WriteString("- Überwachen Regionen mit steigenden Risiko-Deltas oder Watchlist overlaps.\n")
	b.WriteString("- Prüfen Sie Primärquellen der Events mit hoher Confidence.\n")
	b.WriteString("- Erstellen Sie Alert Rules oder Watchlists für persönliche Projekte/Infrastruktur.\n\n")

	b.WriteString("---\n**Provenance note**: Alle Werte stammen aus IngestObservation (RSS→Observation raw → region+event) oder manuellem Operator-Input. Keine LLM-Erfindungen. Scores deterministisch via ScoringEngine (0.6*max + 0.4*avg, freshness decay). Observation (raw) strikt getrennt von Event/Assessment/Risk (Inference).\n")

	if s.bus != nil {
		s.bus.PublishEvent("briefing.generated", reportType, map[string]any{"sections": 14, "observations": newsObservations, "natural_hazards_excluded": true})
	}
	return b.String()
}

// DomainSummary builds a domain-filtered status from the shared Events + RiskScores.
func (s *Store) DomainSummary(domain string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dom := strings.ToLower(strings.TrimSpace(domain))
	matchDomain := func(evDomain string) bool {
		d := strings.ToLower(evDomain)
		switch dom {
		case "cyber":
			return d == "cyber"
		case "market", "economic":
			return d == "economic"
		case "conflict":
			return d == "humanitarian"
		case "infrastructure":
			return d == "infrastructure" || d == "general"
		default:
			return dom == "" || d == dom
		}
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("## %s summary (SharedIntelStore)\n", strings.ToUpper(dom)))
	n := 0
	for i := len(s.state.Events) - 1; i >= 0 && n < 12; i-- {
		ev := s.state.Events[i]
		if !matchDomain(ev.Domain) {
			continue
		}
		b.WriteString(fmt.Sprintf("- [INFERENCE] %s sev=%s conf=%d%% — %s\n", ev.ID, ev.Severity, ev.Confidence, safeTitle(ev.Title)))
		n++
	}
	if n == 0 {
		b.WriteString("- No classified events for this domain in the shared store.\n")
	}
	b.WriteString("\nRisk dimensions (derived analytical scores):\n")
	for id, rs := range s.state.RiskScores {
		switch dom {
		case "cyber":
			b.WriteString(fmt.Sprintf("- %s CyberRisk=%.1f Overall=%.1f\n", id, rs.CyberRisk, rs.OverallRisk))
		case "market", "economic":
			b.WriteString(fmt.Sprintf("- %s Econ=%.1f Financial=%.1f Overall=%.1f\n", id, rs.EconomicRisk, rs.FinancialRisk, rs.OverallRisk))
		case "conflict":
			b.WriteString(fmt.Sprintf("- %s Conflict=%.1f Overall=%.1f\n", id, rs.ConflictRisk, rs.OverallRisk))
		case "infrastructure":
			b.WriteString(fmt.Sprintf("- %s Infra=%.1f Energy=%.1f Overall=%.1f\n", id, rs.InfrastructureRisk, rs.EnergyRisk, rs.OverallRisk))
		default:
			b.WriteString(fmt.Sprintf("- %s Overall=%.1f\n", id, rs.OverallRisk))
		}
	}
	b.WriteString("\nUncertainties: domain tags are rule-engine inference; raw observations remain unverified.\n")
	return b.String()
}
