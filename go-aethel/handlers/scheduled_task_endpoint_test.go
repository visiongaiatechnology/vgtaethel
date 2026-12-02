// STATUS: DIAMANT VGT SUPREME
package handlers

// SCHEDULED TASK ENDPOINT CONTRACT
//
// The operator panel is only as good as the endpoint behind it. These tests run
// the real HTTP handler against a real task engine and assert the exact contract
// the panel depends on: the field names it reads, the request it sends, and the
// rejections it surfaces to the operator.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/agent"
	"go-aethel/provider"
)

func scheduledTaskEndpoint(t *testing.T) *agent.TaskEngine {
	t.Helper()
	engine := agent.NewTaskEngine(filepath.Join(t.TempDir(), "tasks.json"))
	if err := engine.Load(); err != nil {
		t.Fatalf("task engine load failed: %v", err)
	}
	previous := state
	state = &appState{tasks: engine, providers: provider.NewProviderRegistry()}
	t.Cleanup(func() { state = previous })
	return engine
}

func postScheduledTask(t *testing.T, body map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/kernel/tasks/", bytes.NewReader(encoded))
	recorder := httptest.NewRecorder()
	handleKernelTasks(recorder, request)
	return recorder
}

func TestScheduledTaskEndpointAcceptsThePanelRequest(t *testing.T) {
	engine := scheduledTaskEndpoint(t)
	recorder := postScheduledTask(t, map[string]interface{}{
		"text":                  "Morgenlage",
		"objective":             "Erstelle jeden Morgen eine kompakte Lageuebersicht.",
		"schedule_type":         "daily",
		"scheduled_time":        "07:30",
		"required_capabilities": []string{"intelligence.read", "weather.read"},
		"model_id":              "",
		"notify_popup":          true,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("the panel request was rejected: %d %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Status string `json:"status"`
		ID     string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unexpected response body: %v", err)
	}
	if response.Status != "success" || response.ID == "" {
		t.Fatalf("unexpected response: %+v", response)
	}
	tasks := engine.GetAll()
	if len(tasks) != 1 || tasks[0].ID != response.ID {
		t.Fatalf("the task was not persisted: %+v", tasks)
	}
	if !tasks[0].NotifyPopup || tasks[0].ScheduleType != "daily" || tasks[0].ScheduledTime != "07:30" {
		t.Fatalf("schedule fields were not preserved: %+v", tasks[0])
	}
}

// TestScheduledTaskEndpointListMatchesThePanelContract pins the read model: the
// panel renders these exact JSON names, so a rename on the server would leave it
// silently blank.
func TestScheduledTaskEndpointListMatchesThePanelContract(t *testing.T) {
	engine := scheduledTaskEndpoint(t)
	if recorder := postScheduledTask(t, map[string]interface{}{
		"text": "Lage", "objective": "Erstelle eine Lageuebersicht.",
		"schedule_type": "interval", "interval_seconds": 3600,
		"required_capabilities": []string{"weather.read"},
	}); recorder.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", recorder.Code, recorder.Body.String())
	}
	request := httptest.NewRequest(http.MethodGet, "/v1/kernel/tasks/", nil)
	recorder := httptest.NewRecorder()
	handleKernelTasks(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("listing failed: %d", recorder.Code)
	}
	var tasks []map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &tasks); err != nil {
		t.Fatalf("the listing is not a task array: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("unexpected task count: %d", len(tasks))
	}
	for _, field := range []string{
		"id", "text", "objective", "status", "schedule_type",
		"interval_seconds", "required_capabilities", "last_report", "last_run_at",
	} {
		if _, present := tasks[0][field]; !present {
			t.Errorf("the task listing omits %q, which the operator panel renders unconditionally", field)
		}
	}
	// Optional fields carry `omitempty`, so the panel reads them with a fallback.
	// When they are set they must still be delivered, otherwise the operator
	// would see a schedule the panel never received.
	scheduledTaskEndpoint(t)
	if recorder := postScheduledTask(t, map[string]interface{}{
		"text": "Morgenlage", "objective": "Erstelle eine Lageuebersicht.",
		"schedule_type": "daily", "scheduled_time": "07:30",
		"required_capabilities": []string{"weather.read"},
		"model_id":              "deepseek/deepseek-flash", "notify_popup": true,
	}); recorder.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", recorder.Code, recorder.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/v1/kernel/tasks/", nil)
	recorder = httptest.NewRecorder()
	handleKernelTasks(recorder, request)
	if err := json.Unmarshal(recorder.Body.Bytes(), &tasks); err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 {
		t.Fatalf("unexpected task count: %d", len(tasks))
	}
	for _, field := range []string{"scheduled_time", "model_id", "notify_popup", "next_run_at"} {
		if _, present := tasks[0][field]; !present {
			t.Errorf("the task listing dropped the set field %q", field)
		}
	}
	_ = engine
}

