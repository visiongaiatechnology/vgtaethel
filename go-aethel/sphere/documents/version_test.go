// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/version_test.go
//
// SPH-074 — versions have to be usable, not merely stored.
//
// The engine has written a version list since the beginning and nothing read it. These tests
// cover the two things an operator actually needs from history: seeing what is there, and
// getting back to an earlier state without losing the state they are on.

package documents

import (
	"strings"
	"testing"
)

// creationVersions is the one version every document starts with: creating it stores the
// body it was created with under the summary "Initialversion erstellt". Every count in this
// file is expressed as that baseline plus what the test itself adds, so a change to the
// creation behaviour shows up as a failure here rather than as an off-by-one everywhere.
const creationVersions = 1

// TestVersionsAreListedNewestFirst covers the order a chooser presents them in.
func TestVersionsAreListedNewestFirst(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Fassung eins.</p>`)

	if err := engine.CreateSnapshot(id, "Erste Sicherung"); err != nil {
		t.Fatalf("snapshot 1: %v", err)
	}
	doc, _ := engine.GetDocument(id)
	doc.ContentHTML = `<p>Fassung zwei.</p>`
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := engine.CreateSnapshot(id, "Zweite Sicherung"); err != nil {
		t.Fatalf("snapshot 2: %v", err)
	}

	versions, err := engine.ListVersions(id)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	// Creation plus the two snapshots taken here.
	if len(versions) != creationVersions+2 {
		t.Fatalf("expected %d versions, got %d", creationVersions+2, len(versions))
	}
	if versions[0].Summary != "Zweite Sicherung" {
		t.Errorf("newest version is %q, want %q", versions[0].Summary, "Zweite Sicherung")
	}
	if versions[1].Summary != "Erste Sicherung" {
		t.Errorf("second version is %q, want %q", versions[1].Summary, "Erste Sicherung")
	}

	// Only the newest matches the working body, so that is the one marked current.
	if !versions[0].Current {
		t.Error("the newest version is not marked as the current state")
	}
	if versions[1].Current {
		t.Error("an older version is marked as the current state")
	}
}

// TestVersionListCarriesNoBody covers the reason the summary type exists: listing twenty
// versions of a long document must not ship twenty copies of it.
func TestVersionListCarriesNoBody(t *testing.T) {
	engine := newDocEngine(t)
	body := `<p>` + strings.Repeat("Ein langer Absatz mit viel Text. ", 200) + `</p>`
	id := newDoc(t, engine, body)

	if err := engine.CreateSnapshot(id, "Grosse Fassung"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}

	versions, err := engine.ListVersions(id)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(versions) != creationVersions+1 {
		t.Fatalf("expected %d versions, got %d", creationVersions+1, len(versions))
	}
	// Bytes reports the size without carrying the content.
	if versions[0].Bytes < len(body) {
		t.Errorf("Bytes is %d, want at least %d", versions[0].Bytes, len(body))
	}
}

// TestSnapshotIDsDoNotCollide covers a real defect: the ID was built from the Unix second, so
// two snapshots taken in the same second were indistinguishable and a restore could pick
// either. The test takes many in a tight loop, which is exactly when the old form failed.
func TestSnapshotIDsDoNotCollide(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Text.</p>`)

	for index := 0; index < 50; index++ {
		if err := engine.CreateSnapshot(id, "Sicherung"); err != nil {
			t.Fatalf("snapshot %d: %v", index, err)
		}
	}

	versions, err := engine.ListVersions(id)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(versions) != creationVersions+50 {
		t.Fatalf("expected %d versions, got %d", creationVersions+50, len(versions))
	}

	seen := map[string]bool{}
	for _, version := range versions {
		if version.VersionID == "" {
			t.Fatal("a version has no ID")
		}
		if seen[version.VersionID] {
			t.Fatalf("duplicate version ID %q — a restore could not tell them apart", version.VersionID)
		}
		seen[version.VersionID] = true
	}
}

