// Object API: CRUD with revision checks, tombstones, cloning, listing, search and workspace state.

package sphere

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Put stores or updates a SphereObject.
func (s *ObjectStore) Put(obj *SphereObject) error {
	return s.put(obj, 0, false)
}

// ErrRevisionConflict reports that a write carried an expected revision which no longer
// matches the stored object, because another writer changed it first.
var ErrRevisionConflict = errors.New("sphere: object was modified since the expected revision")

// PutIfRevision writes only when the stored object still carries expectedRevision.
//
// Without this a concurrent UI edit and agent edit are last-write-wins: the second write
// silently discards the first, and neither writer is told. The two callers here are
// genuinely concurrent - an operator typing and an agent acting on the same object - so a
// lost update is a normal Tuesday, not an edge case.
func (s *ObjectStore) PutIfRevision(obj *SphereObject, expectedRevision int) error {
	if expectedRevision < 1 {
		return errors.New("sphere: expected revision must be at least 1")
	}
	return s.put(obj, expectedRevision, true)
}

// put stores an object. When enforce is set and expectedRevision is greater than zero, the
// write is rejected unless the stored version still matches.
func (s *ObjectStore) put(obj *SphereObject, expectedRevision int, enforce bool) error {
	if obj == nil {
		return errors.New("cannot store nil object")
	}
	if err := obj.Validate(); err != nil {
		return err
	}
	// Every object carries the schema it was written with, so a later format change can
	// find and migrate the old ones instead of mis-reading them.
	if obj.SchemaVersion == 0 {
		obj.SchemaVersion = SphereObjectSchemaVersion
	}

	s.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			s.mu.Unlock()
		}
	}()

	now := time.Now().UTC()
	// previous is kept so the committed event can say created vs updated without
	// re-reading the store after the fact.
	var previous *SphereObject
	if existing, exists := s.objects[obj.ID]; exists {
		previous = existing
		if enforce && existing.Version != expectedRevision {
			return fmt.Errorf("%w: object %q is at revision %d, caller expected %d",
				ErrRevisionConflict, obj.ID, existing.Version, expectedRevision)
		}
		obj.CreatedAt = existing.CreatedAt
		obj.Version = existing.Version + 1
		// A write against a soft-deleted object is a resurrection the caller did not ask
		// for, so the tombstone is preserved unless the write clears it deliberately.
		if existing.DeletedAt != nil && obj.DeletedAt == nil {
			obj.DeletedAt = existing.DeletedAt
		}
	} else {
		if enforce {
			return fmt.Errorf("%w: object %q does not exist, so revision %d cannot match",
				ErrRevisionConflict, obj.ID, expectedRevision)
		}
		if obj.CreatedAt.IsZero() {
			obj.CreatedAt = now
		}
		obj.Version = 1
	}
	obj.UpdatedAt = now

	// Store a copy: keeping the caller's pointer would let it mutate persisted
	// state after the call, racing every reader.
	s.objects[obj.ID] = cloneSphereObject(obj)
	data, revision, encodeErr := s.encodeObjectsLocked()
	if encodeErr != nil {
		return encodeErr
	}
	s.mu.Unlock()
	unlocked = true
	if err := s.persistObjects(data, revision); err != nil {
		return err
	}
	// Only a committed write is an event. Firing before persistence would announce an object
	// that a failed disk write then does not have, and a subscriber cannot tell the difference.
	eventType := EventObjectCreated
	if previous != nil {
		eventType = EventObjectUpdated
	}
	s.emit(KernelEvent{
		Type:       eventType,
		ObjectID:   obj.ID,
		ObjectType: obj.Type,
		Revision:   obj.Version,
		SourceApp:  obj.SourceApp,
		Payload:    map[string]interface{}{"title": obj.Title},
	})
	return nil
}

// Get retrieves a live SphereObject by its ID. A soft-deleted object is reported as
// absent, because every caller of Get is asking for something it can work with.
func (s *ObjectStore) Get(id string) (*SphereObject, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	obj, exists := s.objects[id]
	if !exists || obj.DeletedAt != nil {
		return nil, false
	}
	// A deep copy, so a caller cannot mutate stored state without Put.
	return cloneSphereObject(obj), true
}

