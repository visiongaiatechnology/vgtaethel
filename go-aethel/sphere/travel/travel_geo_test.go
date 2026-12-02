// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/travel/travel_geo_test.go

package travel

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"go-aethel/sphere"
)

func ptr(value float64) *float64 { return &value }

func TestGeoConstantsAreTheDocumentedValues(t *testing.T) {
	// These are the one product limit per runtime; the root test
	// frontend_travel_geo_test.go compares them with the JavaScript mirror.
	if MaxFeedWindowHours != 720 {
		t.Fatalf("MaxFeedWindowHours = %d, want the documented 720", MaxFeedWindowHours)
	}
	if DefaultFeedWindowHours != 72 {
		t.Fatalf("DefaultFeedWindowHours = %d, want 72", DefaultFeedWindowHours)
	}
	if GeoMatchRadiusKm != 250 {
		t.Fatalf("GeoMatchRadiusKm = %v, want the explicit 250 km radius", GeoMatchRadiusKm)
	}
}

func TestDistanceKmIsAGreatCircleMeasurement(t *testing.T) {
	berlin := GeoPoint{Latitude: 52.5200, Longitude: 13.4050}
	paris := GeoPoint{Latitude: 48.8566, Longitude: 2.3522}
	if got := DistanceKm(berlin, paris); math.Abs(got-877.46) > 0.5 {
		t.Fatalf("Berlin-Paris = %.3f km, want ~877.46 km", got)
	}
	if got := DistanceKm(berlin, berlin); got != 0 {
		t.Fatalf("distance from a point to itself = %v, want 0", got)
	}
	// One degree of longitude on the equator.
	if got := DistanceKm(GeoPoint{0, 0}, GeoPoint{0, 1}); math.Abs(got-111.195) > 0.05 {
		t.Fatalf("one equatorial degree = %.3f km, want ~111.195 km", got)
	}
	// Antipodes: half the Earth's circumference, and not NaN.
	if got := DistanceKm(GeoPoint{0, 0}, GeoPoint{0, 180}); math.Abs(got-20015.09) > 1.0 {
		t.Fatalf("antipodal distance = %.3f km, want ~20015.09 km", got)
	}
	// The measurement is symmetric.
	back := DistanceKm(paris, berlin)
	if math.Abs(back-DistanceKm(berlin, paris)) > 1e-9 {
		t.Fatalf("distance is not symmetric: %v vs %v", back, DistanceKm(berlin, paris))
	}
}

func TestCoordinateValidationBoundsTheInput(t *testing.T) {
	valid := []struct{ lat, lon float64 }{
		{0, 0}, {90, 180}, {-90, -180}, {52.52, 13.405}, {-33.8688, 151.2093},
	}
	for _, point := range valid {
		if err := ValidateCoordinates(point.lat, point.lon); err != nil {
			t.Fatalf("ValidateCoordinates(%v, %v): %v", point.lat, point.lon, err)
		}
	}
	invalid := []struct{ lat, lon float64 }{
		{90.0001, 0}, {-90.0001, 0}, {0, 180.0001}, {0, -180.0001},
		{math.NaN(), 0}, {0, math.NaN()}, {math.Inf(1), 0}, {0, math.Inf(-1)},
	}
	for _, point := range invalid {
		if err := ValidateCoordinates(point.lat, point.lon); err == nil {
			t.Fatalf("ValidateCoordinates(%v, %v) was accepted", point.lat, point.lon)
		}
	}

	if err := ValidateOptionalCoordinates(nil, nil); err != nil {
		t.Fatalf("absent coordinates must be the valid default: %v", err)
	}
	if err := ValidateOptionalCoordinates(ptr(52.52), nil); err == nil {
		t.Fatal("a latitude without a longitude was accepted as a place")
	}
	if err := ValidateOptionalCoordinates(nil, ptr(13.405)); err == nil {
		t.Fatal("a longitude without a latitude was accepted as a place")
	}
	if err := ValidateOptionalCoordinates(ptr(91), ptr(0)); err == nil {
		t.Fatal("an out-of-range latitude was accepted")
	}
}

func TestTripCoordinatesDistinguishAbsentFromZeroZero(t *testing.T) {
	without := &sphere.TripObject{Title: "Ohne", Destination: "Nirgendwo"}
	if point, ok := TripCoordinates(without); ok {
		t.Fatalf("a trip without coordinates reported %+v", point)
	}
	if point, ok := CoordinatesFromOptional(nil, nil); ok {
		t.Fatalf("nil pair reported %+v", point)
	}
	// 0,0 is a legal coordinate when it was actually entered.
	nullIsland := &sphere.TripObject{Title: "Äquator", Destination: "Golf von Guinea", Latitude: ptr(0), Longitude: ptr(0)}
	point, ok := TripCoordinates(nullIsland)
	if !ok || point.Latitude != 0 || point.Longitude != 0 {
		t.Fatalf("entered 0,0 was not preserved: %+v ok=%v", point, ok)
	}
	// An out-of-range stored pair is not a place to match against.
	outOfRange := &sphere.TripObject{Title: "Kaputt", Destination: "X", Latitude: ptr(91), Longitude: ptr(0)}
	if _, ok := TripCoordinates(outOfRange); ok {
		t.Fatal("an out-of-range coordinate was treated as matchable")
	}
}

