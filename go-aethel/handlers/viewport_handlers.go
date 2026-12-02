package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"go-aethel/security"
	"go-aethel/skills"
	"go-aethel/sphere/documents"
)

func handleViewportScreenshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	data, err := skills.GetLatestScreenshot()
	if err != nil {
		http.Error(w, fmt.Sprintf("Screenshot capture failed: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

func handleViewportStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"active":      true,
		"width":       1280,
		"height":      720,
		"browser_url": skills.GetLastBrowserURL(),
	})
}

// handleSphereDocument serves the legacy single Writer document for migration.
//
// STATUS: read-only compatibility shim.
//
// This used to be the Writer's store and it accepted writes of raw HTML. Since
// SPH-061 the Writer persists through /v1/sphere/documents (object store,
// revisions, track changes), and the agent's Writer tool was moved onto the same
// engine, so the write half has no caller left. Keeping it would leave a second,
// unsanitised document writer reachable over HTTP; writes are therefore refused
// with an explicit message rather than silently succeeding into a file nothing
// reads any more.
//
// The GET half stays for one reason: the engine mirrors this file into the
// canonical store on that request (SPH-070), so an operator upgrading from an
// older build keeps the text that existed only here. The path is built once from
// security.WorkspaceDir - it used to be a second literal spelling of the same
// location - and the body is delivered as text/plain with nosniff, never as an
// HTML document on the application origin.
func handleSphereDocument(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	if r.Method != http.MethodGet {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error":   "legacy_document_write_retired",
			"message": "Der direkte Schreibpfad wurde entfernt. Dokumente werden ueber /v1/sphere/documents gespeichert.",
		})
		return
	}

	docPath := filepath.Join(security.WorkspaceDir, "sphere_document.html")

	// The body is markup, but it is delivered as data. The client sanitizes; the
	// origin does not vouch for it.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	// SPH-070: bring the file into the canonical engine, once, and leave the file
	// alone. The call is additive on purpose: the response is still served from
	// the file, so nothing about this request depends on the import having worked.
	if globalDocEng != nil {
		if _, importErr := documents.ImportLegacyDocument(globalDocEng, docPath); importErr != nil {
			// Not fatal to the request, and worth a line: a migration that silently
			// does nothing is how content ends up stranded in a file nobody reads.
			log.Printf("[SPHERE] Legacy-Dokument konnte nicht in die Engine uebernommen werden: %v", importErr)
		}
	}

	data, err := os.ReadFile(docPath)
	if err != nil {
		if os.IsNotExist(err) {
			_, _ = w.Write([]byte("<h1>Aethel Document</h1><p>Beginne mit dem Schreiben oder lass Aethel ein Dokument erstellen...</p>"))
			return
		}
		http.Error(w, fmt.Sprintf("Failed to read document: %v", err), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(data)
}

type sphereWorkspaceEntry struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Size int64  `json:"size,omitempty"`
}

// handleSphereWorkspace exposes a deliberately shallow, metadata-only view
// of Aethel's own workspace. File contents and secret-like names never leave
// the local skill boundary through this desktop convenience endpoint.
func handleSphereWorkspace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	entries := make([]sphereWorkspaceEntry, 0, 80)
	err := filepath.WalkDir(security.WorkspaceDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil || len(entries) >= 80 {
			return walkErr
		}
		if path == security.WorkspaceDir {
			return nil
		}
		rel, err := filepath.Rel(security.WorkspaceDir, path)
		if err != nil {
			return err
		}
		if strings.Count(filepath.ToSlash(rel), "/") > 1 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := strings.ToLower(entry.Name())
		if strings.Contains(name, "secret") || strings.Contains(name, "vault") || strings.HasSuffix(name, ".key") || strings.HasSuffix(name, ".pem") || strings.HasPrefix(name, ".env") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		kind := "file"
		var size int64
		if entry.IsDir() {
			kind = "folder"
		} else if info, infoErr := entry.Info(); infoErr == nil {
			size = info.Size()
		}
		entries = append(entries, sphereWorkspaceEntry{Path: filepath.ToSlash(rel), Kind: kind, Size: size})
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		http.Error(w, "Workspace unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"entries": entries, "root": "vgt_workspace"})
}
