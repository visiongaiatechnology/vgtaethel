//go:build network

// STATUS: DIAMANT VGT SUPREME
// Opt-in live verification of the shipped space weather adapters. Excluded from
// every normal test run; run it deliberately:
//
//	go test -tags network ./handlers -run TestLiveSpace -v -count=1
//
// It goes through the production path only: the catalog, the production URL
// resolver, the production bounded GET/classification code and fetchSpaceSource's
// parser dispatch. This file never parses a payload itself and never substitutes a
// fallback value. An unreachable upstream is an honest t.Skip carrying the observed
// HTTP status and transport error; a reachable upstream whose response the shipped
// parser rejects is a failure, because then the adapter no longer works live.
//
// SUITE NETWORK GUARD: handlers/network_guard_test.go installs internal/testnet in
// TestMain, which refuses every non-loopback dial made through http.DefaultTransport
// to protect billable provider calls. That guard stays in place: this file does not
// touch http.DefaultTransport but injects its own transport whose dialler accepts
// exactly the free public science hosts verified here and refuses all others. A
// clone of http.DefaultTransport would inherit the blanket guard, hence the
// explicit transport. Nothing outside this opt-in file gains network access.
package handlers

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// liveSpaceTimeout is the hard deadline for one live source check; the production
// client itself stays bounded by spaceSourceSoftTimeout (5 s).
const liveSpaceTimeout = 8 * time.Second

// liveSpaceAllowedHosts is the positive allowlist of free public products this
// opt-in test may reach. It is narrower than the suite guard, not a general
// network allowance: any other host is refused before a socket is opened.
var liveSpaceAllowedHosts = map[string]bool{
	"services.swpc.noaa.gov":  true, // NOAA SWPC (US), public and free
	"www-app3.gfz-potsdam.de": true, // GFZ Potsdam (DE) Kp nowcast, public and free
	"spaceweather.ru":         true, // IKI RAS auroral oval mirror (RU), public and free
	"img.nsmc.org.cn":         true, // NCSW/CMA daily report (CN), public and free
}

// liveSpaceDialContext allows only the allowlisted free public products, so an
// unexpected redirect or a changed catalog entry fails closed.
func liveSpaceDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if !liveSpaceAllowedHosts[strings.ToLower(host)] {
		return nil, fmt.Errorf("live space check refused unlisted host %q: this opt-in test only reaches the free public products it verifies", address)
	}
	dialer := &net.Dialer{Timeout: liveSpaceTimeout, KeepAlive: 30 * time.Second}
	return dialer.DialContext(ctx, network, address)
}

// liveSpaceTransportBase is deliberately not http.DefaultTransport (or a clone):
// the suite guard has armed the default transport's dialler and a clone inherits it.
func liveSpaceTransportBase() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           liveSpaceDialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   liveSpaceTimeout,
		ResponseHeaderTimeout: liveSpaceTimeout,
		IdleConnTimeout:       liveSpaceTimeout,
		ExpectContinueTimeout: time.Second,
	}
}

// liveSpaceTransport records what the production request actually did, so a skip
// names the real transport error instead of only the classified state.
type liveSpaceTransport struct {
	base http.RoundTripper
	mu   sync.Mutex
	err  error
	code int
}

func (transport *liveSpaceTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := transport.base.RoundTrip(request)
	transport.mu.Lock()
	transport.err = err
	if response != nil {
		transport.code = response.StatusCode
	}
	transport.mu.Unlock()
	return response, err
}

func (transport *liveSpaceTransport) recorded() (int, error) {
	transport.mu.Lock()
	defer transport.mu.Unlock()
	return transport.code, transport.err
}

// liveSpaceEvidence is the observed result of one production fetch plus the detail
// needed for an honest skip report.
type liveSpaceEvidence struct {
	ID        string
	Host      string
	HTTP      int
	State     string
	Bytes     int64
	LatencyMS int64
	UpdatedAt string
	Stale     bool
	Data      SpaceSourceData
}

// spaceSourceHost reduces a resolved URL to host:port for the log; the full URL is
// not logged because an override could carry a token.
func spaceSourceHost(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return "unparsable-url"
	}
	return parsed.Host
}