func TestEvaluateGeoCorrelationStates(t *testing.T) {
	tokyo := GeoPoint{Latitude: 35.6895, Longitude: 139.6917}
	near := GeoPoint{Latitude: 35.6762, Longitude: 139.6503} // ~5 km away
	far := GeoPoint{Latitude: 48.8566, Longitude: 2.3522}    // Paris

	cases := []struct {
		name   string
		trip   *GeoPoint
		event  *GeoPoint
		state  GeoCorrelationState
		radius float64
	}{
		{"missing trip coordinates", nil, &near, GeoStateMissingTripCoordinates, GeoMatchRadiusKm},
		{"missing event coordinates", &tokyo, nil, GeoStateMissingEventCoordinates, GeoMatchRadiusKm},
		{"invalid trip coordinate", &GeoPoint{Latitude: 91}, &near, GeoStateInvalidCoordinates, GeoMatchRadiusKm},
		{"invalid event coordinate", &tokyo, &GeoPoint{Longitude: 181}, GeoStateInvalidCoordinates, GeoMatchRadiusKm},
		{"within radius", &tokyo, &near, GeoStateWithinRadius, GeoMatchRadiusKm},
		{"outside radius", &tokyo, &far, GeoStateOutsideRadius, GeoMatchRadiusKm},
	}
	for _, testCase := range cases {
		got := EvaluateGeoCorrelation(testCase.trip, testCase.event)
		if got.State != testCase.state {
			t.Fatalf("%s: state = %q, want %q", testCase.name, got.State, testCase.state)
		}
		if got.RadiusKm != testCase.radius {
			t.Fatalf("%s: radius = %v, want the explicit %v", testCase.name, got.RadiusKm, testCase.radius)
		}
		if got.State == GeoStateWithinRadius && got.DistanceKm > GeoMatchRadiusKm {
			t.Fatalf("%s: inside-radius result carries distance %v", testCase.name, got.DistanceKm)
		}
	}
	// The distance in the result is the measured one, not a classification.
	nearResult := EvaluateGeoCorrelation(&tokyo, &near)
	if nearResult.DistanceKm <= 0 || nearResult.DistanceKm > 30 {
		t.Fatalf("near-Tokyo distance = %v km, want a few kilometres", nearResult.DistanceKm)
	}
}

func TestGeoRadiusBoundaryIsInclusive(t *testing.T) {
	// Points on the equator: distance is linear in the longitude difference.
	pointAt := func(km float64) *GeoPoint {
		degrees := km / (earthRadiusKm * math.Pi / 180)
		return &GeoPoint{Latitude: 0, Longitude: degrees}
	}
	inside := EvaluateGeoCorrelation(&GeoPoint{}, pointAt(GeoMatchRadiusKm-1))
	if inside.State != GeoStateWithinRadius {
		t.Fatalf("249 km was not inside the %v km radius: %+v", GeoMatchRadiusKm, inside)
	}
	outside := EvaluateGeoCorrelation(&GeoPoint{}, pointAt(GeoMatchRadiusKm+1))
	if outside.State != GeoStateOutsideRadius {
		t.Fatalf("251 km was not outside the %v km radius: %+v", GeoMatchRadiusKm, outside)
	}
}

func TestParseTripDateUTCIsDateOnlyMidnightUTC(t *testing.T) {
	parsed, ok := ParseTripDateUTC("2026-11-30")
	if !ok {
		t.Fatal("a valid date-only trip date was rejected")
	}
	if want := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC); !parsed.Equal(want) {
		t.Fatalf("date-only parsed as %v, want UTC midnight %v", parsed, want)
	}
	if parsed.Location() != time.UTC {
		t.Fatalf("date-only location = %v, want UTC", parsed.Location())
	}
	for _, invalid := range []string{
		"", "  ", "2026-11-30T00:00:00Z", "2026-1-1", "30.11.2026",
		"2026-02-30", "2026-13-01", "0000-00-00",
	} {
		if _, ok := ParseTripDateUTC(invalid); ok {
			t.Fatalf("malformed date %q was accepted as a trip date", invalid)
		}
	}
	// Surrounding whitespace is tolerated; the value is still a date.
	padded, ok := ParseTripDateUTC(" 2026-11-30 ")
	if !ok || !padded.Equal(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("padded date parsed as %v ok=%v", padded, ok)
	}
}

