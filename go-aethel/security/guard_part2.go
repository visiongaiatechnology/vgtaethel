package security

import (
	"encoding/json"
	"fmt"
	"strings"
)

func (sg *SecurityGuard) Scan(toolName string, args string) ThreatReport {
	var threats []string
	riskScore := 0
	riskLevel := RiskSafe
	var cap Capability

	// Global Check: Path Traversal
	if sg.rePathTraversal.MatchString(args) {
		threats = append(threats, "PATH_TRAVERSAL_DETECTED: System-Zugriff außerhalb der Sandbox blockiert.")
		riskScore += 80
		riskLevel = RiskCritical
	}

	switch toolName {
	case "sys_exec_cmd":
		cap = CapSysExec
		riskLevel = RiskHigh
		riskScore = 70
		threats, riskScore, riskLevel = sg.scanSysExecCommand(args, threats, riskScore, riskLevel)

	case "fs_read_file":
		cap = CapFsRead
		riskLevel = RiskLow
		riskScore = 15

	case "fs_list_dir":
		cap = CapFsRead
		riskLevel = RiskLow
		riskScore = 10

	case "fs_write_file", "fs_replace_file_content":
		cap = CapFsWrite
		riskLevel = RiskModerate
		riskScore = 40

		lowerArgs := strings.ToLower(args)
		if strings.Contains(lowerArgs, ".sh") || strings.Contains(lowerArgs, ".exe") || strings.Contains(lowerArgs, ".bat") || strings.Contains(lowerArgs, ".cmd") {
			threats = append(threats, "EXECUTABLE_WRITE_ATTEMPT: Erstellung ausführbarer Dateien ist restricted.")
			riskScore = 85
			riskLevel = RiskCritical
		}

	case "fs_restore_snapshot":
		cap = CapFsWrite
		riskLevel = RiskCritical
		riskScore = 80

	case "fs_mount_folder":
		cap = CapFsMount
		riskLevel = RiskModerate
		riskScore = 50

	case "code_cartography":
		cap = CapFsWrite
		riskLevel = RiskModerate
		riskScore = 45

	case "nexus_save":
		cap = CapMemoryWrite
		riskLevel = RiskSafe
		riskScore = 5

	case "nexus_recall":
		cap = CapMemoryRead
		riskLevel = RiskSafe
		riskScore = 5

	case "personal_memory_save":
		cap = CapMemoryWrite
		riskLevel = RiskSafe
		riskScore = 5

	case "personal_memory_recall":
		cap = CapMemoryRead
		riskLevel = RiskSafe
		riskScore = 5

	case "task_set_checklist":
		cap = CapTaskCreate
		riskLevel = RiskSafe
		riskScore = 5

	case "task_update_checklist":
		cap = CapTaskCreate
		riskLevel = RiskSafe
		riskScore = 5

	// A plan proposal is a durable operator-facing document, not an external
	// effect: nothing from it executes until the operator approves it. It is
	// Moderate rather than Safe on purpose — interactive mode must ask the
	// operator before a plan is recorded, and the plan-review endpoint is the
	// second, explicit decision.
	//
	// The plan body is inert text, so the global path heuristic above is not a
	// finding here: a plan that documents C:\Windows or ../ is describing work,
	// not traversing anything. The case therefore clears the heuristic threats it
	// inherits; the value is stored as JSON text and rendered with DOM text nodes.
	case "plan_propose":
		cap = CapTaskCreate
		riskLevel = RiskModerate
		riskScore = 30
		threats = nil

	// Reading the operator's schedule is harmless; creating autonomous
	// background work is not, so it stays approval-gated in interactive mode.
	case "task_list_scheduled":
		cap = CapTaskCreate
		riskLevel = RiskSafe
		riskScore = 5

	case "task_schedule_objective":
		cap = CapTaskSchedule
		riskLevel = RiskModerate
		riskScore = 45

		var scheduleArgs struct {
			ScheduleType         string   `json:"schedule_type"`
			RequiredCapabilities []string `json:"required_capabilities"`
			Objective            string   `json:"objective"`
		}
		if err := json.Unmarshal([]byte(args), &scheduleArgs); err == nil {
			lowerObjective := strings.ToLower(scheduleArgs.Objective)
			for _, forbidden := range []string{"shell", "powershell", "cmd.exe", "rm -rf", "format ", "upload", "exfiltrier", "exfiltrat"} {
				if strings.Contains(lowerObjective, forbidden) {
					threats = append(threats, "UNSAFE_AUTONOMOUS_OBJECTIVE: Das Hintergrundziel enthaelt ein verbotenes Muster.")
					riskScore = 100
					riskLevel = RiskForbidden
					break
				}
			}
		}

	case "agent_handoff":
		cap = CapCodexHandoff
		riskLevel = RiskModerate
		riskScore = 35

	// Delegating a sub-objective creates a real child run with its own budget.
	// It stays approval-gated in interactive mode and its target profile is
	// validated by the run engine against a closed least-privilege set.
	case "delegate_objective":
		cap = CapCodexHandoff
		riskLevel = RiskModerate
		riskScore = 40

		var delegationArgs struct {
			ProfileID string `json:"profile_id"`
		}
		if err := json.Unmarshal([]byte(args), &delegationArgs); err == nil {
			switch strings.ToLower(strings.TrimSpace(delegationArgs.ProfileID)) {
			case "analyst", "collector", "researcher", "case_worker", "global_watch_operator":
			default:
				threats = append(threats, "DELEGATION_SCOPE_VIOLATION: Das angeforderte Unteragenten-Profil ist nicht freigegeben.")
				riskScore = 90
				riskLevel = RiskHigh
			}
		}

	case "web_browser":
		cap = CapBrowserOpen
		riskLevel = RiskModerate
		riskScore = 30

	// Reading a public URL over HTTP. The risk is moderate rather than low because the
	// destination is caller-chosen, so the guard has to assume the target is hostile
	// even though the operation itself only reads. The actual containment lives in
	// webfetch: the URL is validated, every redirect is re-validated, and the resolved
	// address is checked against the blocked ranges before a socket opens.
	case "web_fetch", "web_research":
		cap = CapWebRead
		riskLevel = RiskModerate
		riskScore = 25

	case "weather_lookup":
		cap = CapWeatherRead
		riskLevel = RiskLow
		riskScore = 10

	case "personal_operations":
		cap = CapTaskCreate
		riskLevel = RiskModerate
		riskScore = 30

	case "market_lookup":
		cap = CapMarketRead
		riskLevel = RiskLow
		riskScore = 10

	case "mail_list_messages", "mail_read_message", "mail_manage":
		cap = CapSecretUse
		riskLevel = RiskModerate
		riskScore = 40

	case "mail_send_message":
		cap = CapMessagingSend
		riskLevel = RiskCritical
		riskScore = 85

	case "sphere_write_document":
		cap = CapSphereWrite
		riskLevel = RiskLow
		riskScore = 15

	case "sphere_link_objects":
		// A local, evidence-carrying edge between two stored objects. Same authority class
		// as the other Sphere writes; no host, network, mail or process effect.
		cap = CapSphereWrite
		riskLevel = RiskLow
		riskScore = 15

	case "sphere_list_relations":
		cap = CapSphereRead
		riskLevel = RiskLow
		riskScore = 5

	case "sphere_search":
		// Read-only metadata search over the local object store. No Data payload is
		// returned, so this is a narrower disclosure than the app-specific read tools.
		cap = CapSphereRead
		riskLevel = RiskLow
		riskScore = 5

	case "sphere_attach_file":
		// Reads a workspace-jailed file and copies it into the attachment store. Moderate:
		// file content moves into a durable Sphere object and must stay approval-gated.
		cap = CapSphereWrite
		riskLevel = RiskModerate
		riskScore = 40

	case "sphere_list_attachments":
		// Attachment metadata only (name/size/type/timestamps); no blob content.
		cap = CapSphereRead
		riskLevel = RiskLow
		riskScore = 5

	case "intelligence_status", "global_watch_nexus_context", "global_watch_natural_hazards_context":
		cap = CapIntelRead
		riskLevel = RiskLow
		riskScore = 10

	// The Global Watch presentation controls only change what the operator sees:
	// map focus, time window, open report, layer visibility. Classifying them as
	// intelligence writes made every view change approval-gated and forced the
	// read-only situational profile to hold write authority it must never have.
	// They are view state, so they belong to the navigation capability.
	case "global_watch_toggle_layer", "global_watch_focus_region", "global_watch_time_window",
		"global_watch_open_report", "global_watch_focus":
		cap = CapUINavigation
		riskLevel = RiskLow
		riskScore = 10

	case "navigate_ui":
		cap = CapUINavigation
		riskLevel = RiskSafe
		riskScore = 2

	case "global_watch_schedule_briefing":
		cap = CapIntelWrite
		riskLevel = RiskModerate
		riskScore = 40

	case "osint_timeline_generate", "osint_report_generate", "intelligence_identity_status",
		"intelligence_sync_personal", "intelligence_personal_impact", "intelligence_source_health":
		cap = CapIntelRead
		riskLevel = RiskLow
		riskScore = 10

	case "intelligence_connector_fetch":
		cap = CapIntelSources
		riskLevel = RiskLow
		riskScore = 20

	case "intelligence_propose_observation", "global_watch_observe":
		cap = CapIntelWrite
		riskLevel = RiskModerate
		riskScore = 35

	case "intelligence_create_case", "intelligence_add_entity", "intelligence_link_entities",
		"osint_case_create", "osint_entity_propose", "osint_relation_propose", "osint_evidence_capture",
		"intelligence_set_assessment_status":
		cap = CapIntelWrite
		riskLevel = RiskModerate
		riskScore = 45

	case "intelligence_request_reid", "intelligence_approve_reid":
		cap = CapIntelWrite
		riskLevel = RiskHigh
		riskScore = 75

	case "osint_add_custom_feed", "osint_set_briefing_prompt":
		cap = CapIntelSources
		riskLevel = RiskModerate
		riskScore = 50

	// ── SHADOW OSINT ─────────────────────────────────────────────────
	// SHADOW is a separate intelligence domain with its own sealed store. The
	// read and collection paths stay at the same level as the unified
	// intelligence connector; an explicit analysis writes a sealed dossier and
	// therefore remains approval-gated in interactive mode.
	case "shadow_osint_read":
		cap = CapIntelRead
		riskLevel = RiskLow
		riskScore = 10

	case "shadow_osint_collect":
		cap = CapIntelSources
		riskLevel = RiskLow
		riskScore = 20

	case "shadow_osint_analyze":
		cap = CapIntelWrite
		riskLevel = RiskModerate
		riskScore = 45

	// ── Unified intelligence read projection ─────────────────────────
	// Every one of these tools reads the same canonical SharedIntelStore. They
	// must never be classified as safe-by-default, because an unclassified tool
	// silently falls through to the automatic-allow path.
	case "intelligence_region_status", "intelligence_region_compare", "intelligence_explain_score",
		"intelligence_generate_brief", "intelligence_global_status", "intelligence_recent_changes",
		"intelligence_market_summary", "intelligence_infrastructure_summary",
		"intelligence_conflict_summary", "intelligence_cyber_summary":
		cap = CapIntelRead
		riskLevel = RiskLow
		riskScore = 10

	case "intelligence_collect_source":
		cap = CapIntelSources
		riskLevel = RiskLow
		riskScore = 20

	case "intelligence_create_watchlist", "intelligence_create_alert_rule":
		cap = CapIntelWrite
		riskLevel = RiskModerate
		riskScore = 40

	// ── Sphere workspace mutations ───────────────────────────────────
	case "sphere_manage_trip", "sphere_manage_plan", "sphere_research_capture",
		"sphere_propose_document_change", "sphere_send_to":
		cap = CapSphereWrite
		riskLevel = RiskLow
		riskScore = 15

	case "sphere_market_overview":
		cap = CapMarketRead
		riskLevel = RiskLow
		riskScore = 10

	// ── GEOINT presentation and public geodata ───────────────────────
	case "geo_focus", "geo_layer_enable", "geo_track":
		cap = CapUINavigation
		riskLevel = RiskSafe
		riskScore = 5

	case "geo_contacts_nearest", "geo_cctv_lookup", "geo_correlate":
		cap = CapIntelRead
		riskLevel = RiskLow
		riskScore = 15

	case "media_control":
		cap = CapMediaControl
		riskLevel = RiskLow
		riskScore = 10

	case "youtube_control":
		cap = CapBrowserCtl
		riskLevel = RiskLow
		riskScore = 15

	case "vision_context":
		cap = CapScreenRead
		riskLevel = RiskModerate
		riskScore = 35

	case "gui_control":
		cap = CapGuiMoveMouse // Default
		riskLevel = RiskLow
		riskScore = 15
		threats, riskScore, riskLevel, cap = sg.scanGUIControl(args, threats, riskScore, riskLevel, cap)
	case "gui_window_control":
		cap = CapGuiMoveMouse
		riskLevel = RiskLow
		riskScore = 15
		riskScore, riskLevel, cap = sg.scanGUIWindowControl(args, riskScore, riskLevel, cap)
	}

	if cap == "" && strings.HasPrefix(toolName, "mcp_") {
		cap = CapMCPExec
		riskLevel = RiskHigh
		riskScore = 70
		if sg.reDestructive.MatchString(args) {
			match := sg.reDestructive.FindString(args)
			threats = append(threats, fmt.Sprintf("DESTRUCTIVE_COMMAND_DETECTED: '%s'", match))
			riskScore = 100
			riskLevel = RiskForbidden
		}
	}

	// FAIL-CLOSED: a tool the scanner has no case for has no capability mapping and no
	// risk classification, so it must not fall through to RiskSafe (the pre-fix behaviour
	// auto-allowed it). This is the guard side of VGT-100 FIND-002; the agent profile side
	// is fixed in profileAllows (agent/run_engine_steps.go).
	if cap == "" {
		threats = append(threats, "UNCLASSIFIED_TOOL: Für dieses Werkzeug existiert keine Risiko-/Capability-Zuordnung; Ausführung wird verweigert.")
		riskScore = 100
		riskLevel = RiskForbidden
	}

	if riskScore > 100 {
		riskScore = 100
	}

	isSafe := len(threats) == 0 && riskLevel != RiskForbidden && riskLevel != RiskCritical

	return ThreatReport{
		IsSafe:     isSafe,
		Threats:    threats,
		RiskScore:  riskScore,
		RiskLevel:  riskLevel,
		Capability: cap,
	}
}

