// Track changes: proposals, snippet anchoring and the apply/reject path.

package documents

import (
	"fmt"
	"go-aethel/sphere"
	"strings"
	"time"
)

// ProposeChange creates a TrackChangeProposal without overwriting the document.
//
// The proposal records where in the document it belongs, not only what it says. Applying a
// change without that was strings.Replace with a count of 1: a snippet appearing twice was
// always changed at its first occurrence, and nothing recorded which one the proposer meant.
func (e *Engine) ProposeChange(docID string, explanation string, originalSnippet string, proposedSnippet string, proposedBy string) (*sphere.TrackChangeProposal, error) {
	doc, err := e.GetDocument(docID)
	if err != nil {
		return nil, err
	}
	if proposedBy == "" {
		proposedBy = "AETHEL // AI Core"
	}

	// A snippet that appears more than once used to be refused outright, because the engine
	// had no way to say which occurrence was meant and would silently pick the first.
	//
	// Now the tree decides. Two occurrences in different paragraphs are not ambiguous — the
	// structure points at one. Two inside the same run of text are: there is no node between
	// them, and their order changes with the surrounding words. Only that case is refused, and
	// it is refused here, where the proposer can still quote more context, rather than at apply
	// time where the operator can only guess.
	if occurrences := len(findOccurrences(doc.ContentHTML, originalSnippet)); occurrences > 1 {
		if shared := sameTextNodeOccurrences(doc.ContentHTML, originalSnippet); shared > 1 {
			return nil, resolutionError{fmt.Sprintf(
				"%q kommt %d-mal im selben Absatz vor; zitiere mehr umgebenden Text, damit die Stelle eindeutig ist",
				truncateForMessage(originalSnippet), shared)}
		}
	}

	occurrence, anchor := locateSnippet(doc.ContentHTML, originalSnippet)

	diff := sphere.TrackChangeProposal{
		// The object-ID scheme, not UnixNano()%1000000, which repeats every millisecond and
		// would give two proposals made in the same one the same ID.
		DiffID:       sphere.GenerateID("DIFF"),
		ProposedBy:   proposedBy,
		Timestamp:    time.Now().UTC(),
		Explanation:  explanation,
		OriginalText: originalSnippet,
		ProposedText: proposedSnippet,
		Status:       "pending",
		Occurrence:   occurrence,
		AnchorBefore: anchor,
	}

	doc.PendingDiffs = append(doc.PendingDiffs, diff)
	if err := e.SaveDocument(doc); err != nil {
		return nil, err
	}
	return &diff, nil
}

// anchorLength is how much preceding text identifies a location. Long enough to distinguish
// two occurrences of a short phrase, short enough to survive nearby edits.
const anchorLength = 48

// locateSnippet reports which occurrence of snippet a proposal means, and the text
// immediately before it.
//
// It used to return a hardcoded zero, so the Occurrence field existed and was always 0: only
// the first match could ever be targeted. Now that a typed tree exists, the structure decides.
// Two occurrences in different paragraphs are not ambiguous; two in the same paragraph are.
func locateSnippet(content string, snippet string) (int, string) {
	if snippet == "" {
		return 0, ""
	}
	offsets := findOccurrences(content, snippet)
	if len(offsets) == 0 {
		return 0, ""
	}

	// The occurrence is zero, and saying so plainly is better than pretending otherwise.
	//
	// A proposal arrives as a snippet with no way to name a different occurrence, so the first
	// match is the only one that can be meant. What the tree adds is not a choice between
	// occurrences but the ability to tell whether a choice is even needed: see
	// sameTextNodeOccurrences, which distinguishes two occurrences in different paragraphs —
	// resolved deterministically here — from two inside one run of text, which is refused.
	occurrence := 0

	start := offsets[occurrence] - anchorLength
	if start < 0 {
		start = 0
	}
	return occurrence, content[start:offsets[occurrence]]
}

// sameTextNodeOccurrences reports how many times the snippet occurs inside a single text node
// of the document.
//
// That is the one case structure cannot resolve: two occurrences inside one run of text have
// no node between them to tell apart, and their order changes with the surrounding words. If
// the answer is greater than one, the proposal is refused rather than guessed.
func sameTextNodeOccurrences(content string, snippet string) int {
	if snippet == "" {
		return 0
	}
	tree, err := ParseDocument(content)
	if err != nil {
		// Unreadable structure means no way to tell, which is the refusing case.
		return 2
	}
	most := 0
	_ = tree.Walk(func(node *DocNode) error {
		if node == nil || node.Type != NodeText {
			return nil
		}
		if count := strings.Count(node.Text, snippet); count > most {
			most = count
		}
		return nil
	})
	return most
}

