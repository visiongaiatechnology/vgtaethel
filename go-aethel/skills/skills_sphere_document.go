// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/skills/skills_sphere_document.go
// Purpose: AI Agent tools for the AETHEL Writer — writing into the canonical document engine,
// proposing Track-Changes diffs, and the HTML allowlist those tools use.

package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"

	"go-aethel/security"
	"go-aethel/sphere/documents"

	xhtml "golang.org/x/net/html"
)

// SphereWriteDocumentSkill is a provider-independent Writer contract.
//
// It writes through the canonical document engine, which is what the Writer UI
// reads. It used to write ./vgt_workspace/sphere_document.html directly: that
// file stopped being the Writer's store in SPH-061, so every agent write became
// invisible to the operator while the tool still answered "sichtbar aktualisiert".
type SphereWriteDocumentSkill struct {
	Engine *documents.Engine
}

type sphereWriteDocumentArgs struct {
	Content    string `json:"content"`
	Format     string `json:"format,omitempty"`
	DocumentID string `json:"document_id,omitempty"`
	Title      string `json:"title,omitempty"`
}

func (s *SphereWriteDocumentSkill) Name() string { return "sphere_write_document" }
func (s *SphereWriteDocumentSkill) Description() string {
	return "Schreibt in das aktuelle Dokument des AETHEL Writers. Ohne document_id wird das zuletzt bearbeitete Dokument aktualisiert; gibt es noch keines, wird eines mit 'title' angelegt. Der vorherige Inhalt bleibt als Version wiederherstellbar."
}
func (s *SphereWriteDocumentSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereWriteDocumentSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"content":     map[string]interface{}{"type": "string", "minLength": 1, "maxLength": 500000},
			"format":      map[string]interface{}{"type": "string", "enum": []string{"plain", "markdown", "html"}},
			"document_id": map[string]interface{}{"type": "string", "description": "Optionale ID des Dokuments, das ersetzt werden soll."},
			"title":       map[string]interface{}{"type": "string", "description": "Titel, falls ein neues Dokument angelegt werden muss."},
		},
		"required":             []string{"content"},
		"additionalProperties": false,
	}
}

func (s *SphereWriteDocumentSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereWriteDocumentArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Writer-Anfrage")
	}
	input.Content = strings.TrimSpace(input.Content)
	if input.Content == "" || len([]rune(input.Content)) > 500000 {
		return "", errors.New("Writer-Inhalt muss zwischen 1 und 500000 Zeichen enthalten")
	}
	format := strings.ToLower(strings.TrimSpace(input.Format))
	if format == "" {
		format = "html"
	}
	var document string
	switch format {
	case "plain", "markdown":
		document = "<pre>" + html.EscapeString(input.Content) + "</pre>"
	case "html":
		document = sanitizeSphereHTML(input.Content)
	default:
		return "", errors.New("Writer-Format wird nicht unterstützt")
	}
	if strings.TrimSpace(document) == "" {
		return "", errors.New("Writer-Sanitizer entfernte den vollständigen Inhalt")
	}
	engine := s.Engine
	if engine == nil {
		// Failing closed matters more than a pretty message: reporting success
		// without a store is the defect this path was repaired for.
		return "", errors.New("Dokument-Engine nicht verfügbar; es wurde nichts geschrieben")
	}

	documentID := strings.TrimSpace(input.DocumentID)
	if documentID != "" {
		if _, err := engine.GetDocument(documentID); err != nil {
			return "", fmt.Errorf("Dokument %q konnte nicht geladen werden: %w", documentID, err)
		}
		return updateSphereDocument(engine, documentID, document, format)
	}

	documents, err := engine.ListDocuments()
	if err != nil {
		return "", fmt.Errorf("Dokumentliste konnte nicht geladen werden: %w", err)
	}
	if len(documents) == 0 {
		title := strings.TrimSpace(input.Title)
		if title == "" {
			title = "Aethel Dokument"
		}
		created, err := engine.CreateDocument(title, document, "AETHEL // AI Core")
		if err != nil {
			return "", fmt.Errorf("Dokument konnte nicht angelegt werden: %w", err)
		}
		security.LogKernelActivity("SPHERE_DOCUMENT_WRITE", created.ID, "SUCCESS")
		return fmt.Sprintf("Writer-Dokument '%s' angelegt (ID: %s, %d Zeichen, Format %s).", created.Title, created.ID, len([]rune(input.Content)), format), nil
	}
	latest := documents[0]
	for _, candidate := range documents[1:] {
		if candidate.LastModified.After(latest.LastModified) {
			latest = candidate
		}
	}
	return updateSphereDocument(engine, latest.ID, document, format)
}

// updateSphereDocument replaces a document body after preserving the previous
// one as a version. The snapshot is written first: if it fails, nothing is
// overwritten, so an agent call can never cost the operator their last draft.
//
// The document is re-read after the snapshot instead of reusing the caller's
// copy. That copy predates the snapshot, so saving it would silently drop the
// version that was just written — the same lost-update the revision model
// exists to prevent.
func updateSphereDocument(engine *documents.Engine, documentID string, content string, format string) (string, error) {
	if strings.TrimSpace(documentID) == "" {
		return "", errors.New("kein Zieldokument ausgewählt")
	}
	if err := engine.CreateSnapshot(documentID, "Sicherung vor Agenten-Übernahme"); err != nil {
		return "", fmt.Errorf("vorheriger Inhalt konnte nicht gesichert werden: %w", err)
	}
	target, err := engine.GetDocument(documentID)
	if err != nil {
		return "", fmt.Errorf("Dokument %q konnte nach der Sicherung nicht geladen werden: %w", documentID, err)
	}
	target.ContentHTML = content
	if err := engine.SaveDocument(target); err != nil {
		return "", fmt.Errorf("Dokument konnte nicht gespeichert werden: %w", err)
	}
	security.LogKernelActivity("SPHERE_DOCUMENT_WRITE", target.ID, "SUCCESS")
	return fmt.Sprintf("Writer-Dokument '%s' aktualisiert (ID: %s, %d Zeichen, Format %s). Der vorherige Inhalt ist als Version gesichert.", target.Title, target.ID, len([]rune(content)), format), nil
}

