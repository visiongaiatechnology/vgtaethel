// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_dashboard_manifest_handlers.go
// Purpose: Serve the validated dashboard widget manifest (GET /v1/sphere/dashboard/manifest).
//
// The manifest is built from the kernel's registered app manifests on every request: a card is
// only served while the app it deep-links to still exists, still persists its object type and
// still advertises the capability the card needs. The frontend renders this list instead of a
// hardcoded one, so the backend decides what a dashboard card is.

package handlers

import (
	"encoding/json"
	"log"
	"net/http"

	"go-aethel/sphere/dashboard"
)

// HandleSphereDashboardManifest answers GET /v1/sphere/dashboard/manifest.
func HandleSphereDashboardManifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	service, sphereErr := getSphereService()
	if sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	manifest, err := dashboard.BuildManifest(service.Kernel().Apps())
	if err != nil {
		// The validation reason names apps and capabilities: useful to the operator's log,
		// not to a client. The response says the contract is unavailable, which is true.
		log.Printf("[SPHERE] dashboard widget manifest rejected: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "manifest_unavailable",
			"message": "Das Widget-Manifest konnte nicht validiert werden.",
		})
		return
	}
	_ = json.NewEncoder(w).Encode(manifest)
}
