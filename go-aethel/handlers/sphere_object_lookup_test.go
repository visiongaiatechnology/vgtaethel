package handlers

// The `?ids=` lookup exists so the relation panels can show counterpart titles without
// receiving whole objects. It must be metadata-only, bounded and tolerant of unknown ids.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSphereObjectIDLookupIsMetadataOnly(t *testing.T) {
	initTestSphereEnv(t)
	first := createRelationTestDocument(t, "Alpha-Dokument")
	second := createRelationTestDocument(t, "Beta-Dokument")

	request := httptest.NewRequest(http.MethodGet, "/v1/sphere/objects?ids="+url.QueryEscape(first.ID+","+second.ID+",OBJ-MISSING"), nil)
	recorder := httptest.NewRecorder()
	HandleSphereObjects(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("id lookup returned %d: %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if strings.Contains(body, `"data"`) {
		t.Fatalf("id lookup exposed object Data: %s", body)
	}
	var payload struct {
		Objects []struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Title   string `json:"title"`
			Summary string `json:"summary"`
		} `json:"objects"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode id lookup: %v", err)
	}
	if payload.Count != 2 || len(payload.Objects) != 2 {
		t.Fatalf("lookup returned %d objects, want 2 (unknown id skipped): %s", payload.Count, body)
	}
	titles := map[string]string{}
	for _, object := range payload.Objects {
		if object.ID == "" || object.Type == "" {
			t.Fatalf("lookup row is incomplete: %+v", object)
		}
		titles[object.ID] = object.Title
	}
	if titles[first.ID] != "Alpha-Dokument" || titles[second.ID] != "Beta-Dokument" {
		t.Fatalf("lookup lost the titles: %+v", titles)
	}
}

func TestSphereObjectIDLookupBoundsAndFallback(t *testing.T) {
	initTestSphereEnv(t)

	ids := make([]string, 0, 21)
	for index := 0; index < 21; index++ {
		ids = append(ids, "OBJ-"+strings.Repeat("x", index%3+1))
	}
	tooMany := httptest.NewRequest(http.MethodGet, "/v1/sphere/objects?ids="+url.QueryEscape(strings.Join(ids, ",")), nil)
	recorder := httptest.NewRecorder()
	HandleSphereObjects(recorder, tooMany)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("21 ids returned %d, want 400", recorder.Code)
	}

	// Without the parameter the endpoint keeps its previous listing contract.
	createRelationTestDocument(t, "Listen-Dokument")
	listRecorder := httptest.NewRecorder()
	HandleSphereObjects(listRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/objects", nil))
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("plain list returned %d: %s", listRecorder.Code, listRecorder.Body.String())
	}
	var listed struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(listRecorder.Body.Bytes(), &listed)
	if listed.Count < 1 {
		t.Fatalf("plain list returned no objects after creating one: %s", listRecorder.Body.String())
	}
}
