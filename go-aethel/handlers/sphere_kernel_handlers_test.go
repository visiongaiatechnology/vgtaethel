// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_kernel_handlers_test.go
// Purpose: HTTP tests for the Sphere kernel control plane — health, manifests, commands and the
// event cursor (SPH-011, SPH-013, SPH-014, SPH-015).

package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func getKernelHealth(t *testing.T) map[string]interface{} {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/v1/sphere/kernel", nil)
	recorder := httptest.NewRecorder()
	HandleSphereKernel(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("kernel health answered %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode kernel health: %v", err)
	}
	return payload
}

func dispatchCommand(t *testing.T, request map[string]interface{}) (int, map[string]interface{}) {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encode command request: %v", err)
	}
	httpRequest := httptest.NewRequest(http.MethodPost, "/v1/sphere/commands", strings.NewReader(string(body)))
	recorder := httptest.NewRecorder()
	HandleSphereCommands(recorder, httpRequest)
	var payload map[string]interface{}
	_ = json.Unmarshal(recorder.Body.Bytes(), &payload)
	return recorder.Code, payload
}

func TestKernelHealthReportsAppsAndCommands(t *testing.T) {
	initTestSphereEnv(t)

	health := getKernelHealth(t)

	if version, _ := health["version"].(string); strings.TrimSpace(version) == "" {
		t.Fatalf("health carries no kernel version: %v", health)
	}
	apps, ok := health["apps"].([]interface{})
	if !ok || len(apps) != 15 {
		t.Fatalf("health reports %v apps, want 15", health["apps"])
	}
	commandCount, _ := health["command_count"].(float64)
	if int(commandCount) != 9 {
		t.Fatalf("health reports %d commands, want 9", int(commandCount))
	}
	store, _ := health["store"].(map[string]interface{})
	if ready, _ := store["ready"].(bool); !ready {
		t.Fatalf("health reports the store as not ready: %v", store)
	}
}

func TestEveryManifestCommandIsRegisteredInTheRouter(t *testing.T) {
	initTestSphereEnv(t)

	service, err := getSphereService()
	if err != nil {
		t.Fatalf("getSphereService: %v", err)
	}
	router := service.Kernel().Commands()

	for _, manifest := range service.Kernel().Apps() {
		for _, commandID := range manifest.Commands {
			command, exists := router.Lookup(commandID)
			if !exists {
				t.Errorf("app %q advertises command %q, which the router does not have", manifest.AppID, commandID)
				continue
			}
			if command.AppID != manifest.AppID {
				t.Errorf("command %q belongs to app %q but app %q advertises it", commandID, command.AppID, manifest.AppID)
			}
			if strings.TrimSpace(command.Capability) == "" {
				t.Errorf("command %q has no capability", commandID)
			}
		}
	}
}

