package intelligence

import (
	"fmt"
	"strings"
	"time"
)

// GetTimeline returns events in reverse chrono order (timeline view per spec).
func (s *Store) GetTimeline(limit int) []Event {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := len(s.state.Events)
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]Event, 0, limit)
	for i := n - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.state.Events[i])
	}
	return out
}

// EvaluateAlertRules evaluates stored AlertRules and rising-risk watchlists against RiskScores.
// All creates go through AlertManager (cooldown / min-confidence / dedup).
func (s *Store) EvaluateAlertRules() []Alert {
	s.mu.Lock()
	defer s.mu.Unlock()
	var triggered []Alert
	now := time.Now().UTC()
	mgr := NewAlertManager()

	// Operator-defined rules (persisted via AddAlertRule)
	for _, rule := range s.state.AlertRules {
		if !rule.Enabled || rule.RegionID == "" {
			continue
		}
		rs, ok := s.state.RiskScores[rule.RegionID]
		if !ok {
			continue
		}
		if rs.OverallRisk < rule.MinOverallRisk {
			continue
		}
		// Severity gate: high requires elevated overall
		if rule.MinSeverity == "high" && rs.OverallRisk < 55 {
			continue
		}
		conf := rs.Confidence
		if conf < 1 {
			conf = int(rs.OverallRisk)
		}
		if conf > 100 {
			conf = 100
		}
		sev := rule.MinSeverity
		if sev == "" {
			sev = "medium"
		}
		candidate := Alert{
			ID:              "rule-alert-" + rule.ID + "-" + now.Format("150405"),
			Severity:        sev,
			Confidence:      conf,
			Region:          rule.RegionID,
			AffectedDomains: []string{"alert_rule"},
			Reason:          fmt.Sprintf("AlertRule %s: OverallRisk %.1f >= %.0f (sev=%s)", rule.ID, rs.OverallRisk, rule.MinOverallRisk, sev),
			EscalationState: "new",
		}
		if created := mgr.CreateAlert(candidate, s.state.Alerts, 1); created != nil {
			al := *created
			triggered = append(triggered, al)
			s.state.Alerts = append(s.state.Alerts, al)
			s.state.Identity.LastWarnedAt = now
			s.state.Identity.PendingAlertIDs = appendPending(s.state.Identity.PendingAlertIDs, al.ID, 20)
			if s.bus != nil {
				s.bus.PublishEvent("alert.created", al.ID, al)
			}
		}
	}

	// Watchlist rising-risk correlation
	for rid, rs := range s.state.RiskScores {
		if rs.Trend != "up" || rs.OverallRisk <= 45 {
			continue
		}
		for _, wl := range s.state.Watchlists {
			for _, wr := range wl.RegionIDs {
				if !strings.EqualFold(wr, rid) {
					continue
				}
				conf := rs.Confidence
				if conf < 1 {
					conf = int(rs.OverallRisk)
				}
				if conf > 100 {
					conf = 100
				}
				candidate := Alert{
					ID:              "wl-alert-" + rid + "-" + now.Format("150405"),
					Severity:        "medium",
					Confidence:      conf,
					Region:          rid,
					AffectedDomains: []string{"watchlist"},
					Reason:          "Rising risk on personal watchlist region " + rid,
					EscalationState: "new",
				}
				if created := mgr.CreateAlert(candidate, s.state.Alerts, 1); created != nil {
					al := *created
					triggered = append(triggered, al)
					s.state.Alerts = append(s.state.Alerts, al)
					s.state.Identity.LastWarnedAt = now
					s.state.Identity.PendingAlertIDs = appendPending(s.state.Identity.PendingAlertIDs, al.ID, 20)
					if s.bus != nil {
						s.bus.PublishEvent("alert.created", al.ID, al)
					}
				}
			}
		}
	}
	_ = s.save()
	return triggered
}

// SetPersonalContext wires the Personal Context Model (operator-declared) into the shared World State store for correlation.
func (s *Store) SetPersonalContext(pc PersonalContext) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pc.LastUpdated = time.Now().UTC()
	s.state.Personal = pc
	if s.bus != nil {
		s.bus.PublishEvent("personal.updated", pc.OperatorID, pc)
	}
	_ = s.save()
}

// GetPersonalContext returns a copy of the operator-declared personal context (opt-in trust class).
func (s *Store) GetPersonalContext() PersonalContext {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.Personal
}

