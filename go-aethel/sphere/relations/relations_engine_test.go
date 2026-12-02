package relations

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go-aethel/sphere"
)

func newTestRelationEngine(t *testing.T, dir string) (*Engine, *sphere.ObjectStore) {
	t.Helper()
	service, err := sphere.NewService(dir)
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	return NewEngine(store), store
}

func putObject(t *testing.T, store *sphere.ObjectStore, id string, objectType sphere.ObjectType, title string) {
	t.Helper()
	object := &sphere.SphereObject{
		ID:    id,
		Type:  objectType,
		Title: title,
		Data:  json.RawMessage(`{}`),
	}
	if err := store.Put(object); err != nil {
		t.Fatalf("put %s: %v", id, err)
	}
}

func TestRelationCreateListAndConfidence(t *testing.T) {
	dir := t.TempDir()
	engine, store := newTestRelationEngine(t, dir)
	putObject(t, store, "DOC-A", sphere.TypeDocument, "Sicherheitskonzept")
	putObject(t, store, "CLIP-B", sphere.TypeResearchItem, "Studie zur Lieferkette")

	created, err := engine.Create(&sphere.RelationObject{
		FromID:      "CLIP-B",
		ToID:        "DOC-A",
		Type:        "supports",
		Provenance:  "research",
		EvidenceIDs: []string{"CLIP-B", " ", "CLIP-B"},
		Note:        "Die Studie belegt die Aussage im Konzept.",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !strings.HasPrefix(created.ID, "REL-") {
		t.Fatalf("relation id %q does not use the generated relation prefix", created.ID)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatal("relation carries no timestamps")
	}
	if created.Confidence != sphere.ConfidenceUnassessed {
		t.Fatalf("relation without assessment claims confidence %q", created.Confidence)
	}
	if len(created.EvidenceIDs) != 1 || created.EvidenceIDs[0] != "CLIP-B" {
		t.Fatalf("evidence ids were not normalized: %+v", created.EvidenceIDs)
	}

	stored, exists := store.Get(created.ID)
	if !exists || stored.Type != sphere.TypeRelation {
		t.Fatalf("relation is not stored as a type=relation object: %+v", stored)
	}
	if !strings.Contains(stored.Title, "supports") {
		t.Fatalf("stored relation title does not name its type: %q", stored.Title)
	}

	cases := []struct {
		name   string
		filter ListFilter
		want   int
	}{
		{"from", ListFilter{FromID: "CLIP-B"}, 1},
		{"to", ListFilter{ToID: "DOC-A"}, 1},
		{"object from side", ListFilter{ObjectID: "CLIP-B"}, 1},
		{"object to side", ListFilter{ObjectID: "DOC-A"}, 1},
		{"type", ListFilter{Type: "SUPPORTS"}, 1},
		{"unrelated object", ListFilter{ObjectID: "DOC-X"}, 0},
		{"other type", ListFilter{Type: "contradicts"}, 0},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := engine.List(testCase.filter)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(got) != testCase.want {
				t.Fatalf("List(%+v) returned %d relations, want %d", testCase.filter, len(got), testCase.want)
			}
		})
	}
}

