package main

// Runtime tests for the shipped travel geo JavaScript, executed with goja.
//
// node --check proves syntax, not behaviour. These tests run the real modules from
// frontend/modules/sphere/apps (import/export syntax stripped, browser globals not needed for
// the pure helpers) and compare the results with the Go rules in sphere/travel. That is how
// the "same 720 h cap / same radius / same UTC date" claim is checked across runtimes.
//
// DOM rendering is NOT tested here.

import (
	_ "embed"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"

	"go-aethel/sphere/travel"
)

//go:embed frontend/modules/sphere/apps/travel_geo.js
var travelGeoRuntimeJS []byte

//go:embed frontend/modules/sphere/apps/travel_risk.js
var travelRiskRuntimeJS []byte

var travelESImport = regexp.MustCompile(`(?ms)^import\s+.*?;`)

// stripTravelModuleSyntax removes the ES module statements goja does not load, leaving the
// function and constant bodies the runtime tests execute.
func stripTravelModuleSyntax(source string) string {
	withoutImports := travelESImport.ReplaceAllString(source, "")
	return strings.ReplaceAll(withoutImports, "export ", "")
}

// loadTravelJSModule wraps one stripped module in an IIFE and returns the named exports.
func loadTravelJSModule(t *testing.T, vm *goja.Runtime, source, prelude string, exports ...string) *goja.Object {
	t.Helper()
	var body strings.Builder
	body.WriteString("(function(){\n")
	body.WriteString(prelude)
	body.WriteString(stripTravelModuleSyntax(source))
	body.WriteString("\nreturn {")
	for index, name := range exports {
		if index > 0 {
			body.WriteString(",")
		}
		body.WriteString(name + ":" + name)
	}
	body.WriteString("};\n})()")
	value, err := vm.RunString(body.String())
	if err != nil {
		t.Fatalf("load JS module: %v", err)
	}
	return value.ToObject(vm)
}

func runJS(t *testing.T, vm *goja.Runtime, source string) goja.Value {
	t.Helper()
	value, err := vm.RunString(source)
	if err != nil {
		t.Fatalf("run JS %q: %v", source, err)
	}
	return value
}

func TestTravelGeoJSRuntimeMatchesGoRules(t *testing.T) {
	vm := goja.New()
	geo := loadTravelJSModule(t, vm, string(travelGeoRuntimeJS), "",
		"GEO_MATCH_RADIUS_KM", "MAX_FEED_WINDOW_HOURS", "DEFAULT_FEED_WINDOW_HOURS",
		"GEO_STATE", "distanceKm", "geoCorrelation", "validateCoordinatePair",
		"readTripCoordinates", "readEventCoordinates")
	if err := vm.Set("geo", geo); err != nil {
		t.Fatalf("bind geo module: %v", err)
	}

	// Constants: the JS mirror must be the Go values.
	if got := geo.Get("GEO_MATCH_RADIUS_KM").ToFloat(); got != travel.GeoMatchRadiusKm {
		t.Fatalf("GEO_MATCH_RADIUS_KM = %v, Go says %v", got, travel.GeoMatchRadiusKm)
	}
	if got := geo.Get("MAX_FEED_WINDOW_HOURS").ToInteger(); got != travel.MaxFeedWindowHours {
		t.Fatalf("MAX_FEED_WINDOW_HOURS = %d, Go says %d", got, travel.MaxFeedWindowHours)
	}
	if got := geo.Get("DEFAULT_FEED_WINDOW_HOURS").ToInteger(); got != travel.DefaultFeedWindowHours {
		t.Fatalf("DEFAULT_FEED_WINDOW_HOURS = %d, Go says %d", got, travel.DefaultFeedWindowHours)
	}

	// Distance: the JS haversine must agree with the Go one for real coordinates.
	jsDistance := runJS(t, vm, "geo.distanceKm({latitude:52.52,longitude:13.405},{latitude:48.8566,longitude:2.3522})").ToFloat()
	goDistance := travel.DistanceKm(travel.GeoPoint{Latitude: 52.52, Longitude: 13.405}, travel.GeoPoint{Latitude: 48.8566, Longitude: 2.3522})
	if math.Abs(jsDistance-goDistance) > 1e-6 {
		t.Fatalf("JS distance = %v km, Go distance = %v km", jsDistance, goDistance)
	}

	// States: the JS state strings must be the Go enum values.
	stateCases := map[string]string{
		"geo.geoCorrelation(null, {latitude:1,longitude:2})":                                      string(travel.GeoStateMissingTripCoordinates),
		"geo.geoCorrelation({latitude:1,longitude:2}, null)":                                      string(travel.GeoStateMissingEventCoordinates),
		"geo.geoCorrelation({latitude:35.68,longitude:139.69},{latitude:35.67,longitude:139.65})": string(travel.GeoStateWithinRadius),
		"geo.geoCorrelation({latitude:35.68,longitude:139.69},{latitude:48.85,longitude:2.35})":   string(travel.GeoStateOutsideRadius),
	}
	for expression, want := range stateCases {
		if got := runJS(t, vm, expression+".state").String(); got != want {
			t.Fatalf("%s.state = %q, want %q", expression, got, want)
		}
	}
	if got := runJS(t, vm, "geo.geoCorrelation({latitude:1,longitude:2},null).radiusKm").ToFloat(); got != travel.GeoMatchRadiusKm {
		t.Fatalf("JS correlation radius = %v, want the explicit %v", got, travel.GeoMatchRadiusKm)
	}

	// Coordinate validation: both-or-neither and bounded ranges, mirroring Go.
	validation := map[string]bool{
		"geo.validateCoordinatePair('', '').ok":                                true,
		"geo.validateCoordinatePair('', '').empty":                             true,
		"geo.validateCoordinatePair('48.8566', '').ok":                         false,
		"geo.validateCoordinatePair('', '2.3522').ok":                          false,
		"geo.validateCoordinatePair('91', '0').ok":                             false,
		"geo.validateCoordinatePair('0', '181').ok":                            false,
		"geo.validateCoordinatePair('48.8566', '2.3522').ok":                   true,
		"geo.readTripCoordinates({}) === null":                                 true,
		"geo.readTripCoordinates({latitude:91,longitude:0}) === null":          true,
		"geo.readTripCoordinates({latitude:0,longitude:0}) !== null":           true,
		"geo.readEventCoordinates({has_geo:false,lat:52.5,lon:13.4}) === null": true,
		"geo.readEventCoordinates({has_geo:true,lat:52.5,lon:13.4}) !== null":  true,
	}
	for expression, want := range validation {
		if got := runJS(t, vm, expression).ToBoolean(); got != want {
			t.Fatalf("%s = %v, want %v", expression, got, want)
		}
	}
	if got := runJS(t, vm, "geo.validateCoordinatePair('48.8566','2.3522').latitude").ToFloat(); math.Abs(got-48.8566) > 1e-9 {
		t.Fatalf("validated latitude = %v", got)
	}
}

