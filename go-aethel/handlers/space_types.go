// STATUS: DIAMANT VGT SUPREME
// Space weather snapshot model — every value is source-attributed and may be absent.
//
// An unavailable measurement is encoded as JSON `null`, never as a plausible default.
// `sources` carries one explicit state per upstream, `fields` maps each telemetry
// field to the source that would have supplied it.
package handlers

import (
	"fmt"
	"strconv"
)

// Source states. A source is either usable (ok) or reports exactly why it is not.
const (
	SpaceSourceOK            = "ok"
	SpaceSourceTimeout       = "timeout"
	SpaceSourceUnreachable   = "unreachable"
	SpaceSourceNotConfigured = "not_configured"
	SpaceSourceInvalid       = "invalid"
)

// Aggregate snapshot states.
const (
	SpaceSnapshotOK          = "ok"
	SpaceSnapshotPartial     = "partial"
	SpaceSnapshotUnavailable = "unavailable"
	SpaceSnapshotStale       = "stale"
)

// Cache states reported in the `cache` field of a snapshot.
const (
	SpaceCacheMiss  = "miss"
	SpaceCacheHit   = "hit"
	SpaceCacheRetry = "retry"
)

// SpaceSourceStatus is the health record of one upstream source.
type SpaceSourceStatus struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Provider    string `json:"provider"`
	Role        string `json:"role"` // primary | fallback | adapter
	State       string `json:"state"`
	Configured  bool   `json:"configured"`
	Detail      string `json:"detail,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	FetchedAt   string `json:"fetched_at,omitempty"`
	LatencyMS   int64  `json:"latency_ms,omitempty"`
	HTTPStatus  int    `json:"http_status,omitempty"`
	Bytes       int64  `json:"bytes,omitempty"`
	Stale       bool   `json:"stale,omitempty"`
	UsingCached bool   `json:"using_cached,omitempty"`
}

// SpaceFieldState makes the provenance of a single telemetry field explicit.
type SpaceFieldState struct {
	Source    string `json:"source"`
	State     string `json:"state"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Stale     bool   `json:"stale,omitempty"`
	Derived   bool   `json:"derived,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// SeriesPoint is a compact telemetry sample for sparklines.
type SeriesPoint struct {
	T string  `json:"t"`
	V float64 `json:"v"`
}

// SpaceWeatherResponse is the honest, source-attributed dashboard payload.
//
// Nullable fields are pointers: `nil` marshals to JSON `null`. A reader must never
// treat a nil value as zero. Derived classifications (G/R/S scales, status strings)
// are flagged as derived in `fields`.
type SpaceWeatherResponse struct {
	Timestamp     string   `json:"timestamp"`
	GeneratedAt   string   `json:"generated_at"`
	SnapshotState string   `json:"snapshot_state"`
	Partial       bool     `json:"partial"`
	Stale         bool     `json:"stale"`
	Cache         string   `json:"cache"`
	FailedSources []string `json:"failed_sources"`

	KpIndex  *float64 `json:"kp_index"`
	KpSource string   `json:"kp_source,omitempty"`
	KpStatus *string  `json:"kp_status"`
	GScale   *int     `json:"g_scale"`
	RScale   *int     `json:"r_scale"`
	SScale   *int     `json:"s_scale"`

	SolarWindSpeed   *float64 `json:"solar_wind_speed_km_s"`
	SolarWindDensity *float64 `json:"solar_wind_density_p_cm3"`
	BtTotal          *float64 `json:"bt_total_nt"`
	BzVector         *float64 `json:"bz_vector_nt"`
	DstIndex         *float64 `json:"dst_index_nt"`
	DstStatus        *string  `json:"dst_status"`

	SolarXRayFlux   *string  `json:"solar_xray_flux_class"`
	XRayFlux        *float64 `json:"xray_flux"`
	ProtonFlux10MeV *float64 `json:"proton_flux_10mev"`
	SunspotCount    *int     `json:"sunspot_count"`
	FlareMax72h     *string  `json:"flare_max_72h"`
	FlareLastClass  *string  `json:"flare_last_class"`
	FlareLastTime   *string  `json:"flare_last_time"`
	RecentFlares    []string `json:"recent_flares"`

	GeomagneticField  *string  `json:"geomagnetic_field_status"`
	AuroraActivity    *string  `json:"aurora_activity_level"`
	AuroraMinLat      *string  `json:"aurora_min_lat"`
	AuroraConfidence  *int     `json:"aurora_confidence"`
	AuroraHemispheric *float64 `json:"aurora_hemispheric_power_gw"`
	AuroraNorthPower  *float64 `json:"aurora_north_power_gw"`
	AuroraSouthPower  *float64 `json:"aurora_south_power_gw"`

	ProbMClass  *int    `json:"prob_m_class"`
	ProbXClass  *int    `json:"prob_x_class"`
	ProbProton  *int    `json:"prob_proton"`
	GeoForecast *string `json:"geo_forecast"`

	SeriesXRay   []SeriesPoint `json:"series_xray,omitempty"`
	SeriesMagBz  []SeriesPoint `json:"series_mag_bz,omitempty"`
	SeriesProton []SeriesPoint `json:"series_proton,omitempty"`
	SeriesWind   []SeriesPoint `json:"series_wind,omitempty"`
	SeriesKp     []SeriesPoint `json:"series_kp,omitempty"`
	SeriesDst    []SeriesPoint `json:"series_dst,omitempty"`

	Sources map[string]SpaceSourceStatus `json:"sources"`
	Fields  map[string]SpaceFieldState   `json:"fields"`
}

// SpaceSourceData is the normalised payload of one successful source fetch.
// Each pointer that is nil means "this source did not deliver that measurement".
type SpaceSourceData struct {
	UpdatedAt string

	Kp       *float64
	KpSeries []SeriesPoint

	WindSpeed   *float64
	WindDensity *float64
	WindSeries  []SeriesPoint

	Bt        *float64
	Bz        *float64
	MagSeries []SeriesPoint

	XRayClass      *string
	XRayFlux       *float64
	FlareMaxClass  *string
	FlareLastClass *string
	FlareLastTime  *string
	FlaresKnown    bool
	Flares         []string
	XRaySeries     []SeriesPoint

	ProtonFlux   *float64
	ProtonSeries []SeriesPoint

	Sunspot *int

	Dst       *float64
	DstSeries []SeriesPoint

	AuroraNorth *float64
	AuroraSouth *float64
	// AuroraMinLat is the minimum equatorward auroral-oval boundary in
	// geomagnetic latitude degrees (IKI RAS one-hour forecast).
	AuroraMinLat *float64

	// Forecast probabilities in whole percent from the NCSW daily report (T1,
	// next 24 h). nil means the product did not publish that probability.
	ProbMClass *int
	ProbXClass *int
	ProbProton *int
}

// sp is the one spelling for "a value that exists" in this package.
func sp[T any](value T) *T { return &value }

// itoa is the one spelling for integer formatting in this package.
func itoa(value int) string { return strconv.Itoa(value) }

// spaceNumText renders a nullable measurement for the analysis pipeline.
func spaceNumText(value *float64, format string) string {
	if value == nil {
		return "KEINE DATEN"
	}
	return fmt.Sprintf(format, *value)
}

// spaceIntText renders a nullable integer measurement for the analysis pipeline.
func spaceIntText(value *int) string {
	if value == nil {
		return "KEINE DATEN"
	}
	return strconv.Itoa(*value)
}

// spaceProbText renders a nullable forecast probability (whole percent) for the
// analysis pipeline. It names the value as a forecast, never as a measurement.
func spaceProbText(value *int) string {
	if value == nil {
		return "KEINE DATEN (keine Prognosequelle)"
	}
	return fmt.Sprintf("%d %% (Vorhersage)", *value)
}

// spaceStrText renders a nullable classification for the analysis pipeline.
func spaceStrText(value *string) string {
	if value == nil || *value == "" {
		return "KEINE DATEN"
	}
	return *value
}

// fieldOKFromSnapshot reports whether a snapshot field key carries a value.
// A snapshot built by tests or other packages without provenance metadata is
// treated as complete so explicit struct literals keep working.
func fieldOKFromSnapshot(snap SpaceWeatherResponse, field string) bool {
	if len(snap.Fields) == 0 {
		return true
	}
	state, ok := snap.Fields[field]
	if !ok {
		return false
	}
	return state.State == SpaceSourceOK
}
