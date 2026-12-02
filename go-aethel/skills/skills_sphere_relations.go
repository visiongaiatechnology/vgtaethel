// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/skills/skills_sphere_relations.go
// Purpose: Agent tools for the Sphere relations layer (SPH-034).
//
// Two tools, deliberately narrow:
//
//   - sphere_link_objects writes one typed, evidence-carrying edge. Provenance is set to
//     "agent" by the skill, never by the model: the graph must say who asserted the edge.
//   - sphere_list_relations reads the edges of one object as a bounded JSON projection.
//
// The engine owns validation (closed type vocabulary, live endpoints, idempotent duplicates);
// these skills only translate the tool contract and fail closed when no engine is wired.

package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go-aethel/security"
	"go-aethel/sphere"
	"go-aethel/sphere/relations"
)

const (
	maxListedRelations    = 30
	maxListedRelationNote = 300
	sphereLinkProvenance  = "agent"
)

var sphereRelationConfidenceValues = map[string]bool{
	"HIGH":   true,
	"MEDIUM": true,
	"LOW":    true,
}

// SphereLinkObjectsSkill creates one typed relation between two existing Sphere objects.
type SphereLinkObjectsSkill struct {
	Engine *relations.Engine
}

type sphereLinkObjectsArgs struct {
	FromID      string   `json:"from_id"`
	ToID        string   `json:"to_id"`
	Type        string   `json:"type"`
	Note        string   `json:"note,omitempty"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	Confidence  string   `json:"confidence,omitempty"`
}

func (s *SphereLinkObjectsSkill) Name() string { return "sphere_link_objects" }
func (s *SphereLinkObjectsSkill) Description() string {
	return "Verknüpft zwei vorhandene Sphere-Objekte typisiert und belegt (unterstützt, widerlegt, zitiert, leitet ab, hängt ab, erwähnt, bezieht sich auf, ersetzt). Die Kante wird als Objekt gespeichert und ist auditierbar; als Urheber wird 'agent' eingetragen."
}
func (s *SphereLinkObjectsSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereLinkObjectsSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"from_id":      map[string]interface{}{"type": "string", "minLength": 1, "description": "ID des Ausgangsobjekts."},
			"to_id":        map[string]interface{}{"type": "string", "minLength": 1, "description": "ID des Zielobjekts."},
			"type":         map[string]interface{}{"type": "string", "enum": relations.RelationTypes, "description": "Bedeutung der Kante."},
			"note":         map[string]interface{}{"type": "string", "maxLength": relations.MaxNoteRunes, "description": "Kurze Begründung."},
			"evidence_ids": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}, "maxItems": relations.MaxEvidenceIDs, "description": "Objekte, die die Kante belegen."},
			"confidence":   map[string]interface{}{"type": "string", "enum": []string{"HIGH", "MEDIUM", "LOW"}, "description": "Optional: Bewertung der Kante. Ohne Angabe bleibt sie UNBEWERTET."},
		},
		"required":             []string{"from_id", "to_id", "type"},
		"additionalProperties": false,
	}
}

func (s *SphereLinkObjectsSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereLinkObjectsArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Verknüpfungs-Anfrage")
	}
	confidence := strings.ToUpper(strings.TrimSpace(input.Confidence))
	if confidence != "" && !sphereRelationConfidenceValues[confidence] {
		return "", errors.New("Confidence muss HIGH, MEDIUM oder LOW sein")
	}
	if s.Engine == nil {
		return "", errors.New("Relations-Engine nicht verfügbar; es wurde nichts verknüpft")
	}
	relation, err := s.Engine.Create(&sphere.RelationObject{
		FromID:      input.FromID,
		ToID:        input.ToID,
		Type:        input.Type,
		Provenance:  sphereLinkProvenance,
		EvidenceIDs: input.EvidenceIDs,
		Confidence:  confidence,
		Note:        input.Note,
	})
	if err != nil {
		return "", err
	}
	security.LogKernelActivity("SPHERE_RELATION_CREATED", relation.ID, "SUCCESS")
	return fmt.Sprintf("Verknüpfung %s gespeichert: %s → %s (%s, Confidence %s).",
		relation.ID, relation.FromID, relation.ToID, relation.Type, relation.Confidence), nil
}

// SphereListRelationsSkill reads the relations of one object as a bounded JSON projection.
type SphereListRelationsSkill struct {
	Engine *relations.Engine
}

type sphereListRelationsArgs struct {
	ObjectID string `json:"object_id"`
	Type     string `json:"type,omitempty"`
}

func (s *SphereListRelationsSkill) Name() string { return "sphere_list_relations" }
func (s *SphereListRelationsSkill) Description() string {
	return "Liest die typisierten Verknüpfungen eines Sphere-Objekts (eingehend und ausgehend) als JSON, optional gefiltert nach Beziehungstyp."
}
func (s *SphereListRelationsSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereListRelationsSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"object_id": map[string]interface{}{"type": "string", "minLength": 1, "description": "ID des Objekts, dessen Verknüpfungen gelesen werden."},
			"type":      map[string]interface{}{"type": "string", "enum": relations.RelationTypes, "description": "Optionaler Filter auf den Beziehungstyp."},
		},
		"required":             []string{"object_id"},
		"additionalProperties": false,
	}
}

// sphereRelationProjection is the bounded model-facing view of a relation.
type sphereRelationProjection struct {
	ID          string   `json:"id"`
	FromID      string   `json:"from_id"`
	ToID        string   `json:"to_id"`
	Type        string   `json:"type"`
	Provenance  string   `json:"provenance,omitempty"`
	Confidence  string   `json:"confidence"`
	EvidenceIDs []string `json:"evidence_ids,omitempty"`
	Note        string   `json:"note,omitempty"`
}

func (s *SphereListRelationsSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereListRelationsArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Relations-Leseanfrage")
	}
	if strings.TrimSpace(input.ObjectID) == "" {
		return "", errors.New("object_id ist erforderlich")
	}
	if s.Engine == nil {
		return "", errors.New("Relations-Engine nicht verfügbar; es wurde nichts gelesen")
	}
	found, err := s.Engine.List(relations.ListFilter{ObjectID: input.ObjectID, Type: input.Type})
	if err != nil {
		return "", err
	}
	if len(found) > maxListedRelations {
		found = found[:maxListedRelations]
	}
	projection := make([]sphereRelationProjection, 0, len(found))
	for _, relation := range found {
		note := relation.Note
		if len([]rune(note)) > maxListedRelationNote {
			note = string([]rune(note)[:maxListedRelationNote]) + "…"
		}
		projection = append(projection, sphereRelationProjection{
			ID:          relation.ID,
			FromID:      relation.FromID,
			ToID:        relation.ToID,
			Type:        relation.Type,
			Provenance:  relation.Provenance,
			Confidence:  relation.Confidence,
			EvidenceIDs: relation.EvidenceIDs,
			Note:        note,
		})
	}
	encoded, err := json.Marshal(map[string]interface{}{"object_id": input.ObjectID, "relations": projection, "count": len(projection)})
	if err != nil {
		return "", errors.New("Relations-Ausgabe konnte nicht kodiert werden")
	}
	return string(encoded), nil
}
