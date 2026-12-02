package sphere

// STATUS: DIAMANT VGT SUPREME
//
// SPHERE FOUNDATION CONTRACTS — SPH-031, SPH-032, SPH-033, SPH-037
//
// Four guarantees every app above this store relies on:
//
//  1. An identifier is unique. Two objects created in the same millisecond must not
//     receive the same ID, because Put is an upsert and a collision is a silent overwrite.
//  2. A record states the schema it was written with, so a later format change can find
//     the objects that predate it.
//  3. A write can carry the revision it expects, so a concurrent edit is refused instead
//     of silently discarded.
//  4. A deletion is reversible and leaves a tombstone, so a mistake is recoverable and a
//     reference can still be resolved.
//
// Each test below encodes the failure it prevents, not the function it calls.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newFoundationStore(t *testing.T) *ObjectStore {
	t.Helper()
	store, err := NewObjectStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	return store
}

func foundationObject(id, title string) *SphereObject {
	return &SphereObject{
		ID:    id,
		Type:  TypeDocument,
		Title: title,
		Data:  json.RawMessage(`{"body":"x"}`),
	}
}

// TestIdentifiersDoNotCollideWithinOneMillisecond covers the defect directly.
//
// The previous suffix was UnixNano() % 1000000, which repeats every millisecond. Because
// Put is an upsert with no duplicate rejection, two objects minted in the same millisecond
// received identical IDs and the second silently replaced the first.
func TestIdentifiersDoNotCollideWithinOneMillisecond(t *testing.T) {
	// Generate as fast as possible so the whole batch lands inside a few milliseconds.
	seen := make(map[string]bool, 20000)
	for index := 0; index < 20000; index++ {
		id := GenerateID("DOC")
		if seen[id] {
			t.Fatalf("duplicate identifier after %d generations: %s", index, id)
		}
		seen[id] = true
	}
}

// TestIdentifierKeepsItsReadablePrefix covers the property worth preserving: the ID stays
// legible and roughly sortable, which is why the timestamp was there in the first place.
//
// The suffix length is deliberately not asserted. Pinning it here would make this test a
// second place that knows how an ID is built, and it would then fail on a change that
// breaks nothing — which is exactly what happened when the suffix moved from hex to
// rand.Text. What matters is that a type prefix and a time component are present.
func TestIdentifierKeepsItsReadablePrefix(t *testing.T) {
	id := GenerateID("trip")
	if !strings.HasPrefix(id, "TRIP-") {
		t.Fatalf("identifier does not lead with its type: %q", id)
	}
	parts := strings.Split(id, "-")
	// TRIP, YYYYMMDD, HHMMSS, suffix
	if len(parts) != 4 {
		t.Fatalf("identifier does not have four parts: %q", id)
	}
	if len(parts[1]) != 8 || len(parts[2]) != 6 {
		t.Errorf("the time component is malformed: %q", id)
	}
	if len(parts[3]) < 8 {
		t.Errorf("the varying suffix is too short to carry uniqueness: %q", id)
	}
}

// TestIdentifierIsNotDerivedFromTheClock covers the root cause of the original defect.
//
// The old suffix was UnixNano() % 1000000 — a function of the clock, repeating every
// millisecond. This asserts the property that made it wrong: consecutive identifiers must
// differ in their varying part, not merely in their timestamp.
func TestIdentifierIsNotDerivedFromTheClock(t *testing.T) {
	first := GenerateID("OBJ")
	second := GenerateID("OBJ")
	if first == second {
		t.Fatalf("two identifiers minted back to back are identical: %q", first)
	}
	firstSuffix := first[strings.LastIndex(first, "-")+1:]
	secondSuffix := second[strings.LastIndex(second, "-")+1:]
	if firstSuffix == secondSuffix {
		t.Errorf("identifiers share their varying suffix: %q and %q", first, second)
	}
}

