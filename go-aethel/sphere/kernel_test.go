// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/kernel_test.go
// Purpose: Tests for the Sphere kernel, its manifests, its health payload and the store-to-bus
// event wiring (SPH-011, SPH-013, SPH-015).

package sphere

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestKernelRegistersManifestsAndReportsHealth(t *testing.T) {
	store, err := NewObjectStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	kernel := NewKernel(store)

	for _, manifest := range DefaultAppManifests() {
		if err := kernel.RegisterApp(manifest); err != nil {
			t.Fatalf("register %s: %v", manifest.AppID, err)
		}
	}

	apps := kernel.Apps()
	if len(apps) != 15 {
		t.Fatalf("registered %d apps, want 15", len(apps))
	}
	if apps[0].AppID != "aethel" {
		t.Fatalf("apps are not sorted by app id: first is %q", apps[0].AppID)
	}

	health := kernel.Health()
	if health.Status != "ok" {
		t.Fatalf("health status = %q, want ok", health.Status)
	}
	if health.Version != KernelVersion {
		t.Fatalf("health version = %q, want %q", health.Version, KernelVersion)
	}
	if len(health.Apps) != 15 {
		t.Fatalf("health lists %d apps, want 15", len(health.Apps))
	}
	if !health.Store.Ready {
		t.Fatal("health reports an attached store as not ready")
	}
	if health.CommandCount != 0 {
		t.Fatalf("health claims %d commands, but none were registered", health.CommandCount)
	}
}

func TestKernelWithoutStoreReportsDegradedInsteadOfHealthyZero(t *testing.T) {
	kernel := NewKernel(nil)
	health := kernel.Health()
	if health.Status != "degraded" {
		t.Fatalf("kernel without a store reports status %q, want degraded", health.Status)
	}
	if len(health.Degraded) == 0 {
		t.Fatal("degraded health carries no reason")
	}
}

func TestRegisterAppRejectsIncompleteManifest(t *testing.T) {
	kernel := NewKernel(nil)
	if err := kernel.RegisterApp(AppManifest{AppID: "", Title: "x", Version: "1"}); err == nil {
		t.Fatal("manifest without app_id was accepted")
	}
	if err := kernel.RegisterApp(AppManifest{AppID: "x", Title: "", Version: "1"}); err == nil {
		t.Fatal("manifest without a title was accepted")
	}
	if err := kernel.RegisterApp(AppManifest{AppID: "x", Title: "x", Version: ""}); err == nil {
		t.Fatal("manifest without a version was accepted")
	}
}

func TestEveryDefaultManifestIsComplete(t *testing.T) {
	seen := make(map[string]bool)
	for _, manifest := range DefaultAppManifests() {
		if seen[manifest.AppID] {
			t.Fatalf("duplicate app id %q", manifest.AppID)
		}
		seen[manifest.AppID] = true
		if len(manifest.Capabilities) == 0 {
			t.Fatalf("app %q declares no capabilities", manifest.AppID)
		}
		if len(manifest.Commands) > 0 && len(manifest.RequiredServices) == 0 {
			t.Fatalf("app %q declares commands but no required services", manifest.AppID)
		}
		for _, commandID := range manifest.Commands {
			if commandID == "" {
				t.Fatalf("app %q declares an empty command id", manifest.AppID)
			}
		}
	}
}

