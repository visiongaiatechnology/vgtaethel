package intelligence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

func (s *IntelligenceStore) SealEvidence(caseID, source, url, excerpt, operator string) (IntelligenceEvidence, error) {
	return s.SealEvidenceWithEvent(caseID, source, url, excerpt, operator, "")
}

// SealEvidenceWithEvent seals evidence and optionally records promote provenance (source_event_id) in audit.
func (s *IntelligenceStore) SealEvidenceWithEvent(caseID, source, url, excerpt, operator, sourceEventID string) (IntelligenceEvidence, error) {
	if s.canonical != nil {
		body := []byte(strings.TrimSpace(source) + "\n" + strings.TrimSpace(url) + "\n" + strings.TrimSpace(excerpt))
		if len(body) == 0 {
			return IntelligenceEvidence{}, errors.New("evidence content is required")
		}
		digest := sha256.Sum256(body)
		evidenceID := intelID("ev")
		sealed, err := s.canonical.SealCaseEvidence(caseID, evidenceID, source, url, excerpt, hex.EncodeToString(digest[:]), strings.TrimSpace(sourceEventID))
		if err != nil {
			return IntelligenceEvidence{}, err
		}
		result := compatibilityEvidence(sealed)
		s.publishCompatibility("evidence.sealed", result.ID)
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ci := range s.data.Cases {
		if s.data.Cases[ci].ID == caseID {
			b := []byte(strings.TrimSpace(source) + "\n" + strings.TrimSpace(url) + "\n" + strings.TrimSpace(excerpt))
			if len(b) == 0 {
				return IntelligenceEvidence{}, errors.New("evidence content is required")
			}
			sum := sha256.Sum256(b)
			sourceEventID = strings.TrimSpace(sourceEventID)
			e := IntelligenceEvidence{
				ID: intelID("ev"), CaseID: caseID, Source: source, URL: url, Excerpt: excerpt,
				SHA256: hex.EncodeToString(sum[:]), CollectedAt: time.Now().UTC(), Sealed: true,
				ValidationStatus: "pending", SourceEventID: sourceEventID,
			}
			s.data.Cases[ci].Evidence = append(s.data.Cases[ci].Evidence, e)
			detail := e.ID
			if sourceEventID != "" {
				detail = e.ID + " source_event_id=" + sourceEventID
				s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{
					At: time.Now().UTC(), Action: "event.promoted", Actor: operator, Detail: "source_event_id=" + sourceEventID + " evidence_id=" + e.ID,
				})
			}
			s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{At: time.Now().UTC(), Action: "evidence.sealed", Actor: operator, Detail: detail})
			s.data.Revision++
			if err := s.commitLocked("evidence.sealed", e.ID); err != nil {
				return IntelligenceEvidence{}, err
			}
			// U5/U6: shared case graph gets the same sealed evidence (authority alignment)
			if SharedIntelStore != nil {
				_, _ = SharedIntelStore.SealCaseEvidence(caseID, e.ID, source, url, excerpt, e.SHA256, sourceEventID)
			}
			return e, nil
		}
	}
	return IntelligenceEvidence{}, errors.New("case not found")
}

func (s *IntelligenceStore) ValidateEvidence(caseID, evidenceID, operator, decision string) (IntelligenceEvidence, error) {
	if decision != "verified" && decision != "disputed" && decision != "rejected" {
		return IntelligenceEvidence{}, errors.New("validation decision is invalid")
	}
	if s.canonical != nil {
		validated, err := s.canonical.ValidateCaseEvidence(caseID, evidenceID, operator, decision)
		if err != nil {
			return IntelligenceEvidence{}, err
		}
		result := compatibilityEvidence(validated)
		s.publishCompatibility("evidence."+decision, evidenceID)
		return result, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ci := range s.data.Cases {
		if s.data.Cases[ci].ID != caseID {
			continue
		}
		for ei := range s.data.Cases[ci].Evidence {
			e := &s.data.Cases[ci].Evidence[ei]
			if e.ID != evidenceID {
				continue
			}
			e.ValidationStatus = decision
			e.ValidatedBy = operator
			s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{At: time.Now().UTC(), Action: "evidence." + decision, Actor: operator, Detail: evidenceID})
			s.data.Revision++
			return *e, s.commitLocked("evidence."+decision, evidenceID)
		}
		return IntelligenceEvidence{}, errors.New("evidence not found")
	}
	return IntelligenceEvidence{}, errors.New("case not found")
}

func (s *IntelligenceStore) Correlations() []IntelligenceCorrelation {
	d := s.Snapshot()
	out := []IntelligenceCorrelation{}
	for i := 0; i < len(d.Events); i++ {
		for j := i + 1; j < len(d.Events); j++ {
			shared := sharedIntelTokens(d.Events[i].Title, d.Events[j].Title)
			if len(shared) < 2 {
				continue
			}
			out = append(out, IntelligenceCorrelation{EventIDs: []string{d.Events[i].ID, d.Events[j].ID}, Label: strings.Join(shared[:minIntel(3, len(shared))], " / "), Strength: minIntel(100, len(shared)*25+d.Events[i].Confidence/4+d.Events[j].Confidence/4), Reason: "shared normalized headline terms"})
		}
	}
	return out
}

func (s *IntelligenceStore) Alerts() []IntelligenceAlert {
	d := s.Snapshot()
	out := []IntelligenceAlert{}
	for _, event := range d.Events {
		if intelligenceAlertEligible(event) {
			out = append(out, IntelligenceAlert{EventID: event.ID, Title: event.Title, Severity: event.Severity, Confidence: event.Confidence, Reason: "confidence and severity threshold reached", ObservedAt: event.ObservedAt})
		}
	}
	return out
}