// TestRestoreBringsBackTheOldBody is the primary contract.
func TestRestoreBringsBackTheOldBody(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Ursprung.</p>`)
	if err := engine.CreateSnapshot(id, "Ursprung"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	versions, _ := engine.ListVersions(id)
	original := versions[0].VersionID

	doc, _ := engine.GetDocument(id)
	doc.ContentHTML = `<p>Versehentlich ueberschrieben.</p>`
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}

	if err := engine.RestoreVersion(id, original, "OPERATOR"); err != nil {
		t.Fatalf("restore: %v", err)
	}

	after := contentOf(t, engine, id)
	if !strings.Contains(after, "Ursprung.") {
		t.Errorf("the original body did not come back: %s", after)
	}
	if strings.Contains(after, "Versehentlich") {
		t.Errorf("the overwritten body is still present: %s", after)
	}
}

// TestRestoreDoesNotDestroyTheStateItLeavesBehind is the property that makes a mistaken
// restore recoverable. Overwriting history would make the one failure a restore feature must
// not have: restoring the wrong version and being unable to get back.
func TestRestoreDoesNotDestroyTheStateItLeavesBehind(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Erste Fassung.</p>`)
	if err := engine.CreateSnapshot(id, "Erste"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	versions, _ := engine.ListVersions(id)
	first := versions[0].VersionID

	doc, _ := engine.GetDocument(id)
	doc.ContentHTML = `<p>Zweite Fassung mit wichtiger Arbeit.</p>`
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}

	if err := engine.RestoreVersion(id, first, "OPERATOR"); err != nil {
		t.Fatalf("restore: %v", err)
	}

	// The document now holds the first version, and the second is recoverable.
	versions, err := engine.ListVersions(id)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	// Creation, the explicit snapshot this test takes, and the two a restore records: the
	// state being left behind and the restore itself.
	if len(versions) != creationVersions+3 {
		t.Fatalf("expected %d versions after a restore, got %d", creationVersions+3, len(versions))
	}

	var recovered bool
	for _, version := range versions {
		if strings.HasPrefix(version.Summary, "Stand vor Wiederherstellung") {
			recovered = true
		}
	}
	if !recovered {
		t.Errorf("the state left behind was not preserved: %+v", versions)
	}

	// And restoring that entry gives the second version back.
	for _, version := range versions {
		if strings.HasPrefix(version.Summary, "Stand vor Wiederherstellung") {
			if err := engine.RestoreVersion(id, version.VersionID, "OPERATOR"); err != nil {
				t.Fatalf("restore back: %v", err)
			}
			back := contentOf(t, engine, id)
			if !strings.Contains(back, "wichtiger Arbeit") {
				t.Errorf("the work was not recoverable: %s", back)
			}
			return
		}
	}
}

// TestRestoreIsRefusedWhenTheVersionAlreadyIsTheState covers the no-op: adding two versions
// and changing nothing while reporting success is worse than refusing.
func TestRestoreIsRefusedWhenTheVersionAlreadyIsTheState(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Aktuell.</p>`)
	if err := engine.CreateSnapshot(id, "Aktuell"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	versions, _ := engine.ListVersions(id)

	err := engine.RestoreVersion(id, versions[0].VersionID, "OPERATOR")
	if err == nil {
		t.Fatal("restoring the current state was accepted")
	}
	if !strings.Contains(err.Error(), "already the current state") {
		t.Errorf("the error does not explain the refusal: %v", err)
	}

	after, _ := engine.ListVersions(id)
	if len(after) != creationVersions+1 {
		t.Errorf("a refused restore added versions anyway: %d", len(after))
	}
}

// TestUnknownVersionIsRefused covers an ID that does not belong to the document.
func TestUnknownVersionIsRefused(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Text.</p>`)
	if err := engine.CreateSnapshot(id, "Eins"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}

	if _, err := engine.GetVersion(id, "SNAP-GIBT-ES-NICHT"); err == nil {
		t.Error("an unknown version ID was returned")
	}
	if err := engine.RestoreVersion(id, "SNAP-GIBT-ES-NICHT", "OPERATOR"); err == nil {
		t.Error("an unknown version ID was restored")
	}
	// The document is untouched.
	if content := contentOf(t, engine, id); !strings.Contains(content, "Text.") {
		t.Errorf("a failed restore changed the document: %s", content)
	}
}

