// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/legacy_import_test.go
//
// SPH-070 — the legacy Writer file must arrive in the engine, and it must still be there
// afterwards. Every test below checks the second half of that sentence as well as the first,
// because an import that eats its source is not a migration.

package documents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/sphere"
)

func newImportFixture(t *testing.T) (*Engine, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := sphere.NewObjectStore(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	return NewEngine(store), dir
}

func writeLegacy(t *testing.T, dir, content string) string {
	t.Helper()
	path := DefaultLegacyDocumentPath(dir)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write legacy file: %v", err)
	}
	return path
}

// TestLegacyImportCreatesADocumentAndKeepsTheOriginal is the core contract.
func TestLegacyImportCreatesADocumentAndKeepsTheOriginal(t *testing.T) {
	engine, dir := newImportFixture(t)
	const body = "<h1>Quartalsbericht</h1><p>Umsatz und Aufwand.</p>"
	path := writeLegacy(t, dir, body)

	result, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if !result.Imported {
		t.Fatalf("nothing was imported: %s", result.Reason)
	}
	if result.Record == nil || result.Record.DocumentID == "" {
		t.Fatal("no document ID was recorded, so the import cannot be found again")
	}

	doc, err := engine.GetDocument(result.Record.DocumentID)
	if err != nil {
		t.Fatalf("the imported document is not retrievable: %v", err)
	}
	if doc.ContentHTML != body {
		t.Errorf("content was altered during import:\n got %q\nwant %q", doc.ContentHTML, body)
	}
	// The engine stores the content as version 1, which is the immutable legacy version.
	if len(doc.Versions) == 0 {
		t.Error("no version was created, so there is no immutable legacy version to return to")
	}
	if doc.Versions[0].ContentHTML != body {
		t.Error("version 1 does not hold the imported content")
	}

	// The source file is untouched. This is the part that makes the import safe to run.
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the legacy file is gone after import: %v", err)
	}
	if string(after) != body {
		t.Errorf("the legacy file was modified:\n got %q\nwant %q", string(after), body)
	}
}

