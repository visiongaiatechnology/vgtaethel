package security

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func securityEventEntry(t *testing.T, entries []AuditEntry, operation string) AuditEntry {
	t.Helper()
	for _, entry := range entries {
		if entry.Operation == operation {
			return entry
		}
	}
	t.Fatalf("audit entry %q not found in %d entries", operation, len(entries))
	return AuditEntry{}
}

func decodeSecurityEventSummary(t *testing.T, entry AuditEntry) securityEventSummary {
	t.Helper()
	var summary securityEventSummary
	if entry.ResultSummary == "" {
		t.Fatalf("entry %q has no result summary", entry.Operation)
	}
	if err := json.Unmarshal([]byte(entry.ResultSummary), &summary); err != nil {
		t.Fatalf("decode result summary of %q: %v", entry.Operation, err)
	}
	return summary
}

// TestLogSecurityEventPersistsHashChainedEvents is the regression test for
// FIND-007: lease and mode events must live in the durable, hash-chained trail
// and must survive a logger reload with a verifiable chain.
func TestLogSecurityEventPersistsHashChainedEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := NewAuditLogger(path)

	issuedHash, err := logger.LogSecurityEvent(SecurityEvent{
		Actor:     "operator",
		Source:    "192.0.2.5:4444",
		Operation: AuditOpSecurityLeaseIssued,
		Target:    string(CapFsWrite),
		Risk:      RiskHigh,
		LeaseID:   "lease_123",
		Mode:      string(PermissionModeInteractive),
		Result:    SecurityEventSuccess,
		Detail:    "capability=fs.write expires=2026-12-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("log lease issued event: %v", err)
	}
	if !validAuditHash(issuedHash) {
		t.Fatalf("lease event hash is not a 64-hex digest: %q", issuedHash)
	}

	if _, err := logger.LogSecurityEvent(SecurityEvent{
		Actor:     "operator",
		Source:    "192.0.2.5:4444",
		Operation: AuditOpSecurityLeaseRevoked,
		Target:    "lease_123",
		Risk:      RiskModerate,
		LeaseID:   "lease_123",
		Mode:      string(PermissionModeInteractive),
		Result:    SecurityEventSuccess,
		Detail:    "lease removed from the active set",
	}); err != nil {
		t.Fatalf("log lease revoked event: %v", err)
	}

	modeHash, err := logger.LogSecurityEvent(SecurityEvent{
		Actor:     "operator",
		Source:    "192.0.2.5:4444",
		Operation: AuditOpSecurityModeChange,
		Target:    string(PermissionModeFullAccess),
		Risk:      RiskHigh,
		Mode:      string(PermissionModeFullAccess),
		Result:    SecurityEventSuccess,
		Detail:    "from=interactive to=full_access",
	})
	if err != nil {
		t.Fatalf("log mode change event: %v", err)
	}

	entries := logger.GetLogs()
	if len(entries) != 3 {
		t.Fatalf("expected 3 durable entries, got %d", len(entries))
	}
	if entries[0].PrevHash != auditGenesisHash {
		t.Fatalf("first security event does not start at genesis: %q", entries[0].PrevHash)
	}
	for index := 1; index < len(entries); index++ {
		if entries[index].PrevHash != entries[index-1].Hash {
			t.Fatalf("hash chain gap between entry %d and %d", index-1, index)
		}
	}

	issued := securityEventEntry(t, entries, AuditOpSecurityLeaseIssued)
	if issued.Actor != "operator" || issued.LeaseID != "lease_123" || issued.Target != string(CapFsWrite) {
		t.Fatalf("lease event lost its actor/lease/target fields: %+v", issued)
	}
	if issued.Risk != RiskHigh || issued.Decision != "allowed" {
		t.Fatalf("lease event risk/decision wrong: risk=%s decision=%s", issued.Risk, issued.Decision)
	}
	if !strings.Contains(issued.Reason, "lease_id=lease_123") || !strings.Contains(issued.Reason, "source=192.0.2.5:4444") {
		t.Fatalf("lease event reason lacks actor-facing context: %q", issued.Reason)
	}
	issuedSummary := decodeSecurityEventSummary(t, issued)
	if issuedSummary.Result != SecurityEventSuccess || issuedSummary.Mode != string(PermissionModeInteractive) ||
		issuedSummary.Source != "192.0.2.5:4444" {
		t.Fatalf("lease event result summary wrong: %+v", issuedSummary)
	}

	modeEntry := securityEventEntry(t, entries, AuditOpSecurityModeChange)
	modeSummary := decodeSecurityEventSummary(t, modeEntry)
	if modeSummary.Result != SecurityEventSuccess || modeSummary.Mode != string(PermissionModeFullAccess) {
		t.Fatalf("mode event result summary wrong: %+v", modeSummary)
	}
	if !strings.Contains(modeEntry.Reason, "from=interactive to=full_access") {
		t.Fatalf("mode event reason lacks the transition: %q", modeEntry.Reason)
	}

	// Persistence + chain evidence: a fresh logger reads the same trail from disk
	// and must verify it end-to-end (sealed current segment).
	reloaded := NewAuditLogger(path)
	if err := reloaded.ValidateChain(); err != nil {
		t.Fatalf("reloaded audit chain does not verify: %v", err)
	}
	if tampered, lastHash := reloaded.Status(); tampered {
		t.Fatal("valid security-event chain reported as tampered")
	} else if lastHash != modeHash {
		t.Fatalf("reloaded chain head %q does not match last written hash %q", lastHash, modeHash)
	}
	reloadedEntries := reloaded.GetLogs()
	if len(reloadedEntries) != 3 {
		t.Fatalf("expected 3 persisted entries after reload, got %d", len(reloadedEntries))
	}
	if got := securityEventEntry(t, reloadedEntries, AuditOpSecurityLeaseIssued).LeaseID; got != "lease_123" {
		t.Fatalf("persisted lease id lost: %q", got)
	}
}

