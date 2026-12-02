package handlers

// HTTP contract for the aggregated dashboard ViewModel (SPH-052). The aggregation logic is
// tested with fake sources in sphere/dashboard; here the handler and the city pass-through
// are pinned.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"go-aethel/sphere/dashboard"
)

func TestSphereDashboardAggregatesSources(t *testing.T) {
	previous := dashboardServiceFactory
	t.Cleanup(func() { dashboardServiceFactory = previous })

	weatherCity := ""
	dashboardServiceFactory = func(context.Context) *dashboard.Service {
		return dashboard.NewService(dashboard.Sources{
			Travel: func() (dashboard.SourceResult, error) {
				return dashboard.SourceResult{Value: "Bilbao", Detail: "9 Tage", ObjectID: "TRIP-1"}, nil
			},
			Plans: func() (dashboard.SourceResult, error) {
				return dashboard.SourceResult{Value: "Kein Plan erfasst", Detail: "Lege einen Plan an.", Empty: true}, nil
			},
			Research: func() (dashboard.SourceResult, error) {
				return dashboard.SourceResult{}, errors.New("research store unavailable")
			},
			Runs: func() (dashboard.SourceResult, error) {
				return dashboard.SourceResult{Value: "2 Runs", Detail: "1 aktiv"}, nil
			},
			Markets: func() (dashboard.SourceResult, error) {
				return dashboard.SourceResult{Value: "BTC: 61.234,50 USD", Detail: "coingecko"}, nil
			},
			Weather: func(city string) (dashboard.SourceResult, error) {
				weatherCity = city
				return dashboard.SourceResult{Value: "14.2 °C", Detail: "Bewölkt"}, nil
			},
		})
	}

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/sphere/dashboard?city=Bilbao", nil)
	HandleSphereDashboard(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("dashboard returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var snapshot dashboard.Snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if snapshot.City != "Bilbao" || weatherCity != "Bilbao" {
		t.Fatalf("city was not passed to the weather source: city=%q weather=%q", snapshot.City, weatherCity)
	}
	if snapshot.Summary.Total != 6 || snapshot.Summary.OK != 4 || snapshot.Summary.Empty != 1 || snapshot.Summary.Error != 1 {
		t.Fatalf("summary counts are wrong: %+v", snapshot.Summary)
	}
	byID := make(map[string]dashboard.Widget)
	for _, widget := range snapshot.Widgets {
		byID[widget.ID] = widget
	}
	if byID["research"].Status != dashboard.StatusError || byID["planner"].Status != dashboard.StatusEmpty {
		t.Fatalf("mixed states did not survive the wire: research=%+v planner=%+v", byID["research"], byID["planner"])
	}
	if byID["travel"].AppID != "travel" {
		t.Fatalf("widget lost its quick-action app id: %+v", byID["travel"])
	}
	if byID["travel"].ObjectID != "TRIP-1" {
		t.Fatalf("widget lost its entity deep-link id: %+v", byID["travel"])
	}
	if byID["planner"].ObjectID != "" {
		t.Fatalf("an empty widget gained an entity id: %+v", byID["planner"])
	}

	postRecorder := httptest.NewRecorder()
	HandleSphereDashboard(postRecorder, httptest.NewRequest(http.MethodPost, "/v1/sphere/dashboard", nil))
	if postRecorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST returned %d, want 405", postRecorder.Code)
	}
}
