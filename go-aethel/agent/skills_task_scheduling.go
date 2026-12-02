package agent

// STATUS: DIAMANT VGT SUPREME
//
// Scheduled-background-task control surface for the chat agent.
//
// The background task engine was previously reachable only through the HTTP
// administration endpoint, so "remind me every morning and watch this topic"
// could not be expressed in chat. These two tools close that gap with the same
// boundaries the operator has in the UI:
//
//   - task_list_scheduled    read-only view of the operator's scheduled tasks
//   - task_schedule_objective  create exactly one scheduled task
//
// A scheduled task may only declare the closed set of read-only, autonomous
// capabilities (scheduledTaskTools). A model can therefore never grant itself
// workspace mutation, message sending, GUI control or process execution for
// unattended execution.

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"go-aethel/security"
)

const (
	maxSchedulableTasks     = 32
	maxScheduleObjectiveLen = 4000
)

// TaskScheduler is the bounded administration surface of the background engine.
type TaskScheduler interface {
	GetAll() []TaskItem
	Add(item TaskItem) error
}

// AutonomousCapabilities returns the closed set of capabilities an unattended
// background task may declare. Operator surfaces must offer exactly this set:
// anything else is rejected by the engine, so offering it would be a promise the
// runtime cannot keep.
func AutonomousCapabilities() []string {
	seen := make(map[string]bool, len(scheduledTaskTools))
	result := make([]string, 0, len(scheduledTaskTools))
	for _, capability := range scheduledTaskTools {
		value := string(capability)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

// TaskListScheduledSkill lists the operator's scheduled background tasks.
type TaskListScheduledSkill struct {
	Engine TaskScheduler
}

func (s *TaskListScheduledSkill) Name() string { return "task_list_scheduled" }

func (s *TaskListScheduledSkill) Description() string {
	return "Listet die zeitgesteuerten Hintergrundauftraege des Operators mit Status, Zeitplan, Modell, deklarierten Faehigkeiten und letztem Bericht auf. Nur lesend."
}

func (s *TaskListScheduledSkill) RiskLevel() security.RiskLevel { return security.RiskSafe }

func (s *TaskListScheduledSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}, "additionalProperties": false}
}

func (s *TaskListScheduledSkill) Execute(args json.RawMessage) (string, error) {
	if len(args) > 0 && string(args) != "null" && string(args) != "{}" {
		if err := json.Unmarshal(args, &struct{}{}); err != nil {
			return "", errors.New("invalid task list arguments")
		}
	}
	if s == nil || s.Engine == nil {
		return "", errors.New("task engine unavailable")
	}
	tasks := s.Engine.GetAll()
	projected := make([]map[string]interface{}, 0, len(tasks))
	for _, task := range tasks {
		projected = append(projected, map[string]interface{}{
			"id":               task.ID,
			"text":             task.Text,
			"objective":        clampTaskReport(task.Objective),
			"status":           task.Status,
			"schedule_type":    task.ScheduleType,
			"scheduled_time":   task.ScheduledTime,
			"interval_seconds": task.IntervalSeconds,
			"cron_expression":  task.CronExpression,
			"next_run_at":      task.NextRunAt,
			"model_id":         task.ModelID,
			"capabilities":     task.RequiredCapabilities,
			"run_count":        task.RunCount,
			"last_run_at":      task.LastRunAt,
			"last_report":      clampTaskReport(task.LastReport),
		})
	}
	encoded, err := json.Marshal(map[string]interface{}{"authority": "operator_schedule", "count": len(projected), "tasks": projected})
	if err != nil {
		return "", errors.New("scheduled tasks could not be encoded")
	}
	return string(encoded), nil
}

// TaskScheduleSkill creates exactly one scheduled background task.
type TaskScheduleSkill struct {
	Engine TaskScheduler
}

type scheduleTaskArgs struct {
	Text                 string   `json:"text"`
	Objective            string   `json:"objective"`
	ScheduleType         string   `json:"schedule_type"`
	ScheduledTime        string   `json:"scheduled_time"`
	IntervalSeconds      int      `json:"interval_seconds"`
	CronExpression       string   `json:"cron_expression"`
	RequiredCapabilities []string `json:"required_capabilities"`
	ModelID              string   `json:"model_id"`
	NotifyPopup          bool     `json:"notify_popup"`
}

func (s *TaskScheduleSkill) Name() string { return "task_schedule_objective" }

func (s *TaskScheduleSkill) Description() string {
	return "Legt genau einen zeitgesteuerten Hintergrundauftrag an (once, hourly, daily, weekly, interval, cron). Der Auftrag darf ausschliesslich lesende, autonome Faehigkeiten deklarieren. Nur verwenden, wenn der Operator ausdruecklich eine wiederkehrende oder terminierte Ausfuehrung verlangt."
}

