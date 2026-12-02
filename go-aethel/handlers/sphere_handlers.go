// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_handlers.go
// Purpose: HTTP Handlers for Sphere 2.0 Desktop Workspace, Universal Object Store, Context Bus, and Cross-App Workflows

package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
	"go-aethel/sphere"
	"go-aethel/sphere/attachments"
	"go-aethel/sphere/browser"
	"go-aethel/sphere/documents"
	"go-aethel/sphere/notes"
	"go-aethel/sphere/planner"
	"go-aethel/sphere/relations"
	"go-aethel/sphere/research"
	"go-aethel/sphere/travel"
)

var (
	sphereSvcMu          sync.RWMutex
	globalSphereSvc      *sphere.Service
	globalTravelEng      *travel.Engine
	globalDocEng         *documents.Engine
	globalPlanEng        *planner.Engine
	globalResEng         *research.Engine
	globalNotesEng       *notes.Engine
	globalRelationsEng   *relations.Engine
	globalAttachmentsEng *attachments.Engine
	globalBrowserMgr     *browser.SessionManager
)

// InitSphereServices initializes all backend Sphere engines and the kernel registry.
//
// The globals are assigned only after the manifests and commands registered cleanly. A
// half-initialised workspace — engines in place but no command plane — would answer every
// Sphere request with something subtly broken instead of refusing, so the function fails closed
// and getSphereService reports the failure.
func InitSphereServices(workspaceDir string) (*sphere.Service, error) {
	sphereSvcMu.Lock()
	defer sphereSvcMu.Unlock()

	svc, err := sphere.NewService(workspaceDir)
	if err != nil {
		return nil, err
	}
	store := svc.GetStore()
	travelEng := travel.NewEngine(store)
	docEng := documents.NewEngine(store)
	planEng := planner.NewEngine(store)
	resEng := research.NewEngine(store)
	notesEng := notes.NewEngine(store)
	relationsEng := relations.NewEngine(store)
	attachmentsEng := attachments.NewEngine(store, filepath.Join(workspaceDir, "sphere", "attachments"))
	browserMgr := browser.NewSessionManager()

	kernel := svc.Kernel()
	if err := registerSphereApps(kernel); err != nil {
		return nil, fmt.Errorf("register sphere app manifests: %w", err)
	}
	if err := registerSphereCommands(kernel, docEng, planEng, resEng, travelEng, svc); err != nil {
		return nil, fmt.Errorf("register sphere commands: %w", err)
	}

	globalSphereSvc = svc
	globalTravelEng = travelEng
	globalDocEng = docEng
	globalPlanEng = planEng
	globalResEng = resEng
	globalNotesEng = notesEng
	globalRelationsEng = relationsEng
	globalAttachmentsEng = attachmentsEng
	globalBrowserMgr = browserMgr

	return svc, nil
}

// SphereRuntime is the set of live Sphere engines that the HTTP handlers and
// the agent tool composition must share.
//
// It exists because the agent's Sphere tools were registered with nil engines:
// every "create trip / plan / research item / document" call reported success
// while persisting nothing, and the Writer tool wrote a legacy HTML file that
// the Writer UI stopped reading after SPH-061. A second engine set over the
// same files would be worse than none — two writers, one store — so the agent
// receives exactly the engines the handlers use.
//
// A nil *SphereRuntime is a valid value meaning "workspace not initialised";
// the accessors below return nil for each engine so a skill fails closed with
// an explicit message instead of pretending to have saved something.
type SphereRuntime struct {
	Service     *sphere.Service
	Documents   *documents.Engine
	Travel      *travel.Engine
	Planner     *planner.Engine
	Research    *research.Engine
	Notes       *notes.Engine
	Relations   *relations.Engine
	Attachments *attachments.Engine
	Browser     *browser.SessionManager
}

// SphereEngines returns the live engines, or nil when the Sphere workspace has
// not been initialised yet. Callers must treat nil as "not available".
func SphereEngines() *SphereRuntime {
	sphereSvcMu.RLock()
	defer sphereSvcMu.RUnlock()
	if globalSphereSvc == nil {
		return nil
	}
	return &SphereRuntime{
		Service:     globalSphereSvc,
		Documents:   globalDocEng,
		Travel:      globalTravelEng,
		Planner:     globalPlanEng,
		Research:    globalResEng,
		Notes:       globalNotesEng,
		Relations:   globalRelationsEng,
		Attachments: globalAttachmentsEng,
		Browser:     globalBrowserMgr,
	}
}