func TestRelationValidationRefusesDanglingAndSelfEdges(t *testing.T) {
	engine, store := newTestRelationEngine(t, t.TempDir())
	putObject(t, store, "DOC-A", sphere.TypeDocument, "Dokument A")
	putObject(t, store, "DOC-A2", sphere.TypeDocument, "Dokument A2")

	longNote := strings.Repeat("x", MaxNoteRunes+1)
	tooManyEvidence := make([]string, MaxEvidenceIDs+1)
	for index := range tooManyEvidence {
		// Unique ids: the engine de-duplicates, so repeated values would hide the limit.
		tooManyEvidence[index] = fmt.Sprintf("EV-%03d", index)
	}

	cases := []struct {
		name     string
		relation *sphere.RelationObject
	}{
		{"nil", nil},
		{"missing from", &sphere.RelationObject{ToID: "DOC-A", Type: "supports"}},
		{"missing to", &sphere.RelationObject{FromID: "DOC-A", Type: "supports"}},
		{"self edge", &sphere.RelationObject{FromID: "DOC-A", ToID: "DOC-A", Type: "supports"}},
		{"unknown type", &sphere.RelationObject{FromID: "DOC-A", ToID: "MISSING", Type: "because"}},
		{"dangling from", &sphere.RelationObject{FromID: "MISSING", ToID: "DOC-A", Type: "supports"}},
		{"dangling to", &sphere.RelationObject{FromID: "DOC-A", ToID: "MISSING", Type: "supports"}},
		{"note too long", &sphere.RelationObject{FromID: "DOC-A", ToID: "DOC-A2", Type: "supports", Note: longNote}},
		{"too many evidence ids", &sphere.RelationObject{FromID: "DOC-A", ToID: "DOC-A2", Type: "supports", EvidenceIDs: tooManyEvidence}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := engine.Create(testCase.relation); err == nil {
				t.Fatalf("%s was accepted", testCase.name)
			}
		})
	}

	all, err := engine.List(ListFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != 0 {
		t.Fatalf("a refused relation was stored: %d relations", len(all))
	}
}

