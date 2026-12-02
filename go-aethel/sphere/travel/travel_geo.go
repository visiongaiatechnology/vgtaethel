// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/travel/travel_geo.go
// Purpose: Geographic correlation (great-circle distance, explicit radius), the explicit
//          feed-window cap, and the explicit UTC semantics of stored YYYY-MM-DD dates.
//
// Global Watch events carry coordinates (`lat`, `lon`, `has_geo` on intelligence.OSINTEvent,
// returned by /v1/osint/feeds). A trip may carry optional coordinates in
// sphere.TripObject.Latitude/Longitude. This file owns the rule that connects the two for
// the travel engine: distance is computed, never estimated; a coordinate that is absent
// stays absent (nil, not 0,0); and a radius is a stated number, not a judgement.
//
// The JavaScript mirror lives in frontend/modules/sphere/apps/travel_geo.js. Root test
// frontend_travel_geo_test.go pins MaxFeedWindowHours / DefaultFeedWindowHours /
// GeoMatchRadiusKm in both runtimes, so the two copies cannot drift silently.

package travel

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"go-aethel/sphere"
)

const (
	// MaxFeedWindowHours is the hard upper bound of the /v1/osint/feeds `hours` parameter.
	//
	// handlers/osint_handlers.go rejects hours > 720 and the travel risk module clamps its
	// derived trip window to the same value. These are one product limit expressed once per
	// runtime; the cross-runtime test frontend_travel_geo_test.go fails if they diverge.
	MaxFeedWindowHours = 720

	// MinFeedWindowHours is the floor the risk module applies before asking the feed for a
	// window: a period shorter than an hour is still queried as one hour.
	MinFeedWindowHours = 1

	// DefaultFeedWindowHours is the labelled fallback window for a trip without dates. It is
	// a fixed, stated window ("72H-FENSTER"), never presented as the trip's own period.
	DefaultFeedWindowHours = 72

	// GeoMatchRadiusKm is the explicit radius of the geographic correlation. Two coordinates
	// closer than this belong to the same correlation; farther apart do not. It is a stated
	// search radius, not a risk assessment: being inside it says "distance <= radius", and
	// nothing about severity, likelihood or impact.
	GeoMatchRadiusKm = 250.0

	// FeedWindowLabelTripPeriod labels a window derived from the trip's own dates.
	FeedWindowLabelTripPeriod = "REISEZEITRAUM"
	// FeedWindowLabelDefault labels the fixed fallback window for a trip without dates.
	FeedWindowLabelDefault = "72H-FENSTER"

	earthRadiusKm = 6371.0088 // IUGG mean Earth radius
)

// GeoPoint is one WGS84 coordinate pair in decimal degrees.
type GeoPoint struct {
	Latitude  float64
	Longitude float64
}

// ValidateCoordinates bounds one coordinate pair to the legal ranges. Bounded input is the
// contract: a latitude of 91 or a longitude of 181 is a data error, not a place, and NaN or
// infinity must never reach a distance calculation.
func ValidateCoordinates(latitude, longitude float64) error {
	if math.IsNaN(latitude) || math.IsInf(latitude, 0) {
		return errors.New("trip latitude is not a finite number")
	}
	if math.IsNaN(longitude) || math.IsInf(longitude, 0) {
		return errors.New("trip longitude is not a finite number")
	}
	if latitude < -90 || latitude > 90 {
		return fmt.Errorf("trip latitude %.6f is outside -90..90", latitude)
	}
	if longitude < -180 || longitude > 180 {
		return fmt.Errorf("trip longitude %.6f is outside -180..180", longitude)
	}
	return nil
}

// ValidateOptionalCoordinates validates an optional coordinate pair. Both pointers nil is
// the normal, backward-compatible state of a trip without coordinates. Half a pair is
// refused: a latitude without a longitude cannot be placed on the globe, and silently
// dropping it would make the operator believe a coordinate was stored.
func ValidateOptionalCoordinates(latitude, longitude *float64) error {
	if latitude == nil && longitude == nil {
		return nil
	}
	if latitude == nil || longitude == nil {
		return errors.New("trip coordinates require both latitude and longitude")
	}
	return ValidateCoordinates(*latitude, *longitude)
}

// CoordinatesFromOptional returns the point when (and only when) both coordinates exist.
// The bool is "the trip has coordinates", not "the coordinates are zero".
func CoordinatesFromOptional(latitude, longitude *float64) (GeoPoint, bool) {
	if latitude == nil || longitude == nil {
		return GeoPoint{}, false
	}
	return GeoPoint{Latitude: *latitude, Longitude: *longitude}, true
}

// TripCoordinates returns the trip's optional coordinates when both are present and legal.
// An out-of-range pair reports ok=false: an invalid coordinate is not a place to match.
func TripCoordinates(trip *sphere.TripObject) (GeoPoint, bool) {
	if trip == nil {
		return GeoPoint{}, false
	}
	point, ok := CoordinatesFromOptional(trip.Latitude, trip.Longitude)
	if !ok {
		return GeoPoint{}, false
	}
	if err := ValidateCoordinates(point.Latitude, point.Longitude); err != nil {
		return GeoPoint{}, false
	}
	return point, true
}

