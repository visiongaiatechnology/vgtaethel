package handlers

import (
	"encoding/json"
	"io"
	"net/http"

	"go-aethel/intelligence"
)

func decodeAnalysisRequest(w http.ResponseWriter, r *http.Request, destination any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, analysisRequestLimit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid analysis payload"})
		return false
	}
	return true
}

func handleImageMatch(w http.ResponseWriter, r *http.Request, store *intelligence.Store) {
	r.Body = http.MaxBytesReader(w, r.Body, (8<<20)+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil { // #nosec G120 -- r.Body is MaxBytesReader-bounded immediately above; 1 MiB in-memory cap.
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid or oversized multipart image payload"})
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile("image")
	if err != nil {
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": "image file is required"})
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, (8<<20)+1))
	if err != nil || len(raw) > 8<<20 {
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": "image size boundary violation"})
		return
	}
	index := r.FormValue("index") != "false"
	fingerprint, matches, err := store.MatchImage(raw, r.FormValue("case_id"), r.FormValue("source_id"), r.FormValue("label"), index)
	if err != nil {
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	intelligence.WriteIntelJSON(w, http.StatusOK, map[string]any{"query": fingerprint, "matches": matches, "indexed": index})
}

func handleDocumentImport(w http.ResponseWriter, r *http.Request, store *intelligence.Store) {
	r.Body = http.MaxBytesReader(w, r.Body, (8<<20)+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil { // #nosec G120 -- r.Body is MaxBytesReader-bounded immediately above; 1 MiB in-memory cap.
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid or oversized document payload"})
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("document")
	if err != nil {
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": "document file is required"})
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, (8<<20)+1))
	if err != nil || len(raw) > 8<<20 {
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": "document size boundary violation"})
		return
	}
	filename := r.FormValue("filename")
	if filename == "" {
		filename = header.Filename
	}
	result, err := store.ImportDocument(raw, r.FormValue("format"), r.FormValue("source_id"), filename, r.FormValue("domain"))
	if err != nil {
		intelligence.WriteIntelJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	intelligence.WriteIntelJSON(w, http.StatusCreated, result)
}