func TestRelationDuplicateIsIdempotent(t *testing.T) {
	engine, store := newTestRelationEngine(t, t.TempDir())
	putObject(t, store, "DOC-A", sphere.TypeDocument, "Dokument A")
	putObject(t, store, "CLIP-B", sphere.TypeResearchItem, "Quelle B")

	assertion := &sphere.RelationObject{
		FromID: "CLIP-B", ToID: "DOC-A", Type: "supports", Provenance: "operator",
		EvidenceIDs: []string{"EV-1"}, Confidence: "HIGH",
	}
	putObject(t, store, "EV-1", sphere.TypeResearchItem, "Beleg 1")
	putObject(t, store, "EV-2", sphere.TypeResearchItem, "Beleg 2")
	first, err := engine.Create(assertion)
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	second, err := engine.Create(assertion)
	if err != nil {
		t.Fatalf("duplicate create: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("duplicate assertion created a second relation: %s vs %s", first.ID, second.ID)
	}
	all, _ := engine.List(ListFilter{})
	if len(all) != 1 {
		t.Fatalf("duplicate assertion stored %d relations, want 1", len(all))
	}

	// Different evidence is a different assertion and must be kept.
	withOtherEvidence := &sphere.RelationObject{
		FromID: "CLIP-B", ToID: "DOC-A", Type: "supports", Provenance: "operator",
		EvidenceIDs: []string{"EV-2"}, Confidence: "HIGH",
	}
	if _, err := engine.Create(withOtherEvidence); err != nil {
		t.Fatalf("second assertion: %v", err)
	}
	all, _ = engine.List(ListFilter{})
	if len(all) != 2 {
		t.Fatalf("two assertions with different evidence stored %d relations, want 2", len(all))
	}
}

func TestRelationEvidenceMustReferenceLiveObjects(t *testing.T) {
	engine, store := newTestRelationEngine(t, t.TempDir())
	putObject(t, store, "DOC-A", sphere.TypeDocument, "Dokument A")
	putObject(t, store, "DOC-B", sphere.TypeDocument, "Dokument B")

	if _, err := engine.Create(&sphere.RelationObject{
		FromID: "DOC-B", ToID: "DOC-A", Type: "supports", EvidenceIDs: []string{"MISSING-EVIDENCE"},
	}); err == nil {
		t.Fatal("a relation was stored with a non-existent evidence object")
	}

	created, err := engine.Create(&sphere.RelationObject{
		FromID: "DOC-B", ToID: "DOC-A", Type: "cites", EvidenceIDs: []string{"DOC-A"},
	})
	if err != nil {
		t.Fatalf("live evidence was refused: %v", err)
	}
	if len(created.EvidenceIDs) != 1 || created.EvidenceIDs[0] != "DOC-A" {
		t.Fatalf("evidence ids were not stored: %+v", created.EvidenceIDs)
	}

	// Withdraw the evidence: a new assertion may no longer reference it.
	if err := engine.Delete(created.ID); err != nil {
		t.Fatalf("Delete relation: %v", err)
	}
	deleted, err := store.Delete("DOC-A")
	if err != nil || !deleted {
		t.Fatalf("Delete evidence object: deleted=%t err=%v", deleted, err)
	}
	if _, err := engine.Create(&sphere.RelationObject{
		FromID: "DOC-B", ToID: "DOC-A", Type: "supports", EvidenceIDs: []string{"DOC-A"},
	}); err == nil {
		t.Fatal("a relation was stored with a tombstoned evidence object")
	}
}

func TestRelationDeleteIsTombstoneAndTypeGuarded(t *testing.T) {
	engine, store := newTestRelationEngine(t, t.TempDir())
	putObject(t, store, "DOC-A", sphere.TypeDocument, "Dokument A")
	putObject(t, store, "DOC-B", sphere.TypeDocument, "Dokument B")

	created, err := engine.Create(&sphere.RelationObject{FromID: "DOC-A", ToID: "DOC-B", Type: "relates_to"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := engine.Delete(created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := engine.Get(created.ID); err == nil {
		t.Fatal("deleted relation is still readable")
	}
	all, _ := engine.List(ListFilter{})
	if len(all) != 0 {
		t.Fatalf("deleted relation still listed: %d", len(all))
	}
	tombstone, exists := store.GetIncludingDeleted(created.ID)
	if !exists || tombstone.DeletedAt == nil {
		t.Fatalf("relation delete is not a tombstone: %+v", tombstone)
	}

	// The relation delete path must not be a way to withdraw another object.
	if err := engine.Delete("DOC-A"); err == nil {
		t.Fatal("Delete accepted a document id")
	}
	if _, exists := store.Get("DOC-A"); !exists {
		t.Fatal("relation delete removed a document")
	}
	if _, err := engine.Get("DOC-A"); err == nil {
		t.Fatal("Get returned a document through the relation engine")
	}
}

func TestRelationSurvivesRestartAndIsNewestFirst(t *testing.T) {
	dir := t.TempDir()
	engine, store := newTestRelationEngine(t, dir)
	putObject(t, store, "DOC-A", sphere.TypeDocument, "Dokument A")
	putObject(t, store, "DOC-B", sphere.TypeDocument, "Dokument B")

	older, err := engine.Create(&sphere.RelationObject{FromID: "DOC-A", ToID: "DOC-B", Type: "mentions"})
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	newer, err := engine.Create(&sphere.RelationObject{FromID: "DOC-B", ToID: "DOC-A", Type: "cites"})
	if err != nil {
		t.Fatalf("second create: %v", err)
	}

	restarted, _ := newTestRelationEngine(t, dir)
	all, err := restarted.List(ListFilter{ObjectID: "DOC-A"})
	if err != nil {
		t.Fatalf("List after restart: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("relations did not survive a restart: %d", len(all))
	}
	if all[0].ID != newer.ID || all[1].ID != older.ID {
		t.Fatalf("relations are not newest-first: %s, %s", all[0].ID, all[1].ID)
	}
	if all[0].Type != "cites" || all[1].Type != "mentions" {
		t.Fatalf("relation types changed across restart: %+v", all)
	}
}

func TestRelationEngineRefusesWithoutStore(t *testing.T) {
	engine := NewEngine(nil)
	if _, err := engine.Create(&sphere.RelationObject{FromID: "A", ToID: "B", Type: "supports"}); err == nil {
		t.Fatal("Create without a store reported success")
	}
	if _, err := engine.List(ListFilter{}); err == nil {
		t.Fatal("List without a store reported success")
	}
	var absent *Engine
	if err := absent.Delete("REL-1"); err == nil {
		t.Fatal("nil engine reported success")
	}
}
