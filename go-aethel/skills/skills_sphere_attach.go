// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/skills/skills_sphere_attach.go
// Purpose: Agent tool to attach a workspace file to a Sphere object (SPH-035 follow-up).
//
// The read half is the existing workspace jail: `validatePath` resolves the path through
// security.ValidatePathForAccess with MountRead, so an active workspace or a mounted folder is
// required and a path traversal is refused before any byte is read. The copy half is the
// content-addressed attachment engine, which enforces the 16 MiB cap, sanitizes the display
// name and verifies the blob on every read.
//
// Risk is Moderate, not Low: the tool copies file content the operator may not consider part
// of the Sphere graph yet, so it stays approval-gated rather than silently auto-approved.

package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go-aethel/security"
	"go-aethel/sphere/attachments"
)

// SphereAttachFileSkill attaches one local file to an existing Sphere object.
type SphereAttachFileSkill struct {
	Engine *attachments.Engine
}

type sphereAttachFileArgs struct {
	ObjectID    string `json:"object_id"`
	Path        string `json:"path"`
	DisplayName string `json:"display_name,omitempty"`
}

func (s *SphereAttachFileSkill) Name() string { return "sphere_attach_file" }
func (s *SphereAttachFileSkill) Description() string {
	return "Hängt eine Datei aus dem freigegebenen Workspace an ein vorhandenes Sphere-Objekt an (kopiert die Bytes in den Attachment-Store, max. 16 MB). Der Pfad muss im Workspace oder einem freigegebenen Mount liegen."
}
func (s *SphereAttachFileSkill) RiskLevel() security.RiskLevel { return security.RiskModerate }
func (s *SphereAttachFileSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"object_id":    map[string]interface{}{"type": "string", "minLength": 1, "description": "ID des Sphere-Objekts, an das angehängt wird."},
			"path":         map[string]interface{}{"type": "string", "minLength": 1, "maxLength": 500, "description": "Pfad der Datei im Workspace oder einem freigegebenen Mount."},
			"display_name": map[string]interface{}{"type": "string", "maxLength": 160, "description": "Optionaler Anzeigename; ohne Angabe der Dateiname."},
		},
		"required":             []string{"object_id", "path"},
		"additionalProperties": false,
	}
}

func (s *SphereAttachFileSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereAttachFileArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Anhang-Anfrage")
	}
	objectID := strings.TrimSpace(input.ObjectID)
	if objectID == "" {
		return "", errors.New("object_id ist erforderlich")
	}
	if strings.TrimSpace(input.Path) == "" {
		return "", errors.New("path ist erforderlich")
	}
	if s == nil || s.Engine == nil {
		return "", errors.New("Attachment-Engine nicht verfügbar; es wurde nichts angehängt")
	}

	// Read authority first: the jail decides whether this process may read the path at all.
	safePath, err := validatePath(input.Path)
	if err != nil {
		return "", err
	}
	handle, err := os.Open(safePath)
	if err != nil {
		return "", fmt.Errorf("Datei konnte nicht geöffnet werden: %w", err)
	}
	defer handle.Close()
	info, err := handle.Stat()
	if err != nil {
		return "", fmt.Errorf("Datei konnte nicht geprüft werden: %w", err)
	}
	if info.IsDir() {
		return "", errors.New("Pfad benennt ein Verzeichnis, keine Datei")
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("nur reguläre Dateien können angehängt werden")
	}
	if info.Size() == 0 {
		return "", errors.New("Datei ist leer und wird nicht angehängt")
	}
	if info.Size() > attachments.MaxAttachmentBytes {
		return "", fmt.Errorf("Datei überschreitet das Limit von %d Bytes", attachments.MaxAttachmentBytes)
	}

	// Read with a hard bound as well: the size on disk can change between stat and read.
	data, err := io.ReadAll(io.LimitReader(handle, attachments.MaxAttachmentBytes+1))
	if err != nil {
		return "", fmt.Errorf("Datei konnte nicht gelesen werden: %w", err)
	}
	if int64(len(data)) > attachments.MaxAttachmentBytes {
		return "", fmt.Errorf("Datei überschreitet das Limit von %d Bytes", attachments.MaxAttachmentBytes)
	}
	if len(data) == 0 {
		return "", errors.New("Datei ist leer und wird nicht angehängt")
	}

	name := strings.TrimSpace(input.DisplayName)
	if name == "" {
		name = filepath.Base(safePath)
	}
	saved, err := s.Engine.Save(objectID, name, "", data)
	if err != nil {
		return "", err
	}
	security.LogKernelActivity("SPHERE_ATTACHMENT_CREATED", saved.ID, "SUCCESS")
	return fmt.Sprintf("Anhang %s gespeichert: %s (%d Bytes, %s) an Objekt %s.",
		saved.ID, saved.FileName, saved.SizeBytes, saved.ContentType, saved.ObjectID), nil
}
