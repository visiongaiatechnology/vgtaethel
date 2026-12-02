package intelligence

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"go-aethel/security"
)

func (s *IntelligenceStore) CreateCase(title, purpose string) (IntelligenceCase, error) {
	return s.CreateCaseWithID("", title, purpose)
}

// CreateCaseWithID opens a root case. When id is empty a new id is generated.
// Mirrors into SharedIntelStore under the SAME id (U5 case graph alignment).
func (s *IntelligenceStore) CreateCaseWithID(id, title, purpose string) (IntelligenceCase, error) {
	title = strings.TrimSpace(title)
	purpose = strings.TrimSpace(purpose)
	if title == "" || purpose == "" {
		return IntelligenceCase{}, errors.New("title and purpose are required")
	}
	if s.canonical != nil {
		created, err := s.canonical.CreateCaseWithID(id, title, purpose)
		if err != nil {
			return IntelligenceCase{}, err
		}
		result := compatibilityCase(created)
		s.publishCompatibility("case.created", result.ID)
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if strings.TrimSpace(id) == "" {
		id = intelID("case")
	} else {
		id = strings.TrimSpace(id)
		for _, existing := range s.data.Cases {
			if existing.ID == id {
				return IntelligenceCase{}, errors.New("case id already exists")
			}
		}
	}
	c := IntelligenceCase{
		ID: id, Title: title, Purpose: purpose, Classification: "operator-controlled", Status: "open",
		CreatedAt: now, Evidence: []IntelligenceEvidence{}, Entities: []IntelligenceEntity{},
		Relations: []IntelligenceRelation{}, ReIDRequests: []IntelligenceReIDRequest{},
		Audit: []IntelligenceAuditEntry{{At: now, Action: "case.created", Actor: "operator", Detail: "Case opened with stated purpose."}},
	}
	s.data.Cases = append(s.data.Cases, c)
	s.data.Revision++
	if err := s.commitLocked("case.created", c.ID); err != nil {
		return IntelligenceCase{}, err
	}
	// U5: same case id in SharedIntelStore (shell for chat/map linkage; graph authority remains root UI)
	if SharedIntelStore != nil {
		_, _ = SharedIntelStore.CreateCaseWithID(c.ID, title, purpose)
	}
	return c, nil
}

// DeleteCase removes a case and all nested evidence/entities/relations (local-first, audited).
func (s *IntelligenceStore) DeleteCase(caseID string) error {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return errors.New("case id required")
	}
	if s.canonical != nil {
		if err := s.canonical.DeleteCase(caseID); err != nil {
			return err
		}
		s.publishCompatibility("case.deleted", caseID)
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, c := range s.data.Cases {
		if c.ID == caseID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("case not found")
	}
	s.data.Cases = append(s.data.Cases[:idx], s.data.Cases[idx+1:]...)
	s.data.Revision++
	return s.commitLocked("case.deleted", caseID)
}

func (s *IntelligenceStore) ProposeEvent(event IntelligenceEvent) error {
	event.Title = strings.TrimSpace(event.Title)
	event.Source = strings.TrimSpace(event.Source)
	if event.Title == "" || event.Source == "" {
		return errors.New("event title and source are required")
	}
	if event.Confidence < 0 || event.Confidence > 100 || event.Latitude < -90 || event.Latitude > 90 || event.Longitude < -180 || event.Longitude > 180 {
		return errors.New("event coordinates or confidence are invalid")
	}
	if event.ID == "" {
		event.ID = intelID("obs")
	}
	if event.ObservedAt.IsZero() {
		event.ObservedAt = time.Now().UTC()
	}
	event.Status = "proposed"
	if s.canonical != nil {
		snapshot := s.canonical.GetSnapshot()
		for _, observation := range snapshot.Observations {
			if observation.ID == event.ID || (observation.SourceID == event.Source && strings.EqualFold(observation.FinalURL, event.SourceURL) && strings.EqualFold(safeTitle(observation.RawText), event.Title)) {
				return ErrDuplicateObservation
			}
		}
		s.canonical.IngestObservation(Observation{ID: event.ID, SourceID: event.Source, RawText: strings.TrimSpace(event.Title + " " + event.Summary), ObservedAt: event.ObservedAt, Latitude: event.Latitude, Longitude: event.Longitude, Domain: "general", OriginalURL: event.SourceURL, FinalURL: event.SourceURL, FetchedAt: time.Now().UTC(), PublishedAt: event.ObservedAt, ParserVersion: "compatibility-adapter-v2"})
		s.publishCompatibility("observation.proposed", event.ID)
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// 1. Strict duplicate check first (exact match of Source, SourceURL, and Title)
	for _, existing := range s.data.Events {
		if strings.EqualFold(existing.Source, event.Source) &&
			strings.EqualFold(strings.TrimSpace(existing.SourceURL), strings.TrimSpace(event.SourceURL)) &&
			strings.EqualFold(existing.Title, event.Title) {
			return ErrDuplicateObservation
		}
	}

	// 2. Semantic clustering check next (overlapping updates from same source/URL)
	for idx, existing := range s.data.Events {
		timeDiff := event.ObservedAt.Sub(existing.ObservedAt)
		if timeDiff < 0 {
			timeDiff = -timeDiff
		}

		if timeDiff < 30*time.Minute {
			sameURL := event.SourceURL != "" && strings.EqualFold(strings.TrimSpace(event.SourceURL), strings.TrimSpace(existing.SourceURL))
			sameSource := strings.EqualFold(event.Source, existing.Source)

			if sameURL || (sameSource && (titlesAreSimilar(event.Title, existing.Title) || strings.EqualFold(event.Title, existing.Title))) {
				dist := haversineDistance(event.Latitude, event.Longitude, existing.Latitude, existing.Longitude)
				if dist < 50.0 {
					log.Printf("[Intelligence] Clustered incoming event '%s' into existing event '%s' (dist: %.2f km)", event.Title, existing.Title, dist)
					if event.Confidence > existing.Confidence {
						s.data.Events[idx].Confidence = event.Confidence
					}
					if !strings.Contains(existing.Source, event.Source) {
						s.data.Events[idx].Source = existing.Source + ", " + event.Source
					}
					s.data.Revision++
					_ = s.saveLocked()
					return nil // Clustered, do not add duplicate event
				}
			}
		}
	}

	s.data.Events = append(s.data.Events, event)
	sort.Slice(s.data.Events, func(i, j int) bool { return s.data.Events[i].ObservedAt.After(s.data.Events[j].ObservedAt) })
	s.data.Revision++
	if err := s.commitLocked("observation.proposed", event.ID); err != nil {
		return err
	}
	if s.bus != nil && intelligenceAlertEligible(event) {
		s.bus.PublishGlobalWatchAlert(IntelligenceAlert{
			EventID: event.ID, Title: event.Title, Severity: event.Severity, Confidence: event.Confidence,
			Reason: "confidence and severity threshold reached", ObservedAt: event.ObservedAt,
		}, s.data.Revision)
	}
	return nil
}

func intelligenceAlertEligible(event IntelligenceEvent) bool {
	return event.Confidence >= 75 && (event.Severity == "high" || event.Severity == "medium")
}

// CaseTimeline returns chronological audit + evidence + entity events for a case.
func (s *IntelligenceStore) CaseTimeline(caseID string) (string, error) {
	d := s.Snapshot()
	for _, c := range d.Cases {
		if c.ID != caseID {
			continue
		}
		var b strings.Builder
		b.WriteString("# Case Timeline: " + c.Title + "\n\n")
		b.WriteString("CaseID: " + c.ID + " · purpose: " + c.Purpose + "\n\n")
		// Merge audit + evidence collection + entities into a sorted narrative
		type row struct {
			at   time.Time
			line string
		}
		rows := make([]row, 0, len(c.Audit)+len(c.Evidence)+len(c.Entities))
		for _, a := range c.Audit {
			rows = append(rows, row{a.At, fmt.Sprintf("[%s] AUDIT %s by %s — %s", a.At.Format(time.RFC3339), a.Action, a.Actor, a.Detail)})
		}
		for _, e := range c.Evidence {
			srcEv := e.SourceEventID
			if srcEv != "" {
				srcEv = " source_event_id=" + srcEv
			}
			rows = append(rows, row{e.CollectedAt, fmt.Sprintf("[%s] EVIDENCE %s status=%s sealed=%v sha=%s%s — %s",
				e.CollectedAt.Format(time.RFC3339), e.ID, e.ValidationStatus, e.Sealed, e.SHA256, srcEv, e.Excerpt)})
		}
		for _, ent := range c.Entities {
			rows = append(rows, row{c.CreatedAt, fmt.Sprintf("[%s] ENTITY %s kind=%s conf=%d%% — %s",
				c.CreatedAt.Format(time.RFC3339), ent.ID, ent.Kind, ent.Confidence, ent.Label)})
		}
		for i := 0; i < len(rows); i++ {
			for j := i + 1; j < len(rows); j++ {
				if rows[j].at.Before(rows[i].at) {
					rows[i], rows[j] = rows[j], rows[i]
				}
			}
		}
		if len(rows) == 0 {
			b.WriteString("(empty timeline)\n")
		}
		for _, r := range rows {
			b.WriteString("- " + r.line + "\n")
		}
		b.WriteString("\n## Relations\n")
		if len(c.Relations) == 0 {
			b.WriteString("- (none)\n")
		}
		for _, rel := range c.Relations {
			b.WriteString(fmt.Sprintf("- %s — %s → %s [evidence=%s conf=%d%%]\n", rel.From, rel.Type, rel.To, rel.EvidenceID, rel.Confidence))
		}
		return b.String(), nil
	}
	return "", errors.New("case not found")
}

func sharedIntelTokens(a, b string) []string {
	set := map[string]bool{}
	for _, v := range strings.Fields(strings.ToLower(a)) {
		v = strings.Trim(v, ".,:;!?()[]\"'")
		if len(v) > 4 {
			set[v] = true
		}
	}
	out := []string{}
	for _, v := range strings.Fields(strings.ToLower(b)) {
		v = strings.Trim(v, ".,:;!?()[]\"'")
		if set[v] && len(v) > 4 {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

func minIntel(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (s *IntelligenceStore) AddEntity(caseID, label, kind string, confidence int) (IntelligenceEntity, error) {
	label, kind = strings.TrimSpace(label), strings.ToLower(strings.TrimSpace(kind))
	if label == "" || (kind != "person" && kind != "organisation" && kind != "location" && kind != "asset" && kind != "event") || confidence < 0 || confidence > 100 {
		return IntelligenceEntity{}, errors.New("entity fields are invalid")
	}
	if s.canonical != nil {
		display := label
		if kind == "person" {
			alias, err := casePseudonym(caseID, label)
			if err != nil {
				return IntelligenceEntity{}, err
			}
			display = alias
		}
		entity := IntelligenceEntity{ID: intelID("ent"), Label: display, Kind: kind, Confidence: confidence}
		if err := s.canonical.AddCaseEntity(caseID, entity.ID, entity.Label, entity.Kind, entity.Confidence); err != nil {
			return IntelligenceEntity{}, err
		}
		s.publishCompatibility("entity.added", entity.ID)
		return entity, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ci := range s.data.Cases {
		if s.data.Cases[ci].ID == caseID {
			display := label
			if kind == "person" {
				alias, err := casePseudonym(caseID, label)
				if err != nil {
					return IntelligenceEntity{}, err
				}
				display = alias
			}
			entity := IntelligenceEntity{ID: intelID("ent"), Label: display, Kind: kind, Confidence: confidence}
			s.data.Cases[ci].Entities = append(s.data.Cases[ci].Entities, entity)
			s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{
				At: time.Now().UTC(), Action: "entity.added", Actor: "operator", Detail: entity.ID + " kind=" + kind,
			})
			s.data.Revision++
			if err := s.commitLocked("entity.added", entity.ID); err != nil {
				return IntelligenceEntity{}, err
			}
			if SharedIntelStore != nil {
				_ = SharedIntelStore.AddCaseEntity(caseID, entity.ID, entity.Label, entity.Kind, entity.Confidence)
			}
			return entity, nil
		}
	}
	return IntelligenceEntity{}, errors.New("case not found")
}

func (s *IntelligenceStore) LinkEntities(caseID, from, to, relation, evidenceID string, confidence int) (IntelligenceRelation, error) {
	if strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" || strings.TrimSpace(relation) == "" || strings.TrimSpace(evidenceID) == "" || confidence < 0 || confidence > 100 {
		return IntelligenceRelation{}, errors.New("relationship fields are invalid")
	}
	if s.canonical != nil {
		result := IntelligenceRelation{From: from, To: to, Type: strings.TrimSpace(relation), EvidenceID: evidenceID, Confidence: confidence}
		if err := s.canonical.LinkCaseRelation(caseID, from, to, result.Type, evidenceID, confidence); err != nil {
			return IntelligenceRelation{}, err
		}
		s.publishCompatibility("relationship.added", caseID)
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ci := range s.data.Cases {
		if s.data.Cases[ci].ID != caseID {
			continue
		}
		foundFrom, foundTo, foundEvidence := false, false, false
		for _, e := range s.data.Cases[ci].Entities {
			foundFrom = foundFrom || e.ID == from
			foundTo = foundTo || e.ID == to
		}
		for _, e := range s.data.Cases[ci].Evidence {
			foundEvidence = foundEvidence || e.ID == evidenceID
		}
		if !foundFrom || !foundTo || !foundEvidence {
			return IntelligenceRelation{}, errors.New("relationship must reference case-local entities and sealed evidence")
		}
		rel := IntelligenceRelation{From: from, To: to, Type: strings.TrimSpace(relation), EvidenceID: evidenceID, Confidence: confidence}
		s.data.Cases[ci].Relations = append(s.data.Cases[ci].Relations, rel)
		s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{
			At: time.Now().UTC(), Action: "relationship.added", Actor: "operator", Detail: from + "→" + to,
		})
		s.data.Revision++
		if err := s.commitLocked("relationship.added", caseID); err != nil {
			return IntelligenceRelation{}, err
		}
		if SharedIntelStore != nil {
			_ = SharedIntelStore.LinkCaseRelation(caseID, from, to, rel.Type, evidenceID, confidence)
		}
		return rel, nil
	}
	return IntelligenceRelation{}, errors.New("case not found")
}

func casePseudonym(caseID, identifier string) (string, error) {
	secret, err := deriveCaseSecret(caseID)
	if err != nil {
		return "", err
	}
	return pseudonymEntity(secret, identifier), nil
}

// deriveCaseSecret derives a stable case-scoped secret from platform-protected
// key material. No repository constant participates in the pseudonym key.
func deriveCaseSecret(caseID string) ([]byte, error) {
	if strings.TrimSpace(caseID) == "" {
		return nil, errors.New("case id is required")
	}
	master, err := security.GetSecretKey()
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte(caseID))
	return mac.Sum(nil)[:32], nil
}