// GetIncludingDeleted retrieves an object regardless of its tombstone. It exists for
// restore and audit paths, which are the only callers that should see deleted state.
func (s *ObjectStore) GetIncludingDeleted(id string) (*SphereObject, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	obj, exists := s.objects[id]
	if !exists {
		return nil, false
	}
	return cloneSphereObject(obj), true
}

// Delete marks a SphereObject deleted and keeps it.
//
// This used to remove the object outright. Hard deletion with no tombstone means a
// mistaken delete is unrecoverable, a reference to the object silently dangles, and
// nothing can be audited afterwards. The object stays, marked, until Purge removes it
// under an explicit decision.
func (s *ObjectStore) Delete(id string) (bool, error) {
	return s.setDeleted(id, true)
}

// Restore clears a tombstone. It is the undo for Delete and is deliberately cheap,
// because an undo that requires preparation is one nobody reaches for.
func (s *ObjectStore) Restore(id string) (bool, error) {
	return s.setDeleted(id, false)
}

func (s *ObjectStore) setDeleted(id string, deleted bool) (bool, error) {
	s.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			s.mu.Unlock()
		}
	}()

	obj, exists := s.objects[id]
	if !exists {
		return false, nil
	}
	if deleted {
		if obj.DeletedAt != nil {
			return false, nil
		}
	} else if obj.DeletedAt == nil {
		return false, nil
	}

	now := time.Now().UTC()
	stored := cloneSphereObject(obj)
	if deleted {
		stored.DeletedAt = &now
	} else {
		stored.DeletedAt = nil
	}
	stored.Version = obj.Version + 1
	stored.UpdatedAt = now
	s.objects[id] = stored

	data, revision, encodeErr := s.encodeObjectsLocked()
	if encodeErr != nil {
		return true, encodeErr
	}
	s.mu.Unlock()
	unlocked = true
	if err := s.persistObjects(data, revision); err != nil {
		return true, err
	}
	eventType := EventObjectRestored
	if deleted {
		eventType = EventObjectDeleted
	}
	s.emit(KernelEvent{
		Type:       eventType,
		ObjectID:   stored.ID,
		ObjectType: stored.Type,
		Revision:   stored.Version,
		SourceApp:  stored.SourceApp,
		Payload:    map[string]interface{}{"title": stored.Title},
	})
	return true, nil
}

// It is separate from Delete on purpose. Destroying a record that can no longer be
// inspected or restored is a decision, not a side effect of clicking a bin icon, and the
// caller should be a policy- or approval-gated path that says so. An object that is not
// deleted is not purged: the caller has to withdraw it first, so a single wrong call
// cannot destroy live data.
func (s *ObjectStore) Purge(id string) (bool, error) {
	s.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			s.mu.Unlock()
		}
	}()

	obj, exists := s.objects[id]
	if !exists || obj.DeletedAt == nil {
		return false, nil
	}
	delete(s.objects, id)
	data, revision, encodeErr := s.encodeObjectsLocked()
	if encodeErr != nil {
		return true, encodeErr
	}
	s.mu.Unlock()
	unlocked = true
	if err := s.persistObjects(data, revision); err != nil {
		return true, err
	}
	s.emit(KernelEvent{
		Type:       EventObjectPurged,
		ObjectID:   obj.ID,
		ObjectType: obj.Type,
		Revision:   obj.Version,
		SourceApp:  obj.SourceApp,
		Payload:    map[string]interface{}{"title": obj.Title},
	})
	return true, nil
}

// cloneSphereObject returns an object that shares no mutable state with the
// stored one.
//
// The read paths used to return a struct copy, which is only skin deep: Tags,
// Metadata, Data and LinkedIDs stayed shared with the store, so a caller that
// modified a returned object changed the store without Put — the opposite of what
// these functions documented, and a data race against concurrent readers.
func cloneSphereObject(obj *SphereObject) *SphereObject {
	if obj == nil {
		return nil
	}
	clone := *obj
	clone.Tags = append([]string(nil), obj.Tags...)
	clone.LinkedIDs = append([]string(nil), obj.LinkedIDs...)
	clone.Data = append(json.RawMessage(nil), obj.Data...)
	if obj.Metadata != nil {
		clone.Metadata = cloneMetadata(obj.Metadata).(map[string]interface{})
	}
	return &clone
}

