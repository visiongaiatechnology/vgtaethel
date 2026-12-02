// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/legacy_import.go
// Purpose: SPH-070 — bring the single legacy Writer HTML file into the document engine.
//
// THE PROBLEM
//
// Two document implementations exist. The canonical one is this engine: object-store backed,
// revisioned, with track changes and snapshots. The other is one raw HTML file,
// ./vgt_workspace/sphere_document.html, written by handlers/viewport_handlers.go and read by
// the Writer UI. Everything the operator has ever written lives in that file, so retiring the
// path without moving the content would lose it.
//
// WHAT THIS DOES
//
// Reads the legacy file once and creates a document from it. The engine's CreateDocument
// stores the content as version 1, which is the immutable legacy version the contract asks
// for. The original file is never modified, moved or deleted — if this import is wrong, the
// operator still has exactly what they had before.
//
// Idempotent by content hash rather than by a flag. A flag would be wrong the moment the
// legacy file was edited between two runs: the import would report "already done" and the
// edit would silently never arrive. Comparing the hash means an unchanged file imports once,
// and a changed file imports again as a new document, so nothing is dropped in either
// direction.

package documents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LegacyImportSchemaVersion is the shape of the record file. It exists so a later change to
// this structure can find and migrate the records written before it.
const LegacyImportSchemaVersion = 1

// LegacyImportRecord remembers which document a legacy HTML file became.
//
// It is stored beside the legacy file rather than inside the object store, because it
// describes a file on disk and is only meaningful while that file is there.
type LegacyImportRecord struct {
	SchemaVersion int       `json:"schema_version"`
	SourcePath    string    `json:"source_path"`
	SourceSHA256  string    `json:"source_sha256"`
	DocumentID    string    `json:"document_id"`
	ImportedAt    time.Time `json:"imported_at"`
	// ImportCount rises when the legacy file changed after an earlier import and a second
	// document was created from it. A value above 1 means the operator edited the file
	// outside the Writer, which is worth being able to see.
	ImportCount int `json:"import_count"`
}

// LegacyImportResult reports what an import call did.
type LegacyImportResult struct {
	// Imported is true when this call created a document. False means nothing needed doing.
	Imported bool
	// Reason states why nothing was done, for the log and for the evidence trail.
	Reason string
	// Record is the current mapping, or nil when there was no legacy file to import.
	Record *LegacyImportRecord
}

// DefaultLegacyDocumentPath is the single spelling of the legacy Writer file.
//
// handlers/viewport_handlers.go and skills/skills_sphere.go both build this path from
// security.WorkspaceDir. This helper exists so a caller does not spell it a third time.
func DefaultLegacyDocumentPath(workspaceDir string) string {
	return filepath.Join(workspaceDir, "sphere_document.html")
}

// LegacyImportRecordPath is where the mapping for a given legacy file is kept.
func LegacyImportRecordPath(legacyPath string) string {
	return legacyPath + ".imported.json"
}

// ImportLegacyDocument creates a document from the legacy HTML file if one is not already
// recorded for its current content. The file itself is only ever read.
func ImportLegacyDocument(engine *Engine, legacyPath string) (LegacyImportResult, error) {
	if engine == nil {
		return LegacyImportResult{}, fmt.Errorf("documents: engine is required for the legacy import")
	}
	if strings.TrimSpace(legacyPath) == "" {
		return LegacyImportResult{}, fmt.Errorf("documents: legacy path is required")
	}

	content, err := os.ReadFile(legacyPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Nothing to import is a normal outcome on a fresh installation, not a failure.
			return LegacyImportResult{Reason: "keine Legacy-Datei vorhanden"}, nil
		}
		return LegacyImportResult{}, fmt.Errorf("documents: legacy file unreadable: %w", err)
	}

	// An empty file is a file the operator cleared. Creating an empty document from it would
	// add a blank entry to their list for no reason.
	if len(strings.TrimSpace(string(content))) == 0 {
		return LegacyImportResult{Reason: "Legacy-Datei ist leer"}, nil
	}

	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])

	recordPath := LegacyImportRecordPath(legacyPath)
	existing, err := loadLegacyImportRecord(recordPath)
	if err != nil {
		return LegacyImportResult{}, err
	}

	if existing != nil && existing.SourceSHA256 == digest {
		// The documented document must still exist. If it was deleted, the record is stale
		// and the import has to run again or the content is unreachable.
		if _, getErr := engine.GetDocument(existing.DocumentID); getErr == nil {
			return LegacyImportResult{Record: existing, Reason: "bereits importiert, Inhalt unveraendert"}, nil
		}
	}

	title := legacyDocumentTitle(content, legacyPath)
	doc, err := engine.CreateDocument(title, string(content), "LEGACY-IMPORT")
	if err != nil {
		return LegacyImportResult{}, fmt.Errorf("documents: legacy import failed: %w", err)
	}

	next := &LegacyImportRecord{
		SchemaVersion: LegacyImportSchemaVersion,
		SourcePath:    legacyPath,
		SourceSHA256:  digest,
		DocumentID:    doc.ID,
		ImportedAt:    time.Now().UTC(),
		ImportCount:   1,
	}
	if existing != nil {
		next.ImportCount = existing.ImportCount + 1
	}

	if err := saveLegacyImportRecord(recordPath, next); err != nil {
		return LegacyImportResult{}, err
	}

	return LegacyImportResult{Imported: true, Record: next, Reason: "aus Legacy-Datei importiert"}, nil
}

// legacyDocumentTitle takes the first heading if the legacy markup has one, because that is
// what the operator called the document, and falls back to the file name otherwise.
func legacyDocumentTitle(content []byte, legacyPath string) string {
	text := string(content)
	lower := strings.ToLower(text)

	for _, tag := range []string{"h1", "h2", "title"} {
		open := "<" + tag + ">"
		closeTag := "</" + tag + ">"
		start := strings.Index(lower, open)
		if start < 0 {
			continue
		}
		end := strings.Index(lower[start:], closeTag)
		if end < 0 {
			continue
		}
		heading := strings.TrimSpace(stripTags(text[start+len(open) : start+end]))
		if heading != "" && len(heading) <= 120 {
			return heading
		}
	}

	base := filepath.Base(legacyPath)
	if base == "" || base == "." {
		return "Legacy-Dokument"
	}
	return "Legacy-Dokument (" + base + ")"
}

// stripTags removes markup from a heading candidate so the title is plain text.
func stripTags(value string) string {
	var out strings.Builder
	depth := 0
	for _, r := range value {
		switch r {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				out.WriteRune(r)
			}
		}
	}
	return out.String()
}

func loadLegacyImportRecord(path string) (*LegacyImportRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("documents: legacy import record unreadable: %w", err)
	}
	var record LegacyImportRecord
	if err := json.Unmarshal(data, &record); err != nil {
		// A corrupt record must not block the import. The content hash is the real
		// authority; the record only remembers where the previous import went.
		return nil, nil
	}
	if strings.TrimSpace(record.DocumentID) == "" {
		return nil, nil
	}
	return &record, nil
}

func saveLegacyImportRecord(path string, record *LegacyImportRecord) error {
	if record.SchemaVersion == 0 {
		record.SchemaVersion = LegacyImportSchemaVersion
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return fmt.Errorf("documents: legacy import record not encodable: %w", err)
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return fmt.Errorf("documents: legacy import record not writable: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("documents: legacy import record not committed: %w", err)
	}
	return nil
}
