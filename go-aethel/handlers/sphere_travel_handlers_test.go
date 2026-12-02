package handlers

// The trip/Global Watch correlation route is the other place that used to answer a
// missing assessment with a made-up one: it defaulted confidence to "HIGH" and severity
// to "WATCH". These tests pin the refusal and the honest empty fields.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"go-aethel/sphere"
)

func createHandlerTrip(t *testing.T) *sphere.TripObject {
	t.Helper()
	trip := &sphere.TripObject{
		Title:       "Testreise",
		Destination: "Lissabon, Portugal",
		StartDate:   "2027-05-01",
		EndDate:     "2027-05-10",
	}
	created, err := globalTravelEng.CreateTrip(trip)
	if err != nil {
		t.Fatalf("CreateTrip: %v", err)
	}
	return created
}

func postTripImpact(t *testing.T, payload map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	recorder := httptest.NewRecorder()
	HandleSphereTripImpact(recorder, httptest.NewRequest(http.MethodPost, "/v1/sphere/trips/impact", bytes.NewReader(body)))
	return recorder
}

func TestHandleSphereTripImpactRequiresAssessmentInputs(t *testing.T) {
	initTestSphereEnv(t)
	trip := createHandlerTrip(t)

	for _, payload := range []map[string]string{
		{"trip_id": trip.ID, "signal": "Streik"},
		{"trip_id": trip.ID, "region": "Lissabon"},
		{"trip_id": trip.ID, "region": "   ", "signal": "Streik"},
	} {
		recorder := postTripImpact(t, payload)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("payload %v returned %d, want 400", payload, recorder.Code)
		}
	}

	stored, err := globalTravelEng.GetTrip(trip.ID)
	if err != nil {
		t.Fatalf("GetTrip: %v", err)
	}
	if len(stored.GlobalWatchRisks) != 0 {
		t.Fatalf("a refused request still attached %d risks", len(stored.GlobalWatchRisks))
	}
}

func TestHandleSphereTripImpactDoesNotFillMissingAssessment(t *testing.T) {
	initTestSphereEnv(t)
	trip := createHandlerTrip(t)

	recorder := postTripImpact(t, map[string]string{
		"trip_id": trip.ID,
		"region":  "Lissabon",
		"signal":  "Streik im Nahverkehr",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("valid request returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Status  string                    `json:"status"`
		HasRisk bool                      `json:"has_risk"`
		Impact  *sphere.GlobalWatchImpact `json:"impact"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.HasRisk || response.Impact == nil {
		t.Fatalf("valid request produced no impact: %s", recorder.Body.String())
	}
	if response.Impact.Confidence != sphere.ConfidenceUnassessed {
		t.Fatalf("omitted confidence was filled with %q", response.Impact.Confidence)
	}
	if response.Impact.Severity != "" {
		t.Fatalf("omitted severity was filled with %q", response.Impact.Severity)
	}
	if response.Impact.PotentialImpact != "" || response.Impact.SourceCount != 0 {
		t.Fatalf("impact carries invented findings: %+v", response.Impact)
	}
	if response.Impact.AffectedDates != "2027-05-01 – 2027-05-10" {
		t.Fatalf("affected dates = %q, want the trip's factual range", response.Impact.AffectedDates)
	}
}
