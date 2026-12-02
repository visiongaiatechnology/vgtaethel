package handlers

// HTTP contract for the Sphere relations API (SPH-034). The engine semantics — idempotent
// duplicates, tombstones, dangling-edge refusal, type guard — are tested in
// sphere/relations/relations_engine_test.go; here the wire contract is pinned.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go-aethel/sphere"
)

func createRelationTestDocument(t *testing.T, title string) *sphere.DocumentObject {
	t.Helper()
	document, err := globalDocEng.CreateDocument(title, "<p>Inhalt</p>", "OPERATOR")
	if err != nil {
		t.Fatalf("CreateDocument: %v", err)
	}
	return document
}

func postRelation(t *testing.T, payload map[string]interface{}) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal relation payload: %v", err)
	}
	recorder := httptest.NewRecorder()
	HandleSphereRelations(recorder, httptest.NewRequest(http.MethodPost, "/v1/sphere/relations", strings.NewReader(string(body))))
	return recorder
}

func TestSphereRelationsRoundTrip(t *testing.T) {
	initTestSphereEnv(t)
	from := createRelationTestDocument(t, "Behauptung")
	to := createRelationTestDocument(t, "Evidenzsammlung")

	recorder := postRelation(t, map[string]interface{}{
		"from_id":      from.ID,
		"to_id":        to.ID,
		"type":         "supports",
		"provenance":   "operator",
		"evidence_ids": []string{to.ID},
		"confidence":   "MEDIUM",
		"note":         "Die Sammlung belegt die Behauptung.",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST relation returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var created struct {
		Relation sphere.RelationObject `json:"relation"`
		Status   string                `json:"status"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created relation: %v", err)
	}
	if created.Status != "stored" || created.Relation.ID == "" {
		t.Fatalf("unexpected create response: %s", recorder.Body.String())
	}

	listRecorder := httptest.NewRecorder()
	HandleSphereRelations(listRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/relations?object="+from.ID, nil))
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("GET relations returned %d: %s", listRecorder.Code, listRecorder.Body.String())
	}
	var listed struct {
		Relations []sphere.RelationObject `json:"relations"`
		Count     int                     `json:"count"`
	}
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listed.Count != 1 || len(listed.Relations) != 1 {
		t.Fatalf("object filter returned %d relations, want 1: %s", listed.Count, listRecorder.Body.String())
	}
	if listed.Relations[0].Type != "supports" || listed.Relations[0].Confidence != "MEDIUM" {
		t.Fatalf("relation fields did not round-trip: %+v", listed.Relations[0])
	}

	deleteRecorder := httptest.NewRecorder()
	HandleSphereRelations(deleteRecorder, httptest.NewRequest(http.MethodDelete, "/v1/sphere/relations?id="+created.Relation.ID, nil))
	if deleteRecorder.Code != http.StatusOK {
		t.Fatalf("DELETE relation returned %d: %s", deleteRecorder.Code, deleteRecorder.Body.String())
	}
	afterRecorder := httptest.NewRecorder()
	HandleSphereRelations(afterRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/relations?from="+from.ID, nil))
	var after struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(afterRecorder.Body.Bytes(), &after)
	if after.Count != 0 {
		t.Fatalf("deleted relation still listed: %s", afterRecorder.Body.String())
	}
}

func TestSphereRelationsRejectsInvalidRequests(t *testing.T) {
	initTestSphereEnv(t)
	document := createRelationTestDocument(t, "Nur ein Dokument")
	other := createRelationTestDocument(t, "Zweites Dokument")

	cases := []struct {
		name    string
		payload map[string]interface{}
	}{
		{"self edge", map[string]interface{}{"from_id": document.ID, "to_id": document.ID, "type": "supports"}},
		{"unknown type", map[string]interface{}{"from_id": document.ID, "to_id": other.ID, "type": "because"}},
		{"dangling target", map[string]interface{}{"from_id": document.ID, "to_id": "DOC-DOES-NOT-EXIST", "type": "supports"}},
		{"unknown field", map[string]interface{}{"from_id": document.ID, "to_id": other.ID, "type": "supports", "unexpected": true}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := postRelation(t, testCase.payload)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("%s returned %d, want 400: %s", testCase.name, recorder.Code, recorder.Body.String())
			}
		})
	}

	malformed := httptest.NewRecorder()
	HandleSphereRelations(malformed, httptest.NewRequest(http.MethodPost, "/v1/sphere/relations", strings.NewReader(`{"from_id":`)))
	if malformed.Code != http.StatusBadRequest {
		t.Fatalf("malformed payload returned %d, want 400", malformed.Code)
	}

	missingID := httptest.NewRecorder()
	HandleSphereRelations(missingID, httptest.NewRequest(http.MethodDelete, "/v1/sphere/relations", nil))
	if missingID.Code != http.StatusBadRequest {
		t.Fatalf("DELETE without id returned %d, want 400", missingID.Code)
	}

	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		recorder := httptest.NewRecorder()
		HandleSphereRelations(recorder, httptest.NewRequest(method, "/v1/sphere/relations", nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s returned %d, want 405", method, recorder.Code)
		}
	}
}
