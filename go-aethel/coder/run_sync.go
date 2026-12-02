// STATUS: DIAMANT VGT SUPREME
package coder

// RUN PROJECTION
//
// A coder session is a transport view over the durable agent run. Everything in
// this file is a pure projection of AgentRun records onto the operator surface:
// events, validation rows, counters and the deterministic verification
// observation. No I/O, no locks and no mutation of the run happen here, which is
// what makes the projection testable without a manager.
//
// The verification observation is deliberately derived from the agent contract
// (agent.ObserveRunVerification) instead of being re-classified here: the runtime
// rejection of an unverified completion and the operator-facing status must be
// the same decision, or the UI and the contract would disagree.

import (
	"encoding/json"
	"fmt"
	"strings"

	"go-aethel/agent"
)

func eventsFromRun(sessionID string, run agent.AgentRun) []CoderEvent {
	result := make([]CoderEvent, 0, len(run.Trace))
	steps := make(map[string]agent.RunStep, len(run.Steps))
	for _, step := range run.Steps {
		steps[step.ID] = step
	}
	for _, trace := range run.Trace {
		step := steps[trace.StepID]
		eventType := eventTypeForTrace(trace.Event, step.ToolName)
		status := eventStatusForTrace(trace.Event)
		if step.ID != "" {
			switch step.Status {
			case agent.StepVerified:
				status = EventSuccess
			case agent.StepFailed:
				status = EventFailed
			case agent.StepRunning:
				status = EventRunning
			case agent.StepWaitingApproval:
				status = EventQueued
			case agent.StepPending:
				status = EventQueued
			}
		}
		if trace.Event == "model_turn" {
			for index := len(result) - 1; index >= 0; index-- {
				if result[index].Type == "ANALYSIS" && result[index].Status == EventRunning {
					result[index].Status = EventSuccess
					break
				}
			}
		}
		event := CoderEvent{ID: fmt.Sprintf("%s-event-%d", sessionID, trace.Sequence), SessionID: sessionID, Timestamp: trace.Timestamp, Type: eventType, Status: status, Title: eventTitle(trace.Event, step), Summary: redactSecrets(trace.Detail)}
		if step.ToolName == "fs_read_file" || step.ToolName == "fs_write_file" || step.ToolName == "fs_replace_file_content" {
			event.Path = extractJSONText(step.ToolArgs, "path")
		}
		if step.ToolName == "sys_exec_cmd" {
			event.Command = redactedCommand(step.ToolArgs)
		}
		if !step.StartedAt.IsZero() && !step.FinishedAt.IsZero() {
			event.DurationMS = step.FinishedAt.Sub(step.StartedAt).Milliseconds()
		}
		result = append(result, event)
	}
	return result
}

func validationsFromRun(run agent.AgentRun) []CoderValidationResult {
	result := []CoderValidationResult{}
	for _, step := range run.Steps {
		if step.ToolName != "sys_exec_cmd" {
			continue
		}
		command := redactedCommand(step.ToolArgs)
		lower := strings.ToLower(command)
		name := "Command"
		if strings.Contains(lower, "test") {
			name = "Tests"
		} else if strings.Contains(lower, "lint") || strings.Contains(lower, "vet") {
			name = "Lint"
		} else if strings.Contains(lower, "build") {
			name = "Build"
		} else {
			continue
		}
		status := "QUEUED"
		failed, passed := 0, 0
		if step.Status == agent.StepVerified {
			status, passed = "PASS", 1
		} else if step.Status == agent.StepFailed {
			status, failed = "FAIL", 1
		} else if step.Status == agent.StepRunning {
			status = "RUNNING"
		}
		duration := int64(0)
		if !step.StartedAt.IsZero() && !step.FinishedAt.IsZero() {
			duration = step.FinishedAt.Sub(step.StartedAt).Milliseconds()
		}
		result = append(result, CoderValidationResult{ID: step.ID, Name: name, Command: command, Status: status, Passed: passed, Failed: failed, DurationMS: duration, Output: redactSecrets(clamp(firstNonEmpty(step.Result, step.Error), 2000))})
	}
	return result
}

