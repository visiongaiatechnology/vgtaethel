package main

// Static + contract tests for the travel geographic-correlation batch.
//
// There is no frontend test runner in this repository and headless Chrome is unavailable in
// this sandbox, so the frontend half is asserted on the shipped source: the constants both
// runtimes must agree on, the product strings that state an honest geo state, and the
// coordinate fields the form sends. The Go half is asserted by behaviour (date-only UTC
// semantics, the 720 h cap, JSON backward compatibility). Rendering itself is NOT tested.

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"go-aethel/sphere"
	"go-aethel/sphere/travel"
)

// travelModuleLineLimit is the repository's 500-line rule for frontend modules.
const travelModuleLineLimit = 500

// jsNumberConstant reads `export const NAME = <number>;` from a JavaScript module and
// returns the number. Parsing the source is how a cross-runtime constant is checked without
// a JS runtime in the test.
func jsNumberConstant(t *testing.T, source, name string) float64 {
	t.Helper()
	marker := "export const " + name + " = "
	index := strings.Index(source, marker)
	if index < 0 {
		t.Fatalf("%s is not exported by the module", name)
	}
	rest := source[index+len(marker):]
	end := strings.Index(rest, ";")
	if end < 0 {
		t.Fatalf("%s declaration is not terminated", name)
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(rest[:end]), 64)
	if err != nil {
		t.Fatalf("%s is not a numeric literal: %v", name, err)
	}
	return value
}

func TestTravelGeoConstantsAreIdenticalInBothRuntimes(t *testing.T) {
	geo := readFrontendModule(t, "modules/sphere/apps/travel_geo.js")

	// The Go side is the source of truth for the values; the JS side is the mirror.
	if travel.MaxFeedWindowHours != 720 {
		t.Fatalf("travel.MaxFeedWindowHours = %d, want the documented 720", travel.MaxFeedWindowHours)
	}
	if travel.DefaultFeedWindowHours != 72 {
		t.Fatalf("travel.DefaultFeedWindowHours = %d, want 72", travel.DefaultFeedWindowHours)
	}
	if travel.GeoMatchRadiusKm != 250 {
		t.Fatalf("travel.GeoMatchRadiusKm = %v, want the explicit 250 km radius", travel.GeoMatchRadiusKm)
	}
	pairs := map[string]float64{
		"MAX_FEED_WINDOW_HOURS":     float64(travel.MaxFeedWindowHours),
		"DEFAULT_FEED_WINDOW_HOURS": float64(travel.DefaultFeedWindowHours),
		"GEO_MATCH_RADIUS_KM":       travel.GeoMatchRadiusKm,
	}
	for name, want := range pairs {
		if got := jsNumberConstant(t, geo, name); got != want {
			t.Fatalf("%s in travel_geo.js = %v, Go says %v; the two runtimes diverge", name, got, want)
		}
	}

	risk := readFrontendModule(t, "modules/sphere/apps/travel_risk.js")
	if !strings.Contains(risk, "from './travel_geo.js'") {
		t.Fatal("travel_risk.js does not import the shared geo module")
	}
	// One location, one spelling: the 720 h cap must not be re-declared in the risk module.
	if strings.Contains(risk, "MAX_FEED_WINDOW_HOURS = 720") {
		t.Fatal("travel_risk.js re-declares the 720 h cap instead of importing it")
	}
	if strings.Contains(risk, "const MAX_FEED_WINDOW_HOURS") {
		t.Fatal("travel_risk.js declares the feed-window cap locally; travel_geo.js owns it")
	}
}

func TestTravelFormCollectsValidatedOptionalCoordinates(t *testing.T) {
	travelJS := readFrontendModule(t, "modules/sphere/apps/travel.js")
	for _, required := range []string{
		"trip-input-lat",
		"trip-input-lon",
		"validateCoordinatePair",
		"coordinates.latitude",
		"coordinates.longitude",
		"payload.latitude",
		"payload.longitude",
		"BREITE -90..90",
		"LÄNGE -180..180",
		// A failed create must be visible, not silently discarded.
		"REISE NICHT GESPEICHERT",
		// The panel that states the geo state is mounted on the detail view.
		"renderTripGeoPanel(activeTrip",
	} {
		if !strings.Contains(travelJS, required) {
			t.Fatalf("travel.js has no coordinate form path (%q missing)", required)
		}
	}
	// Coordinates are optional: an old trip or a new trip without them must not fail the
	// create request, so the payload is extended only when a pair was entered.
	if !strings.Contains(travelJS, "if (!coordinates.empty)") {
		t.Fatal("travel.js sends coordinates unconditionally; old trips would break")
	}
}

