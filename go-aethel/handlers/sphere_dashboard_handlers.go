// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_dashboard_handlers.go
// Purpose: The dashboard endpoint — one aggregated ViewModel instead of six browser fetches.
//
// The source adapters below are the only place that knows where a dashboard number comes
// from. They read the same engines, agent run store and provider helpers the individual
// endpoints use; the aggregation and the honest empty/error states live in sphere/dashboard
// and are unit-tested with fake sources.

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go-aethel/skills"
	"go-aethel/sphere/dashboard"
)

// dashboardServiceFactory is replaceable in tests. Production builds the live adapters.
var dashboardServiceFactory = func(ctx context.Context) *dashboard.Service {
	return buildDashboardService(ctx)
}

// HandleSphereDashboard serves the aggregated personal-operations view.
func HandleSphereDashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	city := strings.TrimSpace(r.URL.Query().Get("city"))
	snapshot := dashboardServiceFactory(r.Context()).Snapshot(city)
	_ = json.NewEncoder(w).Encode(snapshot)
}

func buildDashboardService(ctx context.Context) *dashboard.Service {
	return dashboard.NewService(dashboard.Sources{
		Travel:   dashboardTravelSource,
		Plans:    dashboardPlanSource,
		Research: dashboardResearchSource,
		Runs:     dashboardRunsSource,
		Markets: func() (dashboard.SourceResult, error) {
			return dashboardMarketSource(ctx)
		},
		Weather: dashboardWeatherSource,
	})
}

func dashboardTravelSource() (dashboard.SourceResult, error) {
	if globalTravelEng == nil {
		return dashboard.SourceResult{}, errors.New("travel engine is not initialised")
	}
	trips, err := globalTravelEng.ListTrips()
	if err != nil {
		return dashboard.SourceResult{}, fmt.Errorf("trips: %w", err)
	}
	if len(trips) == 0 {
		return dashboard.SourceResult{
			Value:  "Keine Reise erfasst",
			Detail: "Lege unter Travel eine Reise an.",
			Empty:  true,
		}, nil
	}
	chosen := trips[0]
	for _, trip := range trips[1:] {
		if trip.UpdatedAt.After(chosen.UpdatedAt) {
			chosen = trip
		}
	}
	parts := make([]string, 0, 3)
	if chosen.Destination != "" {
		parts = append(parts, chosen.Destination)
	}
	if chosen.DurationDays > 0 {
		parts = append(parts, fmt.Sprintf("%d Tage", chosen.DurationDays))
	}
	if chosen.BudgetTotalEUR > 0 {
		parts = append(parts, fmt.Sprintf("Budget %.0f €", chosen.BudgetTotalEUR))
	}
	return dashboard.SourceResult{
		Value:    chosen.Title,
		Detail:   strings.Join(parts, " · "),
		ObjectID: chosen.ID,
	}, nil
}

func dashboardPlanSource() (dashboard.SourceResult, error) {
	if globalPlanEng == nil {
		return dashboard.SourceResult{}, errors.New("planner engine is not initialised")
	}
	plans, err := globalPlanEng.ListPlans()
	if err != nil {
		return dashboard.SourceResult{}, fmt.Errorf("plans: %w", err)
	}
	if len(plans) == 0 {
		return dashboard.SourceResult{
			Value:  "Kein Plan erfasst",
			Detail: "Lege unter Planner einen Plan an.",
			Empty:  true,
		}, nil
	}
	chosen := plans[0]
	for _, plan := range plans[1:] {
		if plan.UpdatedAt.After(chosen.UpdatedAt) {
			chosen = plan
		}
	}
	completed, total := 0, len(chosen.Milestones)
	for _, milestone := range chosen.Milestones {
		if milestone.Completed {
			completed++
		}
	}
	progress := globalPlanEng.CalculateProgress(chosen)
	detail := "Keine Meilensteine erfasst."
	if total > 0 {
		detail = fmt.Sprintf("%d %% · %d/%d Meilensteinen erledigt", progress, completed, total)
	}
	return dashboard.SourceResult{Value: chosen.Title, Detail: detail, ObjectID: chosen.ID}, nil
}