func (s *TaskScheduleSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }

func (s *TaskScheduleSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"text":             map[string]interface{}{"type": "string", "maxLength": 300, "description": "Kurzer Anzeigename des Auftrags."},
			"objective":        map[string]interface{}{"type": "string", "maxLength": maxScheduleObjectiveLen, "description": "Vollstaendiges Operatorziel fuer den Hintergrundlauf."},
			"schedule_type":    map[string]interface{}{"type": "string", "enum": []string{"once", "hourly", "daily", "weekly", "interval", "cron"}},
			"scheduled_time":   map[string]interface{}{"type": "string", "description": "Uhrzeit HH:MM, nur fuer schedule_type daily."},
			"interval_seconds": map[string]interface{}{"type": "integer", "minimum": 60, "maximum": 604800, "description": "Intervall in Sekunden, nur fuer schedule_type interval."},
			"cron_expression":  map[string]interface{}{"type": "string", "description": "Fuenfteiliger Cron-Ausdruck, nur fuer schedule_type cron."},
			"required_capabilities": map[string]interface{}{
				"type": "array", "maxItems": 8, "items": map[string]interface{}{"type": "string"},
				"description": "Ausschliesslich lesende Faehigkeiten, z. B. intelligence.read, weather.read, market.read, browser.open_url, intelligence.manage_sources.",
			},
			"model_id":     map[string]interface{}{"type": "string", "maxLength": 256, "description": "Optionales Modell aus der Registry. Leer lassen, damit Aethel das guenstigste konfigurierte Modell waehlt."},
			"notify_popup": map[string]interface{}{"type": "boolean", "description": "Operator nach jedem Lauf benachrichtigen."},
		},
		"required":             []string{"text", "objective", "schedule_type", "required_capabilities"},
		"additionalProperties": false,
	}
}

func (s *TaskScheduleSkill) Execute(args json.RawMessage) (string, error) {
	if s == nil || s.Engine == nil {
		return "", errors.New("task engine unavailable")
	}
	var input scheduleTaskArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("invalid scheduled task arguments")
	}
	text := strings.TrimSpace(input.Text)
	objective := strings.TrimSpace(input.Objective)
	if text == "" || objective == "" {
		return "", errors.New("a scheduled task needs a title and a complete objective")
	}
	scheduleType := strings.ToLower(strings.TrimSpace(input.ScheduleType))
	if scheduleType == "" {
		return "", errors.New("a scheduled task needs an explicit schedule type")
	}
	if len(input.RequiredCapabilities) == 0 {
		return "", errors.New("a scheduled task must declare at least one read-only capability")
	}
	// The autonomous capability boundary is data, not prompt text: a background
	// job can never be granted mutation, messaging, GUI or process authority.
	normalized := make([]string, 0, len(input.RequiredCapabilities))
	for _, declared := range input.RequiredCapabilities {
		capability := taskCapability(declared)
		if !scheduledCapabilityAllowed(capability) {
			return "", fmt.Errorf("capability %q is not permitted for an autonomous background task", declared)
		}
		normalized = append(normalized, string(capability))
	}
	if existing := s.Engine.GetAll(); len(existing) >= maxSchedulableTasks {
		return "", fmt.Errorf("the operator schedule already holds %d tasks", len(existing))
	}

	task := TaskItem{
		ID:                   fmt.Sprintf("task_%d", time.Now().UnixNano()),
		Text:                 text,
		Objective:            objective,
		Status:               "pending",
		ScheduleType:         scheduleType,
		ScheduledTime:        strings.TrimSpace(input.ScheduledTime),
		IntervalSeconds:      input.IntervalSeconds,
		CronExpression:       strings.TrimSpace(input.CronExpression),
		RequiredCapabilities: normalized,
		ModelID:              strings.TrimSpace(input.ModelID),
		NotifyPopup:          input.NotifyPopup,
		RiskLevel:            "Moderate",
		LimitSteps:           5,
		LimitToolCalls:       10,
	}
	if err := s.Engine.Add(task); err != nil {
		return "", err
	}
	encoded, err := json.Marshal(map[string]interface{}{
		"status":        "scheduled",
		"id":            task.ID,
		"schedule_type": task.ScheduleType,
		"capabilities":  task.RequiredCapabilities,
		"model_id":      task.ModelID,
		"note":          "Der Auftrag laeuft ausschliesslich mit den deklarierten lesenden Faehigkeiten.",
	})
	if err != nil {
		return "", errors.New("scheduled task could not be reported")
	}
	return string(encoded), nil
}