func (sg *SecurityGuard) scanSysExecCommand(args string, threats []string, riskScore int, riskLevel RiskLevel) ([]string, int, RiskLevel) {
	var execArgs struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if err := json.Unmarshal([]byte(args), &execArgs); err == nil {
		cmd := strings.ToLower(strings.TrimSpace(execArgs.Command))
		joinedArgs := strings.ToLower(strings.Join(execArgs.Args, " "))
		switch cmd {
		case "powershell", "powershell.exe", "pwsh", "cmd", "cmd.exe", "sh", "bash", "zsh":
			threats = append(threats, fmt.Sprintf("SHELL_INTERPRETER_DETECTED: %s", cmd))
			riskScore = 80
			riskLevel = RiskHigh
		}
		if cmd == "rm" && strings.Contains(joinedArgs, "-rf") {
			threats = append(threats, "DESTRUCTIVE_COMMAND_DETECTED: rm -rf")
			riskScore = 100
			riskLevel = RiskForbidden
		}
		if cmd == "dd" || cmd == "mkfs" || cmd == "format" || cmd == "shred" || cmd == "wipe" {
			threats = append(threats, fmt.Sprintf("DESTRUCTIVE_COMMAND_DETECTED: %s", cmd))
			riskScore = 100
			riskLevel = RiskForbidden
		}
	}

	if sg.reShellInjection.MatchString(args) {
		match := sg.reShellInjection.FindString(args)
		threats = append(threats, fmt.Sprintf("SHELL_INJECTION_DETECTED: Illegales Zeichen '%s'", match))
		riskScore = 90
		riskLevel = RiskCritical
	}

	if sg.reDestructive.MatchString(args) {
		match := sg.reDestructive.FindString(args)
		threats = append(threats, fmt.Sprintf("DESTRUCTIVE_COMMAND_DETECTED: Sabotageversuch '%s'", match))
		riskScore = 100
		riskLevel = RiskForbidden
	}

	if sg.reNetExfil.MatchString(args) {
		match := sg.reNetExfil.FindString(args)
		threats = append(threats, fmt.Sprintf("NETWORK_TOOL_DETECTED: Exfiltration über '%s'", match))
		riskScore = 80
		riskLevel = RiskHigh
	}
	return threats, riskScore, riskLevel
}
