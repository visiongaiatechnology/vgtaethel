package skills

// sphere_search is the agent's read-only way to find objects in the Sphere store. The audit
// found no such tool; these tests pin that it searches title/summary/tag, filters by type,
// bounds its results, refuses a dump-everything query, and never returns object Data.

import (
	"encoding/json"
	"strings"
	"testing"

	"go-aethel/sphere"
)

func newSearchStore(t *testing.T) *sphere.ObjectStore {
	t.Helper()
	service, err := sphere.NewService(t.TempDir())
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	seed := []*sphere.SphereObject{
		{ID: "DOC-1", Type: sphere.TypeDocument, Title: "Sicherheitskonzept", Summary: "Lieferkette und Zero Trust", Tags: []string{"security"}, Data: json.RawMessage(`{"content":"SECRET_MARKER"}`)},
		{ID: "TRIP-1", Type: sphere.TypeTrip, Title: "Japan 2027", Summary: "Tokyo · 12 Tage", Tags: []string{"travel"}, Data: json.RawMessage(`{"notes":"SECRET_MARKER"}`)},
		{ID: "NOTE-1", Type: sphere.TypeNote, Title: "Scratch Notes", Summary: "Alpha beta gamma", Tags: []string{"notes"}, Data: json.RawMessage(`{"content":"SECRET_MARKER"}`)},
	}
	for _, object := range seed {
		if err := store.Put(object); err != nil {
			t.Fatalf("seed %s: %v", object.ID, err)
		}
	}
	return store
}

func decodeSearch(t *testing.T, output string) struct {
	Query   string                   `json:"query"`
	Type    string                   `json:"type"`
	Objects []sphereObjectProjection `json:"objects"`
	Count   int                      `json:"count"`
} {
	t.Helper()
	var payload struct {
		Query   string                   `json:"query"`
		Type    string                   `json:"type"`
		Objects []sphereObjectProjection `json:"objects"`
		Count   int                      `json:"count"`
	}
	if err := json.Unmarshal([]byte(output), &payload); err != nil {
		t.Fatalf("search output is not JSON: %v (%q)", err, output)
	}
	return payload
}

func TestSphereSearchFindsByTitleSummaryAndTag(t *testing.T) {
	store := newSearchStore(t)
	skill := &SphereSearchObjectsSkill{Store: store}

	cases := []struct {
		name     string
		payload  string
		wantID   string
		wantType string
	}{
		{"title, case-insensitive", `{"query":"sicherheitskonzept"}`, "DOC-1", "document"},
		{"summary", `{"query":"lieferkette"}`, "DOC-1", "document"},
		{"tag", `{"query":"travel"}`, "TRIP-1", "trip"},
		{"with type filter", `{"query":"alpha","type":"note"}`, "NOTE-1", "note"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			result, err := executeSkill(t, skill, testCase.payload)
			if err != nil {
				t.Fatalf("search failed: %v", err)
			}
			payload := decodeSearch(t, result)
			if payload.Count != 1 || len(payload.Objects) != 1 {
				t.Fatalf("search did not narrow to one object: %s", result)
			}
			if payload.Objects[0].ID != testCase.wantID || payload.Objects[0].Type != testCase.wantType {
				t.Fatalf("wrong object matched: %+v", payload.Objects[0])
			}
			if payload.Objects[0].Title == "" || payload.Objects[0].UpdatedAt == "" {
				t.Fatalf("projection is missing metadata: %+v", payload.Objects[0])
			}
		})
	}

	typeFiltered, err := executeSkill(t, skill, `{"query":"2027","type":"document"}`)
	if err != nil {
		t.Fatalf("filtered search failed: %v", err)
	}
	if payload := decodeSearch(t, typeFiltered); payload.Count != 0 {
		t.Fatalf("type filter returned a trip as a document: %s", typeFiltered)
	}
}

func TestSphereSearchNeverReturnsObjectData(t *testing.T) {
	store := newSearchStore(t)
	skill := &SphereSearchObjectsSkill{Store: store}
	result, err := executeSkill(t, skill, `{"query":"sicherheitskonzept"}`)
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if strings.Contains(result, "SECRET_MARKER") {
		t.Fatalf("search output leaked object Data: %s", result)
	}
}

func TestSphereSearchRefusesDumpAndInvalidInput(t *testing.T) {
	store := newSearchStore(t)
	skill := &SphereSearchObjectsSkill{Store: store}

	for name, payload := range map[string]string{
		"empty query":      `{"query":""}`,
		"one character":    `{"query":"a"}`,
		"whitespace query": `{"query":"   "}`,
		"unknown field":    `{"query":"alpha","unexpected":true}`,
		"oversized query":  `{"query":"` + strings.Repeat("x", 201) + `"}`,
	} {
		if _, err := executeSkill(t, skill, payload); err == nil {
			t.Fatalf("%s was accepted by the search tool", name)
		}
	}

	if _, err := executeSkill(t, &SphereSearchObjectsSkill{}, `{"query":"alpha"}`); err == nil {
		t.Fatal("search reported success without a store")
	}
}

func TestSphereSearchBoundsResultsAndSummaries(t *testing.T) {
	store := newSearchStore(t)
	for index := 0; index < 25; index++ {
		object := &sphere.SphereObject{
			ID:      sphere.GenerateID("DOC"),
			Type:    sphere.TypeDocument,
			Title:   "Muster " + strings.Repeat("A", 2),
			Summary: strings.Repeat("s", 300),
			Data:    json.RawMessage(`{}`),
		}
		if err := store.Put(object); err != nil {
			t.Fatalf("seed %d: %v", index, err)
		}
	}
	skill := &SphereSearchObjectsSkill{Store: store}
	result, err := executeSkill(t, skill, `{"query":"Muster"}`)
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	payload := decodeSearch(t, result)
	if payload.Count != maxSphereSearchResults {
		t.Fatalf("result count = %d, want the %d cap", payload.Count, maxSphereSearchResults)
	}
	if !strings.HasSuffix(payload.Objects[0].Summary, "…") {
		t.Fatalf("long summary was not truncated: %q", payload.Objects[0].Summary)
	}

	// A soft-deleted object must not be found again.
	store.Delete("DOC-1")
	deleted, err := executeSkill(t, skill, `{"query":"sicherheitskonzept"}`)
	if err != nil {
		t.Fatalf("search after delete failed: %v", err)
	}
	if payload := decodeSearch(t, deleted); payload.Count != 0 {
		t.Fatalf("deleted object still searchable: %s", deleted)
	}
}
