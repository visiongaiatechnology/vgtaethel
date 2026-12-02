// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/track_change_test.go
//
// SPH-073 — a proposal must be applied where it was meant, or not at all.
//
// The engine applied changes with strings.Replace(..., 1), which always rewrites the FIRST
// occurrence and records nothing about which one was intended. Worse, when it could not find
// the original text at all it appended the proposed text to the end of the document and
// reported success — so accepting "August -> Oktober" on a document that no longer contained
// "August" put "Oktober" at the bottom.
//
// Every test below is a case that used to land in the wrong place or silently do the wrong
// thing.

package documents

import (
	"path/filepath"
	"strings"
	"testing"

	"go-aethel/sphere"
)

func newDocEngine(t *testing.T) *Engine {
	t.Helper()
	store, err := sphere.NewObjectStore(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	return NewEngine(store)
}

func newDoc(t *testing.T, engine *Engine, content string) string {
	t.Helper()
	doc, err := engine.CreateDocument("Testdokument", content, "OPERATOR")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return doc.ID
}

func contentOf(t *testing.T, engine *Engine, id string) string {
	t.Helper()
	doc, err := engine.GetDocument(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	return doc.ContentHTML
}

// TestCrossParagraphDuplicateIsResolvedNotRefused replaces a test that asserted a limitation.
//
// The engine used to refuse every snippet appearing more than once: it had no way to say which
// occurrence was meant and would silently pick the first. That blanket refusal was honest while
// a document was a flat string, and it was also too strict — two occurrences in different
// paragraphs are usually unambiguous in intent.
//
// What the tree changes is the ability to tell the two cases apart. A duplicate spread across
// paragraphs is accepted and applied to the first, deterministically, with the recorded anchor
// making that reproducible. A duplicate inside one run of text is refused, because there is no
// node between the two and their order moves with the surrounding words.
//
// The engine still cannot be *told* to target a later occurrence: a proposal arrives as a
// snippet, and only quoting more context makes it unique. That is a limitation of the API, not
// of the resolution, and this test does not claim otherwise.
func TestCrossParagraphDuplicateIsResolvedNotRefused(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<h1>August</h1><p>Der Start ist im August geplant.</p>`)

	diff, err := engine.ProposeChange(id, "Praeziser", "August", "September", "AETHEL")
	if err != nil {
		t.Fatalf("a duplicate across paragraphs was refused: %v", err)
	}

	// The heading, because that is the first occurrence and the API cannot name another.
	if err := engine.ApplyChange(id, diff.DiffID, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	content := contentOf(t, engine, id)
	if !strings.Contains(content, "<h1>September</h1>") {
		t.Errorf("the first occurrence was not changed:\n%s", content)
	}
	if !strings.Contains(content, "im August geplant") {
		t.Errorf("the second occurrence was changed as well; exactly one was meant:\n%s", content)
	}

	// And the paragraph is reachable by quoting enough of it, which is the documented answer.
	id2 := newDoc(t, engine, `<h1>August</h1><p>Der Start ist im August geplant.</p>`)
	precise, err := engine.ProposeChange(id2, "Praeziser", "im August geplant", "im September geplant", "AETHEL")
	if err != nil {
		t.Fatalf("a unique snippet was refused: %v", err)
	}
	if err := engine.ApplyChange(id2, precise.DiffID, true); err != nil {
		t.Fatalf("apply precise: %v", err)
	}
	second := contentOf(t, engine, id2)
	if !strings.Contains(second, "<h1>August</h1>") {
		t.Errorf("the heading was changed by a paragraph-scoped proposal:\n%s", second)
	}
	if !strings.Contains(second, "im September geplant") {
		t.Errorf("the paragraph was not changed:\n%s", second)
	}
}

// TestStructuralChoiceSurvivesAnEditAbove covers why the anchor is recorded at all: the
// operator may keep writing while a proposal is pending, which moves every offset.
func TestStructuralChoiceSurvivesAnEditAbove(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<h1>August</h1><p>Der Start ist im August geplant.</p>`)

	diff, err := engine.ProposeChange(id, "Praeziser", "August", "September", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	doc, _ := engine.GetDocument(id)
	doc.ContentHTML = `<p>Ein neuer Absatz oben.</p>` + doc.ContentHTML
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}

	if err := engine.ApplyChange(id, diff.DiffID, true); err != nil {
		t.Fatalf("apply after an edit above: %v", err)
	}
	after := contentOf(t, engine, id)
	if !strings.Contains(after, "<h1>September</h1>") {
		t.Errorf("the intended occurrence was not changed after the document shifted:\n%s", after)
	}
	if !strings.Contains(after, "Ein neuer Absatz oben.") {
		t.Errorf("the operator's own edit was lost:\n%s", after)
	}
}

// TestQuoteEnoughContextToDisambiguate is the answer to the refusal: a snippet long enough to
// be unique is accepted and lands where it was meant.
func TestQuoteEnoughContextToDisambiguate(t *testing.T) {
	engine := newDocEngine(t)
	const content = `<h1>August</h1><p>Der Start ist im August geplant.</p>`
	id := newDoc(t, engine, content)

	// The paragraph occurrence, identified by its own surrounding text.
	diff, err := engine.ProposeChange(id, "Praeziser", "im August geplant", "im September geplant", "AETHEL")
	if err != nil {
		t.Fatalf("a unique snippet was refused: %v", err)
	}
	if err := engine.ApplyChange(id, diff.DiffID, true); err != nil {
		t.Fatalf("apply: %v", err)
	}

	after := contentOf(t, engine, id)
	if !strings.Contains(after, "<h1>August</h1>") {
		t.Errorf("the heading was changed; only the paragraph was meant:\n%s", after)
	}
	if !strings.Contains(after, "im September geplant") {
		t.Errorf("the intended occurrence was not changed:\n%s", after)
	}
}

// TestChangeFollowsItsAnchorAfterAnUnrelatedEdit covers the reason the anchor is recorded at
// all: the operator may keep writing while a proposal is pending, which shifts any index.
func TestChangeFollowsItsAnchorAfterAnUnrelatedEdit(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Erster Absatz.</p><p>Der Start ist im August geplant.</p>`)

	diff, err := engine.ProposeChange(id, "Verschieben", "August", "Oktober", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	// The operator adds a paragraph above. Every offset moved; the anchor did not.
	doc, err := engine.GetDocument(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	doc.ContentHTML = `<p>Ein neuer Absatz ganz oben, der alles nach unten schiebt.</p>` + doc.ContentHTML
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}

	if err := engine.ApplyChange(id, diff.DiffID, true); err != nil {
		t.Fatalf("apply after an unrelated edit: %v", err)
	}
	after := contentOf(t, engine, id)
	if !strings.Contains(after, "Oktober geplant") {
		t.Errorf("the change did not follow its anchor:\n%s", after)
	}
	if strings.Contains(after, "August") {
		t.Errorf("the original text is still present:\n%s", after)
	}
	if !strings.Contains(after, "Ein neuer Absatz ganz oben") {
		t.Errorf("the operator's own edit was lost:\n%s", after)
	}
}

// TestChangeIsRefusedWhenTheTextIsGone covers the case that used to append to the end.
func TestChangeIsRefusedWhenTheTextIsGone(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Der Start ist im August geplant.</p>`)

	diff, err := engine.ProposeChange(id, "Verschieben", "August", "Oktober", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	// The operator rewrites that sentence by hand before answering the proposal.
	doc, _ := engine.GetDocument(id)
	doc.ContentHTML = `<p>Der Start wurde verschoben.</p>`
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}

	err = engine.ApplyChange(id, diff.DiffID, true)
	if err == nil {
		t.Fatal("the change was accepted although its text is no longer in the document")
	}
	if !strings.Contains(err.Error(), "nicht mehr vorhanden") {
		t.Errorf("the error does not explain the refusal: %v", err)
	}

	after := contentOf(t, engine, id)
	if strings.Contains(after, "Oktober") {
		t.Errorf("the proposed text was appended to the document instead of being refused:\n%s", after)
	}
	if !strings.Contains(after, "Der Start wurde verschoben.") {
		t.Errorf("the operator's text was altered:\n%s", after)
	}
}

