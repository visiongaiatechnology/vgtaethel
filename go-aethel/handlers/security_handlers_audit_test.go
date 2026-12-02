package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
)

// initSecurityAuditTestState mirrors the production wiring of the security
// handlers: the same lease manager and audit logger are reachable both from the
// handlers (via package state) and from the test.
func initSecurityAuditTestState(t *testing.T, audit *security.AuditLogger) (*security.PolicyEngine, *security.LeaseManager) {
	t.Helper()
	guard := security.NewSecurityGuard()
	directory := t.TempDir()
	leases := security.NewLeaseManager(filepath.Join(directory, "leases.json"))
	policy := security.NewPolicyEngine(guard, leases, audit)
	InitState(guard, leases, audit, policy, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		func() string { return "" }, func() string { return "" }, func() string { return "" }, func() string { return "" }, func() string { return "" },
		func(a, b, c, d, e string) error { return nil }, func() []string { return nil }, func() []security.MountGrant { return nil },
	)
	return policy, leases
}

func auditEntryByOperation(t *testing.T, entries []security.AuditEntry, operation string) security.AuditEntry {
	t.Helper()
	for _, entry := range entries {
		if entry.Operation == operation {
			return entry
		}
	}
	t.Fatalf("audit entry %q is missing from %d entries", operation, len(entries))
	return security.AuditEntry{}
}

func isAuditDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func decodeHandlerEventSummary(t *testing.T, entry security.AuditEntry) map[string]string {
	t.Helper()
	if entry.ResultSummary == "" {
		t.Fatalf("audit entry %q has no result summary", entry.Operation)
	}
	var summary map[string]string
	if err := json.Unmarshal([]byte(entry.ResultSummary), &summary); err != nil {
		t.Fatalf("decode result summary of %q: %v", entry.Operation, err)
	}
	return summary
}

func postSecurityJSON(t *testing.T, handler http.HandlerFunc, path, payload string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(payload))
	recorder := httptest.NewRecorder()
	handler(recorder, req)
	return recorder
}

func requireStatus(t *testing.T, recorder *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if recorder.Code != expected {
		t.Fatalf("expected HTTP %d, got %d: %s", expected, recorder.Code, recorder.Body.String())
	}
}