func TestCommandListAndDispatchCreatesAPersistedDocument(t *testing.T) {
	initTestSphereEnv(t)

	listRequest := httptest.NewRequest(http.MethodGet, "/v1/sphere/commands", nil)
	listRecorder := httptest.NewRecorder()
	HandleSphereCommands(listRecorder, listRequest)
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("command list answered %d", listRecorder.Code)
	}
	var list map[string]interface{}
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode command list: %v", err)
	}
	if count, _ := list["count"].(float64); int(count) != 9 {
		t.Fatalf("command list reports %d commands, want 9", int(count))
	}

	status, payload := dispatchCommand(t, map[string]interface{}{
		"command_id": "sphere.document.create",
		"actor":      "OPERATOR",
		"params":     map[string]string{"title": "Kernel-Testdokument"},
	})
	if status != http.StatusOK {
		t.Fatalf("dispatch answered %d: %v", status, payload)
	}
	command, _ := payload["command"].(map[string]interface{})
	objectID, _ := command["object_id"].(string)
	if objectID == "" {
		t.Fatalf("dispatch returned no object id: %v", payload)
	}

	service, err := getSphereService()
	if err != nil {
		t.Fatalf("getSphereService: %v", err)
	}
	object, exists := service.GetStore().Get(objectID)
	if !exists {
		t.Fatalf("command reported object %q but the store does not contain it", objectID)
	}
	if string(object.Type) != "document" {
		t.Fatalf("stored object type = %q, want document", object.Type)
	}

	// The event stream must show both facts: the object was created and a command ran.
	eventsRequest := httptest.NewRequest(http.MethodGet, "/v1/sphere/events?since=0", nil)
	eventsRecorder := httptest.NewRecorder()
	HandleSphereEvents(eventsRecorder, eventsRequest)
	if eventsRecorder.Code != http.StatusOK {
		t.Fatalf("events answered %d: %s", eventsRecorder.Code, eventsRecorder.Body.String())
	}
	var eventsPayload struct {
		Events []struct {
			Type     string `json:"type"`
			ObjectID string `json:"object_id"`
		} `json:"events"`
		LatestSeq uint64 `json:"latest_seq"`
	}
	if err := json.Unmarshal(eventsRecorder.Body.Bytes(), &eventsPayload); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if eventsPayload.LatestSeq < 2 {
		t.Fatalf("latest_seq = %d, expected at least the object and command events", eventsPayload.LatestSeq)
	}
	seenCreated, seenCommand := false, false
	for _, event := range eventsPayload.Events {
		if event.Type == "object.created" && event.ObjectID == objectID {
			seenCreated = true
		}
		if event.Type == "command.executed" {
			seenCommand = true
		}
	}
	if !seenCreated {
		t.Errorf("event stream does not contain object.created for %q: %+v", objectID, eventsPayload.Events)
	}
	if !seenCommand {
		t.Errorf("event stream does not contain command.executed: %+v", eventsPayload.Events)
	}
}

func TestCommandDispatchClassifiesClientErrors(t *testing.T) {
	initTestSphereEnv(t)

	status, payload := dispatchCommand(t, map[string]interface{}{"command_id": "sphere.does.not.exist"})
	if status != http.StatusNotFound {
		t.Fatalf("unknown command answered %d, want 404: %v", status, payload)
	}

	status, payload = dispatchCommand(t, map[string]interface{}{
		"command_id": "sphere.document.create",
		"params":     map[string]string{},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("missing parameter answered %d, want 400: %v", status, payload)
	}
}

func TestEventCursorSkipsAlreadySeenEvents(t *testing.T) {
	initTestSphereEnv(t)

	status, _ := dispatchCommand(t, map[string]interface{}{
		"command_id": "sphere.document.create",
		"params":     map[string]string{"title": "Cursor-Test"},
	})
	if status != http.StatusOK {
		t.Fatalf("dispatch answered %d", status)
	}

	service, err := getSphereService()
	if err != nil {
		t.Fatalf("getSphereService: %v", err)
	}
	latest := service.Kernel().Events().Latest()
	if latest == 0 {
		t.Fatal("no events were published")
	}

	request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/sphere/events?since=%d", latest), nil)
	recorder := httptest.NewRecorder()
	HandleSphereEvents(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("events answered %d", recorder.Code)
	}
	var payload struct {
		Count  int    `json:"count"`
		Latest uint64 `json:"latest_seq"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if payload.Count != 0 {
		t.Fatalf("since=%d returned %d events, want none", latest, payload.Count)
	}
	if payload.Latest < latest {
		t.Fatalf("latest_seq went backwards: %d < %d", payload.Latest, latest)
	}
}

func TestEventEndpointRejectsANonNumericCursor(t *testing.T) {
	initTestSphereEnv(t)

	request := httptest.NewRequest(http.MethodGet, "/v1/sphere/events?since=abc", nil)
	recorder := httptest.NewRecorder()
	HandleSphereEvents(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("non-numeric cursor answered %d, want 400", recorder.Code)
	}
}
