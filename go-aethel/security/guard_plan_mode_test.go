package security

// STATUS: DIAMANT VGT SUPREME
//
// Plan mode is a first-class tool, so it has an explicit risk mapping and the
// interactive policy must request operator approval before a plan is recorded.
// A plan is inert text, but it is operator-facing evidence of intended action and
// must never execute without the operator having seen it.

import (
	"strings"
	"testing"
)

func TestSecurityGuardMapsPlanPropose(t *testing.T) {
	guard := NewSecurityGuard()
	args := `{"objective":"Deployment vorbereiten","plan_markdown":"# Plan\n\nSchritt 1: Datei C:\\Windows\\System32 pruefen und ../relativ lesen.\n\nSchritt 2: Ergebnis verifizieren.\n"}`
	report := guard.Scan("plan_propose", args)
	if report.Capability != CapTaskCreate {
		t.Fatalf("plan_propose capability = %q, want %q", report.Capability, CapTaskCreate)
	}
	if report.RiskLevel != RiskModerate {
		t.Fatalf("plan_propose risk = %s, want Moderate", report.RiskLevel)
	}
	if !report.IsSafe {
		t.Fatalf("a plan proposal is inert text but scanned as unsafe: %+v", report.Threats)
	}
	if report.RiskScore <= 0 || report.RiskScore >= 100 {
		t.Fatalf("plan_propose risk score = %d, want a bounded Moderate score", report.RiskScore)
	}
}

func TestPlanProposeIsApprovalGatedInInteractiveMode(t *testing.T) {
	engine := NewPolicyEngine(
		NewSecurityGuard(),
		NewLeaseManager(t.TempDir()+"/leases.json"),
		NewAuditLogger(t.TempDir()+"/audit.json"),
	)
	args := `{"objective":"Deployment vorbereiten","plan_markdown":"# Plan\n\nSchritt 1: Datei anlegen.\n\nSchritt 2: Ergebnis verifizieren.\n"}`
	allowed, decision, report := engine.Evaluate("plan_propose", args, false)
	if allowed || decision != "needs_approval" {
		t.Fatalf("interactive plan_propose = allowed=%v decision=%q, want needs_approval", allowed, decision)
	}
	if report.RiskLevel == RiskSafe || report.RiskLevel == RiskLow {
		t.Fatalf("plan_propose is classified %s and would be auto-approved", report.RiskLevel)
	}

	// Full-access mode may record a proposal without the tool-call dialog; the
	// plan review remains an explicit operator decision in the API/UI.
	engine.SetMode(PermissionModeFullAccess)
	allowed, _, _ = engine.Evaluate("plan_propose", args, false)
	if !allowed {
		t.Fatal("full-access mode refused a plan proposal")
	}

	// Forbidden never applies to a plan proposal, and the permanent block path
	// must stay untouched for genuinely forbidden actions.
	engine.SetMode(PermissionModeInteractive)
	forbiddenAllowed, forbiddenDecision, _ := engine.Evaluate("sys_exec_cmd", `{"command":"rm","args":["-rf","/"]}`, true)
	if forbiddenAllowed || forbiddenDecision != "blocked" {
		t.Fatalf("forbidden command = allowed=%v decision=%q", forbiddenAllowed, forbiddenDecision)
	}
}

func TestPlanProposeRiskIsNotLoweredByPathLikePlanText(t *testing.T) {
	guard := NewSecurityGuard()
	// The markdown deliberately contains path-like text. It is documentation, not
	// traversal; the guard must not turn it into a Critical finding, and must not
	// report a path-traversal threat the operator would see as a security warning.
	report := guard.Scan("plan_propose", `{"objective":"Audit","plan_markdown":"# Audit\n\nPruefe /etc/passwd, C:\\Windows und ../../backup."}`)
	if report.RiskLevel != RiskModerate {
		t.Fatalf("path-like plan text escalated to %s", report.RiskLevel)
	}
	for _, threat := range report.Threats {
		if strings.Contains(threat, "PATH_TRAVERSAL") {
			t.Fatalf("inert plan text reported as path traversal: %v", report.Threats)
		}
	}
	// The same text in a tool that acts on paths must still be reported: the
	// finding is attached to the report and the action is not safe.
	fsReport := guard.Scan("fs_read_file", `{"path":"../../../../etc/passwd"}`)
	if fsReport.IsSafe {
		t.Fatal("path traversal on a real path tool scanned as safe")
	}
	if len(fsReport.Threats) == 0 || !strings.Contains(strings.Join(fsReport.Threats, " "), "PATH_TRAVERSAL") {
		t.Fatalf("path traversal on a real path tool was not reported: %v", fsReport.Threats)
	}
}
