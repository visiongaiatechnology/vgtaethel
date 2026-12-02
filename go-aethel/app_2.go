// STATUS: DIAMANT VGT SUPREME
package main

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"time"

	"go-aethel/handlers"
	"go-aethel/provider"
	"go-aethel/security"
	"go-aethel/system"
)

// shutdown is called at app termination
func (a *App) shutdown(ctx context.Context) {
	if a.operations != nil {
		a.operations.Stop()
	}
	if a.geoint != nil {
		a.geoint.Stop()
	}
	log.Println("🔴 VGT AETHEL :: SHUTDOWN")
}

// HideToTray hides the window (callable from frontend via Wails binding)
func (a *App) HideToTray() {
	platformHideWindow(a.ctx)
}

// ShowWindow brings AETHEL back from tray
func (a *App) ShowWindow() {
	platformShowWindow(a.ctx)
}

// SelectDirectory opens a native directory picker dialog and returns the selected path
func (a *App) SelectDirectory() string {
	dir, err := platformOpenDirectoryDialog(a.ctx, "Projektverzeichnis für Aethel freigeben")
	if err != nil {
		log.Printf("Failed to open directory dialog: %v", err)
		return ""
	}
	return dir
}

// SelectCodeProject grants the explicitly selected project read/write access
// for the current coding session. Aethel runtime data is never auto-selected.
func (a *App) SelectCodeProject() map[string]string {
	dir, err := platformOpenDirectoryDialog(a.ctx, "Projekt in VGT Code öffnen")
	if err != nil {
		log.Printf("VGT Code project dialog failed: %v", err)
		return map[string]string{"status": "error", "message": "Projekt-Auswahl fehlgeschlagen."}
	}
	if strings.TrimSpace(dir) == "" {
		return map[string]string{"status": "cancelled"}
	}
	if state == nil {
		return map[string]string{"status": "error", "message": "Aethel Core ist noch nicht bereit."}
	}
	if err := state.AddMount(dir, security.MountWrite, 24*time.Hour); err != nil {
		log.Printf("VGT Code project authorization failed: %v", err)
		return map[string]string{"status": "error", "message": "Projekt konnte nicht freigegeben werden."}
	}
	if err := handlers.SetCodeWorkspaceRoot(dir); err != nil {
		log.Printf("VGT Code project activation failed: %v", err)
		return map[string]string{"status": "error", "message": "Projekt konnte nicht aktiviert werden."}
	}
	a.codeMu.Lock()
	previous := a.codePath
	a.codePath = dir
	a.codeMu.Unlock()
	if previous != "" && !strings.EqualFold(previous, dir) {
		_ = state.RemoveMount(previous, security.MountWrite)
	}
	return map[string]string{"status": "success", "name": filepath.Base(dir), "path": dir}
}

func (a *App) CloseCodeProject() {
	a.codeMu.Lock()
	path := a.codePath
	a.codePath = ""
	a.codeMu.Unlock()
	handlers.ClearCodeWorkspaceRoot()
	if state != nil && path != "" {
		_ = state.RemoveMount(path, security.MountWrite)
	}
}

// GetVersion returns the current version string
func (a *App) GetVersion() string {
	return system.ProductVersion
}

// GetAvailableModels is the direct Wails fallback for the WebView model
// registry. It returns only verified models belonging to configured providers;
// live discovery can never block this path.
func (a *App) GetAvailableModels() []map[string]interface{} {
	if state == nil || state.providers == nil {
		return []map[string]interface{}{}
	}
	models := state.providers.AvailableModels(state)
	if localModels := provider.GetLocalOllamaModels(); len(localModels) > 0 {
		models = append(models, localModels...)
	}
	return models
}

// isAPIPath returns true for paths that should be routed to Go handlers
func isAPIPath(p string) bool {
	return p == "/health" ||
		strings.HasPrefix(p, "/v1/") ||
		strings.HasPrefix(p, "/browser/")
}

// WindowMinimise minimises the Wails application window.
func (a *App) WindowMinimise() {
	platformWindowMinimise(a.ctx)
}

// WindowToggleMaximise toggles between maximised and restored window state.
func (a *App) WindowToggleMaximise() {
	platformWindowToggleMaximise(a.ctx)
}

// WindowClose gracefully shuts down the Wails application.
func (a *App) WindowClose() {
	platformWindowClose(a.ctx)
}

// WindowIsMaximised returns true if the application window is currently maximised.
func (a *App) WindowIsMaximised() bool {
	return platformWindowIsMaximised(a.ctx)
}
