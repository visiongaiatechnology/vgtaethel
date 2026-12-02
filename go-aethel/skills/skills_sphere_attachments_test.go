package skills

// sphere_list_attachments is the read half of attachment management for the agent. These
// tests use the real content-addressed engine; they assert metadata round-trips and that no
// blob content can leave through the tool.

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/sphere"
	"go-aethel/sphere/attachments"
)

func newAttachmentToolEngine(t *testing.T) (*attachments.Engine, *sphere.ObjectStore) {
	t.Helper()
	service, err := sphere.NewService(t.TempDir())
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	owner := &sphere.SphereObject{ID: "DOC-ATT", Type: sphere.TypeDocument, Title: "Befund", Data: json.RawMessage(`{}`)}
	if err := store.Put(owner); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	return attachments.NewEngine(store, filepath.Join(t.TempDir(), "blobs")), store
}

func TestSphereListAttachmentsProjectsMetadataOnly(t *testing.T) {
	engine, _ := newAttachmentToolEngine(t)
	if _, err := engine.Save("DOC-ATT", "befund.txt", "text/plain", []byte("VERTRAULICHER_INHALT")); err != nil {
		t.Fatalf("Save text: %v", err)
	}
	if _, err := engine.Save("DOC-ATT", "evidenz.bin", "", []byte{0x00, 0xff, 0x10}); err != nil {
		t.Fatalf("Save binary: %v", err)
	}
	skill := &SphereListAttachmentsSkill{Engine: engine}

	result, err := executeSkill(t, skill, `{"object_id":"DOC-ATT"}`)
	if err != nil {
		t.Fatalf("list attachments failed: %v", err)
	}
	var payload struct {
		ObjectID    string `json:"object_id"`
		Count       int    `json:"count"`
		Attachments []struct {
			ID          string `json:"id"`
			ObjectID    string `json:"object_id"`
			FileName    string `json:"file_name"`
			SizeBytes   int64  `json:"size_bytes"`
			ContentType string `json:"content_type"`
			CreatedAt   string `json:"created_at"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(result), &payload); err != nil {
		t.Fatalf("list output is not JSON: %v (%q)", err, result)
	}
	if payload.ObjectID != "DOC-ATT" || payload.Count != 2 || len(payload.Attachments) != 2 {
		t.Fatalf("projection is incomplete: %s", result)
	}
	names := map[string]bool{}
	for _, attachment := range payload.Attachments {
		names[attachment.FileName] = true
		if attachment.ID == "" || attachment.ObjectID != "DOC-ATT" || attachment.SizeBytes <= 0 || attachment.CreatedAt == "" {
			t.Fatalf("metadata is incomplete: %+v", attachment)
		}
	}
	if !names["befund.txt"] || !names["evidenz.bin"] {
		t.Fatalf("stored attachments are missing from the projection: %s", result)
	}
	if strings.Contains(result, "VERTRAULICHER_INHALT") {
		t.Fatalf("list output leaked blob content: %s", result)
	}
}

func TestSphereListAttachmentsRefusesInvalidInput(t *testing.T) {
	engine, _ := newAttachmentToolEngine(t)
	skill := &SphereListAttachmentsSkill{Engine: engine}

	for name, payload := range map[string]string{
		"missing object id": `{}`,
		"blank object id":   `{"object_id":"   "}`,
		"unknown field":     `{"object_id":"DOC-ATT","extra":true}`,
	} {
		if _, err := executeSkill(t, skill, payload); err == nil {
			t.Fatalf("%s was accepted by the attachment list tool", name)
		}
	}
	if _, err := executeSkill(t, &SphereListAttachmentsSkill{}, `{"object_id":"DOC-ATT"}`); err == nil {
		t.Fatal("attachment list reported success without an engine")
	}

	empty, err := executeSkill(t, skill, `{"object_id":"DOC-WITHOUT-ATTACHMENTS"}`)
	if err != nil {
		t.Fatalf("empty list failed: %v", err)
	}
	if !strings.Contains(empty, `"count":0`) {
		t.Fatalf("an object without attachments did not return an empty list: %s", empty)
	}
}

func TestSphereListAttachmentsBoundsResults(t *testing.T) {
	engine, _ := newAttachmentToolEngine(t)
	for index := 0; index < maxListedAttachments+3; index++ {
		// Unique bytes per save: the engine deduplicates identical content, so reusing the
		// same byte string would produce far fewer attachments than the cap probes for.
		if _, err := engine.Save("DOC-ATT", fmt.Sprintf("evidenz-%02d.txt", index), "text/plain", []byte(fmt.Sprintf("x-%d", index))); err != nil {
			t.Fatalf("Save %d: %v", index, err)
		}
	}
	result, err := executeSkill(t, &SphereListAttachmentsSkill{Engine: engine}, `{"object_id":"DOC-ATT"}`)
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if !strings.Contains(result, `"count":50`) {
		t.Fatalf("the list is not bounded to %d entries: %s", maxListedAttachments, result)
	}
}