func TestScheduledTaskEndpointRejectsNonAutonomousCapabilities(t *testing.T) {
	engine := scheduledTaskEndpoint(t)
	for _, capability := range []string{"fs.write", "sys.exec", "messaging.send", "gui.click", "memory.write"} {
		recorder := postScheduledTask(t, map[string]interface{}{
			"text": "Unzulaessig", "objective": "Ein unbeaufsichtigter Auftrag.",
			"schedule_type": "hourly", "required_capabilities": []string{capability},
		})
		if recorder.Code == http.StatusOK {
			t.Fatalf("capability %q was accepted for an unattended task", capability)
		}
	}
	if tasks := engine.GetAll(); len(tasks) != 0 {
		t.Fatalf("a rejected request still created a task: %+v", tasks)
	}
}

func TestScheduledTaskEndpointRejectsUnregisteredModel(t *testing.T) {
	engine := scheduledTaskEndpoint(t)
	recorder := postScheduledTask(t, map[string]interface{}{
		"text": "Modell", "objective": "Ein unbeaufsichtigter Auftrag.",
		"schedule_type": "hourly", "required_capabilities": []string{"weather.read"},
		"model_id": "vendor/does-not-exist",
	})
	if recorder.Code == http.StatusOK {
		t.Fatal("an unregistered model was accepted, so every run would fail at provider selection")
	}
	if tasks := engine.GetAll(); len(tasks) != 0 {
		t.Fatalf("a rejected request still created a task: %+v", tasks)
	}
}

func TestScheduledTaskEndpointRequiresATitle(t *testing.T) {
	scheduledTaskEndpoint(t)
	recorder := postScheduledTask(t, map[string]interface{}{
		"objective": "Ohne Titel", "schedule_type": "hourly",
		"required_capabilities": []string{"weather.read"},
	})
	if recorder.Code == http.StatusOK {
		t.Fatal("a task without a title was accepted")
	}
}

func TestScheduledTaskLifecycleActionsAreReachable(t *testing.T) {
	engine := scheduledTaskEndpoint(t)
	if recorder := postScheduledTask(t, map[string]interface{}{
		"text": "Lage", "objective": "Erstelle eine Lageuebersicht.",
		"schedule_type": "interval", "interval_seconds": 3600,
		"required_capabilities": []string{"weather.read"},
	}); recorder.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", recorder.Code, recorder.Body.String())
	}
	taskID := engine.GetAll()[0].ID

	for _, action := range []string{"run", "pause"} {
		request := httptest.NewRequest(http.MethodPost, "/v1/kernel/tasks/"+taskID+"/"+action, nil)
		recorder := httptest.NewRecorder()
		handleKernelTasksPath(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("action %q failed: %d %s", action, recorder.Code, recorder.Body.String())
		}
	}

	request := httptest.NewRequest(http.MethodDelete, "/v1/kernel/tasks/"+taskID, nil)
	recorder := httptest.NewRecorder()
	handleKernelTasksPath(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", recorder.Code, recorder.Body.String())
	}
	if tasks := engine.GetAll(); len(tasks) != 0 {
		t.Fatalf("the task survived deletion: %+v", tasks)
	}
}

func TestScheduledTaskEndpointRejectsUnknownFields(t *testing.T) {
	scheduledTaskEndpoint(t)
	encoded := []byte(`{"text":"Lage","objective":"Ziel","schedule_type":"hourly","required_capabilities":["weather.read"],"unexpected":true}`)
	request := httptest.NewRequest(http.MethodPost, "/v1/kernel/tasks/", bytes.NewReader(encoded))
	recorder := httptest.NewRecorder()
	handleKernelTasks(recorder, request)
	if recorder.Code == http.StatusOK || !strings.Contains(recorder.Body.String(), "invalid task payload") {
		t.Fatalf("an unknown field was tolerated: %d %s", recorder.Code, recorder.Body.String())
	}
}
