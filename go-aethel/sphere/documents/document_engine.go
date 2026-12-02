// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/document_engine.go
// Purpose: Document Versioning, Snapshot Restore Points, and Track Changes Diff Engine for VGT Writer 2.0

package documents

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-aethel/sphere"
	"math"
	"strings"
	"time"
)

type Engine struct {
	store *sphere.ObjectStore
}

func NewEngine(store *sphere.ObjectStore) *Engine {
	return &Engine{store: store}
}

// CalculateMetrics extracts word count, character count, and reading time from HTML/text.
func CalculateMetrics(text string) (int, int, int) {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return 0, 0, 0
	}
	words := len(strings.Fields(clean))
	chars := len([]rune(clean))
	readTime := int(math.Ceil(float64(words) / 220.0))
	if readTime == 0 && words > 0 {
		readTime = 1
	}
	return words, chars, readTime
}

// CreateDocument creates and stores a new rich DocumentObject.
func (e *Engine) CreateDocument(title string, contentHTML string, author string) (*sphere.DocumentObject, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Neues Dokument"
	}
	if author == "" {
		author = "OPERATOR"
	}
	words, chars, readTime := CalculateMetrics(contentHTML)
	now := time.Now().UTC()

	doc := &sphere.DocumentObject{
		ID:           sphere.GenerateID("DOC"),
		Title:        title,
		ContentHTML:  contentHTML,
		WordCount:    words,
		CharCount:    chars,
		ReadTimeMin:  readTime,
		Author:       author,
		LastModified: now,
		Versions: []sphere.DocumentVersion{
			{
				VersionID:   sphere.GenerateID("VER"),
				Timestamp:   now,
				Summary:     "Initialversion erstellt",
				ContentHTML: contentHTML,
				Author:      author,
			},
		},
		PendingDiffs: make([]sphere.TrackChangeProposal, 0),
	}

	if err := e.SaveDocument(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// storeReady reports whether this engine can reach the object store.
//
// NewEngine accepts a nil store, so an engine can exist that panics on first use — a nil
// pointer dereference deep inside Put rather than a refusal at the call site. SPH-012 asks for
// fail-closed initialisation instead of panic paths, and a refusal here is something a caller
// can actually handle: the handler turns it into an unavailable response instead of the
// process going down.
func (e *Engine) storeReady() error {
	if e == nil {
		return errors.New("documents: engine is not initialised")
	}
	if e.store == nil {
		return errors.New("documents: object store is not initialised")
	}
	return nil
}

// SaveDocument persists a DocumentObject as a Universal SphereObject.
func (e *Engine) SaveDocument(doc *sphere.DocumentObject) error {
	if err := e.storeReady(); err != nil {
		return err
	}
	if doc == nil || doc.ID == "" {
		return errors.New("invalid document")
	}
	doc.LastModified = time.Now().UTC()
	doc.WordCount, doc.CharCount, doc.ReadTimeMin = CalculateMetrics(doc.ContentHTML)

	// The outline comes from the typed tree, not from a regular expression over the markup.
	// A body that cannot be parsed leaves the outline empty rather than failing the save: an
	// unreadable outline is a smaller loss than a document the operator cannot store.
	if tree, parseErr := ParseDocument(doc.ContentHTML); parseErr == nil {
		doc.Outline = BuildOutline(tree)
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("failed to marshal document: %w", err)
	}

	obj := &sphere.SphereObject{
		ID:        doc.ID,
		Type:      sphere.TypeDocument,
		Title:     doc.Title,
		Summary:   fmt.Sprintf("%d Wörter · %d Zeichen · %d Min Lesezeit", doc.WordCount, doc.CharCount, doc.ReadTimeMin),
		Desktop:   sphere.DesktopWork,
		Tags:      []string{"writer", "document", "text"},
		Data:      data,
		UpdatedAt: doc.LastModified,
		SourceApp: "writer",
	}
	return e.store.Put(obj)
}

// GetDocument loads a DocumentObject by ID.
func (e *Engine) GetDocument(id string) (*sphere.DocumentObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	obj, exists := e.store.Get(id)
	if !exists || obj.Type != sphere.TypeDocument {
		return nil, fmt.Errorf("document %s not found", id)
	}
	var doc sphere.DocumentObject
	if err := json.Unmarshal(obj.Data, &doc); err != nil {
		return nil, fmt.Errorf("failed to deserialize document data: %w", err)
	}
	return &doc, nil
}

// DeleteDocument withdraws a document and keeps it.
//
// SPH-067 asks for "Löschen/Wiederherstellen" and the engine had neither. It removed nothing
// and there was no way to remove anything, so a document the operator no longer wanted stayed
// in the list forever.
//
// This is a tombstone, not an erasure: the object is marked and disappears from Get and List,
// RestoreDocument brings it back, and the content survives in the object store meanwhile. A
// document holds work that may represent weeks; a delete that cannot be undone is the wrong
// default for it.
func (e *Engine) DeleteDocument(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("document ID is required")
	}
	if _, err := e.GetDocument(id); err != nil {
		return err
	}
	removed, err := e.store.Delete(id)
	if err != nil {
		return fmt.Errorf("document %s could not be deleted: %w", id, err)
	}
	if !removed {
		return fmt.Errorf("document %s could not be deleted", id)
	}
	return nil
}

// RestoreDocument clears a document's tombstone. It is the undo for DeleteDocument.
func (e *Engine) RestoreDocument(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("document ID is required")
	}
	// GetDocument reports a deleted document as absent, so this uses the store directly to
	// tell "deleted" apart from "never existed".
	obj, exists := e.store.GetIncludingDeleted(id)
	if !exists || obj.Type != sphere.TypeDocument {
		return fmt.Errorf("document %s not found", id)
	}
	if obj.DeletedAt == nil {
		return fmt.Errorf("document %s is not deleted", id)
	}
	restored, err := e.store.Restore(id)
	if err != nil {
		return fmt.Errorf("document %s could not be restored: %w", id, err)
	}
	if !restored {
		return fmt.Errorf("document %s could not be restored", id)
	}
	return nil
}

// ListDocuments lists all DocumentObjects.
func (e *Engine) ListDocuments() ([]*sphere.DocumentObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	objects := e.store.List(sphere.TypeDocument, "", "")
	docs := make([]*sphere.DocumentObject, 0, len(objects))
	for _, obj := range objects {
		var doc sphere.DocumentObject
		if err := json.Unmarshal(obj.Data, &doc); err == nil {
			docs = append(docs, &doc)
		}
	}
	return docs, nil
}