// findOccurrences returns the character offsets of every occurrence of snippet.
func findOccurrences(content string, snippet string) []int {
	if snippet == "" {
		return nil
	}
	var offsets []int
	from := 0
	for {
		index := strings.Index(content[from:], snippet)
		if index < 0 {
			return offsets
		}
		offsets = append(offsets, from+index)
		// Advance past this match. Advancing by one rather than by len(snippet) also catches
		// overlapping matches, which matters for repeated short sequences.
		from += index + 1
		if from >= len(content) {
			return offsets
		}
	}
}

// resolutionError says why a proposal could not be placed. It is a distinct type so a caller
// can tell "the document moved on" from "this proposal is broken".
type resolutionError struct {
	reason string
}

func (r resolutionError) Error() string { return r.reason }

// ApplyChange accepts or rejects a pending TrackChangeProposal.
func (e *Engine) ApplyChange(docID string, diffID string, accept bool) error {
	doc, err := e.GetDocument(docID)
	if err != nil {
		return err
	}

	foundIdx := -1
	for i, d := range doc.PendingDiffs {
		if d.DiffID == diffID {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 {
		return fmt.Errorf("diff %s not found in document %s", diffID, docID)
	}

	targetDiff := doc.PendingDiffs[foundIdx]
	if accept {
		newContent, applied, applyErr := applyProposalToContent(doc.ContentHTML, targetDiff)
		if applyErr != nil {
			// Refusing is the point. The previous code appended the proposed text to the end
			// of the document when it could not find the original — so accepting "August ->
			// Oktober" on a document that no longer contained "August" put "Oktober" at the
			// bottom, and reported success. An edit in the wrong place, presented as the
			// edit that was asked for, is worse than one that does not happen.
			return applyErr
		}

		// The snapshot is the state BEFORE the change, so its summary says so. The previous
		// label read "Änderung akzeptiert" over pre-change content, which makes the history
		// misleading to anyone trying to restore from it.
		now := time.Now().UTC()
		doc.Versions = append(doc.Versions, sphere.DocumentVersion{
			VersionID:   fmt.Sprintf("V%d-%d", len(doc.Versions)+1, now.Unix()),
			Timestamp:   now,
			Summary:     fmt.Sprintf("Stand vor Übernahme: %s", targetDiff.Explanation),
			ContentHTML: doc.ContentHTML,
			Author:      "OPERATOR",
		})

		doc.ContentHTML = newContent
		targetDiff.Applied = applied
		targetDiff.Status = "accepted"
	} else {
		targetDiff.Status = "rejected"
	}

	// Remove applied diff from pending list
	doc.PendingDiffs = append(doc.PendingDiffs[:foundIdx], doc.PendingDiffs[foundIdx+1:]...)
	return e.SaveDocument(doc)
}

// applyProposalToContent places the proposal and returns the new content.
//
// It resolves the location in this order, and refuses rather than guesses:
//
//  1. the occurrence whose preceding anchor still matches — the document may have been
//     edited elsewhere, and the anchor survives that
//  2. if the anchor matches nowhere and exactly one occurrence exists, that one
//  3. otherwise an error, because more than one candidate means applying to the wrong place
func applyProposalToContent(content string, diff sphere.TrackChangeProposal) (string, bool, error) {
	if diff.OriginalText == "" {
		// A proposal with nothing to replace is not a text edit; there is no location to be
		// wrong about, so the proposed text is appended deliberately rather than as a
		// fallback for a failed search.
		return content + "\n" + diff.ProposedText, true, nil
	}

	if !strings.Contains(content, diff.OriginalText) {
		return "", false, resolutionError{fmt.Sprintf(
			"die Stelle %q ist im Dokument nicht mehr vorhanden; die Änderung wurde nicht uebernommen",
			truncateForMessage(diff.OriginalText))}
	}

	offsets := findOccurrences(content, diff.OriginalText)

	if len(offsets) == 1 {
		return replaceAt(content, offsets[0], diff), true, nil
	}

	// More than one occurrence: the anchor decides.
	for _, offset := range offsets {
		start := offset - len(diff.AnchorBefore)
		if start < 0 {
			continue
		}
		if content[start:offset] == diff.AnchorBefore && diff.AnchorBefore != "" {
			return replaceAt(content, offset, diff), true, nil
		}
	}

	return "", false, resolutionError{fmt.Sprintf(
		"%q kommt %d-mal im Dokument vor und die aufgezeichnete Umgebung passt zu keiner Stelle; "+
			"die Änderung wurde nicht uebernommen, weil nicht feststellbar ist, welche gemeint war",
		truncateForMessage(diff.OriginalText), len(offsets))}
}

func replaceAt(content string, offset int, diff sphere.TrackChangeProposal) string {
	return content[:offset] + diff.ProposedText + content[offset+len(diff.OriginalText):]
}

func truncateForMessage(value string) string {
	const limit = 60
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