// liveSpaceFetch resolves one catalog source through the production resolver and
// fetches it through fetchSpaceSource, asserting the common success invariants.
func liveSpaceFetch(t *testing.T, id string) liveSpaceEvidence {
	t.Helper()

	spec, known := spaceSpecByID(id)
	if !known {
		t.Fatalf("live check %s: source is missing from spaceSourceCatalog", id)
	}
	if spec.EnvKey != "" {
		// Verify the shipped catalog default, not an operator override.
		t.Setenv(spec.EnvKey, "")
	}
	sourceURL, configDetail, configured := spaceSourceURL(spec, nil)
	if !configured {
		t.Skipf("live check %s skipped: production URL resolver reports not_configured (%s)", id, configDetail)
	}

	recorder := &liveSpaceTransport{base: liveSpaceTransportBase()}
	client := newSpaceSourceClient()
	client.Transport = recorder
	ctx, cancel := context.WithTimeout(context.Background(), liveSpaceTimeout)
	defer cancel()

	started := time.Now()
	outcome := fetchSpaceSource(ctx, spec, sourceURL, client, time.Now().UTC())
	elapsed := time.Since(started)
	status := outcome.Status

	evidence := liveSpaceEvidence{
		ID:        id,
		Host:      spaceSourceHost(sourceURL),
		HTTP:      status.HTTPStatus,
		State:     status.State,
		Bytes:     status.Bytes,
		LatencyMS: elapsed.Milliseconds(),
		UpdatedAt: status.UpdatedAt,
		Stale:     status.Stale,
		Data:      outcome.Data,
	}
	t.Logf("LIVE %-16s host=%-34s http=%3d state=%-14s bytes=%7d latency=%6dms updated_at=%q stale=%v",
		id, evidence.Host, evidence.HTTP, evidence.State, evidence.Bytes, evidence.LatencyMS, evidence.UpdatedAt, evidence.Stale)

	transportCode, transportErr := recorder.recorded()
	if transportCode == 0 {
		transportCode = status.HTTPStatus
	}

	switch status.State {
	case SpaceSourceOK:
		switch {
		case !outcome.HasData:
			t.Fatalf("live check %s: state ok without any normalised data", id)
		case !status.Configured:
			t.Fatalf("live check %s: state ok but source is not configured", id)
		case status.HTTPStatus != http.StatusOK:
			t.Fatalf("live check %s: state ok but HTTP status is %d", id, status.HTTPStatus)
		case status.Bytes <= 0:
			t.Fatalf("live check %s: state ok but the upstream body was empty", id)
		case parseSpaceTime(status.UpdatedAt).IsZero():
			t.Fatalf("live check %s: state ok but the product timestamp %q does not parse", id, status.UpdatedAt)
		case parseSpaceTime(status.FetchedAt).IsZero():
			t.Fatalf("live check %s: fetched_at %q is not a parsable timestamp", id, status.FetchedAt)
		}
		return evidence
	case SpaceSourceTimeout, SpaceSourceUnreachable:
		t.Skipf("live check %s skipped: upstream not reachable (state=%s http=%d transport_error=%v detail=%q) — egress/source-side condition, no adapter claim proven",
			id, status.State, transportCode, transportErr, status.Detail)
	default:
		t.Fatalf("live check %s: upstream answered (http=%d) but the shipped parser/consumer rejected it (state=%s detail=%q transport_error=%v)",
			id, status.HTTPStatus, status.State, status.Detail, transportErr)
	}
	return evidence
}

func liveFloat(value *float64) string {
	if value == nil {
		return "absent"
	}
	return strconv.FormatFloat(*value, 'f', -1, 64)
}

func liveInt(value *int) string {
	if value == nil {
		return "absent"
	}
	return strconv.Itoa(*value)
}

