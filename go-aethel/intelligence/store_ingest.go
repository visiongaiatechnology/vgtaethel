package intelligence

import (
	"fmt"
	"strings"
	"time"
)

// IngestObservation implements the first vertical milestone pipeline:
// Observation (raw, from source) -> Region Detection -> Event Classification (inference layer) ->
// Evidence ref -> Risk recompute (with delta) -> Alert (if significant change) -> bus events + audit.
// Strict separation: Observation is raw/unchanged; Event carries classification; Risk/Alert are derived Assessments.
func (s *Store) IngestObservation(obs Observation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hasObservationLocked(obs.ID) {
		return
	}
	s.ingestObservationLocked(obs)
	if err := s.save(); err != nil {
		s.setupErr = err
	}
}

// ingestObservationLocked performs one observation ingest. The caller must hold
// the write lock; persistence is the caller's decision so a refresh cycle can
// ingest a whole batch under one lock and one write.
func (s *Store) ingestObservationLocked(obs Observation) {
	now := time.Now().UTC()
	if obs.FetchedAt.IsZero() {
		obs.FetchedAt = now
	}
	if obs.ObservedAt.IsZero() {
		obs.ObservedAt = obs.FetchedAt
	}
	if obs.ParserVersion == "" {
		obs.ParserVersion = "ingest-v2"
	}
	obs.RawSHA256 = contentSHA256(obs.RawText)
	obs.NormalizedSHA256 = contentSHA256(normalizeHashInput(obs.RawText))
	obs.ContentHash = obs.RawSHA256
	obs.InstructionFlags = DetectInstructionSignals(obs.RawText)
	obs.Quarantined = len(obs.InstructionFlags) > 0

	// Record raw observation (never mutate — Observation layer only)
	s.state.Observations = append(s.state.Observations, obs)
	s.indexObservationLocked(obs.ID)
	s.publish("observation.created", obs.ID, obs)
	document := SourceDocument{
		ID:               "doc-" + obs.ID,
		SourceID:         obs.SourceID,
		OriginalURL:      obs.OriginalURL,
		FinalURL:         obs.FinalURL,
		MIMEType:         obs.MIMEType,
		FetchedAt:        obs.FetchedAt,
		PublishedAt:      obs.PublishedAt,
		RawSHA256:        obs.RawSHA256,
		NormalizedSHA256: obs.NormalizedSHA256,
		SnapshotID:       obs.SnapshotID,
		ParserVersion:    obs.ParserVersion,
		ResponseHeaders:  obs.ResponseHeaders,
		InstructionFlags: append([]string(nil), obs.InstructionFlags...),
		Quarantined:      obs.Quarantined,
	}
	s.state.Documents = append(s.state.Documents, document)
	s.publish("document.created", document.ID, document)
	passage := Passage{
		ID: "passage-" + obs.ID, DocumentID: document.ID, Text: obs.RawText,
		StartOffset: 0, EndOffset: len([]rune(obs.RawText)),
	}
	s.state.Passages = append(s.state.Passages, passage)
	s.publish("passage.created", passage.ID, passage)

	// Content hash for provenance / multi-source corroboration (U6)
	contentHash := obs.RawSHA256
	// Update stored observation hash (already appended; fix last entry)

	// Register / upsert Source with fuller provenance fields
	src := Source{
		ID:                 obs.SourceID,
		Name:               obs.SourceID,
		URL:                obs.FinalURL,
		OriginalURL:        obs.OriginalURL,
		FinalURL:           obs.FinalURL,
		SourceType:         "rss",
		FetchedAt:          obs.FetchedAt,
		PublishedAt:        obs.PublishedAt,
		TrustTier:          2, // default community until configured
		AvailabilityStatus: "ok",
		ContentHash:        contentHash,
		ParserVersion:      obs.ParserVersion,
		Freshness:          100,
		PermissionStatus:   "local-approved",
	}
	found := false
	for i := range s.state.Sources {
		if s.state.Sources[i].ID == src.ID {
			s.state.Sources[i].FetchedAt = src.FetchedAt
			s.state.Sources[i].ContentHash = contentHash
			s.state.Sources[i].Freshness = 100
			s.state.Sources[i].AvailabilityStatus = "ok"
			found = true
			break
		}
	}
	if !found {
		s.state.Sources = append(s.state.Sources, src)
		s.publish("source.fetched", src.ID, src)
	}

	// Evidence reference (raw level — not sealed case evidence)
	captureScope := "excerpt"
	if obs.SnapshotID != "" {
		captureScope = "original"
	}
	evid := Evidence{
		ID:               "evid-" + obs.ID,
		SourceID:         obs.SourceID,
		Excerpt:          safeTitle(obs.RawText),
		SHA256:           contentHash,
		RawSHA256:        obs.RawSHA256,
		NormalizedSHA256: obs.NormalizedSHA256,
		HashAlgorithm:    "sha256",
		CollectedAt:      now,
		Sealed:           false,
		ValidationStatus: "pending",
		ChainOfCustodyID: "coc-" + obs.ID,
		SnapshotID:       obs.SnapshotID,
		CaptureScope:     captureScope,
	}
	custody := s.appendCustodyLocked(evid.ID, "evidence.created", "collector", "raw observation reference")
	evid.PreviousAuditHash = custody.PreviousHash
	evid.AuditHash = custody.EventHash
	s.state.Evidence = append(s.state.Evidence, evid)
	s.publish("evidence.created", evid.ID, evid)
	if obs.Quarantined {
		s.state.Audits = append(s.state.Audits, AuditEvent{
			At: now, Action: "observation.quarantined", Actor: "ingest-guard", Detail: obs.ID,
		})
		s.publish("observation.quarantined", obs.ID, map[string]any{"flags": obs.InstructionFlags})
		_ = s.save()
		return
	}

	// 1. Region Detection (deterministic polygon)
	matchedRegions := s.regions.MatchPoint(obs.Latitude, obs.Longitude)

	// 2. Event Classification + dedup (doppelte Meldungen zusammenführen per §19)
	// Deterministic similarity: title words overlap + geo proximity + time window
	domain := classifyDomain(obs.RawText, obs.Domain)
	severity := classifySeverity(obs.RawText)
	baseConf := 65
	if obs.Domain != "" && obs.Domain != "general" {
		baseConf = 75
	}

	// Factor source TrustTier for Quellenqualität (§19)
	trustMultiplier := 1.0
	for _, src := range s.state.Sources {
		if src.ID == obs.SourceID {
			switch src.TrustTier {
			case 1:
				trustMultiplier = 1.2
			case 3:
				trustMultiplier = 0.85
			}
			break
		}
	}
	conf := int(float64(baseConf) * trustMultiplier)
	if conf > 95 {
		conf = 95
	}

	candidate := Event{
		ID:         "ev_" + obs.ID,
		SourceID:   obs.SourceID,
		Title:      safeTitle(obs.RawText),
		Summary:    obs.RawText,
		Domain:     domain,
		Latitude:   obs.Latitude,
		Longitude:  obs.Longitude,
		Severity:   severity,
		Confidence: conf,
		ObservedAt: obs.ObservedAt,
	}

	// Dedup: skip if highly similar recent event exists (title overlap + geo < ~50km + < 6h)
	//
	// The scan walks the event history newest-first. Events are appended in
	// arrival order, so once an entry falls outside the 6h window every earlier
	// entry does too, and the scan stops. The iteration cap is a second bound for
	// the case where arrival order and observation time disagree.
	isDup := false
	dupEventID := ""
	for scanned, index := 0, len(s.state.Events)-1; index >= 0 && scanned < maxCorroborationScan; index, scanned = index-1, scanned+1 {
		existing := s.state.Events[index]
		dt := candidate.ObservedAt.Sub(existing.ObservedAt).Hours()
		if dt < 0 {
			dt = -dt
		}
		if dt > 6 {
			break
		}
		if titlesAreSimilar(candidate.Title, existing.Title) {
			dist := haversineDistance(candidate.Latitude, candidate.Longitude, existing.Latitude, existing.Longitude)
			if dist < 50.0 {
				isDup = true
				dupEventID = existing.ID
				break
			}
		}
	}

	if !isDup {
		s.state.Events = append(s.state.Events, candidate)
		s.publish("event.created", candidate.ID, candidate)
	}

	// Multi-source corroboration (U6): distinct sources on similar story (≥2) → Assessment corroborated
	// (still NOT operator-verified). Works even when second obs is geo-deduped against first event.
	assessStatus := "unverified"
	srcSet := map[string]bool{obs.SourceID: true}
	targetTitle := candidate.Title
	if isDup && dupEventID != "" {
		for _, existing := range s.state.Events {
			if existing.ID == dupEventID {
				targetTitle = existing.Title
				break
			}
		}
	}
	// The corroboration scan walks the observation history newest-first with a
	// hard iteration bound. Observation time comes from the source and is not
	// guaranteed to be ordered, so this scan cannot stop early on the recency
	// window the way the event scan does; the bound is what keeps ingest cost
	// independent of the installation's age.
	for scanned, index := 0, len(s.state.Observations)-1; index >= 0 && scanned < maxCorroborationScan; index, scanned = index-1, scanned+1 {
		o := s.state.Observations[index]
		if o.ID == obs.ID {
			continue
		}
		dt := obs.ObservedAt.Sub(o.ObservedAt).Hours()
		if dt < 0 {
			dt = -dt
		}
		if dt > 24 {
			continue
		}
		if titlesAreSimilar(targetTitle, safeTitle(o.RawText)) || titlesAreSimilar(obs.RawText, o.RawText) {
			srcSet[o.SourceID] = true
		}
	}
	if len(srcSet) >= 2 {
		assessStatus = "corroborated"
		conf += 5
		if conf > 95 {
			conf = 95
		}
		candidate.Confidence = conf
		if !isDup && len(s.state.Events) > 0 {
			last := len(s.state.Events) - 1
			if s.state.Events[last].ID == candidate.ID {
				s.state.Events[last].Confidence = conf
			}
		}
		// Upgrade existing assessment on the original event when this is a corroborating dup
		if isDup && dupEventID != "" {
			upgraded := false
			for i := range s.state.Assessments {
				if s.state.Assessments[i].ID == "assess-"+dupEventID || strings.Contains(s.state.Assessments[i].ID, dupEventID) {
					s.state.Assessments[i].Status = "corroborated"
					s.state.Assessments[i].Confidence = conf
					s.state.Assessments[i].EvidenceIDs = appendBoundedUnique(s.state.Assessments[i].EvidenceIDs, evid.ID, maxAssessmentEvidence)
					s.state.Assessments[i].Statement = fmt.Sprintf("Multi-source corroboration (sources=%d) for %s", len(srcSet), dupEventID)
					s.publish("assessment.updated", s.state.Assessments[i].ID, s.state.Assessments[i])
					upgraded = true
					break
				}
			}
			if !upgraded {
				// Create a corroboration assessment linked to the original event
				s.state.Assessments = append(s.state.Assessments, Assessment{
					ID: "assess-corr-" + obs.ID, Statement: fmt.Sprintf("Corroborating observation for %s (sources=%d)", dupEventID, len(srcSet)),
					Confidence: conf, EvidenceIDs: []string{evid.ID}, GeneratedBy: "rule-engine",
					CreatedAt: time.Now().UTC(), Status: "corroborated",
				})
			}
		}
	}

	// Assessment is inference, never treated as verified fact without operator/evidence review.
	// "corroborated" = multi-source agreement only — still not operator-verified.
	if !isDup {
		assess := Assessment{
			ID:          "assess-" + candidate.ID,
			Statement:   fmt.Sprintf("Classified as domain=%s severity=%s from raw observation (sources=%d)", domain, severity, len(srcSet)),
			Confidence:  conf,
			EvidenceIDs: []string{evid.ID},
			GeneratedBy: "rule-engine",
			CreatedAt:   time.Now().UTC(),
			Status:      assessStatus,
		}
		s.state.Assessments = append(s.state.Assessments, assess)
		s.publish("assessment.updated", assess.ID, assess)
	}

	// 3. Recalculate Risk for matched regions using full multi-dim scoring & publish deltas
	alertCreated := false
	for _, r := range matchedRegions {
		regionEvents := []Event{}
		for _, e := range s.state.Events {
			p := Point{Lon: e.Longitude, Lat: e.Latitude}
			for _, poly := range r.Polygons {
				if IsPointInPolygon(p, poly) {
					regionEvents = append(regionEvents, e)
					break
				}
			}
		}

		oldScore := s.state.RiskScores[r.ID]
		newScore := s.scoring.ComputeRiskScore(regionEvents, oldScore.LastUpdated)

		// Fill remaining spec dimensions with reasonable defaults + decay influence
		if newScore.DataFreshness == 0 {
			newScore.DataFreshness = 80.0
		}
		if newScore.InformationReliability == 0 {
			newScore.InformationReliability = float64(conf)
		}
		if newScore.EnergyRisk == 0 {
			newScore.EnergyRisk = newScore.InfrastructureRisk * 0.6
		}
		if newScore.SupplyChainRisk == 0 {
			newScore.SupplyChainRisk = newScore.EconomicRisk * 0.7
		}
		if newScore.ClimateRisk == 0 {
			newScore.ClimateRisk = 10.0 // low default unless signal
		}
		if newScore.PublicSafetyRisk == 0 {
			newScore.PublicSafetyRisk = newScore.ConflictRisk * 0.5
		}
		if newScore.FinancialRisk == 0 {
			newScore.FinancialRisk = newScore.EconomicRisk * 0.8
		}
		newScore.Confidence = conf
		if len(newScore.Trend) == 0 {
			if newScore.OverallRisk > oldScore.OverallRisk+5 {
				newScore.Trend = "up"
			} else if newScore.OverallRisk < oldScore.OverallRisk-5 {
				newScore.Trend = "down"
			} else {
				newScore.Trend = "stable"
			}
		}
		if len(newScore.MissingData) == 0 {
			newScore.MissingData = []string{"No primary sources for all dimensions"}
		}

		s.state.RiskScores[r.ID] = newScore

		delta := newScore.OverallRisk - oldScore.OverallRisk
		s.publish("risk.changed", r.ID, map[string]any{
			"region_id":   r.ID,
			"old_score":   oldScore.OverallRisk,
			"new_score":   newScore.OverallRisk,
			"delta":       delta,
			"drivers":     newScore.PrimaryDrivers,
			"last_update": newScore.LastUpdated,
		})

		// 4. Alert on significant risk delta — spam rules via AlertManager
		if (delta > 8.0 || newScore.OverallRisk > 55) && !alertCreated {
			now := time.Now().UTC()
			eventID := candidate.ID
			alertCand := Alert{
				ID:              "alert-" + eventID + "-" + r.ID,
				Severity:        severity,
				Confidence:      conf,
				Region:          r.ID,
				AffectedDomains: []string{domain},
				EvidenceIDs:     []string{evid.ID},
				Reason:          fmt.Sprintf("Risk delta %.1f for %s (now %.1f%%). Primary: %v", delta, r.Name, newScore.OverallRisk, newScore.PrimaryDrivers),
				EscalationState: "new",
			}
			srcSet := map[string]bool{obs.SourceID: true}
			mgr := NewAlertManager()
			if created := mgr.CreateAlert(alertCand, s.state.Alerts, len(srcSet)); created != nil {
				al := *created
				if al.Reason == "" {
					al.Reason = alertCand.Reason
				}
				s.state.Alerts = append(s.state.Alerts, al)
				s.publish("alert.created", al.ID, al)
				alertCreated = true
				s.state.Identity.LastWarnedAt = now
				s.state.Identity.PendingAlertIDs = appendPending(s.state.Identity.PendingAlertIDs, al.ID, 20)
				s.state.Audits = append(s.state.Audits, AuditEvent{
					At: now, Action: "alert.created", Actor: "system",
					Detail: "Auto-alert from IngestObservation delta for " + r.ID + " event=" + eventID,
				})
			}
		}
	}

	// Always append basic audit for ingestion
	s.state.Audits = append(s.state.Audits, AuditEvent{
		At: time.Now().UTC(), Action: "observation.ingested", Actor: "ingest",
		Detail: fmt.Sprintf("Obs %s -> Event %s , regions=%d", obs.ID, candidate.ID, len(matchedRegions)),
	})
	s.evaluateSearchMonitorsLocked(time.Now().UTC())
	// Persistence is deliberately left to the caller: IngestObservation writes
	// once per item, IngestObservationsBatch writes once per refresh cycle. A save
	// inside this helper would double the write cost of every single ingest.
}
