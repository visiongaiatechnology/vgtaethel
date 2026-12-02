package security

// VGT-100 FIND-002 regression: an unclassified tool must never be treated as safe. Before the
// fix the guard's switch had no default, so an unknown tool fell through to RiskSafe and the
// policy engine auto-allowed it; the agent's profileAllows additionally waived the profile
// boundary for an empty capability.

import "testing"

func TestUnclassifiedToolIsForbiddenNotSafe(t *testing.T) {
	guard := NewSecurityGuard()
	report := guard.Scan("totally_unclassified_tool_xyz", `{"anything":true}`)
	if report.Capability != "" {
		t.Fatalf("the unclassified tool unexpectedly received capability %q", report.Capability)
	}
	if report.RiskLevel != RiskForbidden {
		t.Fatalf("unclassified tool risk level = %s, want %s", report.RiskLevel, RiskForbidden)
	}
	if report.RiskScore != 100 {
		t.Fatalf("unclassified tool risk score = %d, want 100", report.RiskScore)
	}
	if report.IsSafe {
		t.Fatal("unclassified tool was reported safe")
	}
	if len(report.Threats) == 0 || report.Threats[0][:len("UNCLASSIFIED_TOOL")] != "UNCLASSIFIED_TOOL" {
		t.Fatalf("the unclassified refusal is not explicit: %v", report.Threats)
	}
}

func TestPolicyEngineBlocksUnclassifiedTool(t *testing.T) {
	engine := NewPolicyEngine(
		NewSecurityGuard(),
		NewLeaseManager(t.TempDir()+"/leases.json"),
		NewAuditLogger(t.TempDir()+"/audit.json"),
	)
	allowed, decision, report := engine.Evaluate("totally_unclassified_tool_xyz", `{}`, false)
	if allowed || decision != "blocked" {
		t.Fatalf("unclassified tool policy result = allowed=%t decision=%q, want blocked", allowed, decision)
	}
	if report.RiskLevel != RiskForbidden {
		t.Fatalf("policy report risk level = %s, want %s", report.RiskLevel, RiskForbidden)
	}
	// A full-access mode must not bypass the forbidden classification either.
	engine.SetMode(PermissionModeFullAccess)
	allowed, decision, _ = engine.Evaluate("totally_unclassified_tool_xyz", `{}`, false)
	if allowed || decision != "blocked" {
		t.Fatalf("full-access mode allowed an unclassified tool: allowed=%t decision=%q", allowed, decision)
	}
}
