// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_attachments_handlers.go
// Purpose: HTTP contract for Sphere binary attachments (SPH-035).
//
// Uploads are multipart/form-data bounded by the engine's size limit. Downloads are always
// application/octet-stream with nosniff and an attachment disposition: the declared content
// type is metadata, not a serving instruction, so an uploaded .html or .svg cannot execute
// on the application origin.

package handlers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go-aethel/sphere/attachments"
)

// Multipart framing adds a little overhead over the file bytes themselves.
const maxAttachmentMultipartOverhead = 1 << 20

// HandleSphereAttachments lists, uploads, downloads and tombstones attachments.
func HandleSphereAttachments(w http.ResponseWriter, r *http.Request) {
	if _, sphereErr := getSphereService(); sphereErr != nil {
		sphereUnavailable(w, sphereErr)
		return
	}
	engine := globalAttachmentsEng
	if engine == nil {
		sphereUnavailable(w, errors.New("attachments engine is not initialised"))
		return
	}

	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		// The operator-facing quota surface: current enforced limit plus the bounds the API
		// accepts, in one request with the measured usage.
		if r.URL.Query().Get("quota") == "1" {
			serveSphereAttachmentQuota(w, engine)
			return
		}
		// Measured store size: the prune exists but nothing quantified the disk before this.
		if r.URL.Query().Get("stats") == "1" {
			stats, err := engine.Stats()
			if err != nil {
				writeJSONStatus(w, "attachment statistics failed: "+err.Error(), http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"stats": stats})
			return
		}
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id != "" {
			if r.URL.Query().Get("download") == "1" {
				serveAttachmentDownload(w, engine, id)
				return
			}
			attachment, err := engine.Get(id)
			if err != nil {
				writeJSONStatus(w, err.Error(), http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"attachment": attachment})
			return
		}
		objectID := strings.TrimSpace(r.URL.Query().Get("object"))
		if objectID == "" {
			writeJSONStatus(w, "object or id query parameter is required", http.StatusBadRequest)
			return
		}
		found, err := engine.ListByObject(objectID)
		if err != nil {
			writeJSONStatus(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"attachments": found, "count": len(found)})

	case http.MethodPost:
		// Maintenance action: reclaim blob files that no live attachment references. It is a
		// POST because it is an effect, but it carries no body and never touches live blobs.
		if r.URL.Query().Get("prune") == "1" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			removed, err := engine.PruneOrphanBlobs()
			if err != nil {
				writeJSONStatus(w, "attachment pruning failed: "+err.Error(), http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "pruned", "removed": removed})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, attachments.MaxAttachmentBytes+maxAttachmentMultipartOverhead*2)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		var objectID, fileName, contentType string
		var data []byte
		reqCT := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if strings.HasPrefix(reqCT, "application/json") {
			var payload struct {
				ObjectID    string `json:"object_id"`
				FileName    string `json:"file_name"`
				ContentType string `json:"content_type"`
				DataBase64  string `json:"data_base64"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				writeJSONStatus(w, "invalid json attachment payload", http.StatusBadRequest)
				return
			}
			objectID = strings.TrimSpace(payload.ObjectID)
			fileName = strings.TrimSpace(payload.FileName)
			contentType = strings.TrimSpace(payload.ContentType)
			if objectID == "" {
				writeJSONStatus(w, "object_id is required", http.StatusBadRequest)
				return
			}
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(payload.DataBase64))
			if err != nil {
				writeJSONStatus(w, "invalid base64 attachment payload", http.StatusBadRequest)
				return
			}
			data = decoded
		} else {
			if err := r.ParseMultipartForm(1 << 20); err != nil { // #nosec G120 -- r.Body is MaxBytesReader-bounded on the line above; 1 MiB in-memory cap.
				var maxBytesError *http.MaxBytesError
				if errors.As(err, &maxBytesError) {
					writeJSONStatus(w, "attachment too large", http.StatusRequestEntityTooLarge)
					return
				}
				writeJSONStatus(w, "invalid multipart payload", http.StatusBadRequest)
				return
			}
			objectID = strings.TrimSpace(r.FormValue("object_id"))
			if objectID == "" {
				writeJSONStatus(w, "object_id is required", http.StatusBadRequest)
				return
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				writeJSONStatus(w, "file part is required", http.StatusBadRequest)
				return
			}
			defer file.Close()
			readData, err := io.ReadAll(io.LimitReader(file, attachments.MaxAttachmentBytes+1))
			if err != nil {
				writeJSONStatus(w, "file could not be read", http.StatusBadRequest)
				return
			}
			data = readData
			fileName = header.Filename
			contentType = header.Header.Get("Content-Type")
			if strings.TrimSpace(contentType) == "" {
				contentType = r.FormValue("content_type")
			}
		}
		if int64(len(data)) > attachments.MaxAttachmentBytes {
			writeJSONStatus(w, "attachment too large", http.StatusRequestEntityTooLarge)
			return
		}
		saved, err := engine.Save(objectID, fileName, contentType, data)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "exceeds") {
				status = http.StatusRequestEntityTooLarge
			}
			writeJSONStatus(w, err.Error(), status)
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"attachment": saved, "status": "stored"})

	case http.MethodDelete:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			writeJSONStatus(w, "id query parameter is required", http.StatusBadRequest)
			return
		}
		if err := engine.Delete(id); err != nil {
			writeJSONStatus(w, err.Error(), http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "deleted", "id": id})

	case http.MethodPut:
		// Setting the store quota is a settings write, not an upload: it carries a bounded
		// JSON body and never touches blob data.
		if r.URL.Query().Get("quota") != "1" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			writeJSONStatus(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		updateSphereAttachmentQuota(w, r, engine)

	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		writeJSONStatus(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// serveAttachmentDownload verifies the blob before serving it and never renders it inline.
func serveAttachmentDownload(w http.ResponseWriter, engine *attachments.Engine, id string) {
	attachment, data, err := engine.Open(id)
	if err != nil {
		if errors.Is(err, attachments.ErrIntegrity) {
			writeJSONStatus(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSONStatus(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", contentDisposition(attachment.FileName, "bin"))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		// The response is already committed; there is nothing left to report to the client.
		return
	}
}

// writeJSONStatus writes one JSON error object with the given status.
func writeJSONStatus(w http.ResponseWriter, message string, status int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