// TestLiveSpaceSources verifies every required adapter against its real public
// product: NOAA SWPC Kp (plus plasma, magnetometer, X-ray and protons) and the RU
// IKI RAS and CN NCSW/CMA adapters. Each subtest skips honestly when its upstream
// is unreachable; assertions inspect only values the parser produced.
func TestLiveSpaceSources(t *testing.T) {
	cases := []struct {
		id    string
		check func(t *testing.T, data SpaceSourceData)
	}{
		{"noaa_kp", checkLiveKp},
		{"noaa_plasma", checkLivePlasma},
		{"noaa_mag", checkLiveMag},
		{"noaa_xray", checkLiveXray},
		{"noaa_proton", checkLiveProton},
		{"ru_space_weather", checkLiveRU},
		{"cn_space_weather", checkLiveCN},
	}
	for _, testCase := range cases {
		t.Run(testCase.id, func(t *testing.T) {
			evidence := liveSpaceFetch(t, testCase.id)
			testCase.check(t, evidence.Data)
		})
	}
}

func checkLiveKp(t *testing.T, data SpaceSourceData) {
	t.Helper()
	if data.Kp == nil {
		t.Fatal("noaa_kp reported ok but produced no Kp value")
	}
	if *data.Kp < 0 || *data.Kp > 9 {
		t.Fatalf("noaa_kp produced Kp %.2f outside the physical 0-9 range", *data.Kp)
	}
	if len(data.KpSeries) == 0 {
		t.Fatal("noaa_kp reported ok but produced no Kp series")
	}
	first := data.KpSeries[0]
	last := data.KpSeries[len(data.KpSeries)-1]
	if parseSpaceTime(first.T).IsZero() || parseSpaceTime(last.T).IsZero() {
		t.Fatalf("noaa_kp series timestamps do not parse: first=%q last=%q", first.T, last.T)
	}
	t.Logf("LIVE VALUE noaa_kp: kp=%.2f samples=%d first=%s last=%s",
		*data.Kp, len(data.KpSeries), first.T, last.T)
}

func checkLivePlasma(t *testing.T, data SpaceSourceData) {
	t.Helper()
	if data.WindSpeed == nil {
		t.Fatal("noaa_plasma reported ok but produced no solar wind speed")
	}
	if speed := *data.WindSpeed; speed < 150 || speed > 2500 {
		t.Fatalf("noaa_plasma produced solar wind speed %.2f km/s outside the parser's physical 150-2500 band", speed)
	}
	if data.WindDensity != nil {
		if density := *data.WindDensity; density < 0 || density > 10000 {
			t.Fatalf("noaa_plasma produced density %.2f p/cm3 outside the parser's physical 0-10000 band", density)
		}
	}
	if len(data.WindSeries) == 0 {
		t.Fatal("noaa_plasma reported ok but produced no solar wind series")
	}
	t.Logf("LIVE VALUE noaa_plasma: speed_km_s=%s density_p_cm3=%s samples=%d updated_at=%q",
		liveFloat(data.WindSpeed), liveFloat(data.WindDensity), len(data.WindSeries), data.UpdatedAt)
}

func checkLiveMag(t *testing.T, data SpaceSourceData) {
	t.Helper()
	if data.Bz == nil {
		t.Fatal("noaa_mag reported ok but produced no Bz value")
	}
	if bz := *data.Bz; bz < -200 || bz > 200 {
		t.Fatalf("noaa_mag produced Bz %.2f nT outside the parser's physical -200..200 band", bz)
	}
	if data.Bt != nil {
		if bt := *data.Bt; bt < 0 || bt > 500 {
			t.Fatalf("noaa_mag produced Bt %.2f nT outside the parser's physical 0-500 band", bt)
		}
	}
	if len(data.MagSeries) == 0 {
		t.Fatal("noaa_mag reported ok but produced no IMF series")
	}
	t.Logf("LIVE VALUE noaa_mag: bt_nt=%s bz_nt=%s samples=%d updated_at=%q",
		liveFloat(data.Bt), liveFloat(data.Bz), len(data.MagSeries), data.UpdatedAt)
}

func checkLiveXray(t *testing.T, data SpaceSourceData) {
	t.Helper()
	if data.XRayFlux == nil || *data.XRayFlux <= 0 {
		t.Fatalf("noaa_xray reported ok without a positive 0.1-0.8 nm flux: %s", liveFloat(data.XRayFlux))
	}
	if data.XRayClass == nil || strings.TrimSpace(*data.XRayClass) == "" {
		t.Fatal("noaa_xray reported ok without an X-ray class")
	}
	if data.FlareMaxClass == nil || strings.TrimSpace(*data.FlareMaxClass) == "" {
		t.Fatal("noaa_xray reported ok without a 72 h maximum flare class")
	}
	if len(data.XRaySeries) == 0 {
		t.Fatal("noaa_xray reported ok but produced no X-ray series")
	}
	t.Logf("LIVE VALUE noaa_xray: class=%s flux=%.3e flux_max_72h=%s samples=%d flares=%d updated_at=%q",
		*data.XRayClass, *data.XRayFlux, *data.FlareMaxClass, len(data.XRaySeries), len(data.Flares), data.UpdatedAt)
}