// verificationFromRun converts the agent's deterministic observation into the
// operator-facing verification record. Command and output are redacted because
// the session document is transported to the UI: a command argument can contain
// a credential even when the tool result itself was clean.
func verificationFromRun(run agent.AgentRun) CoderVerification {
	observation := agent.ObserveRunVerification(run)
	verification := CoderVerification{
		Status:   observation.Status,
		Required: observation.Required,
		Command:  redactSecrets(clamp(observation.Command, 300)),
		Output:   redactSecrets(clamp(observation.Output, 800)),
		StepID:   observation.StepID,
	}
	if verification.Status == "" {
		verification.Status = agent.VerificationNotRequired
	}
	if !observation.ObservedAt.IsZero() {
		observed := observation.ObservedAt.UTC()
		verification.ObservedAt = &observed
	}
	return verification
}

func statsForSession(session CoderSession, run agent.AgentRun) CoderStats {
	stats := CoderStats{FilesChanged: len(session.ChangedFiles), DurationMS: session.DurationMS}
	for _, file := range session.ChangedFiles {
		stats.LinesAdded += file.Additions
		stats.LinesDeleted += file.Deletions
		switch file.Status {
		case "ADDED":
			stats.FilesAdded++
		case "DELETED":
			stats.FilesDeleted++
		default:
			stats.FilesModified++
		}
	}
	for _, step := range run.Steps {
		if step.ToolName == "sys_exec_cmd" {
			stats.CommandsRun++
		}
	}
	for _, validation := range session.ValidationResults {
		stats.TestsPassed += validation.Passed
		stats.TestsFailed += validation.Failed
	}
	return stats
}

func mapRunStatus(run agent.AgentRun) SessionStatus {
	switch run.Status {
	case agent.RunQueued:
		return StatusPlanning
	case agent.RunRunning:
		if run.AgentTurn == 0 {
			return StatusPlanning
		}
		return StatusRunning
	case agent.RunWaitingApproval, agent.RunPaused:
		return StatusWaitingApproval
	case agent.RunCompleted:
		return StatusCompleted
	case agent.RunCancelled:
		return StatusCancelled
	case agent.RunFailed:
		return StatusFailed
	default:
		return StatusCreated
	}
}

func eventTypeForTrace(event, tool string) string {
	switch tool {
	case "fs_read_file", "fs_list_dir":
		return "READ_FILE"
	case "fs_write_file":
		return "CREATE_FILE"
	case "fs_replace_file_content":
		return "EDIT_FILE"
	case "sys_exec_cmd":
		return "COMMAND"
	}
	switch {
	case event == "model_started":
		return "ANALYSIS"
	case event == "model_turn":
		return "DECISION"
	case strings.Contains(event, "approval"):
		return "APPROVAL"
	case strings.Contains(event, "failed"), strings.Contains(event, "error"):
		return "ERROR"
	case event == "completed":
		return "FINAL"
	case event == "created", strings.Contains(event, "planned"):
		return "PLAN"
	case strings.Contains(event, "verified"):
		return "CHECKPOINT"
	default:
		return "SEARCH"
	}
}

func eventStatusForTrace(event string) EventStatus {
	switch {
	case strings.Contains(event, "failed"), strings.Contains(event, "error"):
		return EventFailed
	case strings.Contains(event, "cancel"):
		return EventCancelled
	case strings.Contains(event, "started"), strings.Contains(event, "running"):
		return EventRunning
	case strings.Contains(event, "planned"), strings.Contains(event, "created"):
		return EventQueued
	default:
		return EventSuccess
	}
}

func eventTitle(event string, step agent.RunStep) string {
	if step.Title != "" {
		return step.Title
	}
	return strings.ReplaceAll(strings.Title(strings.ReplaceAll(event, "_", " ")), "  ", " ") //nolint:staticcheck -- stable presentation only.
}

func redactedCommand(raw json.RawMessage) string {
	var input struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return ""
	}
	return redactSecrets(strings.Join(append([]string{input.Command}, input.Args...), " "))
}

func extractJSONText(raw json.RawMessage, key string) string {
	var input map[string]interface{}
	if json.Unmarshal(raw, &input) != nil {
		return ""
	}
	value, _ := input[key].(string)
	return value
}

func redactSecrets(value string) string {
	patterns := []string{"authorization:", "api_key", "apikey", "password", "private key", "token="}
	lower := strings.ToLower(value)
	for _, pattern := range patterns {
		if index := strings.Index(lower, pattern); index >= 0 {
			end := strings.IndexAny(value[index:], " \r\n\t")
			if end < 0 {
				end = len(value) - index
			}
			value = value[:index] + "[REDACTED]" + value[index+end:]
			lower = strings.ToLower(value)
		}
	}
	return clamp(value, 3000)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
