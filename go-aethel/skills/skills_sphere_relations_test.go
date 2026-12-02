package skills

// The relations tools are the agent-facing half of SPH-034. These tests exercise the real
// engine over a temp store: the write tool must produce an edge the engine can read, the
// read tool must project it honestly, and neither may report success without an engine.

import (
	"encoding/json"
	"strings"
	"testing"

	"go-aethel/sphere"
	"go-aethel/sphere/relations"
)

func newRelationToolEngines(t *testing.T) (*relations.Engine, *sphere.ObjectStore) {
	t.Helper()
	service, err := sphere.NewService(t.TempDir())
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	for _, object := range []*sphere.SphereObject{
		{ID: "DOC-A", Type: sphere.TypeDocument, Title: "Behauptung", Data: json.RawMessage(`{}`)},
		{ID: "CLIP-B", Type: sphere.TypeResearchItem, Title: "Evidenz", Data: json.RawMessage(`{}`)},
	} {
		if err := store.Put(object); err != nil {
			t.Fatalf("seed %s: %v", object.ID, err)
		}
	}
	return relations.NewEngine(store), store
}

func TestSphereLinkObjectsSkillStoresAgentProvenance(t *testing.T) {
	engine, _ := newRelationToolEngines(t)
	link := &SphereLinkObjectsSkill{Engine: engine}

	result, err := executeSkill(t, link, `{"from_id":"CLIP-B","to_id":"DOC-A","type":"supports","note":"Belegt die Aussage.","evidence_ids":["CLIP-B"],"confidence":"MEDIUM"}`)
	if err != nil {
		t.Fatalf("link tool failed: %v", err)
	}
	if !strings.Contains(result, "Verknüpfung") || !strings.Contains(result, "supports") {
		t.Fatalf("link result does not name the stored edge: %q", result)
	}
	stored, err := engine.List(relations.ListFilter{ObjectID: "DOC-A"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(stored) != 1 {
		t.Fatalf("engine holds %d relations, want 1", len(stored))
	}
	if stored[0].Provenance != "agent" {
		t.Fatalf("provenance is %q; the model must not be able to claim another author", stored[0].Provenance)
	}
	if stored[0].Confidence != "MEDIUM" {
		t.Fatalf("confidence was not passed through: %+v", stored[0])
	}
	if stored[0].Type != "supports" || stored[0].FromID != "CLIP-B" || stored[0].ToID != "DOC-A" {
		t.Fatalf("stored edge does not match the request: %+v", stored[0])
	}

	// Exact duplicates are idempotent at the engine level, so a retried tool call does not
	// multiply the graph.
	if _, err := executeSkill(t, link, `{"from_id":"CLIP-B","to_id":"DOC-A","type":"supports","note":"Belegt die Aussage.","evidence_ids":["CLIP-B"],"confidence":"MEDIUM"}`); err != nil {
		t.Fatalf("duplicate link failed: %v", err)
	}
	stored, _ = engine.List(relations.ListFilter{Type: "supports"})
	if len(stored) != 1 {
		t.Fatalf("duplicate tool call stored %d relations, want 1", len(stored))
	}
}

func TestSphereRelationToolsFailClosed(t *testing.T) {
	engine, _ := newRelationToolEngines(t)

	link := &SphereLinkObjectsSkill{}
	if _, err := executeSkill(t, link, `{"from_id":"CLIP-B","to_id":"DOC-A","type":"supports"}`); err == nil {
		t.Fatal("link tool reported success without an engine")
	}
	list := &SphereListRelationsSkill{}
	if _, err := executeSkill(t, list, `{"object_id":"DOC-A"}`); err == nil {
		t.Fatal("list tool reported success without an engine")
	}

	// Engine present, but the request is invalid: the engine's validation is the authority.
	validLink := &SphereLinkObjectsSkill{Engine: engine}
	for name, payload := range map[string]string{
		"self edge":      `{"from_id":"DOC-A","to_id":"DOC-A","type":"supports"}`,
		"unknown type":   `{"from_id":"DOC-A","to_id":"CLIP-B","type":"because"}`,
		"dangling":       `{"from_id":"DOC-A","to_id":"MISSING","type":"supports"}`,
		"bad confidence": `{"from_id":"DOC-A","to_id":"CLIP-B","type":"supports","confidence":"CERTAIN"}`,
	} {
		if _, err := executeSkill(t, validLink, payload); err == nil {
			t.Fatalf("%s was accepted by the link tool", name)
		}
	}
	if _, err := executeSkill(t, &SphereListRelationsSkill{Engine: engine}, `{"object_id":"  "}`); err == nil {
		t.Fatal("list tool accepted an empty object id")
	}
	if _, err := executeSkill(t, &SphereListRelationsSkill{Engine: engine}, `{"object_id":"DOC-A","type":"because"}`); err == nil {
		t.Fatal("list tool accepted an unknown relation type")
	}
}

func TestSphereListRelationsSkillProjectsTheGraph(t *testing.T) {
	engine, _ := newRelationToolEngines(t)
	link := &SphereLinkObjectsSkill{Engine: engine}
	if _, err := executeSkill(t, link, `{"from_id":"CLIP-B","to_id":"DOC-A","type":"supports","note":"`+strings.Repeat("x", 400)+`"}`); err != nil {
		t.Fatalf("seed link: %v", err)
	}
	if _, err := executeSkill(t, link, `{"from_id":"CLIP-B","to_id":"DOC-A","type":"cites","evidence_ids":["CLIP-B"]}`); err != nil {
		t.Fatalf("second link: %v", err)
	}

	list := &SphereListRelationsSkill{Engine: engine}
	result, err := executeSkill(t, list, `{"object_id":"DOC-A"}`)
	if err != nil {
		t.Fatalf("list tool failed: %v", err)
	}
	var payload struct {
		ObjectID  string                     `json:"object_id"`
		Relations []sphereRelationProjection `json:"relations"`
		Count     int                        `json:"count"`
	}
	if err := json.Unmarshal([]byte(result), &payload); err != nil {
		t.Fatalf("list output is not JSON: %v (%q)", err, result)
	}
	if payload.ObjectID != "DOC-A" || payload.Count != 2 || len(payload.Relations) != 2 {
		t.Fatalf("projection is incomplete: %s", result)
	}
	if payload.Relations[0].Confidence == "" {
		t.Fatalf("projection drops the unassessed confidence label: %+v", payload.Relations[0])
	}
	truncated := false
	for _, relation := range payload.Relations {
		if strings.HasSuffix(relation.Note, "…") {
			truncated = true
		}
	}
	if !truncated {
		t.Fatal("a long relation note was not bounded in the model-facing projection")
	}

	filtered, err := executeSkill(t, list, `{"object_id":"DOC-A","type":"cites"}`)
	if err != nil {
		t.Fatalf("filtered list failed: %v", err)
	}
	if !strings.Contains(filtered, `"count":1`) || !strings.Contains(filtered, "cites") {
		t.Fatalf("type filter did not narrow the graph: %s", filtered)
	}

	// CLIP-B is the origin of both edges, so it sees them too; a fresh id must be empty.
	empty, err := executeSkill(t, list, `{"object_id":"DOC-WITHOUT-EDGES"}`)
	if err != nil {
		t.Fatalf("empty list failed: %v", err)
	}
	if !strings.Contains(empty, `"count":0`) {
		t.Fatalf("an object without edges did not return an empty graph: %s", empty)
	}
}