func checkLiveProton(t *testing.T, data SpaceSourceData) {
	t.Helper()
	if data.ProtonFlux == nil {
		t.Fatal("noaa_proton reported ok but produced no >=10 MeV proton flux")
	}
	if *data.ProtonFlux < 0 {
		t.Fatalf("noaa_proton produced a negative flux %.3e", *data.ProtonFlux)
	}
	if len(data.ProtonSeries) == 0 {
		t.Fatal("noaa_proton reported ok but produced no proton series")
	}
	t.Logf("LIVE VALUE noaa_proton: flux_10mev=%.3e samples=%d updated_at=%q",
		*data.ProtonFlux, len(data.ProtonSeries), data.UpdatedAt)
}

func checkLiveRU(t *testing.T, data SpaceSourceData) {
	t.Helper()
	if data.AuroraMinLat == nil {
		t.Fatal("ru_space_weather reported ok but produced no auroral oval boundary latitude")
	}
	if latitude := *data.AuroraMinLat; latitude < -90 || latitude > 90 {
		t.Fatalf("ru_space_weather produced aurora_min_lat %.2f outside -90..90", latitude)
	}
	t.Logf("LIVE VALUE ru_space_weather: aurora_min_lat=%.2f (geomagnetic deg) updated_at=%q",
		*data.AuroraMinLat, data.UpdatedAt)
}

func checkLiveCN(t *testing.T, data SpaceSourceData) {
	t.Helper()
	published := 0
	for _, probability := range []*int{data.ProbMClass, data.ProbXClass, data.ProbProton} {
		if probability == nil {
			continue // the product may omit a block; the parser keeps it absent
		}
		published++
		if *probability < 0 || *probability > 100 {
			t.Fatalf("cn_space_weather produced probability %d outside 0-100", *probability)
		}
	}
	if published == 0 {
		t.Fatal("cn_space_weather reported ok but produced no forecast probability")
	}
	t.Logf("LIVE VALUE cn_space_weather: prob_m_class=%s prob_x_class=%s prob_proton=%s (whole percent, T1) updated_at=%q",
		liveInt(data.ProbMClass), liveInt(data.ProbXClass), liveInt(data.ProbProton), data.UpdatedAt)
}