// cloneMetadata deep-copies a decoded JSON value. Metadata carries arbitrary
// JSON, so a one-level copy would still let a caller mutate the store through a
// nested map or slice.
func cloneMetadata(value interface{}) interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		clone := make(map[string]interface{}, len(typed))
		for key, nested := range typed {
			clone[key] = cloneMetadata(nested)
		}
		return clone
	case []interface{}:
		clone := make([]interface{}, len(typed))
		for index, nested := range typed {
			clone[index] = cloneMetadata(nested)
		}
		return clone
	case []string:
		return append([]string(nil), typed...)
	case json.RawMessage:
		return append(json.RawMessage(nil), typed...)
	case []byte:
		return append([]byte(nil), typed...)
	default:
		// Scalars and time values are immutable, so sharing them is safe.
		return value
	}
}

// listLocked filters the stored objects. The caller must hold the read lock.
//
// Search used to hold the read lock and then call List, which took it again. Go's
// sync.RWMutex documents that this is unsafe: a writer blocked between the two
// acquisitions also blocks the second one, which the first never releases. That
// deadlocked the entire store permanently, reachable from the UI search box and
// from the agent's sphere_search tool.
func (s *ObjectStore) listLocked(filterType ObjectType, filterDesktop VirtualDesktop, filterTag string) []*SphereObject {
	result := make([]*SphereObject, 0, len(s.objects))
	for _, obj := range s.objects {
		// Deleted objects are retained but not listed. Every caller of List is drawing a
		// working surface, and a withdrawn object appearing there is the tombstone leaking
		// into the UI. Restore and audit use GetIncludingDeleted, which is deliberate.
		if obj.DeletedAt != nil {
			continue
		}
		if filterType != "" && obj.Type != filterType {
			continue
		}
		if filterDesktop != "" && obj.Desktop != "" && obj.Desktop != filterDesktop {
			continue
		}
		if filterTag != "" {
			matched := false
			for _, tag := range obj.Tags {
				if strings.EqualFold(tag, filterTag) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		result = append(result, cloneSphereObject(obj))
	}
	return result
}

// List returns all objects optionally filtered by type, desktop, or tag.
func (s *ObjectStore) List(filterType ObjectType, filterDesktop VirtualDesktop, filterTag string) []*SphereObject {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listLocked(filterType, filterDesktop, filterTag)
}

// Search performs a case-insensitive search across title, summary, and tags.
func (s *ObjectStore) Search(query string, limit int) []*SphereObject {
	s.mu.RLock()
	defer s.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		// An empty query lists everything. This must call the locked helper, not
		// List: acquiring the read lock twice is what deadlocked the store.
		return s.listLocked("", "", "")
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}

	result := make([]*SphereObject, 0, limit)
	for _, obj := range s.objects {
		// A deleted object must not surface in search either, or a withdrawn document
		// reappears the moment somebody types a word it contained.
		if obj.DeletedAt != nil {
			continue
		}
		if len(result) >= limit {
			break
		}
		titleMatch := strings.Contains(strings.ToLower(obj.Title), q)
		summaryMatch := strings.Contains(strings.ToLower(obj.Summary), q)
		tagMatch := false
		for _, tag := range obj.Tags {
			if strings.Contains(strings.ToLower(tag), q) {
				tagMatch = true
				break
			}
		}

		if titleMatch || summaryMatch || tagMatch {
			result = append(result, cloneSphereObject(obj))
		}
	}
	return result
}

// GetWorkspaceState returns the current desktop layout state.
func (s *ObjectStore) GetWorkspaceState() DesktopWorkspaceState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

// SaveWorkspaceState updates the current desktop layout state.
func (s *ObjectStore) SaveWorkspaceState(state DesktopWorkspaceState) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if state.Windows == nil {
		state.Windows = make(map[string]DesktopWindowState)
	}
	if state.ActiveDesktop == "" {
		state.ActiveDesktop = DesktopPersonal
	}
	s.state = state
	return s.saveStateAtomic()
}