func TestTravelFeedWindowJSRuntimeMatchesGo(t *testing.T) {
	vm := goja.New()
	geo := loadTravelJSModule(t, vm, string(travelGeoRuntimeJS), "",
		"DEFAULT_FEED_WINDOW_HOURS", "MAX_FEED_WINDOW_HOURS")
	if err := vm.Set("geo", geo); err != nil {
		t.Fatalf("bind geo module: %v", err)
	}
	// The risk module reads the two window constants from the shared geo module.
	prelude := "var DEFAULT_FEED_WINDOW_HOURS = geo.DEFAULT_FEED_WINDOW_HOURS;" +
		"var MAX_FEED_WINDOW_HOURS = geo.MAX_FEED_WINDOW_HOURS;\n"
	risk := loadTravelJSModule(t, vm, string(travelRiskRuntimeJS), prelude, "tripFeedWindow")
	if err := vm.Set("risk", risk); err != nil {
		t.Fatalf("bind risk module: %v", err)
	}

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct{ name, start, end string }{
		{"no dates", "", ""},
		{"future trip", "2027-01-01", "2027-01-10"},
		{"finished trip", "2026-11-01", "2026-11-10"},
		{"ongoing trip", "2026-11-29", "2026-12-05"},
		{"clamped to 720 h", "2026-01-01", "2026-11-29"},
		{"same-day trip", "2026-11-30", "2026-11-30"},
		{"only end date", "", "2026-11-20"},
		{"malformed start with end", "30.11.2026", "2026-11-20"},
	}
	for _, testCase := range cases {
		if err := vm.Set("__nowMs", now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		if err := vm.Set("__start", testCase.start); err != nil {
			t.Fatal(err)
		}
		if err := vm.Set("__end", testCase.end); err != nil {
			t.Fatal(err)
		}
		raw := runJS(t, vm, "Date.now = function(){ return __nowMs; }; JSON.stringify(risk.tripFeedWindow({start_date: __start, end_date: __end}))").String()
		var jsWindow struct {
			Hours  int    `json:"hours"`
			Label  string `json:"label"`
			Future bool   `json:"future"`
		}
		if err := json.Unmarshal([]byte(raw), &jsWindow); err != nil {
			t.Fatalf("%s: JS window is not JSON: %v (%s)", testCase.name, err, raw)
		}
		goWindow := travel.ComputeFeedWindow(testCase.start, testCase.end, now)
		if jsWindow.Hours != goWindow.Hours || jsWindow.Label != goWindow.Label || jsWindow.Future != goWindow.Future {
			t.Fatalf("%s: JS window = %+v, Go window = %+v", testCase.name, jsWindow, goWindow)
		}
	}

	// The UTC date-only boundary: at exactly midnight UTC on the start day the JS module must
	// report the same 1 h floor as the Go helper, not a local-time-shifted window.
	midnight := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	if err := vm.Set("__nowMs", midnight.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := vm.Set("__start", "2026-11-30"); err != nil {
		t.Fatal(err)
	}
	if err := vm.Set("__end", ""); err != nil {
		t.Fatal(err)
	}
	boundaryMs := runJS(t, vm, "Date.now = function(){ return __nowMs; }; JSON.stringify(risk.tripFeedWindow({start_date: __start, end_date: __end}))").String()
	var boundary struct {
		Hours int    `json:"hours"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal([]byte(boundaryMs), &boundary); err != nil {
		t.Fatalf("boundary window is not JSON: %v (%s)", err, boundaryMs)
	}
	goBoundary := travel.ComputeFeedWindow("2026-11-30", "", midnight)
	if boundary.Hours != goBoundary.Hours || boundary.Label != goBoundary.Label {
		t.Fatalf("midnight-UTC boundary: JS = %+v, Go = %+v", boundary, goBoundary)
	}
}