// PersonalImpact builds an opt-in correlation of PersonalContext + Watchlists + RiskScores + Events.
// Recommendations are labeled; no invented world facts.
func (s *Store) PersonalImpact() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var b strings.Builder
	b.WriteString("# Personal Impact Brief (SharedIntelStore)\n\n")
	b.WriteString("**Empfehlungen ≠ Fakten.** Korrelation nur aus Operator-deklariertem Personal Context + World State.\n\n")
	pc := s.state.Personal
	if pc.OperatorID == "" && len(pc.Interests) == 0 && len(pc.Goals) == 0 && len(pc.PreferredRegions) == 0 && len(s.state.Watchlists) == 0 {
		b.WriteString("Kein Personal Context / keine Watchlists. Sync via intelligence_sync_personal oder UI.\n")
		return b.String()
	}
	b.WriteString("## Personal Context\n")
	if pc.OperatorID != "" {
		b.WriteString("- Operator: " + pc.OperatorID + "\n")
	}
	if len(pc.Interests) > 0 {
		b.WriteString("- Interessen: " + strings.Join(pc.Interests, ", ") + "\n")
	}
	if len(pc.Goals) > 0 {
		b.WriteString("- Ziele: " + strings.Join(pc.Goals, ", ") + "\n")
	}
	if len(pc.Projects) > 0 {
		b.WriteString("- Projekte: " + strings.Join(pc.Projects, ", ") + "\n")
	}
	if len(pc.PreferredRegions) > 0 {
		b.WriteString("- Bevorzugte Regionen: " + strings.Join(pc.PreferredRegions, ", ") + "\n")
	}
	b.WriteString(fmt.Sprintf("- Risk tolerance: %s · updated: %s\n\n", pc.RiskTolerance, pc.LastUpdated.Format(time.RFC3339)))

	b.WriteString("## Watchlist × Regional Risk\n")
	hits := 0
	for _, wl := range s.state.Watchlists {
		b.WriteString(fmt.Sprintf("- Watchlist **%s** regions=%v keywords=%v\n", wl.Name, wl.RegionIDs, wl.Keywords))
		for _, rid := range wl.RegionIDs {
			key := normalizeRegionKey(rid)
			if rs, ok := s.state.RiskScores[key]; ok {
				hits++
				b.WriteString(fmt.Sprintf("  → %s Overall=%.1f%% trend=%s drivers=%v\n", key, rs.OverallRisk, rs.Trend, rs.PrimaryDrivers))
				if rs.Trend == "up" && rs.OverallRisk > 40 {
					b.WriteString("     **EMPFEHLUNG (nicht Fakt):** Lage prüfen, Evidence ansehen, ggf. Alert-Rule schärfen.\n")
				}
			}
		}
	}
	for _, rid := range pc.PreferredRegions {
		key := normalizeRegionKey(rid)
		if rs, ok := s.state.RiskScores[key]; ok {
			hits++
			b.WriteString(fmt.Sprintf("- Preferred region **%s**: Overall=%.1f%% trend=%s\n", key, rs.OverallRisk, rs.Trend))
		}
	}
	if hits == 0 {
		b.WriteString("Keine Überlappung Watchlist/PreferredRegions mit berechneten RiskScores.\n")
	}

	b.WriteString("\n## Keyword hits in recent Events (INFERENCE only)\n")
	keys := append([]string{}, pc.Interests...)
	keys = append(keys, pc.Goals...)
	keys = append(keys, pc.Projects...)
	for _, wl := range s.state.Watchlists {
		keys = append(keys, wl.Keywords...)
	}
	matchN := 0
	for i := len(s.state.Events) - 1; i >= 0 && matchN < 8; i-- {
		ev := s.state.Events[i]
		blob := strings.ToLower(ev.Title + " " + ev.Summary)
		for _, k := range keys {
			k = strings.ToLower(strings.TrimSpace(k))
			if len(k) < 3 {
				continue
			}
			if strings.Contains(blob, k) {
				b.WriteString(fmt.Sprintf("- [INFERENCE] keyword=%q event=%s conf=%d%% — %s\n", k, ev.ID, ev.Confidence, safeTitle(ev.Title)))
				matchN++
				break
			}
		}
	}
	if matchN == 0 {
		b.WriteString("- Keine Keyword-Treffer in aktuellen Events.\n")
	}

	b.WriteString("\n## Uncertainties\n")
	b.WriteString("- Keyword-Matches sind heuristisch, keine kausale Beweiskette.\n")
	b.WriteString("- RiskScores sind abgeleitet; Observations bleiben unverified.\n")
	b.WriteString("- Keine automatische Case-Vermischung mit persönlicher Erinnerung.\n")
	return b.String()
}