func TestComputeFeedWindowMirrorsTheFrontend(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		start, end string
		wantHours  int
		wantLabel  string
		wantFuture bool
	}{
		{"no dates", "", "", 72, FeedWindowLabelDefault, false},
		{"future trip", "2027-01-01", "2027-01-10", 0, FeedWindowLabelTripPeriod, true},
		{"finished trip", "2026-11-01", "2026-11-10", 216, FeedWindowLabelTripPeriod, false},
		{"ongoing trip", "2026-11-29", "2026-12-05", 36, FeedWindowLabelTripPeriod, false},
		{"clamped to 720 h", "2026-01-01", "2026-11-29", MaxFeedWindowHours, FeedWindowLabelTripPeriod, false},
		{"same-day trip", "2026-11-30", "2026-11-30", 1, FeedWindowLabelTripPeriod, false},
		{"only end date", "", "2026-11-20", 72, FeedWindowLabelTripPeriod, false},
		{"malformed start with end", "30.11.2026", "2026-11-20", 72, FeedWindowLabelTripPeriod, false},
	}
	for _, testCase := range cases {
		got := ComputeFeedWindow(testCase.start, testCase.end, now)
		if got.Hours != testCase.wantHours || got.Label != testCase.wantLabel || got.Future != testCase.wantFuture {
			t.Fatalf("%s: window = %+v, want hours=%d label=%q future=%v",
				testCase.name, got, testCase.wantHours, testCase.wantLabel, testCase.wantFuture)
		}
	}
}

func TestComputeFeedWindowUsesUTCNotTheCallersClock(t *testing.T) {
	// Exactly midnight UTC on the trip's start day. A date-only value must not be shifted by
	// the caller's timezone: the window is one hour (the floor), both at UTC and when the
	// same instant is expressed in a +05:00 zone.
	utc := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	if got := ComputeFeedWindow("2026-11-30", "", utc); got.Hours != 1 || got.Label != FeedWindowLabelTripPeriod {
		t.Fatalf("midnight-UTC boundary window = %+v, want 1h %s", got, FeedWindowLabelTripPeriod)
	}
	plusFive := time.Date(2026, 11, 30, 5, 0, 0, 0, time.FixedZone("UTC+5", 5*3600))
	if !plusFive.Equal(utc) {
		t.Fatal("test setup: the two values are not the same instant")
	}
	if got := ComputeFeedWindow("2026-11-30", "", plusFive); got.Hours != 1 {
		t.Fatalf("same instant in a +05:00 zone produced %+v, want the same 1h window", got)
	}
	// One second after UTC midnight the period is still clamped to the one-hour floor.
	justAfter := utc.Add(time.Second)
	if got := ComputeFeedWindow("2026-11-30", "", justAfter); got.Hours != 1 {
		t.Fatalf("one second after UTC midnight = %+v, want the 1h floor", got)
	}
	// At 12:00Z the same trip has a twelve-hour window: the date is a UTC day, not local.
	noon := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	if got := ComputeFeedWindow("2026-11-30", "", noon); got.Hours != 12 {
		t.Fatalf("noon UTC = %+v, want 12 hours since UTC midnight", got)
	}
}

// legacyTripJSON is the shape written before TripObject had coordinates.
const legacyTripJSON = `{
	"id": "TRIP-LEGACY",
	"title": "Alte Reise",
	"destination": "Lissabon, Portugal",
	"start_date": "2026-10-01",
	"end_date": "2026-10-08",
	"duration_days": 8,
	"budget_total_eur": 1200,
	"currency": "EUR",
	"status": "completed",
	"created_at": "2026-09-01T00:00:00Z",
	"updated_at": "2026-09-02T00:00:00Z"
}`

func TestLegacyTripWithoutCoordinatesLoadsUnchanged(t *testing.T) {
	store := mustStore(t)
	engine := NewEngine(store)
	// Store the record exactly as an old version wrote it, bypassing CreateTrip.
	if err := store.Put(&sphere.SphereObject{
		ID: "TRIP-LEGACY", Type: sphere.TypeTrip, Title: "Alte Reise",
		Desktop: sphere.DesktopTravel, Data: json.RawMessage(legacyTripJSON),
	}); err != nil {
		t.Fatalf("store legacy trip: %v", err)
	}
	trip, err := engine.GetTrip("TRIP-LEGACY")
	if err != nil {
		t.Fatalf("GetTrip legacy: %v", err)
	}
	if trip.Latitude != nil || trip.Longitude != nil {
		t.Fatalf("legacy trip gained coordinates: lat=%v lon=%v", trip.Latitude, trip.Longitude)
	}
	if _, ok := TripCoordinates(trip); ok {
		t.Fatal("a legacy trip without coordinates reported matchable coordinates")
	}
	if trip.Title != "Alte Reise" || trip.Destination != "Lissabon, Portugal" || trip.DurationDays != 8 {
		t.Fatalf("legacy trip fields changed on load: %+v", trip)
	}
}

