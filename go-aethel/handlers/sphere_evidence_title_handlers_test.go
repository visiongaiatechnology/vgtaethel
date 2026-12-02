package handlers

// The Writer evidence picker edits evidence titles through the existing document update route
// (GET /v1/sphere/documents?id= then PUT /v1/sphere/documents). This pins the contract that
// route has to keep: the stored DocumentObject title and the SphereObject title stay in step,
// so a rename is visible in both the document view and the relation panels, and the document
// body/version list survive the write.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go-aethel/sphere"
)

func TestDocumentUpdateRouteKeepsSphereAndDocumentTitlesInStep(t *testing.T) {
	initTestSphereEnv(t)
	document := createRelationTestDocument(t, "Alter Belegtitel")

	loadRecorder := httptest.NewRecorder()
	HandleSphereDocuments(loadRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/documents?id="+document.ID, nil))
	if loadRecorder.Code != http.StatusOK {
		t.Fatalf("document load returned %d: %s", loadRecorder.Code, loadRecorder.Body.String())
	}
	var loaded sphere.DocumentObject
	if err := json.Unmarshal(loadRecorder.Body.Bytes(), &loaded); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if loaded.Title != "Alter Belegtitel" {
		t.Fatalf("loaded title = %q", loaded.Title)
	}

	loaded.Title = "Neuer Belegtitel"
	body, err := json.Marshal(loaded)
	if err != nil {
		t.Fatalf("marshal document: %v", err)
	}
	saveRecorder := httptest.NewRecorder()
	HandleSphereDocuments(saveRecorder, httptest.NewRequest(http.MethodPut, "/v1/sphere/documents", strings.NewReader(string(body))))
	if saveRecorder.Code != http.StatusOK {
		t.Fatalf("document update returned %d: %s", saveRecorder.Code, saveRecorder.Body.String())
	}

	// The route the evidence picker reads: the DocumentObject title.
	reloadRecorder := httptest.NewRecorder()
	HandleSphereDocuments(reloadRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/documents?id="+document.ID, nil))
	var reloaded sphere.DocumentObject
	if err := json.Unmarshal(reloadRecorder.Body.Bytes(), &reloaded); err != nil {
		t.Fatalf("decode reloaded document: %v", err)
	}
	if reloaded.Title != "Neuer Belegtitel" {
		t.Fatalf("document title after update = %q", reloaded.Title)
	}
	if reloaded.ContentHTML == "" {
		t.Fatal("the document body was lost by the title update")
	}

	// The Writer relation panel resolves evidence through the object lookup, which serves the
	// SphereObject title; it must carry the same new value.
	object, exists := globalSphereSvc.GetStore().Get(document.ID)
	if !exists || object == nil {
		t.Fatal("document object disappeared after the title update")
	}
	if object.Title != "Neuer Belegtitel" {
		t.Fatalf("Sphere object title after update = %q, want the document title", object.Title)
	}
}

func TestDocumentUpdateRouteRefusesAnEmptyTitle(t *testing.T) {
	initTestSphereEnv(t)
	document := createRelationTestDocument(t, "Titel bleibt")

	document.Title = "   "
	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal document: %v", err)
	}
	recorder := httptest.NewRecorder()
	HandleSphereDocuments(recorder, httptest.NewRequest(http.MethodPut, "/v1/sphere/documents", strings.NewReader(string(body))))
	if recorder.Code == http.StatusOK {
		t.Fatalf("an empty document title was accepted: %s", recorder.Body.String())
	}

	stored, exists := globalSphereSvc.GetStore().Get(document.ID)
	if !exists || stored.Title != "Titel bleibt" {
		t.Fatalf("a refused rename changed the stored title: %+v", stored)
	}
}
