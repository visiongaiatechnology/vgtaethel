// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"go-aethel/security"
)

// errSecurityAuditUnavailable marks the "runtime has no audit logger" case so the
// handler can answer honestly instead of treating a discarded record as success.
var errSecurityAuditUnavailable = errors.New("security audit log is unavailable")

// auditRequestSource returns a bounded, honest origin for a security-lifecycle
// audit record. Desktop/UI calls carry no remote address; "local" is informative,
// an empty string is not.
func auditRequestSource(r *http.Request) string {
	if r == nil {
		return "runtime"
	}
	if source := strings.TrimSpace(r.RemoteAddr); source != "" {
		return source
	}
	return "local"
}

// requireDurableAudit refuses a privileged change up front when the runtime has
// no audit logger or the chain is integrity-locked. Recorded after the fact would
// leave an unaudited grant behind, which is the FIND-007 blind spot.
func requireDurableAudit(w http.ResponseWriter, action string) bool {
	logger := auditLogger()
	if logger == nil {
		codeError(w, http.StatusServiceUnavailable, "audit_unavailable",
			"The security audit log is unavailable; "+action+" was refused.")
		return false
	}
	if logger.IsTampered() {
		codeError(w, http.StatusServiceUnavailable, "audit_tampered",
			"The security audit chain failed integrity verification; "+action+" was refused.")
		return false
	}
	return true
}

// writeSecurityEvent persists one durable security-lifecycle event.
func writeSecurityEvent(ev security.SecurityEvent) error {
	logger := auditLogger()
	if logger == nil {
		return errSecurityAuditUnavailable
	}
	_, err := logger.LogSecurityEvent(ev)
	return err
}

// recordSecurityEvent persists an event and, on failure, answers 503 so the
// caller can stop before reporting success. It returns false when the operation
// must be aborted (or, for a revocation, when the caller has to report that it
// could not be recorded).
func recordSecurityEvent(w http.ResponseWriter, ev security.SecurityEvent) bool {
	if err := writeSecurityEvent(ev); err != nil {
		log.Printf("security: durable audit record for %s failed: %v", ev.Operation, err)
		codeError(w, http.StatusServiceUnavailable, "audit_write_failed",
			"The privileged change was refused because it could not be recorded in the durable audit log.")
		return false
	}
	return true
}

