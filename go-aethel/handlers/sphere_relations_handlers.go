// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_relations_handlers.go
// Purpose: HTTP contract for typed, evidence-tied relations between Sphere objects.
//
// This is the API half of SPH-034. The relation itself is stored by sphere/relations as a
// first-class object; the handler only parses, delegates and maps errors to statuses.

package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"go-aethel/sphere"
	"go-aethel/sphere/relations"
)

const maxRelationRequestBody = 64 << 10

// HandleSphereRelations lists, creates and tombstones relations.
func HandleSphereRelations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	engine := globalRelationsEng
	if engine == nil {
		sphereUnavailable(w, errors.New("relations engine is not initialised"))
		return
	}

	switch r.Method {
	case http.MethodGet:
		query := r.URL.Query()
		found, err := engine.List(relations.ListFilter{
			FromID:   query.Get("from"),
			ToID:     query.Get("to"),
			Type:     query.Get("type"),
			ObjectID: query.Get("object"),
		})
		if err != nil {
			writeRelationError(w, err, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"relations": found, "count": len(found)})

	case http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, maxRelationRequestBody)
		var incoming struct {
			FromID      string   `json:"from_id"`
			ToID        string   `json:"to_id"`
			Type        string   `json:"type"`
			Provenance  string   `json:"provenance,omitempty"`
			EvidenceIDs []string `json:"evidence_ids,omitempty"`
			Confidence  string   `json:"confidence,omitempty"`
			Note        string   `json:"note,omitempty"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&incoming); err != nil {
			var maxBytesError *http.MaxBytesError
			if errors.As(err, &maxBytesError) {
				http.Error(w, `{"error":"relation payload too large"}`, http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, `{"error":"invalid relation payload"}`, http.StatusBadRequest)
			return
		}
		created, err := engine.Create(&sphere.RelationObject{
			FromID:      incoming.FromID,
			ToID:        incoming.ToID,
			Type:        incoming.Type,
			Provenance:  incoming.Provenance,
			EvidenceIDs: incoming.EvidenceIDs,
			Confidence:  incoming.Confidence,
			Note:        incoming.Note,
		})
		if err != nil {
			writeRelationError(w, err, http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"relation": created, "status": "stored"})

	case http.MethodDelete:
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			http.Error(w, `{"error":"id query parameter is required"}`, http.StatusBadRequest)
			return
		}
		if err := engine.Delete(id); err != nil {
			writeRelationError(w, err, http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "deleted", "id": id})

	default:
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

// writeRelationError returns the engine's explanation as a JSON error. These messages are
// deliberately specific ("from object ... not found") because the caller is the local
// operator or agent and needs to know which endpoint of the edge was wrong.
func writeRelationError(w http.ResponseWriter, err error, status int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