// SphereProposeDocumentChangeSkill allows the AI to propose structured Track Changes diffs.
type SphereProposeDocumentChangeSkill struct {
	DocEngine *documents.Engine
}

type sphereProposeChangeArgs struct {
	DocumentID      string `json:"document_id,omitempty"`
	Explanation     string `json:"explanation"`
	OriginalSnippet string `json:"original_snippet"`
	ProposedSnippet string `json:"proposed_snippet"`
}

func (s *SphereProposeDocumentChangeSkill) Name() string { return "sphere_propose_document_change" }
func (s *SphereProposeDocumentChangeSkill) Description() string {
	return "Schlägt eine Änderung im Aethel Writer als Track-Changes-Diff vor. Der Operator kann diesen Vorschlag mit einem Klick annehmen oder ablehnen."
}
func (s *SphereProposeDocumentChangeSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *SphereProposeDocumentChangeSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"document_id":      map[string]interface{}{"type": "string", "description": "Optionale ID des Ziel-Dokuments."},
			"explanation":      map[string]interface{}{"type": "string", "description": "Begründung für die vorgeschlagene Änderung."},
			"original_snippet": map[string]interface{}{"type": "string", "description": "Der zu ersetzende Textabschnitt."},
			"proposed_snippet": map[string]interface{}{"type": "string", "description": "Der neue Textabschnitt."},
		},
		"required":             []string{"explanation", "original_snippet", "proposed_snippet"},
		"additionalProperties": false,
	}
}

func (s *SphereProposeDocumentChangeSkill) Execute(args json.RawMessage) (string, error) {
	var input sphereProposeChangeArgs
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return "", errors.New("ungültige Änderungsvorschlag-Anfrage")
	}

	docID := input.DocumentID
	resolvedNote := ""
	if docID == "" {
		// There is no such document as "DOC-DEFAULT" and nothing ever created one, so every
		// call that omitted document_id failed with "document DOC-DEFAULT not found" — an
		// error about a document neither the operator nor the agent had heard of.
		//
		// The engine has a list now, so the default is the document the operator most
		// plausibly means: the one modified last. The answer names it, so the agent and the
		// log both know which document was touched rather than assuming.
		if s.DocEngine == nil {
			return "", errors.New("Dokument-Engine nicht verfügbar")
		}
		docs, err := s.DocEngine.ListDocuments()
		if err != nil {
			return "", err
		}
		if len(docs) == 0 {
			return "", errors.New("kein Dokument vorhanden; lege zuerst eines an oder nenne eine document_id")
		}
		latest := docs[0]
		for _, candidate := range docs[1:] {
			if candidate.LastModified.After(latest.LastModified) {
				latest = candidate
			}
		}
		docID = latest.ID
		resolvedNote = fmt.Sprintf(" (zuletzt bearbeitetes Dokument: %s)", latest.Title)
	}
	if s.DocEngine == nil {
		// A proposal that was never registered is not a proposal. The previous
		// fallback answered "vorgemerkt" for exactly that case.
		return "", errors.New("Dokument-Engine nicht verfügbar; Änderungsvorschlag wurde nicht registriert")
	}
	diff, err := s.DocEngine.ProposeChange(docID, input.Explanation, input.OriginalSnippet, input.ProposedSnippet, "AETHEL // AI Core")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Änderungsvorschlag registriert (Diff-ID: %s%s). Begründung: %s", diff.DiffID, resolvedNote, input.Explanation), nil
}

var sphereAllowedTags = map[string]bool{
	"h1": true, "h2": true, "h3": true, "p": true, "div": true,
	"strong": true, "b": true, "em": true, "i": true, "u": true,
	"ul": true, "ol": true, "li": true, "blockquote": true,
	"pre": true, "code": true, "br": true, "hr": true,
	"table": true, "thead": true, "tbody": true, "tr": true, "th": true, "td": true,
}

func sanitizeSphereHTML(raw string) string {
	root, err := xhtml.Parse(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	var out strings.Builder
	var walk func(*xhtml.Node)
	walk = func(node *xhtml.Node) {
		switch node.Type {
		case xhtml.TextNode:
			out.WriteString(html.EscapeString(node.Data))
		case xhtml.ElementNode:
			tag := strings.ToLower(node.Data)
			if tag == "script" || tag == "style" || tag == "iframe" || tag == "object" || tag == "svg" || tag == "form" {
				return
			}
			allowed := sphereAllowedTags[tag]
			if allowed {
				out.WriteByte('<')
				out.WriteString(tag)
				out.WriteByte('>')
			}
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				walk(child)
			}
			if allowed && tag != "br" && tag != "hr" {
				out.WriteString("</")
				out.WriteString(tag)
				out.WriteByte('>')
			}
		default:
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				walk(child)
			}
		}
	}
	walk(root)
	return strings.TrimSpace(out.String())
}
