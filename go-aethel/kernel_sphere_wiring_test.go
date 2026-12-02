package main

// The composition root is the only place the agent's tool surface is built.
// These tests prove that the Sphere tools are registered with the real engines
// the UI reads, and that a runtime-less composition keeps the tools listed while
// refusing every write instead of reporting a success that never happened.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/handlers"
	"go-aethel/skills"
	"go-aethel/sphere"
	"go-aethel/sphere/attachments"
	"go-aethel/sphere/documents"
	"go-aethel/sphere/planner"
	"go-aethel/sphere/relations"
	"go-aethel/sphere/research"
	"go-aethel/sphere/travel"
)

func newComposedSphereRuntime(t *testing.T) (*handlers.SphereRuntime, *skills.SkillRegistry) {
	t.Helper()
	service, err := sphere.NewService(t.TempDir())
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	runtime := &handlers.SphereRuntime{
		Service:     service,
		Documents:   documents.NewEngine(store),
		Travel:      travel.NewEngine(store),
		Planner:     planner.NewEngine(store),
		Research:    research.NewEngine(store),
		Relations:   relations.NewEngine(store),
		Attachments: attachments.NewEngine(store, filepath.Join(t.TempDir(), "attachments")),
	}
	registry := skills.NewSkillRegistry()
	registerKernelSkills(registry, kernelSkillDeps{sphereRuntime: runtime})
	return runtime, registry
}

