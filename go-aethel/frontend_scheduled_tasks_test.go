// STATUS: DIAMANT VGT SUPREME
package main

// SCHEDULED TASK PANEL WIRING
//
// The kernel task engine, its HTTP endpoint and the five API helpers all existed
// for a long time while nothing in the interface ever called them: unattended
// work could only be created through the chat. These assertions pin the wiring
// so the panel cannot silently become orphaned again — the failure mode was not
// a broken feature but an unreachable one.

import (
	_ "embed"
	"regexp"
	"strings"
	"testing"

	"go-aethel/agent"
)

//go:embed frontend/modules/tasks.js
var scheduledTasksRuntime []byte

//go:embed frontend/index.html
var scheduledTasksMarkup []byte

func scheduledPanelSource() string {
	return string(scheduledTasksRuntime) + "\n" + string(scheduledTasksMarkup)
}

func TestScheduledTaskPanelIsWiredToTheKernelEndpoint(t *testing.T) {
	script := string(scheduledTasksRuntime)
	for _, helper := range []string{"api.getTasks(", "api.addTask(", "api.runTaskManual(", "api.pauseTaskManual(", "api.deleteTask("} {
		if !strings.Contains(script, helper) {
			t.Errorf("the scheduled task panel never calls %s", helper)
		}
	}
	for _, handler := range []string{"fetchScheduledTasks", "addScheduledTask", "buildScheduledTaskCard"} {
		if !strings.Contains(script, handler) {
			t.Errorf("the scheduled task controller is missing %s", handler)
		}
	}
	for _, wiring := range []string{"sched-btn-add", "sched-list-refresh"} {
		if !strings.Contains(script, wiring) || !strings.Contains(string(scheduledTasksMarkup), wiring) {
			t.Errorf("%q must be present in both the markup and the event wiring", wiring)
		}
	}
}

func TestScheduledTaskPanelElementsExistInTheMarkup(t *testing.T) {
	script := string(scheduledTasksRuntime)
	markup := string(scheduledTasksMarkup)
	// Every element id the controller reads must exist in the shipped document,
	// otherwise the panel renders and silently does nothing.
	pattern := regexp.MustCompile(`getElementById\('(sched-[a-z-]+)'\)`)
	matches := pattern.FindAllStringSubmatch(script, -1)
	if len(matches) < 6 {
		t.Fatalf("the controller reads only %d scheduled-task fields; the scan is broken", len(matches))
	}
	seen := make(map[string]bool)
	for _, match := range matches {
		id := match[1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if !strings.Contains(markup, `id="`+id+`"`) {
			t.Errorf("the controller reads %q, which the document does not define", id)
		}
	}
}

// TestScheduledTaskPanelOffersOnlyAutonomousCapabilities is the cross-layer
// invariant: the capability list the interface offers must be exactly the set
// the engine accepts for an unattended run. A wider list is a promise the
// runtime cannot keep, a narrower one hides authority the operator has.
func TestScheduledTaskPanelOffersOnlyAutonomousCapabilities(t *testing.T) {
	script := string(scheduledTasksRuntime)
	start := strings.Index(script, "const AUTONOMOUS_CAPABILITY_CHOICES")
	if start < 0 {
		t.Fatal("the panel does not declare its capability choices")
	}
	end := strings.Index(script[start:], "];")
	if end < 0 {
		t.Fatal("the capability choice list is not terminated")
	}
	block := script[start : start+end]
	offered := make(map[string]bool)
	for _, match := range regexp.MustCompile(`'([a-z][a-z._]+)'`).FindAllStringSubmatch(block, -1) {
		offered[match[1]] = true
	}
	if len(offered) == 0 {
		t.Fatal("the capability choice list is empty")
	}
	accepted := make(map[string]bool)
	for _, capability := range agent.AutonomousCapabilities() {
		accepted[capability] = true
		if !offered[capability] {
			t.Errorf("the engine accepts %q for an unattended task, but the panel does not offer it", capability)
		}
	}
	for capability := range offered {
		if !accepted[capability] {
			t.Errorf("the panel offers %q, which the engine rejects for an unattended task", capability)
		}
	}
}

func TestScheduledTaskPanelKeepsTheAutonomousBoundaryVisible(t *testing.T) {
	markup := string(scheduledTasksMarkup)
	// The operator must be told that these runs are unattended and read-only
	// before they create one.
	lower := strings.ToLower(markup)
	if !strings.Contains(lower, "unbeaufsichtigt") {
		t.Error("the panel does not state that the task runs unattended")
	}
	if !strings.Contains(lower, "lesende faehigkeiten") {
		t.Error("the panel does not state the read-only capability boundary")
	}
}

func TestRunCardsSurfaceTheDelegationRelation(t *testing.T) {
	script := string(scheduledTasksRuntime)
	for _, field := range []string{"delegated_run_ids", "parent_run_id", "delegation_depth"} {
		if !strings.Contains(script, field) {
			t.Errorf("the run card does not surface %q, so a delegated sub-run is invisible to the operator", field)
		}
	}
	if !strings.Contains(script, "UNTERLAUF ") {
		t.Error("the run card does not list the child runs")
	}
}

func TestScheduledTaskPanelUsesOnlyServerConfirmedFieldNames(t *testing.T) {
	script := string(scheduledTasksRuntime)
	// These are the JSON field names of agent.TaskItem; a rename on the server
	// would leave the panel rendering empty values.
	for _, field := range []string{
		"schedule_type", "scheduled_time", "interval_seconds", "cron_expression",
		"required_capabilities", "next_run_at", "last_run_at", "last_report",
		"run_count", "model_id", "notify_popup",
	} {
		if !strings.Contains(script, field) {
			t.Errorf("the panel does not read the server field %q", field)
		}
	}
}

func TestScheduledTaskPanelAvoidsUnsafeRendering(t *testing.T) {
	// Task reports and objectives are untrusted, model-adjacent content. They
	// must only ever be written through textContent.
	script := string(scheduledTasksRuntime)
	for _, forbidden := range []string{"innerHTML", "outerHTML", "document.write", "insertAdjacentHTML"} {
		if strings.Contains(script, forbidden) {
			t.Errorf("the scheduled task panel uses the unsafe sink %q", forbidden)
		}
	}
}