// TestStoredObjectsCarryTheirSchemaVersion covers SPH-031. Without it a later format
// change cannot tell which records predate the change.
func TestStoredObjectsCarryTheirSchemaVersion(t *testing.T) {
	store := newFoundationStore(t)
	object := foundationObject("DOC-1", "Titel")
	if err := store.Put(object); err != nil {
		t.Fatalf("put: %v", err)
	}
	stored, ok := store.Get("DOC-1")
	if !ok {
		t.Fatal("object was not stored")
	}
	if stored.SchemaVersion != SphereObjectSchemaVersion {
		t.Errorf("stored object carries schema version %d, want %d", stored.SchemaVersion, SphereObjectSchemaVersion)
	}
}

// TestLegacyObjectWithoutSchemaVersionStillLoads covers SPH-040's precondition.
//
// Objects written before the field existed have no schema_version. They must load and be
// readable rather than being rejected, and they must be identifiable as legacy so a
// migration can find them.
func TestLegacyObjectWithoutSchemaVersionStillLoads(t *testing.T) {
	store := newFoundationStore(t)
	// Serialise the way the previous version did: no schema_version key at all, and no
	// deleted_at either. This is the shape of a real file written before the fields existed.
	raw, err := json.Marshal([]map[string]interface{}{{
		"id":         "DOC-OLD",
		"type":       string(TypeDocument),
		"title":      "Altes Dokument",
		"data":       json.RawMessage(`{"body":"alt"}`),
		"created_at": time.Now().UTC(),
		"updated_at": time.Now().UTC(),
		"version":    1,
	}})
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(store.baseDir, "sphere_objects.json"), raw, 0o600); err != nil {
		t.Fatalf("seed legacy file: %v", err)
	}
	reloaded, err := NewObjectStore(store.baseDir)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}

	loaded, ok := reloaded.Get("DOC-OLD")
	if !ok {
		t.Fatal("a legacy object without schema_version was not readable")
	}
	if loaded.SchemaVersion != 0 {
		t.Errorf("legacy object was silently stamped with %d, so a migration cannot find it", loaded.SchemaVersion)
	}
	if loaded.Title != "Altes Dokument" {
		t.Errorf("legacy object lost its content: %q", loaded.Title)
	}
}

// TestStaleWriteIsRefusedNotSilentlyDiscarded covers SPH-033.
//
// The two writers here are an operator typing and an agent acting on the same object. Both
// are normal; the second must be told it lost the race rather than quietly winning it.
func TestStaleWriteIsRefusedNotSilentlyDiscarded(t *testing.T) {
	store := newFoundationStore(t)
	if err := store.Put(foundationObject("DOC-1", "Fassung eins")); err != nil {
		t.Fatalf("put: %v", err)
	}

	first, _ := store.Get("DOC-1")
	// The agent reads revision 1, the operator writes, the agent then writes against 1.
	operator := foundationObject("DOC-1", "Fassung zwei")
	if err := store.Put(operator); err != nil {
		t.Fatalf("operator write: %v", err)
	}

	agent := foundationObject("DOC-1", "Fassung des Agenten")
	err := store.PutIfRevision(agent, first.Version)
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("a stale write was accepted: %v", err)
	}

	// The operator's work must still be there, and the refused write must not have landed.
	current, _ := store.Get("DOC-1")
	if current.Title != "Fassung zwei" {
		t.Errorf("the refused write overwrote the stored object: %q", current.Title)
	}
}

// TestCurrentRevisionIsAccepted covers the other half: the guard must not block a writer
// who is up to date, or it becomes an obstacle rather than a protection.
func TestCurrentRevisionIsAccepted(t *testing.T) {
	store := newFoundationStore(t)
	if err := store.Put(foundationObject("DOC-1", "Eins")); err != nil {
		t.Fatalf("put: %v", err)
	}
	current, _ := store.Get("DOC-1")

	if err := store.PutIfRevision(foundationObject("DOC-1", "Zwei"), current.Version); err != nil {
		t.Fatalf("a write against the current revision was refused: %v", err)
	}
	after, _ := store.Get("DOC-1")
	if after.Title != "Zwei" {
		t.Errorf("the accepted write did not land: %q", after.Title)
	}
	if after.Version != current.Version+1 {
		t.Errorf("revision did not advance: %d -> %d", current.Version, after.Version)
	}
}

