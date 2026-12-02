// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/kernel.go
// Purpose: SphereKernel — app manifest registry, health, event bus and command router (SPH-011, SPH-013).
//
// Before this file there was no object called "the Sphere kernel". Handlers reached into a
// package-global pointer, each engine was constructed in one initialisation function, and no
// caller could ask what an app is, what it needs, or whether the workspace is healthy. The
// kernel is that one object: it owns the store-facing services, the event bus and the command
// router, and it answers for them.

package sphere

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// KernelVersion names the contract version of this kernel, so a bridge or a test can tell
// which shape of manifest and health payload it is talking to.
const KernelVersion = "1.0"

// AppManifest is the stable server-side contract of one Sphere app (SPH-013).
//
// It describes what the backend offers, not how the app looks: the frontend registry owns the
// renderer, geometry and accent. Both lists name the same app IDs, and a test asserts that, so
// an app cannot exist in one registry and be missing from the other.
type AppManifest struct {
	AppID            string           `json:"app_id"`
	Title            string           `json:"title"`
	Version          string           `json:"version"`
	Desktops         []VirtualDesktop `json:"desktops,omitempty"`
	ObjectTypes      []ObjectType     `json:"object_types,omitempty"`
	Commands         []string         `json:"commands,omitempty"`
	Capabilities     []string         `json:"capabilities,omitempty"`
	RequiredServices []string         `json:"required_services,omitempty"`
	MultiInstance    bool             `json:"multi_instance"`
	ExportFormats    []string         `json:"export_formats,omitempty"`
}

// StoreHealth reports what the kernel knows about persistence, without exposing paths.
type StoreHealth struct {
	Ready          bool `json:"ready"`
	LiveObjects    int  `json:"live_objects"`
	DeletedObjects int  `json:"deleted_objects"`
	Persisted      bool `json:"persisted"`
}

// KernelHealth is the diagnostics payload (SPH-020's backend half).
type KernelHealth struct {
	Status             string        `json:"status"`
	Version            string        `json:"version"`
	EventSchemaVersion int           `json:"event_schema_version"`
	StartedAt          time.Time     `json:"started_at"`
	Apps               []AppManifest `json:"apps"`
	CommandCount       int           `json:"command_count"`
	RetainedEvents     int           `json:"retained_events"`
	LatestEventSeq     uint64        `json:"latest_event_seq"`
	Store              StoreHealth   `json:"store"`
	Degraded           []string      `json:"degraded,omitempty"`
}

// Kernel owns the Sphere platform services.
type Kernel struct {
	mu        sync.RWMutex
	apps      map[string]AppManifest
	bus       *EventBus
	router    *CommandRouter
	store     *ObjectStore
	startedAt time.Time
}

// NewKernel returns a kernel bound to the workspace store.
//
// The store's event sink is connected here and nowhere else, so every object write the store
// performs becomes a KernelEvent without each engine remembering to publish one.
func NewKernel(store *ObjectStore) *Kernel {
	kernel := &Kernel{
		apps:      make(map[string]AppManifest),
		bus:       NewEventBus(256),
		router:    NewCommandRouter(),
		store:     store,
		startedAt: time.Now().UTC(),
	}
	if store != nil {
		store.SetEventSink(func(event KernelEvent) {
			kernel.bus.Publish(event)
		})
	}
	return kernel
}

