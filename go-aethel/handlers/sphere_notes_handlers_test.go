package handlers

// HTTP contract for the Scratch Notes route. The persistence and revision behaviour is
// tested in sphere/notes/notes_engine_test.go; here the wire contract and the refusal
// paths are pinned.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go-aethel/sphere/notes"
)

func TestSphereNotesGETBeforeAnySave(t *testing.T) {
	initTestSphereEnv(t)

	recorder := httptest.NewRecorder()
	HandleSphereNotes(recorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/notes", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET notes returned %d: %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `"note":null`) || !strings.Contains(body, `"exists":false`) {
		t.Fatalf("empty notes response should report no note: %s", body)
	}
	// The UI mounts the shared relation/attachment panels from this id before a first save.
	if !strings.Contains(body, `"object_id":"`+notes.ScratchNoteID+`"`) {
		t.Fatalf("empty notes response does not name the scratch object: %s", body)
	}
}

func TestSphereNotesPUTRoundTrip(t *testing.T) {
	initTestSphereEnv(t)

	saveRecorder := httptest.NewRecorder()
	saveRequest := httptest.NewRequest(http.MethodPut, "/v1/sphere/notes", strings.NewReader(`{"content":"Alpha\nBeta","author":"OPERATOR"}`))
	HandleSphereNotes(saveRecorder, saveRequest)
	if saveRecorder.Code != http.StatusOK {
		t.Fatalf("PUT note returned %d: %s", saveRecorder.Code, saveRecorder.Body.String())
	}
	if !strings.Contains(saveRecorder.Body.String(), `"status":"saved"`) {
		t.Fatalf("PUT note did not confirm the save: %s", saveRecorder.Body.String())
	}

	loadRecorder := httptest.NewRecorder()
	HandleSphereNotes(loadRecorder, httptest.NewRequest(http.MethodGet, "/v1/sphere/notes", nil))
	if loadRecorder.Code != http.StatusOK {
		t.Fatalf("GET note returned %d: %s", loadRecorder.Code, loadRecorder.Body.String())
	}
	body := loadRecorder.Body.String()
	if !strings.Contains(body, `"content":"Alpha\nBeta"`) {
		t.Fatalf("stored note did not round-trip: %s", body)
	}
	if !strings.Contains(body, `"exists":true`) {
		t.Fatalf("GET after save still reports no note: %s", body)
	}
}

func TestSphereNotesRejectsInvalidPayloads(t *testing.T) {
	initTestSphereEnv(t)

	cases := []struct {
		name string
		body string
		want int
	}{
		{"malformed json", `{"content":`, http.StatusBadRequest},
		{"unknown field", `{"content":"x","unexpected":true}`, http.StatusBadRequest},
		{"wrong type", `{"content":42}`, http.StatusBadRequest},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			HandleSphereNotes(recorder, httptest.NewRequest(http.MethodPut, "/v1/sphere/notes", strings.NewReader(testCase.body)))
			if recorder.Code != testCase.want {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, testCase.want, recorder.Body.String())
			}
		})
	}

	oversized := `{"content":"` + strings.Repeat("a", maxNotesRequestBody) + `"}`
	recorder := httptest.NewRecorder()
	HandleSphereNotes(recorder, httptest.NewRequest(http.MethodPut, "/v1/sphere/notes", strings.NewReader(oversized)))
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, want 413: %s", recorder.Code, recorder.Body.String())
	}
}

func TestSphereNotesRejectsOtherMethods(t *testing.T) {
	initTestSphereEnv(t)

	for _, method := range []string{http.MethodPost, http.MethodDelete, http.MethodPatch} {
		recorder := httptest.NewRecorder()
		HandleSphereNotes(recorder, httptest.NewRequest(method, "/v1/sphere/notes", nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s returned %d, want 405", method, recorder.Code)
		}
	}
}
