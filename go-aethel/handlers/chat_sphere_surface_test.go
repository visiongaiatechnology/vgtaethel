package handlers

import (
	"encoding/json"
	"testing"

	"go-aethel/agent"
	"go-aethel/security"
	"go-aethel/skills"
)

type namedToolSkill struct{ name string }

func (s namedToolSkill) Name() string                            { return s.name }
func (s namedToolSkill) Description() string                     { return "transport surface test tool" }
func (s namedToolSkill) RiskLevel() security.RiskLevel           { return security.RiskLow }
func (s namedToolSkill) Execute(json.RawMessage) (string, error) { return "ok", nil }
func (s namedToolSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "additionalProperties": false}
}

func toolNames(definitions []map[string]interface{}) map[string]bool {
	names := make(map[string]bool, len(definitions))
	for _, tool := range definitions {
		function, _ := tool["function"].(map[string]interface{})
		name, _ := function["name"].(string)
		if name != "" {
			names[name] = true
		}
	}
	return names
}

// TestSphereModeExposesTheSphereProfileSurface guards against the drift that
// made Sphere Travel, Planner and Research unreachable from Sphere mode: the
// transport layer maintained its own tool list instead of using the capability
// catalog, so newly granted profile authority never reached the provider.
func TestSphereModeExposesTheSphereProfileSurface(t *testing.T) {
	previous := state
	registry := skills.NewSkillRegistry()
	for _, name := range []string{
		"sphere_write_document", "sphere_manage_trip", "sphere_manage_plan",
		"sphere_research_capture", "sphere_propose_document_change", "sphere_send_to",
		"global_watch_nexus_context", "shadow_osint_read", "shadow_osint_collect",
		"navigate_ui", "task_set_checklist", "sys_exec_cmd", "gui_control", "fs_mount_folder",
	} {
		registry.Register(namedToolSkill{name: name})
	}
	state = &appState{skills: registry}
	t.Cleanup(func() { state = previous })

	names := toolNames(toolDefinitionsForRequest(false, true))
	for _, required := range []string{
		"sphere_write_document", "sphere_manage_trip", "sphere_manage_plan", "sphere_research_capture",
		"sphere_propose_document_change", "sphere_send_to", "global_watch_nexus_context",
		"shadow_osint_read", "shadow_osint_collect", "navigate_ui", "task_set_checklist",
	} {
		if !names[required] {
			t.Errorf("Sphere mode is missing %q", required)
		}
	}
	for _, forbidden := range []string{"sys_exec_cmd", "gui_control", "fs_mount_folder"} {
		if names[forbidden] {
			t.Errorf("Sphere mode leaked host control tool %q", forbidden)
		}
	}
}

func TestSphereProfileBaselineMatchesCatalogAuthority(t *testing.T) {
	baseline := agent.ProfileToolBaseline("sphere_workspace")
	if len(baseline) == 0 {
		t.Fatal("sphere workspace profile has no advertised tool baseline")
	}
	guard := security.NewSecurityGuard()
	allowed := make(map[security.Capability]bool)
	for _, capability := range agent.ProfileCapabilities("sphere_workspace") {
		allowed[capability] = true
	}
	if len(allowed) == 0 {
		t.Fatal("sphere workspace profile exposes no capability boundary")
	}
	for _, name := range baseline {
		report := guard.Scan(name, `{}`)
		if report.Capability == "" {
			t.Errorf("advertised sphere tool %q has no risk mapping", name)
			continue
		}
		if !allowed[report.Capability] {
			t.Errorf("advertised sphere tool %q needs capability %s which the profile does not hold", name, report.Capability)
		}
	}
}