func TestTripCoordinatesRoundTripThroughTheStore(t *testing.T) {
	engine := NewEngine(mustStore(t))
	created, err := engine.CreateTrip(&sphere.TripObject{
		Title:       "Paris",
		Destination: "Paris, Frankreich",
		StartDate:   "2027-05-01",
		EndDate:     "2027-05-07",
		Latitude:    ptr(48.8566),
		Longitude:   ptr(2.3522),
	})
	if err != nil {
		t.Fatalf("CreateTrip with coordinates: %v", err)
	}
	loaded, err := engine.GetTrip(created.ID)
	if err != nil {
		t.Fatalf("GetTrip: %v", err)
	}
	point, ok := TripCoordinates(loaded)
	if !ok || math.Abs(point.Latitude-48.8566) > 1e-9 || math.Abs(point.Longitude-2.3522) > 1e-9 {
		t.Fatalf("coordinates did not survive the store: %+v ok=%v", point, ok)
	}
	// The persisted JSON name is the backward-compatible one the frontend reads.
	object, exists := engine.store.Get(created.ID)
	if !exists {
		t.Fatal("created trip is not in the store")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(object.Data, &raw); err != nil {
		t.Fatalf("stored trip data is not JSON: %v", err)
	}
	for _, field := range []string{"latitude", "longitude"} {
		if _, present := raw[field]; !present {
			t.Fatalf("stored trip JSON has no %q field: %s", field, object.Data)
		}
	}
}

func TestTripWithoutCoordinatesRoundTripsWithoutThem(t *testing.T) {
	engine := NewEngine(mustStore(t))
	created, err := engine.CreateTrip(&sphere.TripObject{Title: "Ohne", Destination: "Nirgendwo"})
	if err != nil {
		t.Fatalf("CreateTrip: %v", err)
	}
	loaded, err := engine.GetTrip(created.ID)
	if err != nil {
		t.Fatalf("GetTrip: %v", err)
	}
	if loaded.Latitude != nil || loaded.Longitude != nil {
		t.Fatalf("a trip created without coordinates now has some: %v/%v", loaded.Latitude, loaded.Longitude)
	}
	object, _ := engine.store.Get(created.ID)
	if strings.Contains(string(object.Data), "\"latitude\"") || strings.Contains(string(object.Data), "\"longitude\"") {
		t.Fatalf("absent coordinates were written to the store: %s", object.Data)
	}
}

func TestCreateAndUpdateRefuseInvalidCoordinates(t *testing.T) {
	engine := NewEngine(mustStore(t))
	cases := []struct {
		name            string
		latitude        *float64
		longitude       *float64
		wantErrContains string
	}{
		{"latitude above 90", ptr(91), ptr(0), "-90..90"},
		{"latitude below -90", ptr(-91), ptr(0), "-90..90"},
		{"longitude above 180", ptr(0), ptr(181), "-180..180"},
		{"longitude below -180", ptr(0), ptr(-181), "-180..180"},
		{"latitude only", ptr(52.52), nil, "both latitude and longitude"},
		{"longitude only", nil, ptr(13.405), "both latitude and longitude"},
	}
	for _, testCase := range cases {
		_, err := engine.CreateTrip(&sphere.TripObject{
			Title: "Invalid", Destination: "Test", Latitude: testCase.latitude, Longitude: testCase.longitude,
		})
		if err == nil || !strings.Contains(err.Error(), testCase.wantErrContains) {
			t.Fatalf("%s: CreateTrip error = %v, want it to mention %q", testCase.name, err, testCase.wantErrContains)
		}
	}

	created, err := engine.CreateTrip(&sphere.TripObject{
		Title: "Valid", Destination: "Berlin", Latitude: ptr(52.52), Longitude: ptr(13.405),
	})
	if err != nil {
		t.Fatalf("CreateTrip valid: %v", err)
	}
	created.Latitude = ptr(91)
	if err := engine.UpdateTrip(created); err == nil {
		t.Fatal("UpdateTrip accepted an out-of-range latitude")
	}
	// The refused update must not have replaced the stored, valid coordinates.
	stored, err := engine.GetTrip(created.ID)
	if err != nil {
		t.Fatalf("GetTrip after refused update: %v", err)
	}
	point, ok := TripCoordinates(stored)
	if !ok || point.Latitude != 52.52 || point.Longitude != 13.405 {
		t.Fatalf("a refused update changed the stored coordinates: %+v ok=%v", point, ok)
	}
}
