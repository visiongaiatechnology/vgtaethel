package intelligence

import (
	"fmt"
	"strings"
	"time"
)

// RecordAgentAction appends a skill-execution audit row (U7 continuity).
func (s *Store) RecordAgentAction(skill, argsJSON, result, approvedBy, status string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if len(argsJSON) > 2000 {
		argsJSON = argsJSON[:2000] + "…"
	}
	if len(result) > 2000 {
		result = result[:2000] + "…"
	}
	a := AgentAction{
		ID: "act-" + fmt.Sprintf("%d", now.UnixNano()), Skill: skill, Args: argsJSON, Result: result,
		ApprovedBy: approvedBy, ExecutedAt: now, Status: status,
	}
	s.state.AgentActions = append(s.state.AgentActions, a)
	// Cap history
	if len(s.state.AgentActions) > 200 {
		s.state.AgentActions = s.state.AgentActions[len(s.state.AgentActions)-200:]
	}
	s.state.Audits = append(s.state.Audits, AuditEvent{
		At: now, Action: "agent.action", Actor: "system", Detail: skill + " status=" + status,
	})
	_ = s.save()
}

// IdentitySnapshot returns technical continuity fields (not consciousness).
func (s *Store) IdentitySnapshot() IdentityProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id := s.state.Identity
	if id.Name == "" {
		id.Name = "AETHEL"
	}
	if id.Version == "" {
		id.Version = "unified-1"
	}
	return id
}

// SetAssessmentStatus lets the operator mark an assessment verified/disputed/rejected/corroborated.
func (s *Store) SetAssessmentStatus(assessID, status, reviewer string) error {
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case "verified", "disputed", "rejected", "corroborated", "unverified", "hypothesis":
	default:
		return fmt.Errorf("invalid assessment status")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Assessments {
		if s.state.Assessments[i].ID != assessID {
			continue
		}
		s.state.Assessments[i].Status = status
		s.state.Assessments[i].ReviewedBy = strings.TrimSpace(reviewer)
		if s.state.Assessments[i].ReviewedBy == "" {
			s.state.Assessments[i].ReviewedBy = "operator"
		}
		s.state.Audits = append(s.state.Audits, AuditEvent{
			At: time.Now().UTC(), Action: "assessment." + status, Actor: s.state.Assessments[i].ReviewedBy, Detail: assessID,
		})
		if s.bus != nil {
			s.bus.PublishEvent("assessment.updated", assessID, s.state.Assessments[i])
		}
		_ = s.save()
		return nil
	}
	return fmt.Errorf("assessment not found")
}

// UpsertSource registers or updates a source with full provenance fields (U6).
func (s *Store) UpsertSource(src Source) Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if src.FetchedAt.IsZero() {
		src.FetchedAt = now
	}
	if src.AvailabilityStatus == "" {
		src.AvailabilityStatus = "ok"
	}
	if src.TrustTier < 1 || src.TrustTier > 3 {
		src.TrustTier = 2
	}
	for i := range s.state.Sources {
		if s.state.Sources[i].ID == src.ID {
			// Preserve higher trust if already set lower tier number
			if s.state.Sources[i].TrustTier > 0 && s.state.Sources[i].TrustTier < src.TrustTier {
				src.TrustTier = s.state.Sources[i].TrustTier
			}
			s.state.Sources[i] = src
			_ = s.save()
			return src
		}
	}
	s.state.Sources = append(s.state.Sources, src)
	_ = s.save()
	return src
}