// DocumentEngine returns the document engine or nil. It is nil-receiver safe so
// a composition root can pass an absent runtime without a branch per tool.
func (runtime *SphereRuntime) DocumentEngine() *documents.Engine {
	if runtime == nil {
		return nil
	}
	return runtime.Documents
}

// TravelEngine returns the trip engine or nil. Nil-receiver safe.
func (runtime *SphereRuntime) TravelEngine() *travel.Engine {
	if runtime == nil {
		return nil
	}
	return runtime.Travel
}

// PlannerEngine returns the plan engine or nil. Nil-receiver safe.
func (runtime *SphereRuntime) PlannerEngine() *planner.Engine {
	if runtime == nil {
		return nil
	}
	return runtime.Planner
}

// ResearchEngine returns the research engine or nil. Nil-receiver safe.
func (runtime *SphereRuntime) ResearchEngine() *research.Engine {
	if runtime == nil {
		return nil
	}
	return runtime.Research
}

// NotesEngine returns the notes engine or nil. Nil-receiver safe.
func (runtime *SphereRuntime) NotesEngine() *notes.Engine {
	if runtime == nil {
		return nil
	}
	return runtime.Notes
}

// RelationsEngine returns the relation engine or nil. Nil-receiver safe.
func (runtime *SphereRuntime) RelationsEngine() *relations.Engine {
	if runtime == nil {
		return nil
	}
	return runtime.Relations
}

// AttachmentsEngine returns the attachment engine or nil. Nil-receiver safe.
func (runtime *SphereRuntime) AttachmentsEngine() *attachments.Engine {
	if runtime == nil {
		return nil
	}
	return runtime.Attachments
}

// SendToService returns the Sphere service that dispatches cross-app transfers,
// or nil. Nil-receiver safe.
func (runtime *SphereRuntime) SendToService() *sphere.Service {
	if runtime == nil {
		return nil
	}
	return runtime.Service
}

// Store returns the shared object store, or nil. Nil-receiver safe. It exists so a
// read-only agent tool can be handed the store without also receiving the full service.
func (runtime *SphereRuntime) Store() *sphere.ObjectStore {
	if runtime == nil || runtime.Service == nil {
		return nil
	}
	return runtime.Service.GetStore()
}

// getSphereService returns the lazily initialised Sphere workspace.
//
// It used to panic when initialisation failed. Every Sphere HTTP handler calls
// it, so a persistent failure — an unavailable workspace directory, a sealed
// store that cannot be read — produced a raw panic and a dropped connection on
// every single request, with no explanation for the operator. The failure is
// returned instead so each handler can answer with a clear, actionable error.
func getSphereService() (*sphere.Service, error) {
	sphereSvcMu.RLock()
	svc := globalSphereSvc
	sphereSvcMu.RUnlock()
	if svc != nil {
		return svc, nil
	}
	initialized, err := InitSphereServices(security.WorkspaceDir)
	if err != nil {
		return nil, fmt.Errorf("sphere workspace unavailable: %w", err)
	}
	return initialized, nil
}

// sphereUnavailable answers a Sphere handler whose workspace could not be
// initialised. The response is opaque about internals but explicit about the
// condition, so the operator can act instead of retrying a dead endpoint.
func sphereUnavailable(w http.ResponseWriter, err error) {
	log.Printf("[SPHERE] workspace unavailable: %v", err)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":   "sphere_unavailable",
		"message": "Der Sphere-Workspace ist nicht verfügbar. Prüfe das Arbeitsverzeichnis und versuche es erneut.",
	})
}