// RegisterApp adds or replaces an app manifest. A replacement is deliberate: the kernel is
// built once at start and a manifest can be corrected by a later registration, but the AppID
// is what makes it the same app.
func (k *Kernel) RegisterApp(manifest AppManifest) error {
	if strings.TrimSpace(manifest.AppID) == "" {
		return errors.New("sphere: app manifest has no app_id")
	}
	if strings.TrimSpace(manifest.Title) == "" {
		return fmt.Errorf("sphere: app %q has no title", manifest.AppID)
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return fmt.Errorf("sphere: app %q has no version", manifest.AppID)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.apps[manifest.AppID] = manifest
	return nil
}

// Apps returns the manifests sorted by AppID.
func (k *Kernel) Apps() []AppManifest {
	k.mu.RLock()
	defer k.mu.RUnlock()
	manifests := make([]AppManifest, 0, len(k.apps))
	for _, manifest := range k.apps {
		manifests = append(manifests, manifest)
	}
	sort.Slice(manifests, func(i, j int) bool { return manifests[i].AppID < manifests[j].AppID })
	return manifests
}

// App returns one manifest.
func (k *Kernel) App(appID string) (AppManifest, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	manifest, exists := k.apps[appID]
	return manifest, exists
}

// Events exposes the bus.
func (k *Kernel) Events() *EventBus { return k.bus }

// Commands exposes the command router.
func (k *Kernel) Commands() *CommandRouter { return k.router }

// Store exposes the workspace store the kernel was built on.
func (k *Kernel) Store() *ObjectStore { return k.store }

// Health reports the kernel's real state.
//
// It never invents a value: the store counts are read from the store, and an unavailable store
// produces status "degraded" with the reason named instead of a healthy-looking zero.
func (k *Kernel) Health() KernelHealth {
	health := KernelHealth{
		Status:             "ok",
		Version:            KernelVersion,
		EventSchemaVersion: EventSchemaVersion,
		StartedAt:          k.startedAt,
		Apps:               k.Apps(),
		CommandCount:       k.router.Len(),
		RetainedEvents:     k.bus.Len(),
		LatestEventSeq:     k.bus.Latest(),
	}

	if k.store == nil {
		health.Status = "degraded"
		health.Degraded = append(health.Degraded, "object store is not attached")
		return health
	}

	live, deleted := k.store.ObjectCounts()
	health.Store = StoreHealth{
		Ready:          true,
		LiveObjects:    live,
		DeletedObjects: deleted,
		Persisted:      live+deleted > 0,
	}
	return health
}

// PublishCommandEvent records that a command ran and what it produced.
//
// The object store already emits object.* events for its own writes; this is the caller-side
// fact (who asked, which command, which correlation ID) that the store cannot know.
func (k *Kernel) PublishCommandEvent(event CommandResult, actor string, correlationID string) {
	payload := map[string]interface{}{
		"command_id": event.CommandID,
		"status":     event.Status,
	}
	if event.ObjectID != "" {
		payload["object_id"] = event.ObjectID
	}
	if event.Message != "" {
		payload["message"] = event.Message
	}
	k.bus.Publish(KernelEvent{
		Type:          EventCommandRun,
		Actor:         actor,
		SourceApp:     event.AppID,
		CorrelationID: correlationID,
		ObjectID:      event.ObjectID,
		Payload:       payload,
	})
}

// DefaultAppManifests is the server-side description of the fifteen registered Sphere apps.
//
// The lists are facts about the backend: an object type an app persists, the commands it
// registered, the services it needs. Maturity is deliberately absent — that is measured in
// docs/sphere_productization_gap.json and claiming it in a manifest would duplicate a verdict
// that changes with each batch.
func DefaultAppManifests() []AppManifest {
	return []AppManifest{
		{
			AppID: "aethel", Title: "AETHEL CONSOLE", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopPersonal, DesktopWork, DesktopResearch, DesktopTravel, DesktopProject, DesktopIncident},
			ObjectTypes:      []ObjectType{TypeConversation, TypeRun},
			Commands:         []string{"sphere.send_to"},
			Capabilities:     []string{"chat.write", "run.read"},
			RequiredServices: []string{"chat", "run_engine"},
		},
		{
			AppID: "browser", Title: "AETHEL BROWSER // MULTI-TAB", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopResearch},
			Capabilities:     []string{"network.public.read", "browser.navigate", "browser.interact"},
			RequiredServices: []string{"browser_session", "web_fetch"},
			MultiInstance:    true,
		},
		{
			AppID: "dashboard", Title: "PERSONAL DASHBOARD", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopPersonal},
			Commands:         []string{"sphere.search"},
			Capabilities:     []string{"object.read", "weather.read", "market.read"},
			RequiredServices: []string{"object_store", "global_watch"},
			MultiInstance:    true,
		},
		{
			AppID: "files", Title: "VAULT EXPLORER", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopPersonal, DesktopWork, DesktopResearch, DesktopTravel, DesktopProject, DesktopIncident},
			ObjectTypes:      []ObjectType{TypeFile},
			Capabilities:     []string{"file.read", "file.write"},
			RequiredServices: []string{"workspace", "object_store"},
			MultiInstance:    true,
		},
		{
			AppID: "live", Title: "LIVE FLOW", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopWork, DesktopResearch},
			ObjectTypes:      []ObjectType{TypeRun},
			Capabilities:     []string{"run.read"},
			RequiredServices: []string{"run_engine"},
		},
		{
			AppID: "mail", Title: "MAIL DESK", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopPersonal, DesktopWork},
			Capabilities:     []string{"mail.read"},
			RequiredServices: []string{"mailbox"},
		},
		{
			AppID: "market", Title: "MARKET ENGINE", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopWork, DesktopResearch},
			Capabilities:     []string{"market.read"},
			RequiredServices: []string{"global_watch"},
			MultiInstance:    true,
		},
		{
			AppID: "notes", Title: "NOTES", Version: "2.0",
			Desktops:      []VirtualDesktop{DesktopPersonal, DesktopWork, DesktopResearch},
			Capabilities:  []string{"note.read", "note.write"},
			MultiInstance: true,
		},
		{
			AppID: "planner", Title: "MASTER PLANNER // GOALS & RUNS", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopWork, DesktopProject},
			ObjectTypes:      []ObjectType{TypePlan, TypeTask},
			Commands:         []string{"sphere.plan.create"},
			Capabilities:     []string{"planner.read", "planner.write"},
			RequiredServices: []string{"object_store", "planner"},
			MultiInstance:    true,
		},
		{
			AppID: "research", Title: "RESEARCH DESK // EVIDENCE", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopResearch},
			ObjectTypes:      []ObjectType{TypeProject, TypeResearchItem, TypeSource},
			Commands:         []string{"sphere.research.clip.add", "sphere.research.project.create"},
			Capabilities:     []string{"research.read", "research.write"},
			RequiredServices: []string{"object_store", "research"},
			MultiInstance:    true,
		},
		{
			AppID: "runs", Title: "RUN DESK", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopWork, DesktopResearch},
			ObjectTypes:      []ObjectType{TypeRun},
			Capabilities:     []string{"run.read", "run.write"},
			RequiredServices: []string{"run_engine"},
		},
		{
			AppID: "terminal", Title: "TERMINAL", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopWork, DesktopIncident},
			Capabilities:     []string{"process.run", "task.write"},
			RequiredServices: []string{"process_broker", "task_engine"},
			MultiInstance:    true,
		},
		{
			AppID: "travel", Title: "TRIP PLANNER // GLOBAL WATCH", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopTravel},
			ObjectTypes:      []ObjectType{TypeTrip, TypeBooking, TypePlace, TypeAlert},
			Commands:         []string{"sphere.trip.create"},
			Capabilities:     []string{"travel.read", "travel.write", "globalwatch.read"},
			RequiredServices: []string{"object_store", "travel", "global_watch"},
			MultiInstance:    true,
		},
		{
			AppID: "weather", Title: "WEATHER SATELLITE PULSE", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopPersonal, DesktopTravel},
			Capabilities:     []string{"weather.read"},
			RequiredServices: []string{"global_watch"},
			MultiInstance:    true,
		},
		{
			AppID: "writer", Title: "AETHEL WRITER // CANVAS", Version: "2.0",
			Desktops:         []VirtualDesktop{DesktopWork},
			ObjectTypes:      []ObjectType{TypeDocument},
			Commands:         []string{"sphere.document.create"},
			Capabilities:     []string{"document.read", "document.write"},
			RequiredServices: []string{"object_store", "documents"},
			MultiInstance:    true,
			ExportFormats:    []string{"html", "markdown"},
		},
	}
}
