package intelligence

import (
	"errors"
	"strings"
	"time"
)

func (s *IntelligenceStore) ReIDStatus(caseID string) (map[string]any, error) {
	if s.canonical != nil {
		return s.canonical.ReIDStatus(caseID)
	}
	d := s.Snapshot()
	for _, c := range d.Cases {
		if c.ID != caseID {
			continue
		}
		// Expire unlocks past ExpiresAt (lazy)
		s.expireReIDLocked(caseID)
		d = s.Snapshot()
		for _, c2 := range d.Cases {
			if c2.ID != caseID {
				continue
			}
			active := []IntelligenceReIDRequest{}
			for _, r := range c2.ReIDRequests {
				active = append(active, r)
			}
			unlocked := false
			var unlockUntil time.Time
			for _, r := range active {
				if r.Unlocked && r.Status == "unlocked" && time.Now().UTC().Before(r.ExpiresAt) {
					unlocked = true
					unlockUntil = r.ExpiresAt
				}
			}
			return map[string]any{
				"case_id": caseID,
				// Raw PII recovery is never possible — not stored.
				"reidentification":  "not_eligible",
				"reason":            "Aethel stores only case-scoped HMAC aliases for person entities; raw identities are not retained. Dual-approval unlock only expands alias metadata visibility for a time-bound window.",
				"entities":          len(c2.Entities),
				"request_count":     len(active),
				"requests":          active,
				"alias_unlock":      unlocked,
				"unlock_expires_at": unlockUntil,
			}, nil
		}
	}
	return nil, errors.New("case not found")
}

// expireReIDLocked marks expired unlocks (best-effort; may acquire lock).
func (s *IntelligenceStore) expireReIDLocked(caseID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for ci := range s.data.Cases {
		if s.data.Cases[ci].ID != caseID {
			continue
		}
		changed := false
		for ri := range s.data.Cases[ci].ReIDRequests {
			r := &s.data.Cases[ci].ReIDRequests[ri]
			if (r.Status == "unlocked" || r.Unlocked) && now.After(r.ExpiresAt) {
				r.Status = "expired"
				r.Unlocked = false
				changed = true
				s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{
					At: now, Action: "reid.expired", Actor: "system", Detail: r.ID,
				})
			}
		}
		if changed {
			s.data.Revision++
			_ = s.commitLocked("reid.expired", caseID)
		}
		return
	}
}

// RequestReID records a dual-approval Re-ID workflow entry (does not recover raw PII).
func (s *IntelligenceStore) RequestReID(caseID, purpose, actor string) (IntelligenceReIDRequest, error) {
	if s.canonical != nil {
		request, err := s.canonical.RequestReID(caseID, purpose, actor)
		if err == nil {
			s.publishCompatibility("reid.requested", request.ID)
		}
		return request, err
	}
	purpose = strings.TrimSpace(purpose)
	actor = strings.TrimSpace(actor)
	if purpose == "" || len(purpose) < 10 {
		return IntelligenceReIDRequest{}, errors.New("purpose required (min 10 chars)")
	}
	if actor == "" {
		actor = "operator"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ci := range s.data.Cases {
		if s.data.Cases[ci].ID != caseID {
			continue
		}
		now := time.Now().UTC()
		req := IntelligenceReIDRequest{
			ID: intelID("reid"), Purpose: purpose, RequestedBy: actor,
			RequestedAt: now, ExpiresAt: now.Add(24 * time.Hour), Status: "requested", Unlocked: false,
		}
		s.data.Cases[ci].ReIDRequests = append(s.data.Cases[ci].ReIDRequests, req)
		s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{
			At: now, Action: "reid.requested", Actor: actor, Detail: req.ID + " " + purpose,
		})
		s.data.Revision++
		return req, s.commitLocked("reid.requested", req.ID)
	}
	return IntelligenceReIDRequest{}, errors.New("case not found")
}

// ApproveReID applies first or second approval. Second approval unlocks alias metadata for 30 minutes.
// First and second approver must differ (dual-control).
func (s *IntelligenceStore) ApproveReID(caseID, requestID, approver string) (IntelligenceReIDRequest, error) {
	if s.canonical != nil {
		request, err := s.canonical.ApproveReID(caseID, requestID, approver)
		if err == nil {
			s.publishCompatibility("reid."+request.Status, request.ID)
		}
		return request, err
	}
	approver = strings.TrimSpace(approver)
	if approver == "" {
		return IntelligenceReIDRequest{}, errors.New("approver required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ci := range s.data.Cases {
		if s.data.Cases[ci].ID != caseID {
			continue
		}
		for ri := range s.data.Cases[ci].ReIDRequests {
			r := &s.data.Cases[ci].ReIDRequests[ri]
			if r.ID != requestID {
				continue
			}
			now := time.Now().UTC()
			if r.Status == "expired" || r.Status == "denied" {
				return IntelligenceReIDRequest{}, errors.New("request is closed")
			}
			if r.Status == "requested" {
				r.FirstApprover = approver
				r.Status = "approved_once"
				s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{
					At: now, Action: "reid.approved_once", Actor: approver, Detail: r.ID,
				})
				s.data.Revision++
				return *r, s.commitLocked("reid.approved_once", r.ID)
			}
			if r.Status == "approved_once" {
				if strings.EqualFold(r.FirstApprover, approver) {
					return IntelligenceReIDRequest{}, errors.New("second approver must differ from first (dual-control)")
				}
				r.SecondApprover = approver
				r.Status = "unlocked"
				r.Unlocked = true
				r.ExpiresAt = now.Add(30 * time.Minute)
				s.data.Cases[ci].Audit = append(s.data.Cases[ci].Audit, IntelligenceAuditEntry{
					At: now, Action: "reid.unlocked", Actor: approver, Detail: r.ID + " window=30m alias-metadata-only",
				})
				s.data.Revision++
				return *r, s.commitLocked("reid.unlocked", r.ID)
			}
			if r.Status == "unlocked" {
				return *r, nil
			}
			return IntelligenceReIDRequest{}, errors.New("request not approvable in current state")
		}
		return IntelligenceReIDRequest{}, errors.New("reid request not found")
	}
	return IntelligenceReIDRequest{}, errors.New("case not found")
}