func TestTravelUIStatesNoGeoCorrelationInsteadOfInventingOne(t *testing.T) {
	geo := readFrontendModule(t, "modules/sphere/apps/travel_geo.js")
	for _, required := range []string{
		"KEINE GEO-KORRELATION",
		// Both sides must be read through explicit states, not through a fallback guess.
		"readTripCoordinates",
		"readEventCoordinates",
		"has_geo !== true",
		"MISSING_TRIP_COORDINATES",
		"MISSING_EVENT_COORDINATES",
		"WITHIN_RADIUS",
		"OUTSIDE_RADIUS",
		"GEO_MATCH_RADIUS_KM",
		"validateCoordinatePair",
		// The server is re-read after a save; a dropped coordinate is reported, not assumed.
		"KOORDINATEN NICHT GESPEICHERT",
	} {
		if !strings.Contains(geo, required) {
			t.Fatalf("travel_geo.js is missing %q", required)
		}
	}

	risk := readFrontendModule(t, "modules/sphere/apps/travel_risk.js")
	for _, required := range []string{
		"KEINE GEO-KORRELATION",
		"readTripCoordinates(trip)",
		"geoCorrelation(tripPoint, eventPoint)",
		"geo.state === GEO_STATE.WITHIN_RADIUS",
		"formatDistanceKm(match.geo.distanceKm)",
		"AUSSERHALB DES RADIUS",
		"OHNE KOORDINATEN",
		"GEO ≤",
	} {
		if !strings.Contains(risk, required) {
			t.Fatalf("travel_risk.js does not surface the geographic match honestly (%q missing)", required)
		}
	}
	// A region-name hit must never be labelled as a geographic one: only a WITHIN_RADIUS
	// state may mark a match as geo.
	if !strings.Contains(risk, "geoMatch") {
		t.Fatal("travel_risk.js does not distinguish text and geo matches")
	}
}

func TestTravelDateOnlyAndFeedWindowSemanticsAreExplicit(t *testing.T) {
	// The Go helper documented in travel_geo.go: stored YYYY-MM-DD is UTC midnight.
	parsed, ok := travel.ParseTripDateUTC("2026-11-30")
	if !ok {
		t.Fatal("a valid date-only trip date was rejected")
	}
	if want := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC); !parsed.Equal(want) {
		t.Fatalf("date-only parsed as %v, want UTC midnight %v", parsed, want)
	}
	// Boundary: at exactly UTC midnight on the start day the window is the 1 h floor. A
	// local-time interpretation would shift it by the operator's offset.
	midnight := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	window := travel.ComputeFeedWindow("2026-11-30", "", midnight)
	if window.Hours != 1 || window.Label != travel.FeedWindowLabelTripPeriod || window.Future {
		t.Fatalf("midnight-UTC window = %+v, want the 1 h trip-period floor", window)
	}
	// The explicitly documented cap.
	longPast := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	if capped := travel.ComputeFeedWindow("2026-01-01", "2026-12-01", longPast); capped.Hours != travel.MaxFeedWindowHours {
		t.Fatalf("long trip window = %d, want the explicit %d h cap", capped.Hours, travel.MaxFeedWindowHours)
	}

	risk := readFrontendModule(t, "modules/sphere/apps/travel_risk.js")
	if !strings.Contains(risk, "UTC midnight") {
		t.Fatal("travel_risk.js does not document the UTC semantics of stored trip dates")
	}
	if !strings.Contains(risk, "T00:00:00Z") {
		t.Fatal("travel_risk.js does not parse date-only as UTC")
	}
	if !strings.Contains(risk, "MAX_FEED_WINDOW_HOURS") || !strings.Contains(risk, "DEFAULT_FEED_WINDOW_HOURS") {
		t.Fatal("travel_risk.js does not use the shared feed-window constants")
	}
}

func TestTripCoordinateJSONIsBackwardCompatible(t *testing.T) {
	latitude, longitude := 48.8566, 2.3522
	encoded, err := json.Marshal(sphere.TripObject{
		ID: "TRIP-NEW", Title: "Paris", Destination: "Paris, Frankreich",
		Latitude: &latitude, Longitude: &longitude,
	})
	if err != nil {
		t.Fatalf("marshal trip: %v", err)
	}
	for _, field := range []string{`"latitude":48.8566`, `"longitude":2.3522`} {
		if !strings.Contains(string(encoded), field) {
			t.Fatalf("a trip with coordinates does not store %s: %s", field, encoded)
		}
	}

	// A record written before the fields existed must load unchanged, with no coordinates.
	legacy := []byte(`{"id":"TRIP-OLD","title":"Alte Reise","destination":"Lissabon","start_date":"2026-10-01","duration_days":3}`)
	var decoded sphere.TripObject
	if err := json.Unmarshal(legacy, &decoded); err != nil {
		t.Fatalf("unmarshal legacy trip: %v", err)
	}
	if decoded.Latitude != nil || decoded.Longitude != nil {
		t.Fatalf("legacy trip gained coordinates: lat=%v lon=%v", decoded.Latitude, decoded.Longitude)
	}
	if decoded.Title != "Alte Reise" || decoded.Destination != "Lissabon" {
		t.Fatalf("legacy trip fields changed: %+v", decoded)
	}
	roundTripped, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("marshal legacy trip: %v", err)
	}
	if strings.Contains(string(roundTripped), "latitude") || strings.Contains(string(roundTripped), "longitude") {
		t.Fatalf("a trip without coordinates was written with coordinate fields: %s", roundTripped)
	}
}

func TestTravelModulesStayUnderTheLineRule(t *testing.T) {
	for _, path := range []string{
		"modules/sphere/apps/travel.js",
		"modules/sphere/apps/travel_risk.js",
		"modules/sphere/apps/travel_geo.js",
	} {
		content := readFrontendModule(t, path)
		if lines := strings.Count(content, "\n") + 1; lines > travelModuleLineLimit {
			t.Fatalf("%s is %d lines, above the %d-line rule", path, lines, travelModuleLineLimit)
		}
	}
}
