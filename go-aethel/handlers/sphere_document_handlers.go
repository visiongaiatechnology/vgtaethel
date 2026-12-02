// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_document_handlers.go
// Purpose: HTTP Handlers for VGT Writer 2.0 Rich Documents, Version Snapshots, and Track Changes Diffs

package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"go-aethel/sphere"
	"go-aethel/sphere/documents"
)

// HandleSphereDocuments handles listing, loading, creating, and updating VGT Writer documents.
func HandleSphereDocuments(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	eng := globalDocEng

	switch r.Method {
	case http.MethodGet:
		id := r.URL.Query().Get("id")
		if id != "" {
			doc, err := eng.GetDocument(id)
			if err != nil {
				http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(doc)
			return
		}

		docs, err := eng.ListDocuments()
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"documents": docs, "count": len(docs)})

	case http.MethodPost:
		var incoming struct {
			Title       string `json:"title"`
			ContentHTML string `json:"content_html"`
			Author      string `json:"author"`
		}
		if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"Invalid document payload: %s"}`, err.Error()), http.StatusBadRequest)
			return
		}
		created, err := eng.CreateDocument(incoming.Title, incoming.ContentHTML, incoming.Author)
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(created)

	case http.MethodPut:
		var doc sphere.DocumentObject
		if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"Invalid document payload: %s"}`, err.Error()), http.StatusBadRequest)
			return
		}
		if err := eng.SaveDocument(&doc); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "success"})

	case http.MethodDelete:
		// SPH-067 asks for delete and restore. The engine gained both; this is the route.
		//
		// Deletion is a tombstone: the document leaves the list but its content stays until
		// it is purged, so a mistaken click does not destroy weeks of work. Restore is
		// requested with the same route and ?restore=1, because a separate path for the undo
		// is one more thing to get wrong.
		id := r.URL.Query().Get("id")
		if strings.TrimSpace(id) == "" {
			http.Error(w, `{"error":"Document id is required"}`, http.StatusBadRequest)
			return
		}
		if r.URL.Query().Get("restore") == "1" {
			if err := eng.RestoreDocument(id); err != nil {
				http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "restored", "id": id})
			return
		}
		if err := eng.DeleteDocument(id); err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "deleted", "id": id})

	default:
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

// HandleSphereDocumentExport renders a stored document as clean HTML or Markdown.
//
// SPH-078 asks for a server-controlled export pipeline. The conversion belongs here rather
// than in the browser for three reasons: the structure is known, so the mapping is a mapping
// and not a guess; escaping happens once, by the code that knows what it is escaping; and the
// Writer, a future Astraea bridge and the agent tool get one implementation instead of three
// that drift apart.
func HandleSphereDocumentExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}

	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, `{"error":"Document id is required"}`, http.StatusBadRequest)
		return
	}

	doc, err := globalDocEng.GetDocument(id)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusNotFound)
		return
	}

	// The stored body is parsed rather than trusted. A document written by an older version
	// or by the agent may contain markup this build does not produce, and the export must
	// reflect what the document means rather than what its bytes happen to say.
	tree, parseErr := documents.ParseDocument(doc.ContentHTML)
	if parseErr != nil {
		http.Error(w, fmt.Sprintf(`{"error":"Dokument nicht lesbar: %s"}`, parseErr.Error()), http.StatusUnprocessableEntity)
		return
	}

	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "markdown"
	}

	var body string
	switch format {
	case "markdown", "md":
		body, err = documents.RenderMarkdown(tree)
		w.Header().Set("Content-Type", documents.MarkdownMimeType)
		w.Header().Set("Content-Disposition", contentDisposition(doc.Title, "md"))
	case "html":
		body, err = documents.Render(tree)
		if err == nil {
			body = wrapExportedHTML(doc.Title, body)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Disposition", contentDisposition(doc.Title, "html"))
	default:
		http.Error(w, `{"error":"Unbekanntes Exportformat; erlaubt sind html und markdown"}`, http.StatusBadRequest)
		return
	}
	if err != nil {
		// A tree that cannot be rendered is refused rather than written out half-converted:
		// the operator cannot tell which parts of a partial export are missing.
		http.Error(w, fmt.Sprintf(`{"error":"Export nicht moeglich: %s"}`, err.Error()), http.StatusUnprocessableEntity)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// contentDisposition builds a download filename from the document title.
//
// The name is reduced to a safe set rather than quoted, because a title may contain quotes,
// newlines or path separators, and a header carrying those is either broken or a header
// injection.
func contentDisposition(title string, extension string) string {
	safe := make([]rune, 0, len(title))
	for _, r := range strings.TrimSpace(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			safe = append(safe, r)
		case r == ' ' || r == '-' || r == '_' || r == '.':
			safe = append(safe, r)
		}
	}
	name := strings.TrimSpace(string(safe))
	if name == "" {
		name = "dokument"
	}
	return fmt.Sprintf("attachment; filename=%q", name+"."+extension)
}

func wrapExportedHTML(title string, fragment string) string {
	escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(title)
	return "<!DOCTYPE html>\n<html><head><meta charset=\"utf-8\"><title>" + escaped +
		"</title></head>\n<body>\n" + fragment + "\n</body></html>\n"
}

// HandleSphereDocumentVersions lists a document's versions, or returns one with its body.
//
// The list carries no bodies: a document may hold dozens of versions and each is a full copy
// of it, so shipping them together would put every version of every document into one
// response. A caller that wants one body passes ?version_id=.
func HandleSphereDocumentVersions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}

	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		http.Error(w, `{"error":"Document id is required"}`, http.StatusBadRequest)
		return
	}

	if versionID := strings.TrimSpace(r.URL.Query().Get("version_id")); versionID != "" {
		version, err := globalDocEng.GetVersion(id, versionID)
		if err != nil {
			http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(version)
		return
	}

	versions, err := globalDocEng.ListVersions(id)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"document_id": id, "versions": versions})
}

