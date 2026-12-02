package intelligence

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
)

// AddWatchlist stores an operator watchlist for personal↔world correlation.
func (s *Store) AddWatchlist(name string, regionIDs []string, keywords []string) Watchlist {
	s.mu.Lock()
	defer s.mu.Unlock()
	wl := Watchlist{ID: "wl-" + fmt.Sprintf("%d", time.Now().UnixNano()), Name: name, RegionIDs: regionIDs, Keywords: keywords}
	s.state.Watchlists = append(s.state.Watchlists, wl)
	s.bus.PublishEvent("watchlist.created", wl.ID, wl)
	_ = s.save()
	return wl
}

// AddAlertRule persists an operator alert rule on the shared model (no fake success).
func (s *Store) AddAlertRule(regionID, minSeverity string, minOverall float64) AlertRule {
	s.mu.Lock()
	defer s.mu.Unlock()
	sev := strings.ToLower(strings.TrimSpace(minSeverity))
	if sev != "low" && sev != "medium" && sev != "high" {
		sev = "medium"
	}
	if minOverall < 0 {
		minOverall = 0
	}
	if minOverall > 100 {
		minOverall = 100
	}
	now := time.Now().UTC()
	rule := AlertRule{
		ID:             "rule-" + fmt.Sprintf("%d", now.UnixNano()),
		RegionID:       strings.ToUpper(strings.TrimSpace(regionID)),
		MinSeverity:    sev,
		MinOverallRisk: minOverall,
		Enabled:        true,
		CreatedAt:      now,
		CreatedBy:      "operator",
	}
	s.state.AlertRules = append(s.state.AlertRules, rule)
	s.state.Audits = append(s.state.Audits, AuditEvent{
		At: now, Action: "alert_rule.created", Actor: "operator",
		Detail: fmt.Sprintf("%s sev=%s min=%.0f", rule.RegionID, rule.MinSeverity, rule.MinOverallRisk),
	})
	if s.bus != nil {
		s.bus.PublishEvent("alert.rule.created", rule.ID, rule)
	}
	_ = s.save()
	return rule
}

// CreateCase opens an isolated OSINT case in the shared store (not personal memory).
func (s *Store) CreateCase(title, purpose string) (Case, error) {
	return s.CreateCaseWithID("", title, purpose)
}

