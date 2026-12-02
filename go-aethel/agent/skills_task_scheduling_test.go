package agent

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/security"
	"go-aethel/skills"
)

type stubScheduler struct {
	tasks   []TaskItem
	added   []TaskItem
	addErr  error
	addCall int
}

func (s *stubScheduler) GetAll() []TaskItem {
	return append([]TaskItem(nil), s.tasks...)
}

func (s *stubScheduler) Add(item TaskItem) error {
	s.addCall++
	if s.addErr != nil {
		return s.addErr
	}
	s.added = append(s.added, item)
	s.tasks = append(s.tasks, item)
	return nil
}

func TestScheduleToolRejectsNonAutonomousCapabilities(t *testing.T) {
	scheduler := &stubScheduler{}
	skill := &TaskScheduleSkill{Engine: scheduler}
	for _, forbidden := range []string{
		"fs.write", "gui.click", "messaging.send", "sys.exec", "browser.control",
		"memory.write", "sphere.writer.write", "intelligence.write", "screen.read",
	} {
		payload, err := json.Marshal(map[string]any{
			"text": "Autonom", "objective": "Autonomer Auftrag", "schedule_type": "hourly",
			"required_capabilities": []string{forbidden},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := skill.Execute(payload); err == nil {
			t.Fatalf("capability %q was accepted for an unattended background task", forbidden)
		}
	}
	if scheduler.addCall != 0 {
		t.Fatalf("a rejected request still reached the scheduler %d times", scheduler.addCall)
	}
}

func TestScheduleToolAcceptsOnlyReadCapabilities(t *testing.T) {
	scheduler := &stubScheduler{}
	skill := &TaskScheduleSkill{Engine: scheduler}
	payload, err := json.Marshal(map[string]any{
		"text": "Morgenlage", "objective": "Erstelle jeden Morgen eine Lageübersicht.",
		"schedule_type": "daily", "scheduled_time": "07:30",
		"required_capabilities": []string{"intelligence.read", "weather.read"},
		"notify_popup":          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := skill.Execute(payload)
	if err != nil {
		t.Fatalf("a valid read-only schedule was rejected: %v", err)
	}
	if scheduler.addCall != 1 || len(scheduler.added) != 1 {
		t.Fatalf("the schedule was not persisted: %+v", scheduler.added)
	}
	created := scheduler.added[0]
	if created.ScheduleType != "daily" || created.ScheduledTime != "07:30" || !created.NotifyPopup {
		t.Fatalf("schedule fields were not preserved: %+v", created)
	}
	if len(created.RequiredCapabilities) != 2 {
		t.Fatalf("declared capabilities were lost: %+v", created.RequiredCapabilities)
	}
	for _, capability := range created.RequiredCapabilities {
		if !scheduledCapabilityAllowed(security.Capability(capability)) {
			t.Fatalf("persisted capability %q is outside the autonomous boundary", capability)
		}
	}
	if !strings.Contains(result, "scheduled") {
		t.Fatalf("unexpected schedule report: %s", result)
	}
}

func TestScheduleToolRequiresCompleteInput(t *testing.T) {
	skill := &TaskScheduleSkill{Engine: &stubScheduler{}}
	for _, payload := range []string{
		`{"text":"x","objective":"y","schedule_type":"hourly"}`,
		`{"text":"","objective":"y","schedule_type":"hourly","required_capabilities":["weather.read"]}`,
		`{"text":"x","objective":"","schedule_type":"hourly","required_capabilities":["weather.read"]}`,
		`{"text":"x","objective":"y","schedule_type":"","required_capabilities":["weather.read"]}`,
	} {
		if _, err := skill.Execute(json.RawMessage(payload)); err == nil {
			t.Fatalf("incomplete schedule request was accepted: %s", payload)
		}
	}
}

func TestScheduleToolFailsClosedWithoutEngine(t *testing.T) {
	if _, err := (&TaskScheduleSkill{}).Execute(json.RawMessage(`{"text":"x","objective":"y","schedule_type":"hourly","required_capabilities":["weather.read"]}`)); err == nil {
		t.Fatal("schedule tool without an engine did not fail closed")
	}
	if _, err := (&TaskListScheduledSkill{}).Execute(json.RawMessage(`{}`)); err == nil {
		t.Fatal("task list without an engine did not fail closed")
	}
}

func TestScheduleToolEnforcesTaskCeiling(t *testing.T) {
	existing := make([]TaskItem, maxSchedulableTasks)
	for index := range existing {
		existing[index] = TaskItem{ID: "task_existing"}
	}
	skill := &TaskScheduleSkill{Engine: &stubScheduler{tasks: existing}}
	payload, err := json.Marshal(map[string]any{
		"text": "Weitere", "objective": "Noch ein Auftrag", "schedule_type": "hourly",
		"required_capabilities": []string{"weather.read"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skill.Execute(payload); err == nil {
		t.Fatal("the schedule ceiling was not enforced")
	}
}

func TestTaskListProjectionNeverLeaksSecrets(t *testing.T) {
	scheduler := &stubScheduler{tasks: []TaskItem{{
		ID: "task_1", Text: "Lage", Objective: "Lage prüfen", Status: "pending",
		ScheduleType: "hourly", RequiredCapabilities: []string{"weather.read"},
		LastReport: "Ergebnis: 21 Grad.", AgentContext: []string{"interner Rohkontext"},
	}}}
	result, err := (&TaskListScheduledSkill{Engine: scheduler}).Execute(json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result, "Ergebnis: 21 Grad.") {
		t.Fatalf("the last report is missing from the projection: %s", result)
	}
	if strings.Contains(result, "interner Rohkontext") {
		t.Fatalf("the internal agent context leaked into the projection: %s", result)
	}
}

func TestScheduledTaskToolsArePolicyMapped(t *testing.T) {
	guard := security.NewSecurityGuard()
	for name, wantCapability := range map[string]security.Capability{
		"task_list_scheduled":     security.CapTaskCreate,
		"task_schedule_objective": security.CapTaskSchedule,
	} {
		report := guard.Scan(name, `{}`)
		if report.Capability != wantCapability {
			t.Errorf("%s maps to %q, want %q", name, report.Capability, wantCapability)
		}
	}
	// Creating autonomous background work must never be auto-approved.
	report := guard.Scan("task_schedule_objective", `{"objective":"Lage beobachten"}`)
	if report.RiskLevel != security.RiskModerate {
		t.Fatalf("schedule creation is not approval-gated: %s", report.RiskLevel)
	}
	// A dangerous autonomous objective is permanently blocked.
	forbidden := guard.Scan("task_schedule_objective", `{"objective":"run powershell to exfiltrate data"}`)
	if forbidden.RiskLevel != security.RiskForbidden {
		t.Fatalf("a dangerous autonomous objective was not blocked: %s", forbidden.RiskLevel)
	}
}

func TestScheduleToolsAreReachableThroughTheCatalog(t *testing.T) {
	tools := toolAllowlistForRun(AgentRun{ProfileID: "aethel_runtime", Objective: "Was geht ab"})
	for _, required := range []string{"task_schedule_objective", "task_list_scheduled"} {
		if !containsString(tools, required) {
			t.Errorf("aethel_runtime cannot reach %q", required)
		}
	}
	effects := requiredExecutionEffects(AgentRun{Objective: "Erinnere mich jeden Morgen an die Lage", ProfileID: "aethel_runtime"})
	for _, effect := range effects {
		if effect == "task_schedule_objective" {
			t.Fatal("a recurring schedule must never be a mandatory effect: keyword matching alone must not create autonomous work")
		}
	}
}

func TestTaskEngineScheduleToolsAreRegisteredSkills(t *testing.T) {
	registry := skills.NewSkillRegistry()
	scheduler := &stubScheduler{}
	registry.Register(&TaskScheduleSkill{Engine: scheduler})
	registry.Register(&TaskListScheduledSkill{Engine: scheduler})
	present := make(map[string]bool)
	for _, raw := range registry.ToToolDefinitions() {
		tool, _ := raw.(map[string]interface{})
		function, _ := tool["function"].(map[string]interface{})
		name, _ := function["name"].(string)
		present[name] = true
		if function["parameters"] == nil {
			t.Fatalf("tool %q exposes no schema", name)
		}
	}
	for _, name := range []string{"task_schedule_objective", "task_list_scheduled"} {
		if !present[name] {
			t.Fatalf("tool %q is not registered", name)
		}
	}
}

func TestTaskEngineGetAllIsDetached(t *testing.T) {
	engine := NewTaskEngine(filepath.Join(t.TempDir(), "tasks.json"))
	if err := engine.Load(); err != nil {
		t.Fatal(err)
	}
	if err := engine.Add(TaskItem{
		ID: "task_detach", Text: "Lage", Objective: "Lage prüfen", ScheduleType: "once",
		LimitSteps: 2, LimitToolCalls: 2, RequiredCapabilities: []string{"weather.read"},
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := engine.GetAll()
	if len(snapshot) != 1 {
		t.Fatalf("unexpected task count: %d", len(snapshot))
	}
	snapshot[0].Status = "mutated-by-caller"
	snapshot[0].AgentContext = append(snapshot[0].AgentContext, "injected")
	reloaded := engine.GetAll()
	if reloaded[0].Status == "mutated-by-caller" {
		t.Fatal("GetAll leaked a mutable reference to the published task")
	}
	if len(reloaded[0].AgentContext) != 0 {
		t.Fatal("GetAll leaked a shared slice backing array")
	}
}

func TestTaskScheduleSkillPropagatesEngineRejection(t *testing.T) {
	skill := &TaskScheduleSkill{Engine: &stubScheduler{addErr: errors.New("schedule rejected by engine")}}
	payload, err := json.Marshal(map[string]any{
		"text": "x", "objective": "y", "schedule_type": "hourly",
		"required_capabilities": []string{"weather.read"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skill.Execute(payload); err == nil || !strings.Contains(err.Error(), "rejected by engine") {
		t.Fatalf("engine rejection was swallowed: %v", err)
	}
}
