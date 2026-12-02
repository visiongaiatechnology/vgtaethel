package skills

// The agent's Sphere tools must act on the persisted store the Sphere UI reads.
//
// These tests exist because the composition registered the tools with nil
// engines: every create call answered "success" while persisting nothing, and
// the Writer tool wrote a legacy HTML file the Writer UI stopped reading. A test
// that only inspected the returned string would have passed the whole time, so
// each test here reads the object store and the document engine afterwards.

import (
	"encoding/json"
	"strings"
	"testing"

	"go-aethel/sphere"
	"go-aethel/sphere/documents"
	"go-aethel/sphere/planner"
	"go-aethel/sphere/research"
	"go-aethel/sphere/travel"
)

type sphereTestEngines struct {
	service  *sphere.Service
	docs     *documents.Engine
	travel   *travel.Engine
	planner  *planner.Engine
	research *research.Engine
}

func newSphereTestEngines(t *testing.T) *sphereTestEngines {
	t.Helper()
	service, err := sphere.NewService(t.TempDir())
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	return &sphereTestEngines{
		service:  service,
		docs:     documents.NewEngine(store),
		travel:   travel.NewEngine(store),
		planner:  planner.NewEngine(store),
		research: research.NewEngine(store),
	}
}

func executeSkill(t *testing.T, skill VgtSkill, payload string) (string, error) {
	t.Helper()
	if !json.Valid([]byte(payload)) {
		t.Fatalf("test payload is not valid JSON: %s", payload)
	}
	return skill.Execute(json.RawMessage(payload))
}

func TestSphereWriterToolWritesWhereTheWriterReads(t *testing.T) {
	engines := newSphereTestEngines(t)
	tool := &SphereWriteDocumentSkill{Engine: engines.docs}

	first, err := executeSkill(t, tool, `{"content":"<p>Erste Fassung</p>"}`)
	if err != nil {
		t.Fatalf("first write failed: %v", err)
	}
	if !strings.Contains(first, "angelegt") {
		t.Fatalf("first write did not report a created document: %q", first)
	}

	listed, err := engines.docs.ListDocuments()
	if err != nil {
		t.Fatalf("ListDocuments: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("engine holds %d documents after the first write, want 1", len(listed))
	}
	created := listed[0]
	if !strings.Contains(created.ContentHTML, "Erste Fassung") {
		t.Fatalf("the document the Writer UI reads does not contain the written text: %q", created.ContentHTML)
	}

	second, err := executeSkill(t, tool, `{"content":"<p>Zweite Fassung</p>"}`)
	if err != nil {
		t.Fatalf("second write failed: %v", err)
	}
	if !strings.Contains(second, "aktualisiert") {
		t.Fatalf("second write did not report an update: %q", second)
	}

	listed, err = engines.docs.ListDocuments()
	if err != nil {
		t.Fatalf("ListDocuments after update: %v", err)
	}
	if len(listed) != 1 {
		t.Fatalf("the second write created %d documents, want the existing one updated (1)", len(listed))
	}
	updated := listed[0]
	if !strings.Contains(updated.ContentHTML, "Zweite Fassung") {
		t.Fatalf("the engine still holds the old body: %q", updated.ContentHTML)
	}
	// The previous body must survive as a version: an agent overwrite is exactly
	// the write a human is most likely to want back.
	if len(updated.Versions) != 2 {
		t.Fatalf("expected 2 versions (initial + pre-overwrite snapshot), got %d", len(updated.Versions))
	}
	if !strings.Contains(updated.Versions[1].ContentHTML, "Erste Fassung") {
		t.Fatalf("pre-overwrite snapshot does not hold the previous body: %q", updated.Versions[1].ContentHTML)
	}
}

func TestSphereWriterToolTargetsNamedDocumentAndSanitizes(t *testing.T) {
	engines := newSphereTestEngines(t)
	first, err := engines.docs.CreateDocument("Erstes", "<p>alt</p>", "OPERATOR")
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	second, err := engines.docs.CreateDocument("Zweites", "<p>unberuehrt</p>", "OPERATOR")
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}

	tool := &SphereWriteDocumentSkill{Engine: engines.docs}
	payload, _ := json.Marshal(map[string]string{
		"content":     `<script>alert(1)</script><h1>Neu</h1><p>sicher</p>`,
		"document_id": first.ID,
	})
	result, err := tool.Execute(payload)
	if err != nil {
		t.Fatalf("named write failed: %v", err)
	}
	if !strings.Contains(result, first.ID) {
		t.Fatalf("result does not name the targeted document: %q", result)
	}

	updatedFirst, err := engines.docs.GetDocument(first.ID)
	if err != nil {
		t.Fatalf("GetDocument(first): %v", err)
	}
	lower := strings.ToLower(updatedFirst.ContentHTML)
	if strings.Contains(lower, "<script") || strings.Contains(lower, "alert(") {
		t.Fatalf("active content reached the document store: %q", updatedFirst.ContentHTML)
	}
	if !strings.Contains(updatedFirst.ContentHTML, "Neu") {
		t.Fatalf("safe markup was lost: %q", updatedFirst.ContentHTML)
	}

	untouched, err := engines.docs.GetDocument(second.ID)
	if err != nil {
		t.Fatalf("GetDocument(second): %v", err)
	}
	if !strings.Contains(untouched.ContentHTML, "unberuehrt") {
		t.Fatalf("write with document_id touched another document: %q", untouched.ContentHTML)
	}
	if len(untouched.Versions) != 1 {
		t.Fatalf("untargeted document gained %d versions, want 1", len(untouched.Versions))
	}
}

