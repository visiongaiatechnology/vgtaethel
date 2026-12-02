// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/object_store.go
// Purpose: High-performance, concurrent, atomic persistence layer for Universal Sphere Objects

package sphere

import (
	"encoding/json"
	"fmt"
	"go-aethel/security"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ObjectStore manages all persisted Sphere objects and desktop state.
type ObjectStore struct {
	mu       sync.RWMutex
	baseDir  string
	objects  map[string]*SphereObject
	state    DesktopWorkspaceState
	isLoaded bool
	// Persistence is serialised separately from state so a disk write never runs
	// while the store lock is held. Sphere objects grow with every saved document,
	// plan and trip, so holding the lock across the write made every Sphere read —
	// including the agent's own sphere_* tools — wait for the disk.
	persistMu         sync.Mutex
	revision          uint64
	persistedRevision uint64
	// eventSink receives a KernelEvent for every committed mutation (SPH-015). It is set by
	// the kernel and read on each write; a store nobody connected to simply has no sink.
	sinkMu    sync.RWMutex
	eventSink func(KernelEvent)
}

// SetEventSink connects the store to an event consumer. Passing nil disconnects it.
func (s *ObjectStore) SetEventSink(sink func(KernelEvent)) {
	s.sinkMu.Lock()
	defer s.sinkMu.Unlock()
	s.eventSink = sink
}

// emit delivers one event to the connected sink. The sink is read under its own lock so a
// write never runs user callback code while holding the store lock.
func (s *ObjectStore) emit(event KernelEvent) {
	s.sinkMu.RLock()
	sink := s.eventSink
	s.sinkMu.RUnlock()
	if sink == nil {
		return
	}
	sink(event)
}

// ObjectCounts reports how many objects are live and how many are tombstones.
//
// It counts instead of listing: a health endpoint must not clone every document in the
// workspace just to say how many exist.
func (s *ObjectStore) ObjectCounts() (live int, deleted int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, obj := range s.objects {
		if obj.DeletedAt != nil {
			deleted++
			continue
		}
		live++
	}
	return live, deleted
}

// NewObjectStore initializes a store rooted in the secure workspace.
func NewObjectStore(baseDir string) (*ObjectStore, error) {
	if strings.TrimSpace(baseDir) == "" {
		baseDir = filepath.Join(security.WorkspaceDir, "sphere")
	}
	if err := os.MkdirAll(baseDir, 0700); err != nil {
		return nil, fmt.Errorf("failed to initialize sphere storage directory: %w", err)
	}
	store := &ObjectStore{
		baseDir: baseDir,
		objects: make(map[string]*SphereObject),
		state: DesktopWorkspaceState{
			ActiveDesktop: DesktopPersonal,
			AmbientLevel:  12,
			Windows:       make(map[string]DesktopWindowState),
			LastSaved:     time.Now().UTC(),
		},
	}
	if err := store.loadFromDisk(); err != nil {
		// Log and continue with fresh store if load failed
		security.LogKernelActivity("SPHERE_STORE_INIT_WARN", err.Error(), "WARNING")
	}
	return store, nil
}

// loadFromDisk loads all saved objects and workspace state from the sphere directory.
func (s *ObjectStore) loadFromDisk() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 1. Load Workspace State
	stateFile := filepath.Join(s.baseDir, "workspace_state.json")
	if data, err := os.ReadFile(stateFile); err == nil {
		var state DesktopWorkspaceState
		if err := json.Unmarshal(data, &state); err == nil {
			if state.Windows == nil {
				state.Windows = make(map[string]DesktopWindowState)
			}
			if state.ActiveDesktop == "" {
				state.ActiveDesktop = DesktopPersonal
			}
			s.state = state
		}
	}

	// 2. Load Sphere Objects
	objectsFile := filepath.Join(s.baseDir, "sphere_objects.json")
	if data, err := os.ReadFile(objectsFile); err == nil {
		var list []*SphereObject
		if err := json.Unmarshal(data, &list); err == nil {
			for _, obj := range list {
				if obj != nil && obj.ID != "" {
					s.objects[obj.ID] = obj
				}
			}
		}
	}

	s.isLoaded = true
	return nil
}

// encodeObjectsLocked serialises every stored object and stamps it with the next
// revision. The caller must hold the store lock. No I/O happens here.
func (s *ObjectStore) encodeObjectsLocked() ([]byte, uint64, error) {
	list := make([]*SphereObject, 0, len(s.objects))
	for _, obj := range s.objects {
		list = append(list, obj)
	}
	// Compact JSON: this file is machine state rewritten on every mutation, and
	// indentation roughly doubles the bytes written for no reader benefit.
	// Existing indented files still load.
	data, err := json.Marshal(list)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to serialize sphere objects: %w", err)
	}
	s.revision++
	return data, s.revision, nil
}

// persistObjects writes an encoded snapshot without the store lock.
//
// Writes are serialised and ordered by revision: a converted caller releases the
// store lock before writing, so two saves can arrive out of order and an older
// snapshot must never overwrite a newer one.
func (s *ObjectStore) persistObjects(data []byte, revision uint64) error {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	if revision <= s.persistedRevision {
		return nil
	}
	if err := writeAtomic(filepath.Join(s.baseDir, "sphere_objects.json"), data); err != nil {
		return err
	}
	s.persistedRevision = revision
	return nil
}

// saveStateAtomic writes the desktop workspace state to disk atomically.
func (s *ObjectStore) saveStateAtomic() error {
	s.state.LastSaved = time.Now().UTC()
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize workspace state: %w", err)
	}

	targetFile := filepath.Join(s.baseDir, "workspace_state.json")
	return writeAtomic(targetFile, data)
}

// writeAtomic writes data to a temporary file in the same directory, flushes, syncs, chmods 0600, and renames.
func writeAtomic(targetFile string, data []byte) error {
	dir := filepath.Dir(targetFile)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}

	tmpFile, err := os.CreateTemp(dir, ".sphere_tmp_*")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	if err := tmpFile.Chmod(0600); err != nil {
		tmpFile.Close()
		return fmt.Errorf("failed to set chmod on temp file: %w", err)
	}

	if _, err := tmpFile.Write(data); err != nil {
		tmpFile.Close()
		return fmt.Errorf("failed to write temp file: %w", err)
	}

	if err := tmpFile.Sync(); err != nil {
		tmpFile.Close()
		return fmt.Errorf("failed to sync temp file: %w", err)
	}

	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("failed to close temp file: %w", err)
	}

	// Rename temp file to target file (atomic on POSIX and modern Windows)
	if err := os.Rename(tmpName, targetFile); err != nil {
		// On Windows, if target exists, remove then rename
		_ = os.Remove(targetFile)
		if err := os.Rename(tmpName, targetFile); err != nil {
			return fmt.Errorf("failed to replace %s: %w", targetFile, err)
		}
	}
	return nil
}