// DistanceKm is the great-circle distance between two coordinates, in kilometres. It is a
// computed measurement: the same inputs always produce the same number, and it is never
// replaced by a guessed region label.
func DistanceKm(from, to GeoPoint) float64 {
	lat1 := from.Latitude * math.Pi / 180
	lat2 := to.Latitude * math.Pi / 180
	deltaLat := (to.Latitude - from.Latitude) * math.Pi / 180
	deltaLon := (to.Longitude - from.Longitude) * math.Pi / 180

	sinLat := math.Sin(deltaLat / 2)
	sinLon := math.Sin(deltaLon / 2)
	a := sinLat*sinLat + math.Cos(lat1)*math.Cos(lat2)*sinLon*sinLon
	// Floating point can push a just-outside value of a slightly above 1; clamp so Asin is
	// defined and an antipodal pair reports half the circumference instead of NaN.
	a = math.Max(0, math.Min(1, a))
	return 2 * earthRadiusKm * math.Asin(math.Sqrt(a))
}

// GeoCorrelationState is the factual outcome of one distance check. It is a state, not a
// severity: the correlation either had both coordinates or it did not.
type GeoCorrelationState string

const (
	GeoStateMissingTripCoordinates  GeoCorrelationState = "MISSING_TRIP_COORDINATES"
	GeoStateMissingEventCoordinates GeoCorrelationState = "MISSING_EVENT_COORDINATES"
	GeoStateInvalidCoordinates      GeoCorrelationState = "INVALID_COORDINATES"
	GeoStateWithinRadius            GeoCorrelationState = "WITHIN_RADIUS"
	GeoStateOutsideRadius           GeoCorrelationState = "OUTSIDE_RADIUS"
)

// GeoCorrelation records the outcome and, when a distance was measurable, the distance and
// the radius it was compared against. The UI renders these; it must not replace them with a
// region-name guess when a coordinate is missing.
type GeoCorrelation struct {
	State      GeoCorrelationState
	DistanceKm float64
	RadiusKm   float64
}

// EvaluateGeoCorrelation compares the trip and the event coordinates against
// GeoMatchRadiusKm. A nil point means that side exposed no coordinate; the result then says
// so instead of falling back to text matching or inventing a location.
func EvaluateGeoCorrelation(trip, event *GeoPoint) GeoCorrelation {
	result := GeoCorrelation{RadiusKm: GeoMatchRadiusKm}
	if trip == nil {
		result.State = GeoStateMissingTripCoordinates
		return result
	}
	if event == nil {
		result.State = GeoStateMissingEventCoordinates
		return result
	}
	if ValidateCoordinates(trip.Latitude, trip.Longitude) != nil ||
		ValidateCoordinates(event.Latitude, event.Longitude) != nil {
		result.State = GeoStateInvalidCoordinates
		return result
	}
	result.DistanceKm = DistanceKm(*trip, *event)
	if result.DistanceKm <= GeoMatchRadiusKm {
		result.State = GeoStateWithinRadius
	} else {
		result.State = GeoStateOutsideRadius
	}
	return result
}

// FeedWindow is the /v1/osint/feeds time window derived from a trip's dates. Future reports
// that the trip has not started, which is a state the UI names rather than correlating the
// last 72 hours.
type FeedWindow struct {
	Hours  int
	Label  string
	Future bool
}

// ParseTripDateUTC reads a stored trip date.
//
// Trip dates are stored as date-only strings (YYYY-MM-DD) and carry no timezone. The engine
// treats them as UTC midnight: the day starts at 00:00:00Z and the date does not shift with
// the operator's local clock. Anything that is not exactly a calendar date is "unknown" —
// tolerant parsing of a malformed date would move the period silently.
func ParseTripDateUTC(value string) (time.Time, bool) {
	text := strings.TrimSpace(value)
	if len(text) != len("2006-01-02") {
		return time.Time{}, false
	}
	parsed, err := time.Parse("2006-01-02", text)
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}

// ComputeFeedWindow derives the feed window from a trip's dates, mirroring
// tripFeedWindow() in frontend/modules/sphere/apps/travel_risk.js.
//
//   - start in the future: Future=true, no window (there is nothing inside the trip period).
//   - both dates absent: DefaultFeedWindowHours under FeedWindowLabelDefault.
//   - start known: from the UTC start to the earlier of the UTC end and now.
//   - only end known: the DefaultFeedWindowHours before the UTC end.
//
// The result is clamped to MinFeedWindowHours..MaxFeedWindowHours. now is converted to UTC,
// so a caller's local clock cannot shift the boundary.
func ComputeFeedWindow(startDate, endDate string, now time.Time) FeedWindow {
	start, hasStart := ParseTripDateUTC(startDate)
	end, hasEnd := ParseTripDateUTC(endDate)
	nowUTC := now.UTC()

	if hasStart && start.After(nowUTC) {
		return FeedWindow{Label: FeedWindowLabelTripPeriod, Future: true}
	}
	if !hasStart && !hasEnd {
		return FeedWindow{Hours: DefaultFeedWindowHours, Label: FeedWindowLabelDefault}
	}

	from := start
	if !hasStart {
		from = end.Add(-time.Duration(DefaultFeedWindowHours) * time.Hour)
	}
	anchor := nowUTC
	if hasEnd && end.Before(nowUTC) {
		anchor = end
	}
	hours := int(math.Ceil(anchor.Sub(from).Hours()))
	if hours < MinFeedWindowHours {
		hours = MinFeedWindowHours
	}
	if hours > MaxFeedWindowHours {
		hours = MaxFeedWindowHours
	}
	return FeedWindow{Hours: hours, Label: FeedWindowLabelTripPeriod}
}