func TestSphereProposeChangeUsesTheEngine(t *testing.T) {
	engines := newSphereTestEngines(t)
	document, err := engines.docs.CreateDocument("Vertrag", "<p>Der Vertrag ist gueltig.</p>", "OPERATOR")
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}

	tool := &SphereProposeDocumentChangeSkill{DocEngine: engines.docs}
	payload, _ := json.Marshal(map[string]string{
		"document_id":      document.ID,
		"explanation":      "Praeziser formulieren",
		"original_snippet": "gueltig",
		"proposed_snippet": "wirksam",
	})
	result, err := executeSkill(t, tool, string(payload))
	if err != nil {
		t.Fatalf("proposal failed: %v", err)
	}
	if !strings.Contains(result, "Diff-ID") {
		t.Fatalf("proposal did not report a diff id: %q", result)
	}

	stored, err := engines.docs.GetDocument(document.ID)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	if len(stored.PendingDiffs) != 1 {
		t.Fatalf("engine holds %d pending diffs, want 1", len(stored.PendingDiffs))
	}
	if stored.ContentHTML != document.ContentHTML {
		t.Fatalf("proposing a change rewrote the document body: %q", stored.ContentHTML)
	}
}

// TestSphereAgentToolsPersistThroughEngines exercises the exact skills the
// composition register passes to the agent, each against a real store, and then
// reads the data back through the same engine the UI uses.
func TestSphereAgentToolsPersistThroughEngines(t *testing.T) {
	t.Run("trip", func(t *testing.T) {
		engines := newSphereTestEngines(t)
		result, err := executeSkill(t, &SphereManageTripSkill{TravelEngine: engines.travel},
			`{"title":"Reise Lissabon","destination":"Lissabon","budget_total_eur":1200}`)
		if err != nil {
			t.Fatalf("trip tool failed: %v", err)
		}
		trips, err := engines.travel.ListTrips()
		if err != nil {
			t.Fatalf("ListTrips: %v", err)
		}
		if len(trips) != 1 || trips[0].Title != "Reise Lissabon" {
			t.Fatalf("trip was not persisted (result %q): %+v", result, trips)
		}
	})

	t.Run("plan", func(t *testing.T) {
		engines := newSphereTestEngines(t)
		result, err := executeSkill(t, &SphereManagePlanSkill{PlannerEngine: engines.planner},
			`{"title":"Release","objective":"Ausliefern","milestones":["Bauen","Testen"]}`)
		if err != nil {
			t.Fatalf("plan tool failed: %v", err)
		}
		plans, err := engines.planner.ListPlans()
		if err != nil {
			t.Fatalf("ListPlans: %v", err)
		}
		if len(plans) != 1 || plans[0].Title != "Release" || len(plans[0].Milestones) != 2 {
			t.Fatalf("plan was not persisted (result %q): %+v", result, plans)
		}
	})

	t.Run("research", func(t *testing.T) {
		engines := newSphereTestEngines(t)
		result, err := executeSkill(t, &SphereResearchCaptureSkill{ResearchEngine: engines.research},
			`{"title":"Auszug","extracted_text":"Belegter Text","source_url":"https://example.test/a"}`)
		if err != nil {
			t.Fatalf("research tool failed: %v", err)
		}
		items, err := engines.research.ListItems("")
		if err != nil {
			t.Fatalf("ListItems: %v", err)
		}
		if len(items) != 1 || items[0].Title != "Auszug" {
			t.Fatalf("research item was not persisted (result %q): %+v", result, items)
		}
	})

	t.Run("send_to", func(t *testing.T) {
		engines := newSphereTestEngines(t)
		result, err := executeSkill(t, &SphereSendToSkill{Service: engines.service},
			`{"source_app":"browser","target_app":"trip","title":"Notiz","content":"Beobachtung"}`)
		if err != nil {
			t.Fatalf("send_to failed: %v", err)
		}
		if !strings.Contains(result, "übertragen") {
			t.Fatalf("send_to did not confirm the transfer: %q", result)
		}
		objects := engines.service.GetStore().List(sphere.TypeTrip, "", "")
		if len(objects) != 1 {
			t.Fatalf("send_to did not persist a trip draft: %d objects", len(objects))
		}
	})
}

// TestSphereAgentToolsFailClosedWithoutEngines is the regression for the defect
// this wiring repairs: with no store available the tools must say so rather than
// answer with a "prepared" or "gesichert" message for data that was never saved.
func TestSphereAgentToolsFailClosedWithoutEngines(t *testing.T) {
	cases := []struct {
		name    string
		skill   VgtSkill
		payload string
	}{
		{"write_document", &SphereWriteDocumentSkill{}, `{"content":"Text"}`},
		{"propose_change", &SphereProposeDocumentChangeSkill{}, `{"document_id":"DOC-1","explanation":"e","original_snippet":"a","proposed_snippet":"b"}`},
		{"manage_trip", &SphereManageTripSkill{}, `{"title":"Reise","destination":"Ziel"}`},
		{"manage_plan", &SphereManagePlanSkill{}, `{"title":"Plan","objective":"Ziel"}`},
		{"research_capture", &SphereResearchCaptureSkill{}, `{"title":"Auszug","extracted_text":"Text"}`},
		{"send_to", &SphereSendToSkill{}, `{"source_app":"browser","target_app":"trip","title":"T","content":"C"}`},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			result, err := executeSkill(t, testCase.skill, testCase.payload)
			if err == nil {
				t.Fatalf("tool reported success without an engine: %q", result)
			}
			if !strings.Contains(err.Error(), "nicht verfügbar") {
				t.Fatalf("refusal does not name the missing store: %v", err)
			}
			if result != "" {
				t.Fatalf("refused tool still returned a success message: %q", result)
			}
		})
	}
}
