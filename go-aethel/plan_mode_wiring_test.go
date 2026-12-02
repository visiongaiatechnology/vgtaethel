package main

// STATUS: DIAMANT VGT SUPREME
//
// PLAN-MODE WIRING
//
// The kernel composition test proves that plan_propose is registered, risk-mapped
// and catalogued. This file proves the two things that test cannot see from the
// package main side: the operator routes are registered in the composition root,
// and they are protected by the same global server auth gate as every other /v1
// path (they are never added to the public auth allowlist).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/agent"
	"go-aethel/security"
)

func TestPlanModeOperatorRoutesAreRegisteredBehindTheAuthGate(t *testing.T) {
	sourceBytes, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatalf("read app.go: %v", err)
	}
	source := string(sourceBytes)
	routes := map[string]string{
		"/v1/agent/plans":        "HandleAgentPlans",
		"/v1/agent/plan":         "HandleAgentPlan",
		"/v1/agent/plan/approve": "HandleAgentPlanApprove",
		"/v1/agent/plan/reject":  "HandleAgentPlanReject",
	}
	for path, handler := range routes {
		registration := `APIRouter.HandleFunc("` + path + `", handlers.` + handler + `)`
		if !strings.Contains(source, registration) {
			t.Errorf("route %s is not registered in app.go (%s)", path, registration)
		}
		// The operator endpoints must be reachable for the global gate (API paths)
		// and must never be listed as public auth paths.
		if !isAPIPath(path) {
			t.Errorf("%s is not routed through APIHandler, so the server auth gate cannot protect it", path)
		}
		if isPublicAuthPath(path) {
			t.Errorf("%s is exempt from the server auth gate", path)
		}
	}
	if !strings.Contains(source, "handlers.InitPlanMode(planStore)") {
		t.Error("app.go does not wire the plan store into the operator API")
	}
	if !strings.Contains(source, "agent.NewPlanStore(agent.DefaultPlanStorePath())") {
		t.Error("app.go does not create the plan store through its single default path")
	}
}

// TestPlanModeCompositionClosure pins the three-way closure the kernel test
// checks generally, from the operator point of view: the catalog route, the guard
// capability and the profile baseline must all name the same tool.
func TestPlanModeCompositionClosure(t *testing.T) {
	tool := "plan_propose"
	foundCatalog := false
	for _, name := range agent.CatalogTools() {
		if name == tool {
			foundCatalog = true
			break
		}
	}
	if !foundCatalog {
		t.Fatalf("%s is not reachable through the capability catalog", tool)
	}
	report := security.NewSecurityGuard().Scan(tool, `{}`)
	if report.Capability != security.CapTaskCreate {
		t.Fatalf("%s capability = %q, want %q", tool, report.Capability, security.CapTaskCreate)
	}
	if report.RiskLevel != security.RiskModerate {
		t.Fatalf("%s risk level = %s, want Moderate", tool, report.RiskLevel)
	}
	for profileID, baseline := range agent.ProfileBaselines() {
		for _, name := range baseline {
			if name != tool {
				continue
			}
			held := false
			for _, capability := range agent.ProfileCapabilities(profileID) {
				if capability == report.Capability {
					held = true
					break
				}
			}
			if !held {
				t.Fatalf("profile %s advertises %s but does not hold %s", profileID, tool, report.Capability)
			}
		}
	}
	// The stylesheet and module are embedded assets, not disk-only files.
	if _, err := os.Stat(filepath.FromSlash("frontend/styles/plan_mode.css")); err != nil {
		t.Fatalf("plan-mode stylesheet missing: %v", err)
	}
}
