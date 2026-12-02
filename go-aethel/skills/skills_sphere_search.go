// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/skills/skills_sphere_search.go
// Purpose: Read-only agent access to the Sphere object store.
//
// The 2026-10-06 audit noted there was no read tool for the store: two comments claimed a
// `sphere_search` existed, but the tool surface never had one. Without it the agent could
// create objects and never find them again.
//
// The projection is deliberately metadata-only (id, type, title, summary, timestamps). It
// never returns SphereObject.Data, so the tool cannot be used to drain document bodies, trip
// notes or research text in bulk; the app-specific tools remain the way to read content.
// A query of fewer than two characters is refused so the tool cannot dump the whole store.

package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"go-aethel/security"
	"go-aethel/sphere"
)

const (
	maxSphereSearchResults = 20
	maxSphereSearchRunes   = 200
)

// SphereSearchObjectsSkill finds Sphere objects by title, summary or tag.
type SphereSearchObjectsSkill struct {
	Store *sphere.ObjectStore
}

type sphereSearchObjectsArgs struct {
	Query string `json:"query"`
	Type  string `json:"type,omitempty"`
}

func (s *SphereSearchObjectsSkill) Name() string { return "sphere_search" }
func (s *SphereSearchObjectsSkill) Description() string {
	return "Sucht Sphere-Objekte (Dokumente, Reisen, Pläne, Recherche, Notizen) über Titel, Zusammenfassung oder Tags. Liefert Metadaten, keine Inhaltsdaten."
}
func (s *SphereSearchObjectsSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereSearchObjectsSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"query": map[string]interface{}{"type": "string", "minLength": 2, "maxLength": 200, "description": "Suchbegriff (mindestens 2 Zeichen)."},
			"type":  map[string]interface{}{"type": "string", "description": "Optionaler Objekttyp, z.B. document, trip, plan, note."},
		},
		"required":             []string{"query"},
		"additionalProperties": false,
	}
}

// sphereObjectProjection is the bounded model-facing view of a stored object.
type sphereObjectProjection struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	Summary   string `json:"summary,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

func (s *SphereSearchObjectsSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereSearchObjectsArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Sphere-Suchanfrage")
	}
	query := strings.TrimSpace(input.Query)
	if len([]rune(query)) < 2 {
		// A one-character or empty query would enumerate the store; searching must be a
		// question, not a dump.
		return "", errors.New("Suchbegriff muss mindestens 2 Zeichen enthalten")
	}
	if len([]rune(query)) > 200 {
		return "", errors.New("Suchbegriff ist zu lang")
	}
	if s.Store == nil {
		return "", errors.New("Sphere-Objektstore nicht verfügbar; es wurde nichts gelesen")
	}
	objectType := sphere.ObjectType(strings.ToLower(strings.TrimSpace(input.Type)))

	results := s.Store.Search(query, 100)
	projection := make([]sphereObjectProjection, 0, maxSphereSearchResults)
	for _, object := range results {
		if object == nil {
			continue
		}
		if objectType != "" && object.Type != objectType {
			continue
		}
		summary := object.Summary
		if len([]rune(summary)) > maxSphereSearchRunes {
			summary = string([]rune(summary)[:maxSphereSearchRunes]) + "…"
		}
		updated := ""
		if !object.UpdatedAt.IsZero() {
			updated = object.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z")
		}
		projection = append(projection, sphereObjectProjection{
			ID:        object.ID,
			Type:      string(object.Type),
			Title:     object.Title,
			Summary:   summary,
			UpdatedAt: updated,
		})
		if len(projection) >= maxSphereSearchResults {
			break
		}
	}
	encoded, err := json.Marshal(map[string]interface{}{
		"query":   query,
		"type":    string(objectType),
		"objects": projection,
		"count":   len(projection),
	})
	if err != nil {
		return "", errors.New("Suchergebnis konnte nicht kodiert werden")
	}
	return string(encoded), nil
}