func dashboardResearchSource() (dashboard.SourceResult, error) {
	if globalResEng == nil {
		return dashboard.SourceResult{}, errors.New("research engine is not initialised")
	}
	projects, err := globalResEng.ListProjects()
	if err != nil {
		return dashboard.SourceResult{}, fmt.Errorf("research: %w", err)
	}
	if len(projects) == 0 {
		return dashboard.SourceResult{
			Value:  "Kein Projekt erfasst",
			Detail: "Lege unter Research ein Projekt an.",
			Empty:  true,
		}, nil
	}
	chosen := projects[0]
	return dashboard.SourceResult{
		Value:    chosen.Title,
		Detail:   fmt.Sprintf("%d Quellen · %s", chosen.ItemCount, chosen.Status),
		ObjectID: chosen.ID,
	}, nil
}

func dashboardRunsSource() (dashboard.SourceResult, error) {
	if state == nil || state.runs == nil {
		return dashboard.SourceResult{}, errors.New("run engine is not initialised")
	}
	runs := state.runs.List()
	if len(runs) == 0 {
		return dashboard.SourceResult{
			Value:  "Keine Runs erfasst",
			Detail: "Starte im Chat einen Auftrag.",
			Empty:  true,
		}, nil
	}
	active := 0
	latest := runs[0]
	for _, run := range runs {
		switch run.Status {
		case "running", "queued", "paused", "waiting_approval":
			active++
		}
		if run.UpdatedAt.After(latest.UpdatedAt) {
			latest = run
		}
	}
	detail := fmt.Sprintf("%d aktiv · Zuletzt: %s", active, latest.Status)
	return dashboard.SourceResult{Value: fmt.Sprintf("%d Runs", len(runs)), Detail: detail, ObjectID: latest.ID}, nil
}

func dashboardMarketSource(ctx context.Context) (dashboard.SourceResult, error) {
	quotes, err := skills.LookupMarketQuotes(ctx, nil)
	if err != nil {
		return dashboard.SourceResult{}, fmt.Errorf("markets: %w", err)
	}
	if len(quotes) == 0 {
		return dashboard.SourceResult{
			Value:  "Keine Kurse verfügbar",
			Detail: "Der Markt-Provider lieferte keine Instrumente.",
			Empty:  true,
		}, nil
	}
	shown := quotes
	if len(shown) > 2 {
		shown = shown[:2]
	}
	parts := make([]string, 0, len(shown))
	sources := make([]string, 0, len(shown))
	var observed string
	for _, quote := range shown {
		parts = append(parts, fmt.Sprintf("%s: %.2f %s", quote.Symbol, quote.Price, quote.Currency))
		if quote.Source != "" {
			sources = append(sources, quote.Source)
		}
		if !quote.ObservedAt.IsZero() {
			observed = quote.ObservedAt.UTC().Format("15:04 UTC")
		}
	}
	detail := strings.Join(sources, ", ")
	if observed != "" {
		detail += " · Stand " + observed
	}
	return dashboard.SourceResult{Value: strings.Join(parts, " · "), Detail: detail}, nil
}

func dashboardWeatherSource(city string) (dashboard.SourceResult, error) {
	city = strings.TrimSpace(city)
	if city == "" {
		// The dashboard does not pick a city for the operator; it says none is chosen.
		return dashboard.SourceResult{
			Value:  "Kein Ort gewählt",
			Detail: "Wähle unter Weather einen Ort.",
			Empty:  true,
		}, nil
	}
	snapshot, err := skills.LookupWeather(city)
	if err != nil {
		return dashboard.SourceResult{}, fmt.Errorf("weather: %w", err)
	}
	detailParts := make([]string, 0, 3)
	if snapshot.Summary != "" {
		detailParts = append(detailParts, snapshot.Summary)
	}
	if snapshot.WindSpeed > 0 {
		detailParts = append(detailParts, fmt.Sprintf("Wind %.1f km/h", snapshot.WindSpeed))
	}
	if snapshot.ObservedAt != "" {
		detailParts = append(detailParts, "Stand "+snapshot.ObservedAt)
	}
	return dashboard.SourceResult{
		Value:  fmt.Sprintf("%.1f °C", snapshot.Temperature),
		Detail: strings.Join(detailParts, " · "),
	}, nil
}