// TestVersionsAreScopedToTheirDocument covers requesting a version ID that exists, but on a
// different document: it must not be readable or restorable across documents.
func TestVersionsAreScopedToTheirDocument(t *testing.T) {
	engine := newDocEngine(t)
	firstID := newDoc(t, engine, `<p>Dokument eins.</p>`)
	secondID := newDoc(t, engine, `<p>Dokument zwei.</p>`)

	if err := engine.CreateSnapshot(firstID, "Eins"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	versions, _ := engine.ListVersions(firstID)
	foreign := versions[0].VersionID

	if _, err := engine.GetVersion(secondID, foreign); err == nil {
		t.Error("a version was readable from a document it does not belong to")
	}
	if err := engine.RestoreVersion(secondID, foreign, "OPERATOR"); err == nil {
		t.Error("a version was restorable into a document it does not belong to")
	}
	if content := contentOf(t, engine, secondID); !strings.Contains(content, "Dokument zwei.") {
		t.Errorf("the second document was changed: %s", content)
	}
}

// TestGetVersionReturnsTheBody covers the fetch the chooser makes after a selection.
func TestGetVersionReturnsTheBody(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<h1>Titel</h1><p>Inhalt der Fassung.</p>`)
	if err := engine.CreateSnapshot(id, "Mit Titel"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	versions, _ := engine.ListVersions(id)

	version, err := engine.GetVersion(id, versions[0].VersionID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !strings.Contains(version.ContentHTML, "Inhalt der Fassung.") {
		t.Errorf("the body did not come back: %s", version.ContentHTML)
	}
	if version.Author == "" {
		t.Error("the version carries no author")
	}
}

// TestPruneVersionsKeepsTheNewest covers the cap: each version is a full copy, so an uncapped
// list grows without bound on a document that is snapshotted often.
func TestPruneVersionsKeepsTheNewest(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Text.</p>`)

	for index := 0; index < 10; index++ {
		if err := engine.CreateSnapshot(id, "Sicherung"); err != nil {
			t.Fatalf("snapshot %d: %v", index, err)
		}
	}
	if err := engine.PruneVersions(id, 3); err != nil {
		t.Fatalf("prune: %v", err)
	}

	versions, _ := engine.ListVersions(id)
	if len(versions) != 3 {
		t.Fatalf("expected 3 versions after pruning to 3, got %d", len(versions))
	}
	_ = creationVersions
	if !versions[0].Current {
		t.Error("pruning lost the marking of the current state")
	}
}

// TestPruneRefusesAnImpossibleKeep covers a cap that would delete everything.
func TestPruneRefusesAnImpossibleKeep(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Text.</p>`)
	if err := engine.CreateSnapshot(id, "Eins"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}

	if err := engine.PruneVersions(id, 0); err == nil {
		t.Error("pruning to zero was accepted; it would delete the whole history")
	}
	if versions, _ := engine.ListVersions(id); len(versions) != creationVersions+1 {
		t.Errorf("a refused prune changed the history: %d versions", len(versions))
	}
}

// TestRestoreRecordsTheAuthor covers attribution: a restore is an operator action and the
// history must say who performed it.
func TestRestoreRecordsTheAuthor(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Eins.</p>`)
	if err := engine.CreateSnapshot(id, "Eins"); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	versions, _ := engine.ListVersions(id)

	doc, _ := engine.GetDocument(id)
	doc.ContentHTML = `<p>Zwei.</p>`
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}

	if err := engine.RestoreVersion(id, versions[0].VersionID, "AETHEL // AI Core"); err != nil {
		t.Fatalf("restore: %v", err)
	}

	after, _ := engine.ListVersions(id)
	if after[0].Author != "AETHEL // AI Core" {
		t.Errorf("the restore was attributed to %q", after[0].Author)
	}

	// An empty author is recorded as the operator rather than as an empty string.
	id2 := newDoc(t, engine, `<p>Eins.</p>`)
	_ = engine.CreateSnapshot(id2, "Eins")
	v2, _ := engine.ListVersions(id2)
	doc2, _ := engine.GetDocument(id2)
	doc2.ContentHTML = `<p>Zwei.</p>`
	_ = engine.SaveDocument(doc2)
	if err := engine.RestoreVersion(id2, v2[0].VersionID, ""); err != nil {
		t.Fatalf("restore without an author: %v", err)
	}
	after2, _ := engine.ListVersions(id2)
	if after2[0].Author != "OPERATOR" {
		t.Errorf("an unnamed restore was attributed to %q, want OPERATOR", after2[0].Author)
	}
}