// TestDefaultManifestsNameTheSameAppsAsTheFrontendRegistry keeps the two registries honest.
//
// The frontend owns rendering and geometry; the backend owns object types, commands and
// services. They are allowed to hold different fields, but not different apps: an app that
// exists in only one of them is either a button that opens nothing or a service nobody can
// reach.
func TestDefaultManifestsNameTheSameAppsAsTheFrontendRegistry(t *testing.T) {
	path := filepath.Join("..", "frontend", "modules", "sphere", "app_registry.js")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read frontend app registry: %v", err)
	}

	pattern := regexp.MustCompile(`(?m)^    ([a-z0-9_]+): \{`)
	matches := pattern.FindAllStringSubmatch(string(content), -1)
	if len(matches) == 0 {
		t.Fatal("found no app ids in the frontend registry; the extraction pattern is stale")
	}

	frontendApps := make(map[string]bool, len(matches))
	for _, match := range matches {
		frontendApps[match[1]] = true
	}

	backendApps := make(map[string]bool)
	for _, manifest := range DefaultAppManifests() {
		backendApps[manifest.AppID] = true
	}

	for appID := range frontendApps {
		if !backendApps[appID] {
			t.Errorf("frontend registers app %q but the backend manifest list does not", appID)
		}
	}
	for appID := range backendApps {
		if !frontendApps[appID] {
			t.Errorf("backend manifest registers app %q but the frontend registry does not", appID)
		}
	}
}

// TestStoreWritesReachTheEventBus proves the wiring, not just the bus.
//
// The bus could be perfect and still receive nothing if the store were never connected. This
// drives the real store and reads the events back off the bus.
func TestStoreWritesReachTheEventBus(t *testing.T) {
	store, err := NewObjectStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	kernel := NewKernel(store)
	bus := kernel.Events()

	object := &SphereObject{
		ID:    "DOC-EVENT-1",
		Type:  TypeDocument,
		Title: "Ereignis-Dokument",
	}
	if err := store.Put(object); err != nil {
		t.Fatalf("put: %v", err)
	}
	assertLastEvent(t, bus, EventObjectCreated, object.ID)

	object.Title = "Ereignis-Dokument (geändert)"
	if err := store.Put(object); err != nil {
		t.Fatalf("update: %v", err)
	}
	assertLastEvent(t, bus, EventObjectUpdated, object.ID)

	if _, err := store.Delete(object.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	assertLastEvent(t, bus, EventObjectDeleted, object.ID)

	if _, err := store.Restore(object.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	assertLastEvent(t, bus, EventObjectRestored, object.ID)

	if _, err := store.Delete(object.ID); err != nil {
		t.Fatalf("delete before purge: %v", err)
	}
	if _, err := store.Purge(object.ID); err != nil {
		t.Fatalf("purge: %v", err)
	}
	assertLastEvent(t, bus, EventObjectPurged, object.ID)
}

func assertLastEvent(t *testing.T, bus *EventBus, eventType string, objectID string) {
	t.Helper()
	recent := bus.Recent(1)
	if len(recent) != 1 {
		t.Fatalf("expected one event of type %s, the bus holds none", eventType)
	}
	event := recent[0]
	if event.Type != eventType {
		t.Fatalf("last event type = %q, want %q", event.Type, eventType)
	}
	if event.ObjectID != objectID {
		t.Fatalf("last event object = %q, want %q", event.ObjectID, objectID)
	}
	if event.SchemaVersion != EventSchemaVersion {
		t.Fatalf("event schema version = %d, want %d", event.SchemaVersion, EventSchemaVersion)
	}
}

func TestCommandEventRecordsActorAndCorrelation(t *testing.T) {
	store, err := NewObjectStore(t.TempDir())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	kernel := NewKernel(store)
	kernel.PublishCommandEvent(CommandResult{CommandID: "sphere.test.create", ObjectID: "DOC-9", AppID: "writer", Status: "ok"}, "OPERATOR", "corr-1")

	events := kernel.Events().Recent(1)
	if len(events) != 1 {
		t.Fatal("command event was not published")
	}
	event := events[0]
	if event.Type != EventCommandRun {
		t.Fatalf("event type = %q, want %q", event.Type, EventCommandRun)
	}
	if event.Actor != "OPERATOR" || event.CorrelationID != "corr-1" {
		t.Fatalf("actor/correlation not recorded: actor=%q correlation=%q", event.Actor, event.CorrelationID)
	}

	payload, err := json.Marshal(event.Payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if string(payload) == "" || !regexp.MustCompile(`sphere\.test\.create`).Match(payload) {
		t.Fatalf("payload does not name the command: %s", payload)
	}
}