// TestLeaseIssueAndRevokeAreDurablyAudited is the FIND-007 regression test at the
// HTTP boundary: both mutations must land in the hash-chained trail and the chain
// must still verify after a reload (persistence, not just in-memory).
func TestLeaseIssueAndRevokeAreDurablyAudited(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit.json")
	audit := security.NewAuditLogger(auditPath)
	_, leases := initSecurityAuditTestState(t, audit)

	recorder := postSecurityJSON(t, HandleSecurityLeases, "/v1/security/leases", `{"capability":"fs.write","duration_minutes":5}`)
	requireStatus(t, recorder, http.StatusOK)
	if recorder.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("lease response content type changed: %q", recorder.Header().Get("Content-Type"))
	}
	var issuedResponse map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &issuedResponse); err != nil {
		t.Fatalf("decode lease response: %v", err)
	}
	if issuedResponse["status"] != "success" {
		t.Fatalf("lease issue did not succeed: %v", issuedResponse)
	}
	leaseID, _ := issuedResponse["lease_id"].(string)
	if leaseID == "" {
		t.Fatal("lease response has no lease_id")
	}

	entries := audit.GetLogs()
	if len(entries) != 1 {
		t.Fatalf("expected exactly one durable audit entry after lease issue, got %d", len(entries))
	}
	issueEntry := entries[0]
	if issueEntry.Operation != security.AuditOpSecurityLeaseIssued {
		t.Fatalf("wrong operation: %q", issueEntry.Operation)
	}
	if issueEntry.Actor != "operator" || issueEntry.LeaseID != leaseID || issueEntry.Target != string(security.CapFsWrite) {
		t.Fatalf("lease event lacks actor/lease/target: %+v", issueEntry)
	}
	if issueEntry.Risk != security.RiskHigh || issueEntry.Decision != "allowed" {
		t.Fatalf("lease event risk/decision wrong: risk=%s decision=%s", issueEntry.Risk, issueEntry.Decision)
	}
	if issueEntry.PrevHash != strings.Repeat("0", 64) {
		t.Fatalf("first durable entry does not start at genesis: %q", issueEntry.PrevHash)
	}
	if !isAuditDigest(issueEntry.Hash) {
		t.Fatalf("entry hash is not sha256-shaped: %q", issueEntry.Hash)
	}
	issueSummary := decodeHandlerEventSummary(t, issueEntry)
	if issueSummary["result"] != "success" || issueSummary["source"] != "192.0.2.1:1234" ||
		issueSummary["mode"] != string(security.PermissionModeInteractive) {
		t.Fatalf("lease event summary lacks result/source/mode: %+v", issueSummary)
	}

	// Persistence evidence: a fresh logger verifies the on-disk chain.
	reloaded := security.NewAuditLogger(auditPath)
	if err := reloaded.ValidateChain(); err != nil {
		t.Fatalf("persisted lease-event chain does not verify: %v", err)
	}
	if tampered, lastHash := reloaded.Status(); tampered || !isAuditDigest(lastHash) {
		t.Fatalf("reloaded trail reports tampered=%v head=%q", tampered, lastHash)
	}
	persistedEntries := reloaded.GetLogs()
	if len(persistedEntries) != 1 || persistedEntries[0].LeaseID != leaseID {
		t.Fatalf("lease event did not persist: %+v", persistedEntries)
	}

	// Revoke, then verify the second link in the same chain.
	revokeRequest := httptest.NewRequest(http.MethodDelete, "/v1/security/leases?id="+leaseID, nil)
	revokeRecorder := httptest.NewRecorder()
	HandleSecurityLeases(revokeRecorder, revokeRequest)
	requireStatus(t, revokeRecorder, http.StatusOK)
	var revokeResponse map[string]string
	if err := json.Unmarshal(revokeRecorder.Body.Bytes(), &revokeResponse); err != nil {
		t.Fatalf("decode revoke response: %v", err)
	}
	if revokeResponse["status"] != "success" {
		t.Fatalf("lease revoke did not succeed: %v", revokeResponse)
	}

	entries = audit.GetLogs()
	if len(entries) != 2 {
		t.Fatalf("expected two durable audit entries after revoke, got %d", len(entries))
	}
	revokeEntry := entries[1]
	if revokeEntry.Operation != security.AuditOpSecurityLeaseRevoked || revokeEntry.LeaseID != leaseID {
		t.Fatalf("revoke event wrong: %+v", revokeEntry)
	}
	if revokeEntry.PrevHash != entries[0].Hash {
		t.Fatalf("revoke event does not chain to the issue event: prev=%q issue=%q", revokeEntry.PrevHash, entries[0].Hash)
	}
	revokeSummary := decodeHandlerEventSummary(t, revokeEntry)
	if revokeSummary["result"] != "success" {
		t.Fatalf("revoke event result wrong: %+v", revokeSummary)
	}
	if len(leases.GetLeases()) != 0 {
		t.Fatal("revoked lease is still active")
	}

	final := security.NewAuditLogger(auditPath)
	if err := final.ValidateChain(); err != nil {
		t.Fatalf("persisted lease-event chain after revoke does not verify: %v", err)
	}
	if got := len(final.GetLogs()); got != 2 {
		t.Fatalf("expected 2 persisted entries, got %d", got)
	}
}