func handleSecurityLeases(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		leases := state.leases.GetLeases()
		json.NewEncoder(w).Encode(leases)
		return
	} else if r.Method == http.MethodPost {
		var req struct {
			Capability      string `json:"capability"`
			DurationMinutes int    `json:"duration_minutes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		allowedCapabilities := map[security.Capability]bool{
			security.CapSysExec: true, security.CapFsRead: true, security.CapFsWrite: true, security.CapFsMount: true,
			security.CapGuiMoveMouse: true, security.CapGuiClick: true, security.CapGuiType: true, security.CapGuiPressKey: true,
			security.CapMediaControl: true, security.CapBrowserOpen: true, security.CapBrowserCtl: true, security.CapScreenRead: true,
			security.CapMemoryRead: true, security.CapMemoryWrite: true, security.CapCodexHandoff: true,
		}
		capability := security.Capability(req.Capability)
		if !allowedCapabilities[capability] || req.DurationMinutes < 1 || req.DurationMinutes > 60 {
			http.Error(w, "Invalid lease capability or duration", http.StatusBadRequest)
			return
		}
		// A lease is a privilege grant. Refuse to create one the durable trail
		// cannot record: an unaudited grant is exactly the detection blind spot
		// (FIND-007 / CHAIN-005).
		if !requireDurableAudit(w, "lease issuance") {
			return
		}

		leaseID := fmt.Sprintf("lease_%d", time.Now().UnixNano())
		lease := security.PermissionLease{
			LeaseID:             leaseID,
			Capability:          capability,
			CreatedAt:           time.Now(),
			ExpiresAt:           time.Now().Add(time.Duration(req.DurationMinutes) * time.Minute),
			RequiresVisibleMode: true,
			Revocable:           true,
			ApprovedBy:          "user",
			ApprovalMethod:      "ui",
		}

		if lease.Capability == security.CapSysExec {
			lease.Scope.ForbiddenTargets = []string{"rm", "dd", "mkfs", "format", "shred", "wipe"}
		} else if lease.Capability == security.CapGuiPressKey {
			lease.Scope.ForbiddenKeys = []string{"alt+f4", "win+r"}
		}

		err := state.leases.AddLease(lease)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": err.Error()})
			return
		}

		leaseEvent := security.SecurityEvent{
			Actor:     "operator",
			Source:    auditRequestSource(r),
			Operation: security.AuditOpSecurityLeaseIssued,
			Target:    string(capability),
			Risk:      security.RiskHigh,
			LeaseID:   leaseID,
			Mode:      string(state.policy.GetMode()),
			Result:    security.SecurityEventSuccess,
			Detail:    "capability=" + string(capability) + " expires=" + lease.ExpiresAt.Format(time.RFC3339),
		}
		if !recordSecurityEvent(w, leaseEvent) {
			// Fail closed: the grant exists only if the durable record does.
			if revoked := state.leases.RevokeLease(leaseID); !revoked {
				log.Printf("security: CRITICAL unrecorded lease %s could not be revoked", leaseID)
				security.LogKernelActivity("SECURITY_LEASE_AUDIT_ORPHAN", leaseID, "CRITICAL")
			} else {
				security.LogKernelActivity("SECURITY_LEASE_AUDIT_ROLLBACK", leaseID, "ROLLED_BACK")
			}
			return
		}
		security.LogKernelActivity("SECURITY_LEASE_ISSUED", string(capability), "SUCCESS")

		json.NewEncoder(w).Encode(map[string]interface{}{
			"status":   "success",
			"lease_id": leaseID,
			"expires":  lease.ExpiresAt.Format(time.RFC3339),
		})
		return
	} else if r.Method == http.MethodDelete || (r.Method == http.MethodGet && r.URL.Query().Get("action") == "revoke") {
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, "Missing id parameter", http.StatusBadRequest)
			return
		}

		revoked := state.leases.RevokeLease(id)
		revokeEvent := security.SecurityEvent{
			Actor:     "operator",
			Source:    auditRequestSource(r),
			Operation: security.AuditOpSecurityLeaseRevoked,
			Target:    id,
			Risk:      security.RiskModerate,
			LeaseID:   id,
			Mode:      string(state.policy.GetMode()),
			Result:    security.SecurityEventFailure,
			Detail:    "lease not found or already revoked",
		}
		if revoked {
			revokeEvent.Result = security.SecurityEventSuccess
			revokeEvent.Detail = "lease removed from the active set"
		}
		if err := writeSecurityEvent(revokeEvent); err != nil {
			log.Printf("security: durable audit record for %s failed: %v", revokeEvent.Operation, err)
			if revoked {
				codeError(w, http.StatusServiceUnavailable, "audit_write_failed",
					"The lease was revoked, but the durable audit record failed; treat the audit trail as incomplete.")
			} else {
				codeError(w, http.StatusServiceUnavailable, "audit_write_failed",
					"The revocation could not be recorded in the durable audit log.")
			}
			return
		}
		if revoked {
			security.LogKernelActivity("SECURITY_LEASE_REVOKED", id, "SUCCESS")
			json.NewEncoder(w).Encode(map[string]string{"status": "success", "message": "Lease revoked successfully"})
		} else {
			security.LogKernelActivity("SECURITY_LEASE_REVOKED", id, "NOT_FOUND")
			json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": "Lease not found"})
		}
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func handleSecurityAudit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	logger := auditLogger()
	if logger == nil {
		// Refuse rather than report an empty audit trail: "no entries" and "no audit log at
		// all" look identical to an operator, and only one of them is reassuring.
		codeError(w, http.StatusServiceUnavailable, "audit_unavailable", "The audit log is not available in this runtime.")
		return
	}
	logs := logger.GetLogs()
	json.NewEncoder(w).Encode(logs)
}

func handleSecurityStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	leases := state.leases.GetLeases()
	status := "ACTIVE"
	// A missing audit log must not read as "not tampered". The status is reported as
	// unknown instead, which is the honest answer and the one an operator can act on.
	auditTampered, lastAuditHash := false, ""
	auditAvailable := false
	if logger := auditLogger(); logger != nil {
		auditTampered, lastAuditHash = logger.Status()
		auditAvailable = true
	}
	if auditTampered {
		status = "TAMPERED"
	} else if !auditAvailable {
		status = "UNKNOWN"
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"firewall_status":     "ACTIVE",
		"active_leases_count": len(leases),
		"audit_tampered":      auditTampered,
		"audit_available":     auditAvailable,
		"security_status":     status,
		"last_activity_hash":  lastAuditHash,
	})
}

func handleSecurityMode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if state == nil || state.policy == nil {
		http.Error(w, `{"error":"security_unavailable"}`, http.StatusServiceUnavailable)
		return
	}
	if r.Method == http.MethodGet {
		mode := state.policy.GetMode()
		json.NewEncoder(w).Encode(map[string]interface{}{
			"mode":        string(mode),
			"full_access": mode == security.PermissionModeFullAccess,
		})
		return
	}
	if r.Method == http.MethodPost {
		var req struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
			return
		}
		mode := security.PermissionMode(req.Mode)
		if mode != security.PermissionModeInteractive && mode != security.PermissionModeFullAccess {
			http.Error(w, `{"error":"invalid_mode","message":"Mode must be 'interactive' or 'full_access'"}`, http.StatusBadRequest)
			return
		}

		// Record the durable event before applying the change. SetMode cannot fail,
		// so a successful write is followed by the in-memory change; if the write
		// fails the previous mode is untouched and the caller gets 503, never a
		// silent success.
		previousMode := state.policy.GetMode()
		modeEvent := security.SecurityEvent{
			Actor:     "operator",
			Source:    auditRequestSource(r),
			Operation: security.AuditOpSecurityModeChange,
			Target:    string(mode),
			Risk:      security.RiskHigh,
			Mode:      string(mode),
			Result:    security.SecurityEventSuccess,
			Detail:    "from=" + string(previousMode) + " to=" + string(mode),
		}
		if !recordSecurityEvent(w, modeEvent) {
			return
		}
		state.policy.SetMode(mode)

		// Persistence is a separate operational concern: the mode change is
		// already effective in this process and durably audited. A config-write
		// failure is reported to the operator instead of being discarded.
		persisted := true
		if state.saveConfig != nil && state.getAPIKey != nil {
			if err := state.saveConfig(state.getAPIKey(), state.getOpenAIKey(), state.getDeepSeekKey(), state.getGeminiKey(), state.getClaudeKey()); err != nil {
				persisted = false
				log.Printf("security: mode change to %s is effective but could not be persisted: %v", mode, err)
			}
		}
		kernelStatus := "SUCCESS"
		if !persisted {
			kernelStatus = "WARNING_NOT_PERSISTED"
		}
		security.LogKernelActivity("SECURITY_MODE_CHANGE", string(mode), kernelStatus)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"status":      "success",
			"mode":        string(mode),
			"full_access": mode == security.PermissionModeFullAccess,
			"persisted":   persisted,
		})
		return
	}
	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}
