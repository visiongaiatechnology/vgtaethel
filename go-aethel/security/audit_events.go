package security

// Durable audit records for privileged security-lifecycle events.
//
// WHY THIS FILE EXISTS (FIND-007 / VGT-071): issuing or revoking a permission
// lease and changing the security mode are privilege-boundary changes. They were
// only written to the in-memory kernel log (kernel_log.go: max 50 entries, no
// hash, no persistence), so a caller of the local API could widen its own
// permissions without leaving a durable trace. The hash-chained, sealed trail in
// audit_log.go exists for exactly this kind of record; the events below use the
// same append path, so they are covered by the same chain verification, rotation
// and fail-closed tamper detection as tool decisions.
//
// CONVENTION: callers write the event and treat an error as a hard failure of
// the operation. A security-state change that cannot be recorded durably must not
// be reported as successful (see handlers/security_handlers.go).

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Audit operation names for security-lifecycle events. These are the exact
// strings operators and regression tests look for in the trail.
const (
	AuditOpSecurityLeaseIssued  = "SECURITY_LEASE_ISSUED"
	AuditOpSecurityLeaseRevoked = "SECURITY_LEASE_REVOKED"
	AuditOpSecurityModeChange   = "SECURITY_MODE_CHANGE"
)

// Audit result values for SecurityEvent.Result.
const (
	SecurityEventSuccess = "success"
	SecurityEventFailure = "failure"
)

const (
	maxSecurityEventSource = 256
	maxSecurityEventDetail = 512
	maxSecurityEventReason = 1024
)

// SecurityEvent is one durable record of a privileged security action.
//
// Fields map onto the existing AuditEntry columns so the on-disk hash payload is
// unchanged (no migration): Result, Source, Mode and the bounded Detail are
// serialized into ResultSummary, which is part of the entry hash. Owner of this
// struct is the security package; HTTP/UI handlers only fill it.
type SecurityEvent struct {
	// Actor is the principal that caused the action ("operator", "aethel", ...).
	Actor string
	// Source is the request origin (RemoteAddr) or "runtime"/"local".
	Source string
	// Operation is one of the AuditOpSecurity* constants.
	Operation string
	// Target is the affected object: capability for lease events, mode otherwise.
	Target string
	// Risk classifies the event for operators filtering the trail.
	Risk RiskLevel
	// LeaseID binds lease events to the lease they concern.
	LeaseID string
	// Mode is the security mode in effect after (or at) the action.
	Mode string
	// Result is SecurityEventSuccess or SecurityEventFailure.
	Result string
	// Detail is bounded human-readable context (no secrets).
	Detail string
}

// securityEventSummary is the machine-readable part of the record, stored in
// AuditEntry.ResultSummary and therefore covered by the entry hash.
type securityEventSummary struct {
	Result string `json:"result"`
	Source string `json:"source,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// LogSecurityEvent appends one durable, hash-chained security-lifecycle record.
// It returns an error whenever no durable record was written; callers must fail
// closed and must not report the privileged change as successful.
func (al *AuditLogger) LogSecurityEvent(ev SecurityEvent) (string, error) {
	if al == nil {
		return "", errors.New("audit log is unavailable")
	}
	ev.Operation = strings.TrimSpace(ev.Operation)
	if !validSecurityEventOperation(ev.Operation) {
		return "", fmt.Errorf("unsupported security audit operation %q", ev.Operation)
	}
	ev.Result = strings.TrimSpace(ev.Result)
	if ev.Result != SecurityEventSuccess && ev.Result != SecurityEventFailure {
		return "", fmt.Errorf("security audit result must be %q or %q", SecurityEventSuccess, SecurityEventFailure)
	}
	ev.Actor = boundAuditText(ev.Actor, maxSecurityEventSource)
	if ev.Actor == "" {
		return "", errors.New("security audit event requires an actor")
	}
	ev.Source = boundAuditText(ev.Source, maxSecurityEventSource)
	ev.Target = boundAuditText(ev.Target, maxSecurityEventSource)
	ev.LeaseID = boundAuditText(ev.LeaseID, maxSecurityEventSource)
	ev.Mode = boundAuditText(ev.Mode, maxSecurityEventSource)
	ev.Detail = boundAuditText(ev.Detail, maxSecurityEventDetail)
	if ev.Risk == "" {
		ev.Risk = RiskModerate
	}

	summary, err := json.Marshal(securityEventSummary{
		Result: ev.Result,
		Source: ev.Source,
		Mode:   ev.Mode,
		Detail: ev.Detail,
	})
	if err != nil {
		return "", err
	}

	decision := "allowed"
	if ev.Result == SecurityEventFailure {
		decision = "blocked"
	}

	return al.logEntry(AuditEntry{
		Actor:         ev.Actor,
		Operation:     ev.Operation,
		Target:        ev.Target,
		Risk:          ev.Risk,
		LeaseID:       ev.LeaseID,
		Decision:      decision,
		Reason:        securityEventReason(ev),
		InputSummary:  auditInputDigest(securityEventDigestMaterial(ev)),
		ResultSummary: string(summary),
	})
}

func validSecurityEventOperation(operation string) bool {
	switch operation {
	case AuditOpSecurityLeaseIssued, AuditOpSecurityLeaseRevoked, AuditOpSecurityModeChange:
		return true
	default:
		return false
	}
}

// securityEventDigestMaterial is the canonical input the entry's InputSummary
// digests. It is duplicated into the reason in bounded form for operators, but
// only the digest is stored in full.
func securityEventDigestMaterial(ev SecurityEvent) string {
	return strings.Join([]string{
		ev.Operation,
		ev.Actor,
		ev.Source,
		ev.Target,
		ev.LeaseID,
		ev.Mode,
		ev.Result,
		ev.Detail,
	}, "|")
}

func securityEventReason(ev SecurityEvent) string {
	parts := []string{
		"durable security event " + ev.Operation,
		"actor=" + ev.Actor,
		"source=" + ev.Source,
		"result=" + ev.Result,
	}
	if ev.LeaseID != "" {
		parts = append(parts, "lease_id="+ev.LeaseID)
	}
	if ev.Mode != "" {
		parts = append(parts, "mode="+ev.Mode)
	}
	if ev.Target != "" {
		parts = append(parts, "target="+ev.Target)
	}
	if ev.Detail != "" {
		parts = append(parts, "detail="+ev.Detail)
	}
	return boundAuditText(strings.Join(parts, " "), maxSecurityEventReason)
}

// boundAuditText truncates operator-provided text to a rune budget so a single
// audit record cannot grow without bound (e.g. a forged RemoteAddr or a long
// error string).
func boundAuditText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-3]) + "..."
}