// TestLegacyImportTakesTheTitleFromTheDocument covers the small thing that makes the list
// usable: the operator's own heading, not a file name.
func TestLegacyImportTakesTheTitleFromTheDocument(t *testing.T) {
	engine, dir := newImportFixture(t)
	path := writeLegacy(t, dir, "<html><body><h1>Servermigration Q4</h1><p>Text.</p></body></html>")

	result, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	doc, err := engine.GetDocument(result.Record.DocumentID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if doc.Title != "Servermigration Q4" {
		t.Errorf("title is %q, want the document's own heading", doc.Title)
	}
}

// TestLegacyImportFallsBackToAFileNameWhenThereIsNoHeading covers the other half: markup
// without a heading must still produce a named document rather than an empty title.
func TestLegacyImportFallsBackToAFileNameWhenThereIsNoHeading(t *testing.T) {
	engine, dir := newImportFixture(t)
	path := writeLegacy(t, dir, "<p>Nur ein Absatz, keine Ueberschrift.</p>")

	result, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	doc, err := engine.GetDocument(result.Record.DocumentID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if strings.TrimSpace(doc.Title) == "" {
		t.Error("an untitled document was created")
	}
	if !strings.Contains(doc.Title, "sphere_document.html") {
		t.Errorf("title %q does not identify the source file", doc.Title)
	}
}

// TestLegacyImportIsIdempotent covers the property that makes it safe to call on every
// request: running it repeatedly must not fill the list with copies.
func TestLegacyImportIsIdempotent(t *testing.T) {
	engine, dir := newImportFixture(t)
	path := writeLegacy(t, dir, "<h1>Einmalig</h1><p>Inhalt.</p>")

	first, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if !first.Imported {
		t.Fatal("the first import did nothing")
	}

	for attempt := 2; attempt <= 4; attempt++ {
		again, err := ImportLegacyDocument(engine, path)
		if err != nil {
			t.Fatalf("import %d: %v", attempt, err)
		}
		if again.Imported {
			t.Errorf("import %d created a second document from unchanged content", attempt)
		}
		if again.Record == nil || again.Record.DocumentID != first.Record.DocumentID {
			t.Errorf("import %d lost the original document ID", attempt)
		}
	}

	docs, err := engine.ListDocuments()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(docs) != 1 {
		t.Errorf("the list holds %d documents after four imports, want 1", len(docs))
	}
}

// TestLegacyImportPicksUpAnEditToTheFile covers the case a flag would have got wrong.
//
// If the record were a simple "already imported" boolean, an operator editing the legacy file
// between two runs would have their edit silently never arrive. Comparing the content hash
// means a changed file produces a new document instead of being skipped.
func TestLegacyImportPicksUpAnEditToTheFile(t *testing.T) {
	engine, dir := newImportFixture(t)
	path := writeLegacy(t, dir, "<h1>Fassung eins</h1><p>Alt.</p>")

	first, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}

	writeLegacy(t, dir, "<h1>Fassung zwei</h1><p>Neu.</p>")
	second, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if !second.Imported {
		t.Fatal("an edit to the legacy file was skipped, so the edit is unreachable")
	}
	if second.Record.DocumentID == first.Record.DocumentID {
		t.Error("the second import overwrote the first document instead of adding one")
	}
	if second.Record.ImportCount != 2 {
		t.Errorf("import count is %d, want 2 — the file was edited outside the Writer", second.Record.ImportCount)
	}

	// Both versions of the content are reachable; nothing was replaced.
	if _, err := engine.GetDocument(first.Record.DocumentID); err != nil {
		t.Errorf("the first document is no longer retrievable: %v", err)
	}
	docs, err := engine.ListDocuments()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(docs) != 2 {
		t.Errorf("the list holds %d documents, want 2", len(docs))
	}
}

// TestLegacyImportReimportsWhenTheDocumentWasDeleted covers a stale record: the mapping
// points at something that no longer exists, so the content would be unreachable.
func TestLegacyImportReimportsWhenTheDocumentWasDeleted(t *testing.T) {
	engine, dir := newImportFixture(t)
	path := writeLegacy(t, dir, "<h1>Wiederherstellen</h1><p>Inhalt.</p>")

	first, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if err := engine.DeleteDocument(first.Record.DocumentID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	again, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if !again.Imported {
		t.Fatal("the record pointed at a deleted document and the import did nothing, " +
			"so the operator's only copy is now unreachable")
	}
	if again.Record.DocumentID == first.Record.DocumentID {
		t.Error("the re-import reused the deleted document ID")
	}
}

// TestLegacyImportWithoutAFileIsNotAnError covers a fresh installation. Reporting a failure
// here would put an error in the log of every new user for a normal condition.
func TestLegacyImportWithoutAFileIsNotAnError(t *testing.T) {
	engine, dir := newImportFixture(t)

	result, err := ImportLegacyDocument(engine, DefaultLegacyDocumentPath(dir))
	if err != nil {
		t.Fatalf("a missing legacy file was reported as an error: %v", err)
	}
	if result.Imported {
		t.Error("a document was created from a file that does not exist")
	}
	if result.Reason == "" {
		t.Error("no reason was given, so the log cannot explain why nothing happened")
	}
}

// TestLegacyImportSkipsAnEmptyFile covers the operator who cleared the file. Creating a blank
// entry in their list from it would be noise, not a migration.
func TestLegacyImportSkipsAnEmptyFile(t *testing.T) {
	engine, dir := newImportFixture(t)
	path := writeLegacy(t, dir, "   \n\t  ")

	result, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if result.Imported {
		t.Error("an empty file produced a document")
	}
	docs, err := engine.ListDocuments()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(docs) != 0 {
		t.Errorf("the list holds %d documents, want 0", len(docs))
	}
}

// TestLegacyImportSurvivesACorruptRecord covers a half-written record file. The content hash
// is the real authority; a damaged record must not block the content from arriving.
func TestLegacyImportSurvivesACorruptRecord(t *testing.T) {
	engine, dir := newImportFixture(t)
	path := writeLegacy(t, dir, "<h1>Nach beschaedigter Aufzeichnung</h1><p>Inhalt.</p>")

	if err := os.WriteFile(LegacyImportRecordPath(path), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write corrupt record: %v", err)
	}

	result, err := ImportLegacyDocument(engine, path)
	if err != nil {
		t.Fatalf("a corrupt record blocked the import: %v", err)
	}
	if !result.Imported {
		t.Error("a corrupt record suppressed the import, so the content is unreachable")
	}
	doc, err := engine.GetDocument(result.Record.DocumentID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !strings.Contains(doc.ContentHTML, "Nach beschaedigter Aufzeichnung") {
		t.Error("the imported content is wrong")
	}
}

// TestLegacyImportRejectsAMissingEngine covers the caller mistake that would otherwise panic.
//
// NewEngine accepts a nil store, so an engine can exist that cannot reach the object store at
// all. Calling into it used to dereference nil inside Put, which takes the whole process down
// rather than telling the caller anything. SPH-012 asks for fail-closed behaviour here: an
// error the handler can turn into a 503.
func TestLegacyImportRejectsAMissingEngine(t *testing.T) {
	_, dir := newImportFixture(t)
	path := writeLegacy(t, dir, "<h1>Titel</h1><p>Inhalt.</p>")

	if _, err := ImportLegacyDocument(nil, path); err == nil {
		t.Error("a nil engine was accepted")
	}
	if _, err := ImportLegacyDocument(NewEngine(nil), path); err == nil {
		t.Error("an engine with no object store was accepted instead of refusing")
	}
}

// TestEngineWithoutAStoreRefusesInsteadOfPanicking covers the same fault at the two entry
// points everything else routes through. A panic in library code is not a failure mode a
// caller can handle, and it is what this used to do.
func TestEngineWithoutAStoreRefusesInsteadOfPanicking(t *testing.T) {
	engine := NewEngine(nil)

	if _, err := engine.CreateDocument("Titel", "<p>Inhalt</p>", "OPERATOR"); err == nil {
		t.Error("CreateDocument succeeded without an object store")
	}
	if _, err := engine.GetDocument("DOC-ANY"); err == nil {
		t.Error("GetDocument succeeded without an object store")
	}
	if _, err := engine.ListDocuments(); err == nil {
		t.Error("ListDocuments succeeded without an object store")
	}
	if err := engine.SaveDocument(&sphere.DocumentObject{ID: "DOC-ANY"}); err == nil {
		t.Error("SaveDocument succeeded without an object store")
	}
	if err := engine.DeleteDocument("DOC-ANY"); err == nil {
		t.Error("DeleteDocument succeeded without an object store")
	}
}

// TestDefaultLegacyDocumentPathIsTheWorkspaceFile pins the one spelling. The handler and the
// agent tool both build this path; a third spelling is the defect this helper removes.
func TestDefaultLegacyDocumentPathIsTheWorkspaceFile(t *testing.T) {
	got := DefaultLegacyDocumentPath("./vgt_workspace")
	want := filepath.Join("./vgt_workspace", "sphere_document.html")
	if got != want {
		t.Errorf("path is %q, want %q", got, want)
	}
}