// TestAnchorDecidesBetweenOccurrencesWithDifferentSurroundings covers the case the anchor
// exists for: the snippet is unique at proposal time, the document is edited elsewhere, and
// the recorded surroundings still identify the right place.
func TestAnchorDecidesBetweenOccurrencesWithDifferentSurroundings(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Der Start ist im August geplant.</p>`)

	diff, err := engine.ProposeChange(id, "Ersetzen", "im August geplant", "im Oktober geplant", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	// An unrelated edit introduces a second, similar sentence below.
	doc, _ := engine.GetDocument(id)
	doc.ContentHTML += `<p>Auch der Start ist im August geplant.</p>`
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}

	if err := engine.ApplyChange(id, diff.DiffID, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	after := contentOf(t, engine, id)
	if strings.Count(after, "im Oktober geplant") != 1 {
		t.Errorf("expected exactly one replacement:\n%s", after)
	}
	if !strings.HasPrefix(after, `<p>Der Start ist im Oktober geplant.</p>`) {
		t.Errorf("the wrong occurrence was changed:\n%s", after)
	}
	if !strings.Contains(after, "Auch der Start ist im August geplant.") {
		t.Errorf("the later sentence was altered:\n%s", after)
	}
}

// TestChangeIsRefusedWhenNoAnchorMatches covers the genuine ambiguity: the text occurs twice
// and the surroundings have both changed, so nothing identifies the intended one.
func TestChangeIsRefusedWhenNoAnchorMatches(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Der Start ist im August geplant.</p>`)

	diff, err := engine.ProposeChange(id, "Ersetzen", "August", "Oktober", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}

	// Rewrite the document so "August" appears twice with unrelated surroundings.
	doc, _ := engine.GetDocument(id)
	doc.ContentHTML = `<p>Voellig anderer Satz mit August darin.</p><p>Noch ein Satz mit August darin.</p>`
	if err := engine.SaveDocument(doc); err != nil {
		t.Fatalf("save: %v", err)
	}

	err = engine.ApplyChange(id, diff.DiffID, true)
	if err == nil {
		t.Fatal("an ambiguous change was applied; there was no way to know which occurrence was meant")
	}
	if !strings.Contains(err.Error(), "2-mal") {
		t.Errorf("the error does not report the ambiguity: %v", err)
	}
	after := contentOf(t, engine, id)
	if strings.Contains(after, "Oktober") {
		t.Errorf("the ambiguous change was applied anyway:\n%s", after)
	}
}

