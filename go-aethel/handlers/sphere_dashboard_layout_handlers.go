// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_dashboard_layout_handlers.go
// Purpose: Per-virtual-desktop dashboard layouts (GET/POST /v1/sphere/dashboard/layout).
//
// A layout is the operator's card order and visibility for one virtual desktop. It is
// validated against the widget manifest before it is stored: unknown desktops, unknown cards,
// duplicate slots and oversized documents are refused instead of persisted and rendered.

package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"go-aethel/security"
	"go-aethel/sphere/dashboard"
)

// dashboardLayoutBodyLimit bounds the save request. A real layout is a few kilobytes.
const dashboardLayoutBodyLimit = 64 << 10

var (
	dashboardLayoutStoreMu   sync.Mutex
	dashboardLayoutStore     *dashboard.LayoutStore
	dashboardLayoutStorePath string
)

// dashboardLayouts returns the process-wide layout store. One store is intended: two stores
// over the same file could each read it, save their own copy and silently drop the other's
// desktop layout.
func dashboardLayouts() (*dashboard.LayoutStore, error) {
	dashboardLayoutStoreMu.Lock()
	defer dashboardLayoutStoreMu.Unlock()
	if dashboardLayoutStore != nil {
		return dashboardLayoutStore, nil
	}
	path := strings.TrimSpace(dashboardLayoutStorePath)
	if path == "" {
		path = filepath.Join(security.WorkspaceDir, "sphere", "dashboard_layouts.json")
	}
	store, err := dashboard.NewLayoutStore(path)
	if err != nil {
		return nil, err
	}
	dashboardLayoutStore = store
	return store, nil
}

// HandleSphereDashboardLayout answers GET (load) and POST (save) for per-desktop layouts.
func HandleSphereDashboardLayout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	switch r.Method {
	case http.MethodGet:
		handleDashboardLayoutGet(w, r)
	case http.MethodPost:
		handleDashboardLayoutPost(w, r)
	default:
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

func handleDashboardLayoutGet(w http.ResponseWriter, r *http.Request) {
	store, err := dashboardLayouts()
	if err != nil {
		log.Printf("[SPHERE] dashboard layout store unavailable: %v", err)
		writeJSONStatus(w, "layout_store_unavailable", http.StatusInternalServerError)
		return
	}
	desktop := r.URL.Query().Get("desktop")
	layout, err := store.Get(desktop)
	if err != nil {
		if errors.Is(err, dashboard.ErrInvalidLayout) {
			log.Printf("[SPHERE] dashboard layout rejected: %v", err)
			writeJSONStatus(w, "invalid_desktop", http.StatusBadRequest)
			return
		}
		log.Printf("[SPHERE] dashboard layout read failed: %v", err)
		writeJSONStatus(w, "layout_unavailable", http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(layout)
}

func handleDashboardLayoutPost(w http.ResponseWriter, r *http.Request) {
	store, err := dashboardLayouts()
	if err != nil {
		log.Printf("[SPHERE] dashboard layout store unavailable: %v", err)
		writeJSONStatus(w, "layout_store_unavailable", http.StatusInternalServerError)
		return
	}
	incoming, err := decodeDashboardLayoutRequest(w, r)
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeJSONStatus(w, "layout_payload_too_large", http.StatusRequestEntityTooLarge)
			return
		}
		writeJSONStatus(w, "invalid_layout_payload", http.StatusBadRequest)
		return
	}
	saved, err := store.Save(incoming)
	if err != nil {
		if errors.Is(err, dashboard.ErrInvalidLayout) {
			log.Printf("[SPHERE] dashboard layout rejected: %v", err)
			writeJSONStatus(w, "invalid_layout", http.StatusBadRequest)
			return
		}
		log.Printf("[SPHERE] dashboard layout save failed: %v", err)
		writeJSONStatus(w, "layout_save_failed", http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(saved)
}

// decodeDashboardLayoutRequest reads exactly one bounded JSON object and rejects unknown fields,
// so a client cannot smuggle a field the validator never sees into the persisted document.
func decodeDashboardLayoutRequest(w http.ResponseWriter, r *http.Request) (dashboard.DesktopLayout, error) {
	r.Body = http.MaxBytesReader(w, r.Body, dashboardLayoutBodyLimit)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var layout dashboard.DesktopLayout
	if err := decoder.Decode(&layout); err != nil {
		return dashboard.DesktopLayout{}, err
	}
	trailingErr := decoder.Decode(&struct{}{})
	switch {
	case errors.Is(trailingErr, io.EOF):
		return layout, nil
	case trailingErr == nil:
		return dashboard.DesktopLayout{}, errors.New("request body must contain exactly one JSON object")
	default:
		// Preserve the underlying error: a body above the limit must stay recognisable as
		// http.MaxBytesError so the handler can answer 413 instead of a generic 400.
		return dashboard.DesktopLayout{}, trailingErr
	}
}
