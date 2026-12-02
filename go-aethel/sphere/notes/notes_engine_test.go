package notes

import (
	"strings"
	"testing"

	"go-aethel/sphere"
)

func newTestNotesEngine(t *testing.T, dir string) (*Engine, *sphere.ObjectStore) {
	t.Helper()
	service, err := sphere.NewService(dir)
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	return NewEngine(store), store
}

func TestScratchNoteRoundTripAndPersistence(t *testing.T) {
	dir := t.TempDir()
	engine, _ := newTestNotesEngine(t, dir)

	note, err := engine.GetScratch()
	if err != nil {
		t.Fatalf("GetScratch on empty store: %v", err)
	}
	if note != nil {
		t.Fatalf("engine invented a note on an empty store: %+v", note)
	}

	saved, err := engine.SaveScratch("Alpha beta\nGamma", "OPERATOR")
	if err != nil {
		t.Fatalf("SaveScratch: %v", err)
	}
	if saved.CharCount != 16 {
		t.Fatalf("char_count = %d, want 16", saved.CharCount)
	}
	if saved.UpdatedAt.IsZero() {
		t.Fatal("saved note has no timestamp")
	}

	stored, err := engine.GetScratch()
	if err != nil {
		t.Fatalf("GetScratch after save: %v", err)
	}
	if stored == nil || stored.Content != "Alpha beta\nGamma" {
		t.Fatalf("stored note does not match the saved content: %+v", stored)
	}

	// A restart must not lose the note: this is the localStorage defect.
	restarted, _ := newTestNotesEngine(t, dir)
	reloaded, err := restarted.GetScratch()
	if err != nil {
		t.Fatalf("GetScratch after restart: %v", err)
	}
	if reloaded == nil || reloaded.Content != "Alpha beta\nGamma" {
		t.Fatalf("note did not survive a restart: %+v", reloaded)
	}
}

func TestScratchNoteIsSearchableAndRevisioned(t *testing.T) {
	dir := t.TempDir()
	engine, store := newTestNotesEngine(t, dir)

	if _, err := engine.SaveScratch("Projekt Atlas Beobachtung", "OPERATOR"); err != nil {
		t.Fatalf("first save: %v", err)
	}
	stored, exists := store.Get(ScratchNoteID)
	if !exists {
		t.Fatal("note is not stored under its fixed id")
	}
	if stored.Type != sphere.TypeNote {
		t.Fatalf("note stored with type %q", stored.Type)
	}
	if stored.Version != 1 {
		t.Fatalf("first revision = %d, want 1", stored.Version)
	}
	results := store.Search("atlas", 10)
	if len(results) != 1 || results[0].ID != ScratchNoteID {
		t.Fatalf("note content is invisible to search: %+v", results)
	}

	if _, err := engine.SaveScratch("Projekt Atlas Beobachtung, ergänzt", "OPERATOR"); err != nil {
		t.Fatalf("second save: %v", err)
	}
	updated, _ := store.Get(ScratchNoteID)
	if updated.Version != 2 {
		t.Fatalf("second revision = %d, want 2", updated.Version)
	}
	if len(store.Search("atlas", 10)) != 1 {
		t.Fatal("the update created a second note object instead of updating the fixed id")
	}
}

func TestScratchNoteValidation(t *testing.T) {
	dir := t.TempDir()
	engine, _ := newTestNotesEngine(t, dir)

	empty, err := engine.SaveScratch("", "")
	if err != nil {
		t.Fatalf("clearing the note must be allowed: %v", err)
	}
	if empty.CharCount != 0 || empty.Author != "OPERATOR" {
		t.Fatalf("empty note contract: %+v", empty)
	}

	tooLong := strings.Repeat("ä", MaxContentRunes+1)
	if _, err := engine.SaveScratch(tooLong, "OPERATOR"); err == nil {
		t.Fatal("oversized note was accepted")
	}
	if note, _ := engine.GetScratch(); note == nil || note.Content != "" {
		t.Fatalf("a rejected save changed the stored note: %+v", note)
	}

	unicode, err := engine.SaveScratch("äöü", "OPERATOR")
	if err != nil {
		t.Fatalf("unicode note: %v", err)
	}
	if unicode.CharCount != 3 {
		t.Fatalf("rune count = %d, want 3 (not bytes)", unicode.CharCount)
	}
}

func TestNotesEngineRefusesWithoutStore(t *testing.T) {
	engine := NewEngine(nil)
	if _, err := engine.GetScratch(); err == nil {
		t.Fatal("GetScratch without a store reported success")
	}
	if _, err := engine.SaveScratch("x", "OPERATOR"); err == nil {
		t.Fatal("SaveScratch without a store reported success")
	}
	var absent *Engine
	if _, err := absent.GetScratch(); err == nil {
		t.Fatal("nil engine reported success")
	}
}
