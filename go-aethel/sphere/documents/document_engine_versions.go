// Document versions: snapshots, restore points and history pruning.

package documents

import (
	"errors"
	"fmt"
	"go-aethel/sphere"
	"time"
)

// CreateSnapshot manually creates a named restore point for a document.
func (e *Engine) CreateSnapshot(docID string, summary string) error {
	doc, err := e.GetDocument(docID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	doc.Versions = append(doc.Versions, sphere.DocumentVersion{
		VersionID:   sphere.GenerateID("SNAP"),
		Timestamp:   now,
		Summary:     summary,
		ContentHTML: doc.ContentHTML,
		Author:      doc.Author,
	})
	return e.SaveDocument(doc)
}

// ListVersions returns a document's versions newest first, without their bodies.
//
// The selection is newest-first because that is the order a chooser presents them in, and
// because "restore the previous one" is the common case.
func (e *Engine) ListVersions(docID string) ([]sphere.DocumentVersionSummary, error) {
	doc, err := e.GetDocument(docID)
	if err != nil {
		return nil, err
	}

	summaries := make([]sphere.DocumentVersionSummary, 0, len(doc.Versions))
	for index := len(doc.Versions) - 1; index >= 0; index-- {
		version := doc.Versions[index]
		summaries = append(summaries, sphere.DocumentVersionSummary{
			VersionID: version.VersionID,
			Timestamp: version.Timestamp,
			Summary:   version.Summary,
			Author:    version.Author,
			Bytes:     len(version.ContentHTML),
			// The newest version is the one the document currently stands on, which is what
			// the chooser marks so the operator does not restore what is already there.
			Current: index == len(doc.Versions)-1,
		})
	}
	return summaries, nil
}

// GetVersion returns one stored version with its body.
func (e *Engine) GetVersion(docID string, versionID string) (*sphere.DocumentVersion, error) {
	doc, err := e.GetDocument(docID)
	if err != nil {
		return nil, err
	}
	for index := range doc.Versions {
		if doc.Versions[index].VersionID == versionID {
			version := doc.Versions[index]
			return &version, nil
		}
	}
	return nil, fmt.Errorf("version %q not found in document %q", versionID, docID)
}

// RestoreVersion brings back a stored version as a new version.
//
// It does not overwrite history. Restoring replaces the working body with the chosen version
// and records both the state being left behind and the restore itself, so an operator who
// restores the wrong version can restore their way back. Overwriting would make a mistaken
// restore unrecoverable, which is the one failure a restore feature must not have.
func (e *Engine) RestoreVersion(docID string, versionID string, author string) error {
	doc, err := e.GetDocument(docID)
	if err != nil {
		return err
	}

	var chosen *sphere.DocumentVersion
	for index := range doc.Versions {
		if doc.Versions[index].VersionID == versionID {
			chosen = &doc.Versions[index]
			break
		}
	}
	if chosen == nil {
		return fmt.Errorf("version %q not found in document %q", versionID, docID)
	}

	// A version whose body already is the working body would add two versions and change
	// nothing, so the operator is told rather than given a no-op that looks like a success.
	if chosen.ContentHTML == doc.ContentHTML {
		return fmt.Errorf("version %q is already the current state of the document", versionID)
	}

	if author == "" {
		author = "OPERATOR"
	}
	now := time.Now().UTC()

	doc.Versions = append(doc.Versions,
		sphere.DocumentVersion{
			VersionID:   sphere.GenerateID("SNAP"),
			Timestamp:   now,
			Summary:     fmt.Sprintf("Stand vor Wiederherstellung von %s", chosen.VersionID),
			ContentHTML: doc.ContentHTML,
			Author:      doc.Author,
		},
		sphere.DocumentVersion{
			VersionID:   sphere.GenerateID("SNAP"),
			Timestamp:   now,
			Summary:     fmt.Sprintf("Wiederhergestellt aus %s", chosen.VersionID),
			ContentHTML: chosen.ContentHTML,
			Author:      author,
		})

	doc.ContentHTML = chosen.ContentHTML
	doc.Author = author
	return e.SaveDocument(doc)
}

// PruneVersions caps the stored history, dropping the oldest entries first.
//
// Each version is a full copy of the body, so an uncapped list grows without bound on a
// document that is snapshotted often. The newest entries are kept because they are the ones
// a restore reaches for.
func (e *Engine) PruneVersions(docID string, keep int) error {
	if keep < 1 {
		return errors.New("keep must be at least 1")
	}
	doc, err := e.GetDocument(docID)
	if err != nil {
		return err
	}
	if len(doc.Versions) <= keep {
		return nil
	}
	doc.Versions = append([]sphere.DocumentVersion(nil), doc.Versions[len(doc.Versions)-keep:]...)
	return e.SaveDocument(doc)
}
