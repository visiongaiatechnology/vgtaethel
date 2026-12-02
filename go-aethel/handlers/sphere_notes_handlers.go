// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_notes_handlers.go
// Purpose: HTTP contract for the Sphere Scratch Notes document.
//
// The app used to read and write localStorage only: the note vanished with the browser
// profile and /v1/sphere/search could not see it. This route is the one place the note is
// stored, so the UI has a single truth and a save that failed is visible to the operator.

package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"go-aethel/sphere"
	"go-aethel/sphere/notes"
)

// maxNotesRequestBody bounds a single note. The engine enforces the rune limit; this
// limit stops an oversized request from being read into memory first.
const maxNotesRequestBody = 512 << 10

// HandleSphereNotes reads and saves the single Scratch Notes document.
func HandleSphereNotes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	engine := globalNotesEng
	if engine == nil {
		sphereUnavailable(w, errors.New("notes engine is not initialised"))
		return
	}

	switch r.Method {
	case http.MethodGet:
		note, err := engine.GetScratch()
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
			return
		}
		// A missing note is a normal state: the app opens on an empty editor rather
		// than inventing a first note. object_id is always present so the UI can mount
		// the relation/attachment panels for the fixed scratch object before the first save.
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"note": note, "exists": note != nil, "object_id": notes.ScratchNoteID})

	case http.MethodPut:
		r.Body = http.MaxBytesReader(w, r.Body, maxNotesRequestBody)
		var incoming struct {
			Content string `json:"content"`
			Author  string `json:"author,omitempty"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&incoming); err != nil {
			var maxBytesError *http.MaxBytesError
			if errors.As(err, &maxBytesError) {
				http.Error(w, `{"error":"note payload too large"}`, http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, `{"error":"invalid note payload"}`, http.StatusBadRequest)
			return
		}

		note, err := engine.SaveScratch(incoming.Content, incoming.Author)
		if err != nil {
			if errors.Is(err, sphere.ErrRevisionConflict) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]string{
					"error":   "revision_conflict",
					"message": "Die Notiz wurde zwischenzeitlich an anderer Stelle gespeichert. Lade sie neu, bevor du erneut speicherst.",
				})
				return
			}
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"note": note, "status": "saved"})

	default:
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
	}
}
