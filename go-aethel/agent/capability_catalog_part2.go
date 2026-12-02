package agent

import (
	"strings"

	"go-aethel/security"
)

// profileToolBaseline is the least-privilege cross-domain surface of a profile.
// It is deliberately explicit: an unlisted profile gets no baseline, so a new
// profile can never inherit authority by accident.
func profileToolBaseline(profileID string) []string {
	switch profileID {
	case "aethel_runtime":
		// The conversational operator console: every Aethel domain is
		// steerable from one chat, and every execution stays policy-gated.
		return []string{
			"navigate_ui", "task_set_checklist", "task_update_checklist", "task_list_scheduled", "task_schedule_objective", "delegate_objective", "plan_propose",
			"weather_lookup", "market_lookup", "sphere_market_overview", "personal_operations", "media_control", "youtube_control",
			"nexus_save", "nexus_recall", "personal_memory_save", "personal_memory_recall",
			"global_watch_nexus_context", "global_watch_natural_hazards_context", "global_watch_focus",
			"global_watch_focus_region", "global_watch_time_window", "global_watch_open_report", "global_watch_toggle_layer",
			"intelligence_status", "intelligence_region_status", "intelligence_explain_score", "intelligence_generate_brief",
			"intelligence_source_health", "intelligence_recent_changes", "intelligence_global_status", "intelligence_connector_fetch",
			"shadow_osint_read", "shadow_osint_collect", "shadow_osint_analyze",
			"sphere_write_document", "sphere_manage_trip", "sphere_manage_plan", "sphere_research_capture",
			"sphere_propose_document_change", "sphere_send_to",
			"sphere_link_objects", "sphere_list_relations", "sphere_search", "sphere_attach_file", "sphere_list_attachments",
			"mail_list_messages", "mail_read_message", "mail_manage", "mail_send_message",
			"web_browser", "fs_list_dir", "fs_read_file",
		}
	case "global_watch_operator":
		return []string{
			"global_watch_nexus_context", "global_watch_natural_hazards_context", "global_watch_focus",
			"global_watch_focus_region", "global_watch_time_window", "global_watch_open_report", "global_watch_toggle_layer",
			"intelligence_region_status", "intelligence_explain_score", "intelligence_generate_brief",
			"intelligence_source_health", "intelligence_recent_changes", "intelligence_global_status",
			"shadow_osint_read", "market_lookup", "sphere_market_overview", "weather_lookup", "fs_read_file",
		}
	case "collector":
		return []string{
			"intelligence_connector_fetch", "intelligence_source_health", "intelligence_collect_source", "osint_add_custom_feed",
			"global_watch_nexus_context", "shadow_osint_read", "shadow_osint_collect",
		}
	case "analyst":
		return []string{
			"global_watch_nexus_context", "intelligence_region_status", "intelligence_explain_score",
			"intelligence_region_compare", "intelligence_generate_brief", "intelligence_source_health",
			"intelligence_global_status", "intelligence_recent_changes", "intelligence_market_summary",
			"intelligence_infrastructure_summary", "intelligence_conflict_summary", "intelligence_cyber_summary",
			"intelligence_identity_status", "intelligence_personal_impact", "intelligence_sync_personal", "intelligence_generate_brief",
			"shadow_osint_read",
		}
	case "case_worker":
		return []string{
			"osint_case_create", "osint_evidence_capture", "osint_entity_propose",
			"osint_relation_propose", "osint_timeline_generate", "osint_report_generate",
			"intelligence_set_assessment_status", "intelligence_create_case", "intelligence_add_entity",
			"intelligence_link_entities", "intelligence_propose_observation", "intelligence_create_watchlist",
			"intelligence_create_alert_rule", "intelligence_request_reid", "intelligence_approve_reid",
			"global_watch_observe", "global_watch_nexus_context", "shadow_osint_read",
		}
	case "operator":
		return []string{
			"global_watch_nexus_context", "global_watch_observe", "global_watch_schedule_briefing",
			"intelligence_connector_fetch", "intelligence_collect_source", "intelligence_propose_observation",
			"intelligence_create_case", "intelligence_add_entity", "intelligence_link_entities",
			"intelligence_create_watchlist", "intelligence_create_alert_rule", "intelligence_request_reid",
			"intelligence_approve_reid", "intelligence_identity_status", "intelligence_personal_impact",
			"osint_add_custom_feed", "osint_set_briefing_prompt", "osint_case_create",
			"osint_evidence_capture", "osint_entity_propose", "osint_relation_propose",
			"shadow_osint_read", "shadow_osint_collect", "shadow_osint_analyze",
			"mail_list_messages", "mail_read_message", "mail_manage", "mail_send_message",
			"web_browser", "vision_context", "gui_control", "gui_window_control",
			"fs_read_file", "fs_write_file", "fs_replace_file_content",
		}
	case "developer":
		return []string{
			"fs_list_dir", "fs_read_file", "fs_write_file", "fs_replace_file_content",
			"fs_mount_folder", "code_cartography", "sys_exec_cmd", "task_set_checklist", "task_update_checklist", "task_list_scheduled", "task_schedule_objective", "delegate_objective", "plan_propose",
			"navigate_ui", "fs_restore_snapshot", "global_watch_nexus_context", "global_watch_observe",
			"global_watch_schedule_briefing", "intelligence_status", "intelligence_connector_fetch",
			"intelligence_collect_source", "intelligence_propose_observation", "intelligence_create_case",
			"shadow_osint_read", "shadow_osint_collect",
			"sphere_write_document", "market_lookup", "sphere_market_overview",
		}
	case "researcher":
		return []string{
			"web_browser", "fs_read_file", "market_lookup", "sphere_market_overview", "weather_lookup",
		}
	case "browser_operator":
		return []string{"web_browser", "vision_context", "gui_control", "gui_window_control", "market_lookup", "sphere_market_overview", "youtube_control", "media_control"}
	case "sphere_workspace":
		return []string{
			"navigate_ui",
			"sphere_write_document", "sphere_manage_trip", "sphere_manage_plan", "sphere_research_capture",
			"sphere_propose_document_change", "sphere_send_to", "sphere_market_overview",
			"sphere_link_objects", "sphere_list_relations", "sphere_search", "sphere_attach_file", "sphere_list_attachments",
			"web_browser", "weather_lookup", "market_lookup", "media_control",
			"fs_read_file", "fs_write_file", "fs_replace_file_content",
			"global_watch_nexus_context", "global_watch_natural_hazards_context", "global_watch_focus",
			"global_watch_focus_region", "global_watch_time_window", "global_watch_open_report", "global_watch_toggle_layer",
			"intelligence_status", "intelligence_region_status", "intelligence_explain_score", "intelligence_generate_brief",
			"shadow_osint_read", "shadow_osint_collect", "intelligence_connector_fetch", "osint_add_custom_feed",
			"fs_restore_snapshot",
			"task_set_checklist", "nexus_save", "nexus_recall", "personal_memory_save", "personal_memory_recall",
		}
	case "personal_assistant":
		return []string{
			"fs_read_file", "fs_write_file", "fs_replace_file_content", "sphere_write_document",
			"market_lookup", "sphere_market_overview", "weather_lookup", "personal_operations",
			"mail_list_messages", "mail_read_message", "mail_manage", "mail_send_message", "media_control",
			"personal_memory_save", "personal_memory_recall", "nexus_save", "nexus_recall", "task_set_checklist", "task_list_scheduled", "task_schedule_objective",
		}
	default:
		return nil
	}
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func objectiveNeedsDeveloperProfile(objective string) bool {
	text := normalizeAgentObjective(objective)
	return containsAny(text, "datei", "ordner", "verzeichnis", "workspace", "pfad", "code", "build", "programm", "terminal", "install", "refactor")
}

// effectCapabilityGuard maps a tool name onto the capability it needs. It is a package
// value because the mapping is stateless and the resolver runs on request paths.
var effectCapabilityGuard = security.NewSecurityGuard()

// profileCanSatisfyEffects reports whether a profile holds every capability the given
// mandatory effects require. A tool the scanner does not map is gated by risk level
// instead and is not a capability question, so it does not block.
func profileCanSatisfyEffects(profileID string, effects []string) (bool, string, security.Capability) {
	held := make(map[security.Capability]bool, len(ProfileCapabilities(profileID)))
	for _, capability := range ProfileCapabilities(profileID) {
		held[capability] = true
	}
	for _, tool := range effects {
		if strings.TrimSpace(tool) == "" {
			continue
		}
		report := effectCapabilityGuard.Scan(tool, "{}")
		if report.Capability == "" {
			continue
		}
		if !held[report.Capability] {
			return false, tool, report.Capability
		}
	}
	return true, "", ""
}

// routesTheProfileCanExecute drops every advertised route whose capability the profile
// does not hold. It is the prompt-side twin of the policy check: the policy decides what
// may run, and this decides what may be suggested.
func routesTheProfileCanExecute(capabilities []RuntimeCapability, profileID string) []RuntimeCapability {
	if strings.TrimSpace(profileID) == "" {
		return capabilities
	}
	held := make(map[security.Capability]bool, len(ProfileCapabilities(profileID)))
	for _, capability := range ProfileCapabilities(profileID) {
		held[capability] = true
	}
	if len(held) == 0 {
		return nil
	}
	filtered := make([]RuntimeCapability, 0, len(capabilities))
	for _, capability := range capabilities {
		if strings.TrimSpace(capability.Tool) == "" {
			continue
		}
		report := effectCapabilityGuard.Scan(capability.Tool, "{}")
		if report.Capability == "" || held[report.Capability] {
			filtered = append(filtered, capability)
		}
	}
	return filtered
}