// HandleSphereDocumentRestoreVersion brings back a stored version as a new version.
//
// The engine preserves the state being left behind, so a mistaken restore is itself
// restorable. That is the one failure a restore feature must not have.
func HandleSphereDocumentRestoreVersion(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}

	var req struct {
		DocumentID string `json:"document_id"`
		VersionID  string `json:"version_id"`
		Author     string `json:"author"`
	}
	// The body is a small identifier pair. A limit here means a malformed or hostile request
	// cannot make the process read an unbounded stream before the JSON decoder rejects it.
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"Invalid JSON body"}`, http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.DocumentID) == "" || strings.TrimSpace(req.VersionID) == "" {
		http.Error(w, `{"error":"document_id and version_id are required"}`, http.StatusBadRequest)
		return
	}

	if err := globalDocEng.RestoreVersion(req.DocumentID, req.VersionID, req.Author); err != nil {
		// A version that already is the current state is not a server fault: it is a request
		// that would have changed nothing while reporting success.
		status := http.StatusUnprocessableEntity
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), status)
		return
	}

	doc, err := globalDocEng.GetDocument(req.DocumentID)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(doc)
}

// HandleSphereDocumentProposeChange handles AI change proposals as Track Changes diffs.
func HandleSphereDocumentProposeChange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	eng := globalDocEng

	var req struct {
		DocumentID      string `json:"document_id"`
		Explanation     string `json:"explanation"`
		OriginalSnippet string `json:"original_snippet"`
		ProposedSnippet string `json:"proposed_snippet"`
		ProposedBy      string `json:"proposed_by"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"Invalid proposal payload: %s"}`, err.Error()), http.StatusBadRequest)
		return
	}

	diff, err := eng.ProposeChange(req.DocumentID, req.Explanation, req.OriginalSnippet, req.ProposedSnippet, req.ProposedBy)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusBadRequest)
		return
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(diff)
}

// HandleSphereDocumentApplyChange handles Accept / Reject for a pending Track Changes diff.
func HandleSphereDocumentApplyChange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	eng := globalDocEng

	var req struct {
		DocumentID string `json:"document_id"`
		DiffID     string `json:"diff_id"`
		Accept     bool   `json:"accept"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"Invalid payload: %s"}`, err.Error()), http.StatusBadRequest)
		return
	}

	if err := eng.ApplyChange(req.DocumentID, req.DiffID, req.Accept); err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusBadRequest)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"status":   "success",
		"accepted": req.Accept,
		"diff_id":  req.DiffID,
	})
}