// TestExpectedRevisionOnAMissingObjectIsRefused covers the case a caller cannot tell from
// a conflict: asking to overwrite revision 3 of something that does not exist means the
// caller's view of the store is wrong, and creating it silently would hide that.
func TestExpectedRevisionOnAMissingObjectIsRefused(t *testing.T) {
	store := newFoundationStore(t)
	err := store.PutIfRevision(foundationObject("DOC-GONE", "Neu"), 3)
	if !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("a revisioned write to a missing object was accepted: %v", err)
	}
	if _, ok := store.Get("DOC-GONE"); ok {
		t.Error("the refused write created the object anyway")
	}
}

// TestDeleteIsReversibleAndLeavesATombstone covers SPH-037.
func TestDeleteIsReversibleAndLeavesATombstone(t *testing.T) {
	store := newFoundationStore(t)
	if err := store.Put(foundationObject("DOC-1", "Bericht")); err != nil {
		t.Fatalf("put: %v", err)
	}

	removed, err := store.Delete("DOC-1")
	if err != nil || !removed {
		t.Fatalf("delete: removed=%v err=%v", removed, err)
	}

	// Absent from every working surface.
	if _, ok := store.Get("DOC-1"); ok {
		t.Error("a deleted object is still returned by Get")
	}
	if listed := store.List("", "", ""); len(listed) != 0 {
		t.Errorf("a deleted object is still listed: %d entries", len(listed))
	}
	if found := store.Search("Bericht", 10); len(found) != 0 {
		t.Errorf("a deleted object is still searchable: %d hits", len(found))
	}

	// But resolvable for audit and restore.
	tombstoned, ok := store.GetIncludingDeleted("DOC-1")
	if !ok {
		t.Fatal("a deleted object cannot be resolved at all, so it cannot be restored or audited")
	}
	if tombstoned.DeletedAt == nil {
		t.Error("the deleted object carries no tombstone")
	}

	// And the undo works.
	restored, err := store.Restore("DOC-1")
	if err != nil || !restored {
		t.Fatalf("restore: restored=%v err=%v", restored, err)
	}
	back, ok := store.Get("DOC-1")
	if !ok {
		t.Fatal("a restored object is still absent")
	}
	if back.DeletedAt != nil {
		t.Error("a restored object still carries its tombstone")
	}
	if back.Title != "Bericht" {
		t.Errorf("restore lost the content: %q", back.Title)
	}
}