// TestSecurityModeChangeIsDurablyAudited covers the second half of FIND-007.
func TestSecurityModeChangeIsDurablyAudited(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit.json")
	audit := security.NewAuditLogger(auditPath)
	policy, _ := initSecurityAuditTestState(t, audit)

	recorder := postSecurityJSON(t, HandleSecurityMode, "/v1/security/mode", `{"mode":"full_access"}`)
	requireStatus(t, recorder, http.StatusOK)
	var response map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode mode response: %v", err)
	}
	if response["status"] != "success" || response["mode"] != "full_access" || response["full_access"] != true {
		t.Fatalf("mode response keys changed: %v", response)
	}
	if response["persisted"] != true {
		t.Fatalf("mode response does not report persistence: %v", response)
	}
	if policy.GetMode() != security.PermissionModeFullAccess {
		t.Fatalf("policy mode was not applied: %s", policy.GetMode())
	}

	entries := audit.GetLogs()
	if len(entries) != 1 {
		t.Fatalf("expected one durable mode event, got %d", len(entries))
	}
	modeEntry := entries[0]
	if modeEntry.Operation != security.AuditOpSecurityModeChange {
		t.Fatalf("wrong operation: %q", modeEntry.Operation)
	}
	if modeEntry.Actor != "operator" || modeEntry.Decision != "allowed" || modeEntry.Risk != security.RiskHigh {
		t.Fatalf("mode event fields wrong: %+v", modeEntry)
	}
	summary := decodeHandlerEventSummary(t, modeEntry)
	if summary["result"] != "success" || summary["mode"] != "full_access" {
		t.Fatalf("mode event summary lacks result/mode: %+v", summary)
	}
	if !strings.Contains(modeEntry.Reason, "from=interactive to=full_access") {
		t.Fatalf("mode event reason lacks the transition: %q", modeEntry.Reason)
	}

	if _, err := auditLogChainForTest(auditPath); err != nil {
		t.Fatalf("persisted mode event chain does not verify: %v", err)
	}

	// A second change links into the same chain.
	recorder = postSecurityJSON(t, HandleSecurityMode, "/v1/security/mode", `{"mode":"interactive"}`)
	requireStatus(t, recorder, http.StatusOK)
	entries = audit.GetLogs()
	if len(entries) != 2 {
		t.Fatalf("expected two durable mode events, got %d", len(entries))
	}
	if entries[1].PrevHash != entries[0].Hash {
		t.Fatal("second mode event does not chain to the first")
	}
	if policy.GetMode() != security.PermissionModeInteractive {
		t.Fatalf("second mode change not applied: %s", policy.GetMode())
	}
	if _, err := auditLogChainForTest(auditPath); err != nil {
		t.Fatalf("persisted two-event mode chain does not verify: %v", err)
	}
}

// auditLogChainForTest reloads the trail and verifies it.
func auditLogChainForTest(path string) (*security.AuditLogger, error) {
	reloaded := security.NewAuditLogger(path)
	return reloaded, reloaded.ValidateChain()
}

func TestPrivilegedSecurityChangesFailClosedWithoutDurableAudit(t *testing.T) {
	t.Run("no audit logger", func(t *testing.T) {
		policy, leases := initSecurityAuditTestState(t, nil)

		recorder := postSecurityJSON(t, HandleSecurityLeases, "/v1/security/leases", `{"capability":"fs.write","duration_minutes":5}`)
		requireStatus(t, recorder, http.StatusServiceUnavailable)
		if !strings.Contains(recorder.Body.String(), "audit") {
			t.Fatalf("refusal does not name the audit problem: %s", recorder.Body.String())
		}
		if len(leases.GetLeases()) != 0 {
			t.Fatal("lease was granted without a durable audit trail")
		}

		recorder = postSecurityJSON(t, HandleSecurityMode, "/v1/security/mode", `{"mode":"full_access"}`)
		requireStatus(t, recorder, http.StatusServiceUnavailable)
		if policy.GetMode() != security.PermissionModeInteractive {
			t.Fatalf("mode changed without a durable audit trail: %s", policy.GetMode())
		}
	})

	t.Run("tampered audit chain", func(t *testing.T) {
		// A directory as the audit path cannot be read as a sealed trail, so the
		// logger starts integrity-locked.
		audit := security.NewAuditLogger(t.TempDir())
		if !audit.IsTampered() {
			t.Fatal("test setup: audit logger is not integrity-locked")
		}
		policy, leases := initSecurityAuditTestState(t, audit)

		recorder := postSecurityJSON(t, HandleSecurityLeases, "/v1/security/leases", `{"capability":"system.exec","duration_minutes":5}`)
		requireStatus(t, recorder, http.StatusServiceUnavailable)
		if len(leases.GetLeases()) != 0 {
			t.Fatal("lease was granted on a tampered audit chain")
		}

		recorder = postSecurityJSON(t, HandleSecurityMode, "/v1/security/mode", `{"mode":"full_access"}`)
		requireStatus(t, recorder, http.StatusServiceUnavailable)
		if policy.GetMode() != security.PermissionModeInteractive {
			t.Fatalf("mode changed on a tampered audit chain: %s", policy.GetMode())
		}
	})
}