// CreateCaseWithID opens/mirrors a case under a fixed ID (U5 dual-store alignment with root).
func (s *Store) CreateCaseWithID(id, title, purpose string) (Case, error) {
	title = strings.TrimSpace(title)
	purpose = strings.TrimSpace(purpose)
	if title == "" || purpose == "" {
		return Case{}, fmt.Errorf("title and purpose are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if strings.TrimSpace(id) == "" {
		id = "case-" + fmt.Sprintf("%d", now.UnixNano())
	} else {
		id = strings.TrimSpace(id)
		for _, existing := range s.state.Cases {
			if existing.ID == id {
				// Idempotent mirror — already present with same id
				return existing, nil
			}
		}
	}
	c := Case{
		ID:             id,
		Title:          title,
		Purpose:        purpose,
		Classification: "operator-controlled",
		Status:         "open",
		CreatedAt:      now,
		AllowedSources: []string{},
		Evidence:       []Evidence{},
		Entities:       []Entity{},
		Relations:      []Relation{},
		ReIDRequests:   []IntelligenceReIDRequest{},
		Audit: []AuditEvent{{
			At: now, Action: "case.created", Actor: "operator",
			Detail: "Case opened with stated purpose (isolated from personal memory).",
		}},
	}
	s.state.Cases = append(s.state.Cases, c)
	s.state.Audits = append(s.state.Audits, AuditEvent{
		At: now, Action: "case.created", Actor: "operator", Detail: c.ID + " " + purpose,
	})
	if s.bus != nil {
		s.bus.PublishEvent("case.updated", c.ID, c)
	}
	_ = s.save()
	return c, nil
}

// AddCaseEntity mirrors a root-case entity into the shared case shell (same case id).
func (s *Store) AddCaseEntity(caseID, entityID, label, kind string, confidence int) error {
	label = strings.TrimSpace(label)
	kind = strings.ToLower(strings.TrimSpace(kind))
	if entityID == "" || label == "" || confidence < 0 || confidence > 100 {
		return fmt.Errorf("entity fields are invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Cases {
		if s.state.Cases[i].ID != caseID {
			continue
		}
		for _, e := range s.state.Cases[i].Entities {
			if e.ID == entityID {
				return nil
			}
		}
		s.state.Cases[i].Entities = append(s.state.Cases[i].Entities, Entity{
			ID: entityID, Label: label, Kind: kind, Confidence: confidence,
		})
		s.state.Audits = append(s.state.Audits, AuditEvent{
			At: time.Now().UTC(), Action: "entity.added", Actor: "operator", Detail: entityID + " case=" + caseID,
		})
		_ = s.save()
		return nil
	}
	return fmt.Errorf("case not found")
}

// LinkCaseRelation mirrors a root relation into the shared case shell.
func (s *Store) LinkCaseRelation(caseID, from, to, relType, evidenceID string, confidence int) error {
	if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" || strings.TrimSpace(relType) == "" || strings.TrimSpace(evidenceID) == "" || confidence < 0 || confidence > 100 {
		return fmt.Errorf("relationship fields are invalid")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Cases {
		if s.state.Cases[i].ID != caseID {
			continue
		}
		fromFound, toFound, evidenceFound := false, false, false
		for _, entity := range s.state.Cases[i].Entities {
			fromFound = fromFound || entity.ID == from
			toFound = toFound || entity.ID == to
		}
		for _, evidence := range s.state.Cases[i].Evidence {
			evidenceFound = evidenceFound || evidence.ID == evidenceID
		}
		if !fromFound || !toFound || !evidenceFound {
			return fmt.Errorf("relationship must reference case-local entities and sealed evidence")
		}
		for _, existing := range s.state.Cases[i].Relations {
			if existing.FromEntity == from && existing.ToEntity == to && existing.RelationType == relType && len(existing.EvidenceIDs) == 1 && existing.EvidenceIDs[0] == evidenceID {
				return nil
			}
		}
		s.state.Cases[i].Relations = append(s.state.Cases[i].Relations, Relation{
			FromEntity: from, ToEntity: to, RelationType: relType,
			EvidenceIDs: []string{evidenceID}, Confidence: confidence, ValidFrom: time.Now().UTC(),
		})
		_ = s.save()
		return nil
	}
	return fmt.Errorf("case not found")
}

func (s *Store) MigrationApplied(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, exists := s.state.Migrations[id]
	return exists
}

func (s *Store) MarkMigration(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Migrations == nil {
		s.state.Migrations = make(map[string]time.Time)
	}
	s.state.Migrations[id] = time.Now().UTC()
	return s.save()
}

func (s *Store) SetEvaluation(evaluation NeuralCoreEvaluation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Evaluation = evaluation
	return s.save()
}

func (s *Store) ValidateCaseEvidence(caseID, evidenceID, operator, decision string) (Evidence, error) {
	if decision != "verified" && decision != "disputed" && decision != "rejected" {
		return Evidence{}, fmt.Errorf("validation decision is invalid")
	}
	if strings.TrimSpace(operator) == "" {
		operator = "operator"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for caseIndex := range s.state.Cases {
		if s.state.Cases[caseIndex].ID != caseID {
			continue
		}
		for evidenceIndex := range s.state.Cases[caseIndex].Evidence {
			evidence := &s.state.Cases[caseIndex].Evidence[evidenceIndex]
			if evidence.ID != evidenceID {
				continue
			}
			evidence.ValidationStatus = decision
			custody := s.appendCustodyLocked(evidenceID, "evidence."+decision, operator, caseID)
			evidence.PreviousAuditHash = custody.PreviousHash
			evidence.AuditHash = custody.EventHash
			s.state.Cases[caseIndex].Audit = append(s.state.Cases[caseIndex].Audit, AuditEvent{At: custody.At, Action: "evidence." + decision, Actor: operator, Detail: evidenceID})
			for worldIndex := range s.state.Evidence {
				if s.state.Evidence[worldIndex].ID == evidenceID {
					s.state.Evidence[worldIndex] = *evidence
				}
			}
			if err := s.save(); err != nil {
				return Evidence{}, err
			}
			s.publish("evidence."+decision, evidenceID, *evidence)
			return *evidence, nil
		}
		return Evidence{}, fmt.Errorf("evidence not found")
	}
	return Evidence{}, fmt.Errorf("case not found")
}

// SealCaseEvidence adds sealed evidence into the shared case graph (same id as root).
func (s *Store) SealCaseEvidence(caseID, evidenceID, sourceID, url, excerpt, sha256hex, sourceEventID string) (Evidence, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Cases {
		if s.state.Cases[i].ID != caseID {
			continue
		}
		for _, existing := range s.state.Cases[i].Evidence {
			if existing.ID == evidenceID {
				return existing, nil
			}
		}
		now := time.Now().UTC()
		if evidenceID == "" {
			evidenceID = "case-evid-" + fmt.Sprintf("%d", now.UnixNano())
		}
		if len(sha256hex) != sha256.Size*2 {
			sha256hex = contentSHA256(excerpt)
		}
		e := Evidence{
			ID: evidenceID, CaseID: caseID, SourceID: sourceID, URL: url, Excerpt: excerpt,
			SHA256: sha256hex, RawSHA256: sha256hex, HashAlgorithm: "sha256", CollectedAt: now, Sealed: true, ValidationStatus: "pending",
			ChainOfCustodyID: "coc-" + evidenceID,
			CaptureScope:     "excerpt",
		}
		worldEvidenceIndex := -1
		for index := range s.state.Evidence {
			if s.state.Evidence[index].ID != evidenceID {
				continue
			}
			worldEvidenceIndex = index
			source := s.state.Evidence[index]
			e.RawSHA256 = firstNonEmpty(source.RawSHA256, e.RawSHA256)
			e.NormalizedSHA256 = source.NormalizedSHA256
			e.SnapshotID = source.SnapshotID
			e.SnapshotPath = source.SnapshotPath
			e.CaptureScope = firstNonEmpty(source.CaptureScope, e.CaptureScope)
			if source.SHA256 != "" {
				e.SHA256 = source.SHA256
			}
			break
		}
		custody := s.appendCustodyLocked(evidenceID, "evidence.sealed", "operator", caseID)
		e.PreviousAuditHash = custody.PreviousHash
		e.AuditHash = custody.EventHash
		s.state.Cases[i].Evidence = append(s.state.Cases[i].Evidence, e)
		// Promote an existing world evidence reference in place; do not create a
		// second object with the same identifier and divergent provenance.
		if worldEvidenceIndex >= 0 {
			s.state.Evidence[worldEvidenceIndex] = e
		} else {
			s.state.Evidence = append(s.state.Evidence, e)
		}
		detail := evidenceID
		if sourceEventID != "" {
			detail += " source_event_id=" + sourceEventID
			s.state.Cases[i].Audit = append(s.state.Cases[i].Audit, AuditEvent{
				At: now, Action: "event.promoted", Actor: "operator", Detail: "source_event_id=" + sourceEventID + " evidence_id=" + evidenceID,
			})
		}
		s.state.Cases[i].Audit = append(s.state.Cases[i].Audit, AuditEvent{
			At: now, Action: "evidence.sealed", Actor: "operator", Detail: detail,
		})
		s.state.Audits = append(s.state.Audits, AuditEvent{At: now, Action: "evidence.sealed", Actor: "operator", Detail: caseID + " " + evidenceID})
		if s.bus != nil {
			s.bus.PublishEvent("evidence.sealed", evidenceID, e)
		}
		_ = s.save()
		return e, nil
	}
	return Evidence{}, fmt.Errorf("case not found")
}

// GetCase returns a shared case by id (copy).
func (s *Store) GetCase(caseID string) (Case, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.state.Cases {
		if c.ID == caseID {
			return c, true
		}
	}
	return Case{}, false
}

// ListCases returns shared case shells (title/purpose/counts).
func (s *Store) ListCases() []Case {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Case, len(s.state.Cases))
	copy(out, s.state.Cases)
	return out
}

// DeleteCase removes a shared-store case by ID (audited).
func (s *Store) DeleteCase(caseID string) error {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return fmt.Errorf("case id required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, c := range s.state.Cases {
		if c.ID == caseID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("case not found")
	}
	s.state.Cases = append(s.state.Cases[:idx], s.state.Cases[idx+1:]...)
	now := time.Now().UTC()
	s.state.Audits = append(s.state.Audits, AuditEvent{
		At: now, Action: "case.deleted", Actor: "operator", Detail: caseID,
	})
	if s.bus != nil {
		s.bus.PublishEvent("case.updated", caseID, map[string]any{"deleted": true})
	}
	return s.save()
}
