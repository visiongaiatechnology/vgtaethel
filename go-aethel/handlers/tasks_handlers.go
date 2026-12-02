package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go-aethel/agent"
	"go-aethel/skills"
)

func handleChecklist(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		skills.CurrentChecklistMu.Lock()
		defer skills.CurrentChecklistMu.Unlock()
		if skills.CurrentChecklist == nil {
			json.NewEncoder(w).Encode([]interface{}{})
		} else {
			json.NewEncoder(w).Encode(skills.CurrentChecklist)
		}
		return
	}

	if r.Method == http.MethodPost {
		var req []map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		skills.CurrentChecklistMu.Lock()
		skills.CurrentChecklist = req
		skills.CurrentChecklistMu.Unlock()
		json.NewEncoder(w).Encode(map[string]string{"status": "success"})
		return
	}
}

func handleKernelTasks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		list := state.tasks.GetAll()
		if list == nil {
			list = []agent.TaskItem{}
		}
		json.NewEncoder(w).Encode(list)
		return
	} else if r.Method == http.MethodPost {
		var req struct {
			Text                 string   `json:"text"`
			Objective            string   `json:"objective"`
			ScheduleType         string   `json:"schedule_type"`
			ScheduledTime        string   `json:"scheduled_time"`
			IntervalSeconds      int      `json:"interval_seconds"`
			CronExpression       string   `json:"cron_expression"`
			RequiredCapabilities []string `json:"required_capabilities"`
			NotifyPopup          bool     `json:"notify_popup"`
			RiskLevel            string   `json:"risk_level"`
			ModelID              string   `json:"model_id"`
			ReasoningEffort      string   `json:"reasoning_effort"`
			LimitSteps           int      `json:"limit_steps"`
			LimitToolCalls       int      `json:"limit_tool_calls"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			http.Error(w, "invalid task payload", http.StatusBadRequest)
			return
		}

		if req.Text == "" {
			http.Error(w, "Task description is required", http.StatusBadRequest)
			return
		}

		id := fmt.Sprintf("task_%d", time.Now().UnixNano())
		objective := req.Objective
		if objective == "" {
			objective = req.Text
		}
		scheduleType := req.ScheduleType
		if scheduleType == "" {
			scheduleType = "once"
		}
		riskLevel := req.RiskLevel
		if riskLevel == "" {
			riskLevel = "Moderate"
		}
		// The operator picks any model from the registry. An empty selection is
		// legal: the runtime then resolves the least-cost configured model, so a
		// task never depends on one vendor.
		modelID := strings.TrimSpace(req.ModelID)
		if modelID != "" && state != nil && state.providers != nil {
			if _, registered := state.providers.Resolve(modelID); !registered {
				http.Error(w, "Selected model is not registered", http.StatusBadRequest)
				return
			}
		}
		limitSteps, limitToolCalls := req.LimitSteps, req.LimitToolCalls
		if limitSteps <= 0 {
			limitSteps = 5
		}
		if limitToolCalls <= 0 {
			limitToolCalls = 10
		}

		task := agent.TaskItem{
			ID:                   id,
			Text:                 req.Text,
			Objective:            objective,
			Done:                 false,
			Status:               "pending",
			ScheduleType:         scheduleType,
			ScheduledTime:        req.ScheduledTime,
			IntervalSeconds:      req.IntervalSeconds,
			CronExpression:       req.CronExpression,
			RequiredCapabilities: req.RequiredCapabilities,
			NotifyPopup:          req.NotifyPopup,
			RiskLevel:            riskLevel,
			ModelID:              modelID,
			ReasoningEffort:      strings.ToLower(strings.TrimSpace(req.ReasoningEffort)),
			LimitSteps:           limitSteps,
			LimitToolCalls:       limitToolCalls,
		}

		err := state.tasks.Add(task)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		json.NewEncoder(w).Encode(map[string]string{"status": "success", "id": id})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func handleKernelTasksPath(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Methods", "POST, DELETE, GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}

	path := r.URL.Path
	path = strings.TrimPrefix(path, "/v1/kernel/tasks/")

	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		handleKernelTasks(w, r)
		return
	}

	id := parts[0]

	if len(parts) == 2 {
		action := parts[1]
		if action == "run" && r.Method == http.MethodPost {
			err := state.tasks.TriggerManual(id)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"status": "success"})
			return
		}
		if action == "pause" && r.Method == http.MethodPost {
			err := state.tasks.Pause(id)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"status": "success"})
			return
		}
	}

	if r.Method == http.MethodDelete {
		err := state.tasks.Delete(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"status": "success"})
		return
	}

	http.Error(w, "Not found", http.StatusNotFound)
}