func TestKernelSphereToolsReceiveTheSharedEngines(t *testing.T) {
	runtime, registry := newComposedSphereRuntime(t)

	expected := map[string]func(skill skills.VgtSkill) bool{
		"sphere_write_document": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereWriteDocumentSkill)
			return ok && typed.Engine == runtime.Documents
		},
		"sphere_propose_document_change": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereProposeDocumentChangeSkill)
			return ok && typed.DocEngine == runtime.Documents
		},
		"sphere_manage_trip": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereManageTripSkill)
			return ok && typed.TravelEngine == runtime.Travel
		},
		"sphere_manage_plan": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereManagePlanSkill)
			return ok && typed.PlannerEngine == runtime.Planner
		},
		"sphere_research_capture": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereResearchCaptureSkill)
			return ok && typed.ResearchEngine == runtime.Research
		},
		"sphere_send_to": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereSendToSkill)
			return ok && typed.Service == runtime.Service
		},
		"sphere_link_objects": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereLinkObjectsSkill)
			return ok && typed.Engine == runtime.Relations
		},
		"sphere_list_relations": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereListRelationsSkill)
			return ok && typed.Engine == runtime.Relations
		},
		"sphere_search": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereSearchObjectsSkill)
			return ok && typed.Store == runtime.Store()
		},
		"sphere_attach_file": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereAttachFileSkill)
			return ok && typed.Engine == runtime.Attachments
		},
		"sphere_list_attachments": func(skill skills.VgtSkill) bool {
			typed, ok := skill.(*skills.SphereListAttachmentsSkill)
			return ok && typed.Engine == runtime.Attachments
		},
	}

	for name, wired := range expected {
		skill, ok := registry.Get(name)
		if !ok {
			t.Fatalf("composed registry does not contain %s", name)
		}
		if !wired(skill) {
			t.Fatalf("%s is registered without the engine the UI reads", name)
		}
	}

	// A composed write must be visible through the engine afterwards, which is
	// the property the old composition silently violated.
	documentSkill, _ := registry.Get("sphere_write_document")
	result, err := documentSkill.Execute(json.RawMessage(`{"content":"<p>Composed write</p>"}`))
	if err != nil {
		t.Fatalf("composed Writer tool failed: %v", err)
	}
	if !strings.Contains(result, "angelegt") {
		t.Fatalf("composed Writer tool did not report a created document: %q", result)
	}
	documents, err := runtime.Documents.ListDocuments()
	if err != nil {
		t.Fatalf("ListDocuments: %v", err)
	}
	if len(documents) != 1 || !strings.Contains(documents[0].ContentHTML, "Composed write") {
		t.Fatalf("the composed Writer tool persisted nothing the engine can read: %+v", documents)
	}

	tripSkill, _ := registry.Get("sphere_manage_trip")
	if _, err := tripSkill.Execute(json.RawMessage(`{"title":"Composed trip","destination":"Porto"}`)); err != nil {
		t.Fatalf("composed trip tool failed: %v", err)
	}
	trips, err := runtime.Travel.ListTrips()
	if err != nil {
		t.Fatalf("ListTrips: %v", err)
	}
	if len(trips) != 1 || trips[0].Title != "Composed trip" {
		t.Fatalf("the composed trip tool persisted nothing the engine can read: %+v", trips)
	}

	// The relations tools are composed with the same engine the relation API uses.
	firstDoc, err := runtime.Documents.CreateDocument("Behauptung", "<p>A</p>", "OPERATOR")
	if err != nil {
		t.Fatalf("CreateDocument (first): %v", err)
	}
	secondDoc, err := runtime.Documents.CreateDocument("Evidenz", "<p>B</p>", "OPERATOR")
	if err != nil {
		t.Fatalf("CreateDocument (second): %v", err)
	}
	linkSkill, _ := registry.Get("sphere_link_objects")
	linkArguments, _ := json.Marshal(map[string]interface{}{
		"from_id": secondDoc.ID,
		"to_id":   firstDoc.ID,
		"type":    "supports",
		"note":    "Die Evidenz stützt die Behauptung.",
	})
	if _, err := linkSkill.Execute(linkArguments); err != nil {
		t.Fatalf("composed relation tool failed: %v", err)
	}
	stored, err := runtime.Relations.List(relations.ListFilter{ObjectID: firstDoc.ID})
	if err != nil {
		t.Fatalf("relations.List: %v", err)
	}
	if len(stored) != 1 || stored[0].Provenance != "agent" {
		t.Fatalf("the composed relation tool persisted nothing the engine can read: %+v", stored)
	}

	listSkill, _ := registry.Get("sphere_list_relations")
	listArguments, _ := json.Marshal(map[string]string{"object_id": firstDoc.ID})
	listResult, err := listSkill.Execute(listArguments)
	if err != nil {
		t.Fatalf("composed relation read tool failed: %v", err)
	}
	if !strings.Contains(listResult, `"count":1`) || !strings.Contains(listResult, "supports") {
		t.Fatalf("composed relation read tool did not return the stored edge: %s", listResult)
	}

	// The composed store search finds the documents the composed Writer tool created.
	searchSkill, _ := registry.Get("sphere_search")
	searchArguments, _ := json.Marshal(map[string]string{"query": "Behauptung", "type": "document"})
	searchResult, err := searchSkill.Execute(searchArguments)
	if err != nil {
		t.Fatalf("composed store search failed: %v", err)
	}
	if !strings.Contains(searchResult, firstDoc.ID) || !strings.Contains(searchResult, `"count":1`) {
		t.Fatalf("composed store search did not find the created document: %s", searchResult)
	}
	if strings.Contains(searchResult, "SECRET") {
		t.Fatalf("composed store search leaked object data: %s", searchResult)
	}

	// The composed attachment list reads the same engine the upload API uses.
	listAttachments, _ := registry.Get("sphere_list_attachments")
	attachmentArguments, _ := json.Marshal(map[string]string{"object_id": firstDoc.ID})
	attachmentResult, err := listAttachments.Execute(attachmentArguments)
	if err != nil {
		t.Fatalf("composed attachment list failed: %v", err)
	}
	if !strings.Contains(attachmentResult, `"count":0`) {
		t.Fatalf("composed attachment list did not read the shared engine: %s", attachmentResult)
	}
}

func TestKernelSphereToolsStayReachableWithoutEngines(t *testing.T) {
	// The catalogue and profile reachability tests require the tool names to be
	// registered even when the workspace could not be initialised. The tools must
	// then refuse, not disappear and not fake success.
	registry := skills.NewSkillRegistry()
	registerKernelSkills(registry, kernelSkillDeps{})

	for _, name := range []string{
		"sphere_write_document",
		"sphere_propose_document_change",
		"sphere_manage_trip",
		"sphere_manage_plan",
		"sphere_research_capture",
		"sphere_send_to",
		"sphere_link_objects",
		"sphere_list_relations",
		"sphere_search",
		"sphere_attach_file",
		"sphere_list_attachments",
	} {
		if _, ok := registry.Get(name); !ok {
			t.Fatalf("tool %s disappears when the Sphere workspace is unavailable", name)
		}
	}

	writeSkill, _ := registry.Get("sphere_write_document")
	if _, err := writeSkill.Execute(json.RawMessage(`{"content":"<p>x</p>"}`)); err == nil {
		t.Fatal("Writer tool reported success without a document engine")
	}
}
