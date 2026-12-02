// STATUS: DIAMANT VGT SUPREME
package sphere

// SPHERE STORE INTEGRITY
//
// The object store backs every Sphere surface: documents, plans, trips, research
// projects, desktop layout and the agent's own sphere_* tools. Two defects were
// found here by inspection and are pinned by these tests.
//
//  1. Search acquired the read lock and then called List, which acquired it again.
//     Go's sync.RWMutex documents that this is unsafe: a writer blocked between the
//     two acquisitions also blocks the second one, which the first never releases.
//     The result is a permanent deadlock of the whole store, reachable from the UI
//     search box and from the agent's sphere_search tool.
//
//  2. Get, List and Search returned shallow copies, so a caller could mutate the
//     stored Tags, Metadata, Data or LinkedIDs without Put — the opposite of what
//     their doc comments promise, and a data race against concurrent readers.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *ObjectStore {
	t.Helper()
	store, err := NewObjectStore(filepath.Join(t.TempDir(), "sphere"))
	if err != nil {
		t.Fatalf("NewObjectStore failed: %v", err)
	}
	return store
}

func putObject(t *testing.T, store *ObjectStore, id, title string) *SphereObject {
	t.Helper()
	object := &SphereObject{
		ID:      id,
		Type:    TypeDocument,
		Title:   title,
		Summary: "Zusammenfassung für " + title,
		Tags:    []string{"alpha", "beta"},
		Data:    json.RawMessage(`{"body":"inhalt"}`),
		Metadata: map[string]interface{}{
			"author": "operator",
		},
		LinkedIDs: []string{"other"},
	}
	if err := store.Put(object); err != nil {
		t.Fatalf("Put(%s) failed: %v", id, err)
	}
	return object
}

// TestSearchWithEmptyQueryDoesNotDeadlock is the regression guard for the
// recursive read lock. Before the fix this test never returned.
func TestSearchWithEmptyQueryDoesNotDeadlock(t *testing.T) {
	store := newTestStore(t)
	putObject(t, store, "obj-1", "Erster Eintrag")

	// A writer must be waiting while the read path runs, otherwise the recursive
	// acquisition happens to succeed and the deadlock stays hidden. The writer is
	// started first and given time to block on the store mutex.
	writerStarted := make(chan struct{})
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		close(writerStarted)
		for index := 0; index < 40; index++ {
			object := &SphereObject{ID: "writer", Type: TypeDocument, Title: "Schreiber", Data: json.RawMessage(`{}`)}
			_ = store.Put(object)
		}
	}()
	<-writerStarted
	time.Sleep(2 * time.Millisecond)

	searchDone := make(chan int, 1)
	go func() {
		searchDone <- len(store.Search("", 0))
	}()

	select {
	case found := <-searchDone:
		if found == 0 {
			t.Fatal("an empty query returned no objects")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Search with an empty query deadlocked behind a waiting writer")
	}
	<-writerDone

	// The same trap exists on the plain read path; make sure a reader and a writer
	// can interleave at all.
	var waitGroup sync.WaitGroup
	for index := 0; index < 8; index++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for attempt := 0; attempt < 25; attempt++ {
				_ = store.List("", "", "")
				_ = store.Search("erster", 5)
			}
		}()
	}
	waitGroup.Wait()
}

// TestSearchResultsAreIndependentCopies guards the documented contract: a caller
// must not be able to change the store through a returned object.
func TestSearchResultsAreIndependentCopies(t *testing.T) {
	store := newTestStore(t)
	putObject(t, store, "obj-1", "Erster Eintrag")

	results := store.Search("erster", 5)
	if len(results) != 1 {
		t.Fatalf("search returned %d objects", len(results))
	}
	results[0].Tags[0] = "MUTATED"
	results[0].LinkedIDs[0] = "MUTATED"
	results[0].Metadata["author"] = "MUTATED"
	results[0].Data[0] = 'X'

	stored, ok := store.Get("obj-1")
	if !ok {
		t.Fatal("the object disappeared")
	}
	if stored.Tags[0] != "alpha" {
		t.Errorf("mutating a search result changed the stored tags: %v", stored.Tags)
	}
	if stored.LinkedIDs[0] != "other" {
		t.Errorf("mutating a search result changed the stored links: %v", stored.LinkedIDs)
	}
	if stored.Metadata["author"] != "operator" {
		t.Errorf("mutating a search result changed the stored metadata: %v", stored.Metadata)
	}
	if !strings.HasPrefix(string(stored.Data), `{"body"`) {
		t.Errorf("mutating a search result changed the stored payload: %s", stored.Data)
	}
}

