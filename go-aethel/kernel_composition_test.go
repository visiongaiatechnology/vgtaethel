// STATUS: DIAMANT VGT SUPREME
package main

// KERNEL COMPOSITION INVARIANTS
//
// The agent can only use a tool that satisfies all three of these conditions at
// once, and each of them was independently broken at some point:
//
//   1. it is registered in the composition root, so its schema reaches the model
//   2. it is mapped by security.SecurityGuard, so its capability and risk are
//      known — an unmapped tool falls through to the default allow path
//   3. it is reachable through the capability catalog and a profile baseline,
//      so the orchestrator actually selects it for a matching objective
//
// These tests assert all three directions over the real composition root.

import (
	"sort"
	"testing"

	"go-aethel/agent"
	"go-aethel/security"
	"go-aethel/skills"
)

func composedRegistry(t *testing.T) *skills.SkillRegistry {
	t.Helper()
	registry := skills.NewSkillRegistry()
	// The stores may legitimately be nil: a skill that needs one fails closed
	// at execution time. The composition itself must never depend on them.
	registerKernelSkills(registry, kernelSkillDeps{})
	return registry
}

func registeredToolNames(t *testing.T) []string {
	t.Helper()
	names := make([]string, 0, 128)
	for _, raw := range composedRegistry(t).ToToolDefinitions() {
		tool, ok := raw.(map[string]interface{})
		if !ok {
			t.Fatalf("tool definition is not an object: %T", raw)
		}
		function, ok := tool["function"].(map[string]interface{})
		if !ok {
			t.Fatalf("tool definition has no function block: %+v", tool)
		}
		name, _ := function["name"].(string)
		if name == "" {
			t.Fatalf("a registered tool has no name: %+v", function)
		}
		if function["description"] == "" || function["parameters"] == nil {
			t.Errorf("tool %q is registered without a complete contract", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestEveryCataloguedToolIsRegistered(t *testing.T) {
	registered := make(map[string]bool)
	for _, name := range registeredToolNames(t) {
		registered[name] = true
	}
	for _, name := range agent.CatalogTools() {
		if !registered[name] {
			t.Errorf("the capability catalog routes to %q, but the composition root never registers it — the agent would call a tool that does not exist", name)
		}
	}
	for profileID, baseline := range agent.ProfileBaselines() {
		for _, name := range baseline {
			if !registered[name] {
				t.Errorf("profile %s advertises %q, but it is not registered", profileID, name)
			}
		}
	}
}

// TestEveryRegisteredToolHasAnExplicitRiskMapping is the security-critical
// direction: an unmapped tool silently receives the default safe classification
// and is auto-approved regardless of what it actually does.
func TestEveryRegisteredToolHasAnExplicitRiskMapping(t *testing.T) {
	guard := security.NewSecurityGuard()
	unmapped := make([]string, 0, 8)
	for _, name := range registeredToolNames(t) {
		if guard.Scan(name, `{}`).Capability == "" {
			unmapped = append(unmapped, name)
		}
	}
	for _, name := range unmapped {
		t.Errorf("tool %q has no SecurityGuard capability mapping and would fall through to the default allow path", name)
	}
}

func TestEveryRegisteredToolHasAStableRiskLevel(t *testing.T) {
	guard := security.NewSecurityGuard()
	for _, name := range registeredToolNames(t) {
		report := guard.Scan(name, `{}`)
		switch report.RiskLevel {
		case security.RiskSafe, security.RiskLow, security.RiskModerate, security.RiskHigh, security.RiskCritical:
		default:
			t.Errorf("tool %q reports risk level %q, which no policy branch handles", name, report.RiskLevel)
		}
	}
}

func TestMutatingToolsAreNeverSilentlyAutoApproved(t *testing.T) {
	guard := security.NewSecurityGuard()
	// Every tool the catalog marks as a durable mutation must carry a risk level
	// that the interactive policy does not auto-approve.
	mustBeGated := []string{
		"mail_send_message",
		"sys_exec_cmd",
		"fs_mount_folder",
		"global_watch_schedule_briefing",
		"task_schedule_objective",
		"delegate_objective",
		"intelligence_request_reid",
		"intelligence_approve_reid",
		"osint_add_custom_feed",
		"osint_set_briefing_prompt",
		"shadow_osint_analyze",
	}
	for _, name := range mustBeGated {
		report := guard.Scan(name, `{}`)
		if report.RiskLevel == security.RiskSafe || report.RiskLevel == security.RiskLow {
			t.Errorf("%q is a gated effect but is classified %s and would execute without operator approval", name, report.RiskLevel)
		}
	}
}

// TestGUIControlRiskEscalatesByAction documents the two tools whose risk is
// intentionally argument-dependent: moving the mouse is benign, typing into a
// foreign window is not. A change that flattens this must be a deliberate one.
func TestGUIControlRiskEscalatesByAction(t *testing.T) {
	guard := security.NewSecurityGuard()
	benign := guard.Scan("gui_control", `{"action":"move","x":10,"y":10}`)
	if benign.RiskLevel != security.RiskLow || benign.Capability != security.CapGuiMoveMouse {
		t.Fatalf("a pointer move is not classified as benign: %+v", benign)
	}
	typing := guard.Scan("gui_control", `{"action":"type","text":"hello"}`)
	if typing.RiskLevel != security.RiskHigh || typing.Capability != security.CapGuiType {
		t.Fatalf("synthetic typing is not gated: %+v", typing)
	}
	click := guard.Scan("gui_control", `{"action":"click","x":10,"y":10}`)
	if click.RiskLevel != security.RiskModerate || click.Capability != security.CapGuiClick {
		t.Fatalf("a synthetic click is not gated: %+v", click)
	}
	forbidden := guard.Scan("gui_control", `{"action":"press","keys":"alt+f4"}`)
	if forbidden.RiskLevel != security.RiskForbidden {
		t.Fatalf("a system-critical shortcut is not permanently blocked: %+v", forbidden)
	}
	focus := guard.Scan("gui_window_control", `{"action":"focus"}`)
	if focus.RiskLevel != security.RiskModerate {
		t.Fatalf("focusing a foreign window is not gated: %+v", focus)
	}
}

func TestEveryRegisteredToolIsReachableBySomeProfile(t *testing.T) {
	reachable := make(map[string]bool)
	for _, name := range agent.CatalogTools() {
		reachable[name] = true
	}
	for _, baseline := range agent.ProfileBaselines() {
		for _, name := range baseline {
			reachable[name] = true
		}
	}
	for _, name := range registeredToolNames(t) {
		if !reachable[name] {
			t.Errorf("tool %q is registered but no profile can select it; remove it or route it through the capability catalog", name)
		}
	}
}

func TestDelegatableProfilesExistAndAreLeastPrivilege(t *testing.T) {
	profiles := agent.DelegatableProfiles()
	if len(profiles) == 0 {
		t.Fatal("no profile may be delegated to")
	}
	for _, profileID := range profiles {
		capabilities := agent.ProfileCapabilities(profileID)
		if len(capabilities) == 0 {
			t.Errorf("delegatable profile %q is not registered", profileID)
			continue
		}
		for _, forbidden := range []security.Capability{
			security.CapFsWrite, security.CapFsMount, security.CapSysExec,
			security.CapMessagingSend, security.CapGuiClick, security.CapGuiType,
			security.CapGuiPressKey, security.CapSecretUse,
		} {
			for _, capability := range capabilities {
				if capability == forbidden {
					t.Errorf("delegatable profile %q holds host authority %s", profileID, forbidden)
				}
			}
		}
	}
}

func TestProfileBaselinesOnlyAdvertiseExecutableTools(t *testing.T) {
	// A baseline entry the profile cannot execute turns every matching objective
	// into a capability violation, which surfaces to the operator as an abort.
	for profileID, baseline := range agent.ProfileBaselines() {
		allowed := make(map[security.Capability]bool)
		for _, capability := range agent.ProfileCapabilities(profileID) {
			allowed[capability] = true
		}
		guard := security.NewSecurityGuard()
		for _, name := range baseline {
			capability := guard.Scan(name, `{}`).Capability
			if capability == "" {
				t.Errorf("profile %s advertises unmapped tool %q", profileID, name)
				continue
			}
			if !allowed[capability] {
				t.Errorf("profile %s advertises %q but does not hold capability %s", profileID, name, capability)
			}
		}
	}
}

// TestReadOnlySituationProfileCanSteerTheView locks in the fix that made Global
// Watch usable from chat: the situational profile must be able to direct the
// operator's view without holding any write authority over the intelligence
// model, the workspace or the host.
func TestReadOnlySituationProfileCanSteerTheView(t *testing.T) {
	const profileID = "global_watch_operator"
	baseline := agent.ProfileBaselines()[profileID]
	if len(baseline) == 0 {
		t.Fatalf("profile %s has no advertised surface", profileID)
	}
	advertised := make(map[string]bool, len(baseline))
	for _, name := range baseline {
		advertised[name] = true
	}
	for _, required := range []string{
		"global_watch_nexus_context", "global_watch_natural_hazards_context",
		"global_watch_focus", "global_watch_focus_region", "global_watch_time_window",
		"global_watch_open_report", "global_watch_toggle_layer",
	} {
		if !advertised[required] {
			t.Errorf("the situational profile cannot reach %q", required)
		}
	}
	for _, forbidden := range []security.Capability{
		security.CapFsWrite, security.CapIntelWrite, security.CapMemoryWrite,
		security.CapSphereWrite, security.CapSysExec, security.CapMessagingSend,
	} {
		for _, capability := range agent.ProfileCapabilities(profileID) {
			if capability == forbidden {
				t.Errorf("the read-only situational profile holds %s", forbidden)
			}
		}
	}
	guard := security.NewSecurityGuard()
	for name := range advertised {
		report := guard.Scan(name, `{}`)
		if report.RiskLevel == security.RiskForbidden {
			t.Errorf("advertised tool %q is permanently blocked and can never execute", name)
		}
	}
}

func TestKernelSkillsRegistrationIsIdempotentAndComplete(t *testing.T) {
	first := registeredToolNames(t)
	second := registeredToolNames(t)
	if len(first) != len(second) {
		t.Fatalf("composition is not deterministic: %d vs %d tools", len(first), len(second))
	}
	for index := range first {
		if first[index] != second[index] {
			t.Fatalf("composition order is not deterministic at %d: %q vs %q", index, first[index], second[index])
		}
	}
	if len(first) < 80 {
		t.Fatalf("the composed tool surface is unexpectedly small: %d tools", len(first))
	}
	t.Logf("composed kernel tool surface: %d tools, %d catalogued, %d profiles",
		len(first), len(agent.CatalogTools()), len(agent.ProfileBaselines()))
}