// TestRestoreIsIdempotentAndReportsNoWork covers the callers that click twice.
func TestRestoreIsIdempotentAndReportsNoWork(t *testing.T) {
	store := newFoundationStore(t)
	if err := store.Put(foundationObject("DOC-1", "x")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if changed, err := store.Restore("DOC-1"); err != nil || changed {
		t.Errorf("restoring a live object reported work: changed=%v err=%v", changed, err)
	}
	if _, err := store.Delete("DOC-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if changed, err := store.Delete("DOC-1"); err != nil || changed {
		t.Errorf("deleting twice reported work the second time: changed=%v err=%v", changed, err)
	}
}

// TestPurgeRequiresADeletionFirst covers the safety property that matters: one wrong call
// must not be able to destroy live data.
func TestPurgeRequiresADeletionFirst(t *testing.T) {
	store := newFoundationStore(t)
	if err := store.Put(foundationObject("DOC-1", "Lebe")); err != nil {
		t.Fatalf("put: %v", err)
	}

	if purged, err := store.Purge("DOC-1"); err != nil || purged {
		t.Fatalf("purge destroyed a live object: purged=%v err=%v", purged, err)
	}
	if _, ok := store.Get("DOC-1"); !ok {
		t.Fatal("the live object did not survive a refused purge")
	}

	if _, err := store.Delete("DOC-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	purged, err := store.Purge("DOC-1")
	if err != nil || !purged {
		t.Fatalf("purge did not remove a deleted object: purged=%v err=%v", purged, err)
	}
	if _, ok := store.GetIncludingDeleted("DOC-1"); ok {
		t.Error("a purged object is still present")
	}
}

// TestAWriteDoesNotResurrectADeletedObject covers the quiet failure: an unrelated update
// arriving after a delete would otherwise bring the object back to every listing.
func TestAWriteDoesNotResurrectADeletedObject(t *testing.T) {
	store := newFoundationStore(t)
	if err := store.Put(foundationObject("DOC-1", "x")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := store.Delete("DOC-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	update := foundationObject("DOC-1", "nach dem Loeschen")
	if err := store.Put(update); err != nil {
		t.Fatalf("put after delete: %v", err)
	}
	if _, ok := store.Get("DOC-1"); ok {
		t.Error("a write to a deleted object resurrected it")
	}
	still, ok := store.GetIncludingDeleted("DOC-1")
	if !ok || still.DeletedAt == nil {
		t.Error("the tombstone was lost by a later write")
	}
}

// TestDeletionAndRevisionSurviveAReload covers persistence: a tombstone the process forgets
// on restart is not a tombstone.
func TestDeletionAndRevisionSurviveAReload(t *testing.T) {
	dir := t.TempDir()
	store, err := NewObjectStore(dir)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if err := store.Put(foundationObject("DOC-1", "bleibt geloescht")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := store.Put(foundationObject("DOC-2", "bleibt")); err != nil {
		t.Fatalf("put: %v", err)
	}
	if _, err := store.Delete("DOC-1"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	before, _ := store.Get("DOC-2")

	reloaded, err := NewObjectStore(dir)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := reloaded.Get("DOC-1"); ok {
		t.Error("the tombstone did not survive a reload")
	}
	if _, ok := reloaded.GetIncludingDeleted("DOC-1"); !ok {
		t.Error("the deleted object was lost entirely on reload")
	}
	after, ok := reloaded.Get("DOC-2")
	if !ok {
		t.Fatal("the live object did not survive a reload")
	}
	if after.Version != before.Version {
		t.Errorf("revision changed across a reload: %d -> %d", before.Version, after.Version)
	}
	if after.SchemaVersion != SphereObjectSchemaVersion {
		t.Errorf("schema version changed across a reload: %d", after.SchemaVersion)
	}
}

// TestConcurrentWritersCannotBothWinALostUpdate covers the guarantee under contention.
//
// Exactly one of N writers holding the same expected revision may succeed. If more than
// one lands, the guard is decorative.
func TestConcurrentWritersCannotBothWinALostUpdate(t *testing.T) {
	store := newFoundationStore(t)
	if err := store.Put(foundationObject("DOC-1", "Start")); err != nil {
		t.Fatalf("put: %v", err)
	}
	base, _ := store.Get("DOC-1")

	const writers = 8
	var wait sync.WaitGroup
	var mu sync.Mutex
	succeeded := 0
	for index := 0; index < writers; index++ {
		wait.Add(1)
		go func(n int) {
			defer wait.Done()
			object := foundationObject("DOC-1", fmt.Sprintf("Schreiber %d", n))
			if err := store.PutIfRevision(object, base.Version); err == nil {
				mu.Lock()
				succeeded++
				mu.Unlock()
			}
		}(index)
	}
	wait.Wait()

	if succeeded != 1 {
		t.Errorf("%d of %d writers succeeded against one revision, want exactly 1", succeeded, writers)
	}
	final, _ := store.Get("DOC-1")
	if final.Version != base.Version+1 {
		t.Errorf("revision advanced %d times, want 1 (version now %d)", final.Version-base.Version, final.Version)
	}
}