func TestGetAndListReturnIndependentCopies(t *testing.T) {
	store := newTestStore(t)
	putObject(t, store, "obj-1", "Erster Eintrag")

	got, ok := store.Get("obj-1")
	if !ok {
		t.Fatal("Get failed")
	}
	got.Tags[0] = "MUTATED"
	got.Metadata["author"] = "MUTATED"
	got.Data = json.RawMessage(`{"body":"MUTATED"}`)

	listed := store.List("", "", "")
	if len(listed) != 1 {
		t.Fatalf("List returned %d objects", len(listed))
	}
	listed[0].Tags[0] = "MUTATED-AGAIN"
	listed[0].Metadata["author"] = "MUTATED-AGAIN"

	verify, _ := store.Get("obj-1")
	if verify.Tags[0] != "alpha" {
		t.Errorf("Get returned a shared slice: %v", verify.Tags)
	}
	if verify.Metadata["author"] != "operator" {
		t.Errorf("Get returned a shared map: %v", verify.Metadata)
	}
	if string(verify.Data) != `{"body":"inhalt"}` {
		t.Errorf("Get returned a shared payload: %s", verify.Data)
	}
}

// TestNestedMetadataIsCopied guards the recursive case: metadata carries
// arbitrary JSON, so a one-level copy still lets a caller mutate the store.
func TestNestedMetadataIsCopied(t *testing.T) {
	store := newTestStore(t)
	object := &SphereObject{
		ID: "obj-nested", Type: TypeDocument, Title: "Verschachtelt", Data: json.RawMessage(`{}`),
		Metadata: map[string]interface{}{
			"location": map[string]interface{}{"city": "Berlin", "tags": []interface{}{"a", "b"}},
		},
	}
	if err := store.Put(object); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Get("obj-nested")
	location, ok := got.Metadata["location"].(map[string]interface{})
	if !ok {
		t.Fatalf("nested metadata was not preserved: %T", got.Metadata["location"])
	}
	location["city"] = "MUTATED"
	location["tags"].([]interface{})[0] = "MUTATED"

	verify, _ := store.Get("obj-nested")
	verifyLocation := verify.Metadata["location"].(map[string]interface{})
	if verifyLocation["city"] != "Berlin" {
		t.Errorf("mutating nested metadata changed the store: %v", verifyLocation)
	}
	if verifyLocation["tags"].([]interface{})[0] != "a" {
		t.Errorf("mutating a nested slice changed the store: %v", verifyLocation)
	}
}

func TestPutIncrementsVersionAndPreservesCreation(t *testing.T) {
	store := newTestStore(t)
	first := putObject(t, store, "obj-1", "Erster Eintrag")

	update := &SphereObject{ID: "obj-1", Type: TypeDocument, Title: "Geändert", Data: json.RawMessage(`{}`)}
	if err := store.Put(update); err != nil {
		t.Fatal(err)
	}
	stored, _ := store.Get("obj-1")
	if stored.Version != 2 {
		t.Errorf("version is %d, want 2", stored.Version)
	}
	if !stored.CreatedAt.Equal(first.CreatedAt) {
		t.Error("an update replaced the creation timestamp")
	}
}

func TestPutRejectsInvalidObjectsWithoutStoring(t *testing.T) {
	store := newTestStore(t)
	if err := store.Put(&SphereObject{ID: "", Type: TypeDocument}); err == nil {
		t.Fatal("an object without an id was accepted")
	}
	if err := store.Put(&SphereObject{ID: "x", Type: ""}); err == nil {
		t.Fatal("an object without a type was accepted")
	}
	if err := store.Put(nil); err == nil {
		t.Fatal("a nil object was accepted")
	}
	if objects := store.List("", "", ""); len(objects) != 0 {
		t.Fatalf("a rejected object was stored: %+v", objects)
	}
}

func TestObjectsSurviveAReload(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "sphere")
	store, err := NewObjectStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	putObject(t, store, "obj-1", "Erster Eintrag")

	reloaded, err := NewObjectStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	stored, ok := reloaded.Get("obj-1")
	if !ok {
		t.Fatal("the object did not survive a reload")
	}
	if stored.Title != "Erster Eintrag" || stored.Tags[0] != "alpha" {
		t.Fatalf("the reloaded object lost data: %+v", stored)
	}
}
