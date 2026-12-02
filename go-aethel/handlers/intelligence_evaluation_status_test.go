package handlers

// The AI evaluation endpoint is an optional dependency. Before this guard it answered 500
// "model is not registered" from a fresh/isolated server workspace, which the UI and the
// server-mode E2E correctly flagged as an internal server error (wrong class: nothing is broken,
// no model is configured). The status contract is now 503 + a stable code.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEvaluationUnavailableUsesServiceUnavailable(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeEvaluationFailure(recorder, errors.New("model is not registered"))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("evaluation dependency failure must be 503, got %d", recorder.Code)
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "evaluation_unavailable") {
		t.Errorf("response must carry the stable code evaluation_unavailable, got %s", body)
	}
	if strings.Contains(body, "status\":500") {
		t.Errorf("response must not claim a 500 class: %s", body)
	}
}

func TestEvaluationUnavailableKeepsErrorText(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeEvaluationFailure(recorder, errors.New("provider unreachable"))
	body := recorder.Body.String()
	if !strings.Contains(body, "provider unreachable") {
		t.Errorf("operator-visible error text must survive, got %s", body)
	}
}