// TestLiveSpaceSnapshotAssembly runs one complete assembly through
// buildSpaceWeatherSnapshot — the exact fan-out, cache, field-provenance and
// adapter-merge code the dashboard handler uses. Per-source values are asserted by
// TestLiveSpaceSources; here the integration contract is asserted: every required
// source that is reachable in this cycle reaches the assembled response with its
// dashboard field and provenance intact.
func TestLiveSpaceSnapshotAssembly(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Cleanup(resetSpaceSnapshotCache)
	for _, spec := range spaceSourceCatalog {
		if spec.EnvKey != "" {
			t.Setenv(spec.EnvKey, "")
		}
	}

	client := newSpaceSourceClient()
	client.Transport = liveSpaceTransportBase()
	ctx, cancel := context.WithTimeout(context.Background(), liveSpaceTimeout+time.Second)
	defer cancel()
	snapshot := buildSpaceWeatherSnapshot(ctx, spaceBuildOptions{
		Client:  client,
		Timeout: liveSpaceTimeout,
		Now:     time.Now().UTC(),
	})

	t.Logf("LIVE SNAPSHOT state=%s partial=%v stale=%v failed=%v", snapshot.SnapshotState, snapshot.Partial, snapshot.Stale, snapshot.FailedSources)
	if parseSpaceTime(snapshot.Timestamp).IsZero() || parseSpaceTime(snapshot.GeneratedAt).IsZero() {
		t.Fatalf("assembled snapshot timestamps do not parse: timestamp=%q generated_at=%q", snapshot.Timestamp, snapshot.GeneratedAt)
	}
	if len(snapshot.Sources) != len(spaceSourceCatalog) {
		t.Fatalf("assembled snapshot reports %d sources, catalog has %d", len(snapshot.Sources), len(spaceSourceCatalog))
	}

	// source id -> the dashboard field it owns in the assembled response.
	required := []struct{ id, field string }{
		{"noaa_kp", "kp_index"},
		{"noaa_plasma", "solar_wind_speed_km_s"},
		{"noaa_mag", "bz_vector_nt"},
		{"noaa_xray", "xray_flux"},
		{"noaa_proton", "proton_flux_10mev"},
		{"ru_space_weather", "aurora_min_lat"},
		{"cn_space_weather", "prob_m_class"},
	}
	for _, requirement := range required {
		status := snapshot.Sources[requirement.id]
		t.Logf("LIVE SNAPSHOT SOURCE %-16s state=%-14s http=%3d latency=%6dms updated_at=%q stale=%v",
			requirement.id, status.State, status.HTTPStatus, status.LatencyMS, status.UpdatedAt, status.Stale)
		if status.State != SpaceSourceOK {
			continue // honest skip of the missing integration claim; per-source test reports why
		}
		field := snapshot.Fields[requirement.field]
		if field.State != SpaceSourceOK || field.Source != requirement.id || field.UpdatedAt == "" {
			t.Fatalf("assembled %s provenance is not ok: %+v", requirement.field, field)
		}
	}
	if snapshot.SnapshotState == SpaceSnapshotUnavailable {
		t.Skipf("live snapshot skipped: no upstream was usable in this cycle (failed=%v)", snapshot.FailedSources)
	}

	// Kp is the primary indicator: if delivered, it must carry attribution and
	// plausible physics.
	if snapshot.Sources["noaa_kp"].State == SpaceSourceOK {
		if snapshot.KpIndex == nil || snapshot.KpSource != "noaa_kp" || *snapshot.KpIndex < 0 || *snapshot.KpIndex > 9 {
			t.Fatalf("assembled Kp value/source invalid: value=%v source=%q", snapshot.KpIndex, snapshot.KpSource)
		}
	}
	checkRange := func(name string, value *float64, min, max float64) {
		if value != nil && (*value < min || *value > max) {
			t.Fatalf("assembled %s %.3g outside %g..%g", name, *value, min, max)
		}
	}
	checkRange("solar wind speed", snapshot.SolarWindSpeed, 150, 2500)
	checkRange("Bz", snapshot.BzVector, -200, 200)
	checkRange("X-ray flux", snapshot.XRayFlux, 0, 1)
	checkRange("proton flux", snapshot.ProtonFlux10MeV, 0, 1e7)

	// The RU adapter owns aurora_min_lat; the dashboard field is textual
	// ("<deg>° geomagn."), so parse the numeric prefix back out.
	if snapshot.Sources["ru_space_weather"].State == SpaceSourceOK {
		if snapshot.AuroraMinLat == nil {
			t.Fatal("ru_space_weather is ok but the snapshot lost aurora_min_lat")
		}
		latitude, err := strconv.ParseFloat(strings.TrimSuffix(*snapshot.AuroraMinLat, "° geomagn."), 64)
		if err != nil || latitude < -90 || latitude > 90 {
			t.Fatalf("assembled aurora_min_lat %q is not a plausible latitude (parse_err=%v)", *snapshot.AuroraMinLat, err)
		}
	}

	// The CN adapter owns the three forecast probabilities; published ones stay
	// whole percent inside 0-100, missing blocks stay absent.
	if snapshot.Sources["cn_space_weather"].State == SpaceSourceOK {
		published := 0
		for _, probability := range []*int{snapshot.ProbMClass, snapshot.ProbXClass, snapshot.ProbProton} {
			if probability == nil {
				continue
			}
			published++
			if *probability < 0 || *probability > 100 {
				t.Fatalf("assembled forecast probability %d outside 0-100", *probability)
			}
		}
		if published == 0 {
			t.Fatal("cn_space_weather is ok but the snapshot contains no forecast probability")
		}
	}
}
