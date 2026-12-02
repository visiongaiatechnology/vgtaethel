package main

// Static wiring tests for evidence titles and evidence-title editing.
//
// There is no frontend test runner in this repository, so these assertions pin the shipped
// contract instead of rendering: the panel resolves evidence ids through the bounded object
// lookup, renders the resolved title as text, and edits a document evidence title through the
// existing document update route (GET document, then PUT the whole document). The absence of
// innerHTML pins that no server value is interpolated into markup.

import (
	"strings"
	"testing"
)

func TestWriterEvidencePickerResolvesTitlesAndEditsDocuments(t *testing.T) {
	panel := readFrontendModule(t, "modules/sphere/apps/writer_relations.js")
	for _, required := range []string{
		"/v1/sphere/relations",
		"evidence_ids",
		"BELEGE // DOKUMENTE",
		"AUSGEWÄHLT",
		"object_titles.js",
		"resolveObjectTitles",
		"createTitleEditor",
		"NICHT GELADEN",
		"NICHT VERKNÜPFT",
		"UNBEWERTET",
	} {
		if !strings.Contains(panel, required) {
			t.Fatalf("writer relation panel is missing %q", required)
		}
	}
	if strings.Contains(panel, "innerHTML") {
		t.Fatal("writer relation panel must not interpolate evidence data into markup")
	}

	shared := readFrontendModule(t, "modules/sphere/relations_section.js")
	for _, required := range []string{
		"/v1/sphere/objects?ids=",
		"BELEGE SUCHEN",
		"BELEG-KANDIDATEN",
		"evidence_ids",
		"object_titles.js",
		"createTitleEditor",
		"resolvedEvidence",
		"TITEL NICHT GESPEICHERT",
	} {
		if !strings.Contains(shared, required) {
			t.Fatalf("shared relations section is missing %q", required)
		}
	}
	if strings.Contains(shared, "innerHTML") {
		t.Fatal("shared relations section must not interpolate evidence data into markup")
	}

	titles := readFrontendModule(t, "modules/sphere/object_titles.js")
	for _, required := range []string{
		"/v1/sphere/objects?ids=",
		"/v1/sphere/documents",
		"method: 'PUT'",
		"renameDocumentTitle",
		"MAX_LOOKUP_IDS",
		"Titel darf nicht leer sein.",
		"TITEL ÄNDERN",
		"SPEICHERN",
	} {
		if !strings.Contains(titles, required) {
			t.Fatalf("object title module is missing %q", required)
		}
	}
	if strings.Contains(titles, "innerHTML") {
		t.Fatal("object title module must not interpolate server data into markup")
	}

	for path, module := range map[string]string{
		"modules/sphere/apps/writer_relations.js": panel,
		"modules/sphere/relations_section.js":     shared,
		"modules/sphere/object_titles.js":         titles,
	} {
		if lines := strings.Count(module, "\n") + 1; lines > 500 {
			t.Fatalf("%s is %d lines, above the 500-line rule", path, lines)
		}
	}
}

func TestEvidenceTitleEditingUsesTheDocumentUpdateRoute(t *testing.T) {
	titles := readFrontendModule(t, "modules/sphere/object_titles.js")

	// The rename must load the whole document before writing it back: the document PUT
	// replaces the stored record, so a partial object would blank versions and pending diffs.
	if !strings.Contains(titles, "?id=${encodeURIComponent(objectID)}") {
		t.Fatal("title editing does not load the stored document before writing")
	}
	if !strings.Contains(titles, "documentObject.title = nextTitle") {
		t.Fatal("title editing does not set the document title on the loaded record")
	}
	if !strings.Contains(titles, "body: JSON.stringify(documentObject)") {
		t.Fatal("title editing does not send the whole document back")
	}
	// Only document evidence is editable: other types have no title-preserving update route,
	// so the UI must not half-write their Sphere object.
	if !strings.Contains(titles, "objectType !== 'document'") {
		t.Fatal("title editing does not restrict itself to document evidence")
	}
}