// HandleSphereState handles GET and POST for desktop layout, virtual desktops, and window coordinates.
func HandleSphereState(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	svc, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	store := svc.GetStore()

	if r.Method == http.MethodGet {
		state := store.GetWorkspaceState()
		_ = json.NewEncoder(w).Encode(state)
		return
	}

	if r.Method == http.MethodPost {
		var incoming sphere.DesktopWorkspaceState
		decoder := json.NewDecoder(r.Body)
		if err := decoder.Decode(&incoming); err != nil {
			http.Error(w, `{"error":"Invalid workspace state JSON"}`, http.StatusBadRequest)
			return
		}

		if err := store.SaveWorkspaceState(incoming); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"Failed to save state: %s"}`, err.Error()), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "success"})
		return
	}

	http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
}

// HandleSphereObjects provides Universal Object Store CRUD.
func HandleSphereObjects(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	svc, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	store := svc.GetStore()

	switch r.Method {
	case http.MethodGet:
		// Metadata-only id lookup for the relation panels: they store counterpart ids and need
		// display titles without receiving the objects' Data payloads.
		if rawIDs := strings.TrimSpace(r.URL.Query().Get("ids")); rawIDs != "" {
			ids := strings.Split(rawIDs, ",")
			if len(ids) > 20 {
				writeJSONStatus(w, "too many ids (max 20)", http.StatusBadRequest)
				return
			}
			type objectHeader struct {
				ID        string            `json:"id"`
				Type      sphere.ObjectType `json:"type"`
				Title     string            `json:"title"`
				Summary   string            `json:"summary,omitempty"`
				UpdatedAt time.Time         `json:"updated_at"`
			}
			headers := make([]objectHeader, 0, len(ids))
			for _, rawID := range ids {
				id := strings.TrimSpace(rawID)
				if id == "" {
					continue
				}
				object, exists := store.Get(id)
				if !exists || object == nil {
					continue
				}
				headers = append(headers, objectHeader{
					ID:        object.ID,
					Type:      object.Type,
					Title:     object.Title,
					Summary:   object.Summary,
					UpdatedAt: object.UpdatedAt,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"objects": headers, "count": len(headers)})
			return
		}

		// Filter by query parameters
		objType := sphere.ObjectType(r.URL.Query().Get("type"))
		desktop := sphere.VirtualDesktop(r.URL.Query().Get("desktop"))
		tag := r.URL.Query().Get("tag")
		searchQuery := r.URL.Query().Get("q")

		if strings.TrimSpace(searchQuery) != "" {
			results := store.Search(searchQuery, 50)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"objects": results, "count": len(results)})
			return
		}

		results := store.List(objType, desktop, tag)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"objects": results, "count": len(results)})

	case http.MethodPost:
		var obj sphere.SphereObject
		if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"Invalid object payload: %s"}`, err.Error()), http.StatusBadRequest)
			return
		}
		if obj.ID == "" {
			prefix := string(obj.Type)
			if prefix == "" {
				prefix = "OBJ"
			}
			obj.ID = sphere.GenerateID(prefix)
		}
		if err := store.Put(&obj); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"Failed to store object: %s"}`, err.Error()), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(obj)

	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if id == "" {
			http.Error(w, `{"error":"id query parameter is required"}`, http.StatusBadRequest)
			return
		}
		deleted, err := store.Delete(id)
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"Failed to delete object: %s"}`, err.Error()), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "success", "deleted": deleted})

	default:
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

// HandleSphereContext resolves rich context for the active desktop / focused app.
func HandleSphereContext(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	svc, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	focusedApp := r.URL.Query().Get("app")
	query := r.URL.Query().Get("q")

	ctx, err := svc.ResolveContext(focusedApp, query)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"Context resolution failed: %s"}`, err.Error()), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(ctx)
}

// HandleSphereSendTo handles universal cross-app entity dispatching.
func HandleSphereSendTo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var payload sphere.SendToPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"Invalid send_to payload: %s"}`, err.Error()), http.StatusBadRequest)
		return
	}

	svc, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	createdObj, err := svc.DispatchSendTo(&payload)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"Send to failed: %s"}`, err.Error()), http.StatusBadRequest)
		return
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":     "success",
		"target_app": payload.TargetApp,
		"object":     createdObj,
	})
}

// HandleSphereSearch executes instant fuzzy search across all Sphere objects and apps.
func HandleSphereSearch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	q := r.URL.Query().Get("q")
	svc, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	results := svc.GetStore().Search(q, 30)

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"query":   q,
		"results": results,
		"count":   len(results),
	})
}
