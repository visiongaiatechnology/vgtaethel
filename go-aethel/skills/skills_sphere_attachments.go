// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/skills/skills_sphere_attachments.go
// Purpose: Read-only agent access to attachment metadata (SPH-035 follow-up).
//
// The agent can attach a file (batch 28) but could not see what is attached to an object.
// This tool lists metadata only: id, file name, size, content type and timestamps. It never
// returns blob content and has no delete path, so it adds visibility without a binary
// exfiltration or destruction surface.

package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"go-aethel/security"
	"go-aethel/sphere/attachments"
)

const maxListedAttachments = 50

// SphereListAttachmentsSkill lists the attachments of one Sphere object.
type SphereListAttachmentsSkill struct {
	Engine *attachments.Engine
}

type sphereListAttachmentsArgs struct {
	ObjectID string `json:"object_id"`
}

func (s *SphereListAttachmentsSkill) Name() string { return "sphere_list_attachments" }
func (s *SphereListAttachmentsSkill) Description() string {
	return "Listet die Anhänge eines Sphere-Objekts mit Metadaten (Dateiname, Größe, Typ, Zeitstempel). Liefert keine Binärinhalte."
}
func (s *SphereListAttachmentsSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereListAttachmentsSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"object_id": map[string]interface{}{"type": "string", "minLength": 1, "description": "ID des Sphere-Objekts, dessen Anhänge gelesen werden."},
		},
		"required":             []string{"object_id"},
		"additionalProperties": false,
	}
}

type sphereAttachmentProjection struct {
	ID          string `json:"id"`
	ObjectID    string `json:"object_id"`
	FileName    string `json:"file_name"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

func (s *SphereListAttachmentsSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereListAttachmentsArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Anhang-Leseanfrage")
	}
	objectID := strings.TrimSpace(input.ObjectID)
	if objectID == "" {
		return "", errors.New("object_id ist erforderlich")
	}
	if s == nil || s.Engine == nil {
		return "", errors.New("Attachment-Engine nicht verfügbar; es wurde nichts gelesen")
	}
	stored, err := s.Engine.ListByObject(objectID)
	if err != nil {
		return "", err
	}
	if len(stored) > maxListedAttachments {
		stored = stored[:maxListedAttachments]
	}
	projection := make([]sphereAttachmentProjection, 0, len(stored))
	for _, attachment := range stored {
		created := ""
		if !attachment.CreatedAt.IsZero() {
			created = attachment.CreatedAt.UTC().Format("2006-01-02T15:04:05Z")
		}
		projection = append(projection, sphereAttachmentProjection{
			ID:          attachment.ID,
			ObjectID:    attachment.ObjectID,
			FileName:    attachment.FileName,
			SizeBytes:   attachment.SizeBytes,
			ContentType: attachment.ContentType,
			CreatedAt:   created,
		})
	}
	encoded, err := json.Marshal(map[string]interface{}{
		"object_id":   objectID,
		"attachments": projection,
		"count":       len(projection),
	})
	if err != nil {
		return "", errors.New("Anhang-Ausgabe konnte nicht kodiert werden")
	}
	return string(encoded), nil
}
