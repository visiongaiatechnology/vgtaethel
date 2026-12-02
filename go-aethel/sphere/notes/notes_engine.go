// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/notes/notes_engine.go
// Purpose: Persist the Sphere Scratch Notes as a first-class object in the canonical store.
//
// The app used to keep its only copy in localStorage['aethel_sphere_notes']: clearing the
// browser profile deleted weeks of notes, and /v1/sphere/search could never find them
// because they were not objects. One note, one record, one store — the same store every
// other Sphere app uses.

package notes

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go-aethel/sphere"
)

const (
	// ScratchNoteID is deliberately fixed. The Scratch Notes app is a single
	// document; an upsert at a known ID makes "the note" one record instead of a new
	// object for every save.
	ScratchNoteID = "NOTE-SCRATCH"

	// MaxContentRunes bounds one note. It is large enough for pasted text and small
	// enough that a save cannot become an unbounded write.
	MaxContentRunes = 200000

	// summaryRunes bounds the searchable preview written into SphereObject.Summary.
	// ObjectStore.Search matches title, summary and tags only, so without a preview
	// the note content would stay invisible to search.
	summaryRunes = 200
)

// Engine persists the single Scratch Notes document.
type Engine struct {
	store *sphere.ObjectStore
}

// NewEngine returns an engine over the given object store. A nil store is not a
// panic: the engine refuses operations with an explicit error instead.
func NewEngine(store *sphere.ObjectStore) *Engine {
	return &Engine{store: store}
}

func (e *Engine) storeReady() error {
	if e == nil {
		return errors.New("notes: engine is not initialised")
	}
	if e.store == nil {
		return errors.New("notes: object store is not initialised")
	}
	return nil
}

// GetScratch returns the current note, or (nil, nil) when nothing has been saved yet.
// "No note" is a normal state, not an error: the app opens on an empty editor.
func (e *Engine) GetScratch() (*sphere.NoteObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	obj, exists := e.store.Get(ScratchNoteID)
	if !exists {
		return nil, nil
	}
	var note sphere.NoteObject
	if err := json.Unmarshal(obj.Data, &note); err != nil {
		return nil, fmt.Errorf("notes: stored note is not readable: %w", err)
	}
	return &note, nil
}

// SaveScratch writes the note and returns the stored record.
//
// The write is revision-checked. Two windows of the same desktop, or a second process,
// would otherwise silently overwrite each other and one editor would keep showing text
// that is no longer stored. A stale save fails with sphere.ErrRevisionConflict, which the
// handler reports as a conflict the operator can resolve by reloading.
func (e *Engine) SaveScratch(content string, author string) (*sphere.NoteObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	charCount := utf8.RuneCountInString(content)
	if charCount > MaxContentRunes {
		return nil, fmt.Errorf("notes: notiz darf höchstens %d Zeichen enthalten", MaxContentRunes)
	}
	author = strings.TrimSpace(author)
	if author == "" {
		author = "OPERATOR"
	}
	now := time.Now().UTC()
	note := &sphere.NoteObject{
		ID:        ScratchNoteID,
		Content:   content,
		CharCount: charCount,
		Author:    author,
		UpdatedAt: now,
	}
	data, err := json.Marshal(note)
	if err != nil {
		return nil, fmt.Errorf("notes: notiz konnte nicht serialisiert werden: %w", err)
	}
	obj := &sphere.SphereObject{
		ID:        ScratchNoteID,
		Type:      sphere.TypeNote,
		Title:     "Scratch Notes",
		Summary:   noteSummary(content),
		Desktop:   sphere.DesktopWork,
		Tags:      []string{"notes", "scratchpad"},
		Data:      data,
		UpdatedAt: now,
		SourceApp: "notes",
	}
	existing, exists := e.store.Get(ScratchNoteID)
	if !exists {
		if err := e.store.Put(obj); err != nil {
			return nil, fmt.Errorf("notes: notiz konnte nicht gespeichert werden: %w", err)
		}
		return note, nil
	}
	if err := e.store.PutIfRevision(obj, existing.Version); err != nil {
		return nil, err
	}
	return note, nil
}

// noteSummary builds the bounded, search-visible preview for the object record.
func noteSummary(content string) string {
	flat := strings.Join(strings.Fields(content), " ")
	if flat == "" {
		return "Leere Notiz"
	}
	runes := []rune(flat)
	if len(runes) > summaryRunes {
		return string(runes[:summaryRunes]) + "…"
	}
	return string(runes)
}