func TestLogSecurityEventFailureIsRecordedAsBlocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := NewAuditLogger(path)

	if _, err := logger.LogSecurityEvent(SecurityEvent{
		Actor:     "operator",
		Source:    "local",
		Operation: AuditOpSecurityLeaseRevoked,
		Target:    "lease_missing",
		Risk:      RiskModerate,
		LeaseID:   "lease_missing",
		Result:    SecurityEventFailure,
		Detail:    "lease not found or already revoked",
	}); err != nil {
		t.Fatalf("log failure event: %v", err)
	}

	entry := logger.GetLogs()[0]
	if entry.Decision != "blocked" {
		t.Fatalf("failure event must record decision=blocked, got %q", entry.Decision)
	}
	if summary := decodeSecurityEventSummary(t, entry); summary.Result != SecurityEventFailure {
		t.Fatalf("failure event summary is not a failure: %+v", summary)
	}
}

func TestLogSecurityEventFailsClosedAfterTamper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := NewAuditLogger(path)
	if _, err := logger.LogSecurityEvent(SecurityEvent{
		Actor: "operator", Operation: AuditOpSecurityModeChange, Target: "interactive",
		Mode: "interactive", Result: SecurityEventSuccess,
	}); err != nil {
		t.Fatalf("seed event: %v", err)
	}

	// Overwrite the sealed segment with unauthenticated content. A new logger must
	// fail closed and refuse every further security event.
	if err := os.WriteFile(path, []byte("not-a-sealed-audit-trail"), 0600); err != nil {
		t.Fatalf("corrupt audit file: %v", err)
	}
	broken := NewAuditLogger(path)
	if !broken.IsTampered() {
		t.Fatal("corrupted audit trail was not detected as tampered")
	}
	if _, err := broken.LogSecurityEvent(SecurityEvent{
		Actor: "operator", Operation: AuditOpSecurityModeChange, Target: "full_access",
		Mode: "full_access", Result: SecurityEventSuccess,
	}); err == nil {
		t.Fatal("security event was accepted on a tampered chain")
	}
}

func TestLogSecurityEventValidatesInput(t *testing.T) {
	var nilLogger *AuditLogger
	if _, err := nilLogger.LogSecurityEvent(SecurityEvent{Actor: "operator", Operation: AuditOpSecurityModeChange, Result: SecurityEventSuccess}); err == nil {
		t.Fatal("nil audit logger accepted a security event")
	}

	path := filepath.Join(t.TempDir(), "audit.json")
	logger := NewAuditLogger(path)
	base := SecurityEvent{Actor: "operator", Operation: AuditOpSecurityModeChange, Result: SecurityEventSuccess}

	unsupported := base
	unsupported.Operation = "SECURITY_SOMETHING_ELSE"
	if _, err := logger.LogSecurityEvent(unsupported); err == nil {
		t.Fatal("unsupported audit operation was accepted")
	}

	badResult := base
	badResult.Result = ""
	if _, err := logger.LogSecurityEvent(badResult); err == nil {
		t.Fatal("empty audit result was accepted")
	}

	noActor := base
	noActor.Actor = "   "
	if _, err := logger.LogSecurityEvent(noActor); err == nil {
		t.Fatal("actorless security event was accepted")
	}

	noStorage := &AuditLogger{}
	if _, err := noStorage.LogSecurityEvent(base); err == nil {
		t.Fatal("logger without storage path accepted a security event")
	}
}

func TestLogSecurityEventBoundsForgedSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := NewAuditLogger(path)

	if _, err := logger.LogSecurityEvent(SecurityEvent{
		Actor:     "operator",
		Source:    strings.Repeat("9", 5000),
		Operation: AuditOpSecurityModeChange,
		Target:    "interactive",
		Mode:      "interactive",
		Result:    SecurityEventSuccess,
		Detail:    strings.Repeat("detail ", 300),
	}); err != nil {
		t.Fatalf("log bounded event: %v", err)
	}

	entry := logger.GetLogs()[0]
	summary := decodeSecurityEventSummary(t, entry)
	if got := len([]rune(summary.Source)); got > maxSecurityEventSource {
		t.Fatalf("source was not bounded: %d runes", got)
	}
	if got := len([]rune(summary.Detail)); got > maxSecurityEventDetail {
		t.Fatalf("detail was not bounded: %d runes", got)
	}
	if got := len([]rune(entry.Reason)); got > maxSecurityEventReason {
		t.Fatalf("reason was not bounded: %d runes", got)
	}
}