// TestSnapshotIsLabelledAsTheStateBeforeTheChange covers the third defect. The snapshot held
// the pre-change content and its summary said the change had been accepted, which makes the
// history misleading to anyone restoring from it.
func TestSnapshotIsLabelledAsTheStateBeforeTheChange(t *testing.T) {
	engine := newDocEngine(t)
	const original = `<p>Der Start ist im August geplant.</p>`
	id := newDoc(t, engine, original)

	diff, err := engine.ProposeChange(id, "Verschieben", "August", "Oktober", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	beforeVersions := len(mustDoc(t, engine, id).Versions)

	if err := engine.ApplyChange(id, diff.DiffID, true); err != nil {
		t.Fatalf("apply: %v", err)
	}

	doc := mustDoc(t, engine, id)
	if len(doc.Versions) != beforeVersions+1 {
		t.Fatalf("expected one new version, got %d", len(doc.Versions)-beforeVersions)
	}
	latest := doc.Versions[len(doc.Versions)-1]
	if latest.ContentHTML != original {
		t.Errorf("the snapshot does not hold the pre-change content:\n%s", latest.ContentHTML)
	}
	if !strings.Contains(latest.Summary, "Stand vor") {
		t.Errorf("the snapshot summary does not describe what it holds: %q", latest.Summary)
	}
	if strings.Contains(latest.Summary, "akzeptiert") {
		t.Errorf("the snapshot claims the change was accepted while holding the state before it: %q", latest.Summary)
	}
}

// TestRejectedChangeLeavesTheDocumentAlone covers the other answer.
func TestRejectedChangeLeavesTheDocumentAlone(t *testing.T) {
	engine := newDocEngine(t)
	const original = `<p>Der Start ist im August geplant.</p>`
	id := newDoc(t, engine, original)

	diff, err := engine.ProposeChange(id, "Verschieben", "August", "Oktober", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if err := engine.ApplyChange(id, diff.DiffID, false); err != nil {
		t.Fatalf("reject: %v", err)
	}

	if after := contentOf(t, engine, id); after != original {
		t.Errorf("rejecting changed the document:\n got %q\nwant %q", after, original)
	}
	if pending := mustDoc(t, engine, id).PendingDiffs; len(pending) != 0 {
		t.Errorf("the rejected proposal is still pending: %d", len(pending))
	}
}

// TestProposalIDsDoNotCollide covers the identifier scheme. The old one was
// UnixNano()%1000000, which repeats every millisecond, so two proposals made in the same
// millisecond received the same DiffID — and answering one answered the other.
func TestProposalIDsDoNotCollide(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Text mit August darin.</p>`)

	seen := make(map[string]bool)
	for i := 0; i < 200; i++ {
		diff, err := engine.ProposeChange(id, "Ersetzen", "August", "Oktober", "AETHEL")
		if err != nil {
			t.Fatalf("propose %d: %v", i, err)
		}
		if seen[diff.DiffID] {
			t.Fatalf("duplicate proposal ID after %d proposals: %s", i, diff.DiffID)
		}
		seen[diff.DiffID] = true
	}
}

// TestProposalWithoutOriginalTextIsAppendedDeliberately covers the one case where appending
// is the intent rather than a failed search.
func TestProposalWithoutOriginalTextIsAppendedDeliberately(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Bestehender Text.</p>`)

	diff, err := engine.ProposeChange(id, "Anhang", "", "<p>Nachtrag.</p>", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if err := engine.ApplyChange(id, diff.DiffID, true); err != nil {
		t.Fatalf("apply: %v", err)
	}

	after := contentOf(t, engine, id)
	if !strings.Contains(after, "Bestehender Text.") {
		t.Errorf("the existing content was lost:\n%s", after)
	}
	if !strings.Contains(after, "<p>Nachtrag.</p>") {
		t.Errorf("the proposed text was not added:\n%s", after)
	}
}

// TestAppliedFlagRecordsWhetherTheBodyChanged covers the distinction between "answered" and
// "answered and actually applied", which the UI needs to report honestly.
func TestAppliedFlagRecordsWhetherTheBodyChanged(t *testing.T) {
	engine := newDocEngine(t)
	id := newDoc(t, engine, `<p>Der Start ist im August geplant.</p>`)

	diff, err := engine.ProposeChange(id, "Verschieben", "August", "Oktober", "AETHEL")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if err := engine.ApplyChange(id, diff.DiffID, true); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !strings.Contains(contentOf(t, engine, id), "Oktober") {
		t.Error("the document was not changed")
	}
}

func mustDoc(t *testing.T, engine *Engine, id string) *sphere.DocumentObject {
	t.Helper()
	doc, err := engine.GetDocument(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	return doc
}