// TestLeaseIssuanceRollsBackWhenAuditWriteFails forces the rare write failure
// after the lease file was already persisted and proves the handler does not leave
// an unrecorded privilege grant behind.
func TestLeaseIssuanceRollsBackWhenAuditWriteFails(t *testing.T) {
	directory := t.TempDir()
	auditPath := filepath.Join(directory, "audit.json")
	audit := security.NewAuditLogger(auditPath)
	_, leases := initSecurityAuditTestState(t, audit)

	// Block the next sealed write without locking the in-memory logger: the rename
	// target is a directory, so the atomic replace fails.
	if err := os.Mkdir(auditPath, 0700); err != nil {
		t.Fatalf("prepare failing audit path: %v", err)
	}

	recorder := postSecurityJSON(t, HandleSecurityLeases, "/v1/security/leases", `{"capability":"fs.write","duration_minutes":5}`)
	requireStatus(t, recorder, http.StatusServiceUnavailable)
	if !strings.Contains(recorder.Body.String(), "audit_write_failed") {
		t.Fatalf("failure response does not name the audit write failure: %s", recorder.Body.String())
	}
	if len(leases.GetLeases()) != 0 {
		t.Fatalf("unrecorded lease survived the rollback: %+v", leases.GetLeases())
	}

	rolledBack := false
	for _, activity := range security.KernelLogs() {
		if activity.Op == "SECURITY_LEASE_AUDIT_ROLLBACK" {
			rolledBack = true
			break
		}
	}
	if !rolledBack {
		t.Fatal("operator-visible rollback activity was not recorded")
	}
}

// TestLeaseRevokeOfUnknownLeaseIsDurablyAuditedAsFailure keeps failed privileged
// actions visible instead of indistinguishable from "never attempted".
func TestLeaseRevokeOfUnknownLeaseIsDurablyAuditedAsFailure(t *testing.T) {
	auditPath := filepath.Join(t.TempDir(), "audit.json")
	audit := security.NewAuditLogger(auditPath)
	initSecurityAuditTestState(t, audit)

	revokeRequest := httptest.NewRequest(http.MethodDelete, "/v1/security/leases?id=lease_does_not_exist", nil)
	revokeRecorder := httptest.NewRecorder()
	HandleSecurityLeases(revokeRecorder, revokeRequest)
	requireStatus(t, revokeRecorder, http.StatusOK)
	var response map[string]string
	if err := json.Unmarshal(revokeRecorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode revoke response: %v", err)
	}
	if response["status"] != "error" {
		t.Fatalf("unknown lease revoke response changed: %v", response)
	}

	entries := audit.GetLogs()
	if len(entries) != 1 {
		t.Fatalf("expected one durable failure event, got %d", len(entries))
	}
	entry := entries[0]
	if entry.Operation != security.AuditOpSecurityLeaseRevoked || entry.Decision != "blocked" {
		t.Fatalf("failure event wrong: %+v", entry)
	}
	if summary := decodeHandlerEventSummary(t, entry); summary["result"] != "failure" {
		t.Fatalf("failure event summary is not a failure: %+v", summary)
	}
	reloaded := security.NewAuditLogger(auditPath)
	if err := reloaded.ValidateChain(); err != nil {
		t.Fatalf("persisted failure-event chain does not verify: %v", err)
	}
}
