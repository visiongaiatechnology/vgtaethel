package geoint

// STATUS: DIAMANT VGT SUPREME
//
// GEOINT COLLECTOR CONTRACTS — SPH-004, SPH-212, SPH-221, SPH-223
//
// This package had no test file at all, so three collectors that published fabricated
// operational picture were guarded by nothing but the compiler. These tests encode the
// failures that were found:
//
//   - vessels seeded ten invented ships with Source "ais", Freshness 1.0, Confidence 95 and
//     a timestamp of now, and reported SourceStatus "OK"
//   - hazards replaced five distinct FIRMS failure paths with seven invented fire hotspots
//     labelled Source "nasa_firms", returning nil as the error each time, which meant the
//     caller's existing DEGRADED branch could never fire
//   - cctv published twenty cameras as verified without opening a single connection
//
// Every test here is hermetic. No test contacts a public host: the outbound client is
// replaced with a stub transport, and where a real request would be required the test
// asserts the refusal instead and says so.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// stubTransport answers every request from a canned handler, so no test opens a socket.
type stubTransport struct {
	status      int
	contentType string
	body        string
	err         error
}

func (s stubTransport) RoundTrip(*http.Request) (*http.Response, error) {
	if s.err != nil {
		return nil, s.err
	}
	header := make(http.Header)
	if s.contentType != "" {
		header.Set("Content-Type", s.contentType)
	}
	return &http.Response{
		StatusCode: s.status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Request:    &http.Request{Method: http.MethodGet},
	}, nil
}

func statusFor(t *testing.T, bus *GeoEntityBus, key string) CollectorStatus {
	t.Helper()
	all := bus.GetStatus()
	status, ok := all.Collectors[key]
	if !ok {
		t.Fatalf("collector %q reported no status at all", key)
	}
	return status
}

// ── Vessels ─────────────────────────────────────────────────────────────────────────────

// TestVesselsWithoutAFeedPublishNothingAndSaySo covers the defect directly.
//
// The collector used to answer a request for vessel positions with ten invented ships,
// each carrying Source "ais", Freshness 1.0, Confidence 95 and the current time, and report
// SourceStatus "OK" with ActiveCount 10. A false statement about where ships are is worse
// than an empty result, because it carries a source label that says it was observed.
func TestVesselsWithoutAFeedPublishNothingAndSaySo(t *testing.T) {
	bus := NewGeoEntityBus()
	collector := NewVesselCollector(bus)

	entities, err := collector.Refresh(context.Background())
	if err != nil {
		t.Fatalf("refresh with no feed returned an error rather than an empty result: %v", err)
	}
	if len(entities) != 0 {
		t.Fatalf("no feed is configured, yet %d vessel entities were produced", len(entities))
	}

	status := statusFor(t, bus, "vessels")
	if status.SourceStatus != "OFFLINE" {
		t.Errorf("source status is %q, want OFFLINE — there is no feed", status.SourceStatus)
	}
	if status.Enabled {
		t.Error("collector reports itself enabled with no feed configured")
	}
	if status.ActiveCount != 0 {
		t.Errorf("active count is %d, want 0", status.ActiveCount)
	}
	if strings.TrimSpace(status.LastError) == "" {
		t.Error("no reason is given for the absent source, so the operator cannot tell why the layer is empty")
	}
}

// TestVesselsNeverInventAnAISSource covers the property rather than the instance: nothing
// may be published as received AIS traffic unless it arrived as an AIS message. A future
// seeding path would fail here instead of shipping.
func TestVesselsNeverInventAnAISSource(t *testing.T) {
	bus := NewGeoEntityBus()
	collector := NewVesselCollector(bus)

	if _, err := collector.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}

	for _, entity := range bus.ListAll(0) {
		if entity.Type != TypeVessel {
			continue
		}
		t.Errorf("a vessel entity exists without an ingested AIS message: %s (%s)", entity.ID, entity.Label)
	}
}

// TestVesselIngestStillWorks is the counterpart: the live path must survive the hardening.
// The entity is built from a received message and nothing is invented.
//
// The method takes the raw envelope and returns only an error, so the published entity is
// read back from the bus.
func TestVesselIngestStillWorks(t *testing.T) {
	bus := NewGeoEntityBus()
	collector := NewVesselCollector(bus)

	raw := []byte(`{
		"MessageType": "PositionReport",
		"MetaData": {"MMSI": 211234567, "ShipName": "TESTVESSEL", "latitude": 53.55, "longitude": 9.99},
		"Message": {
			"PositionReport": {"Cog": 90.0, "Sog": 10.0, "TrueHeading": 511},
			"ShipStaticData": {"Type": 70, "Destination": "HAMBURG"}
		}
	}`)

	if err := collector.IngestAISMessage(raw); err != nil {
		t.Fatalf("ingest of a received message failed: %v", err)
	}

	entity, ok := bus.Get("vessel:211234567")
	if !ok {
		t.Fatal("an ingested message did not reach the bus")
	}
	if entity.Source != "ais" {
		t.Errorf("an ingested message is published with source %q, want ais", entity.Source)
	}
	if entity.Label != "TESTVESSEL" {
		t.Errorf("name from the message was not used: %q", entity.Label)
	}
	if entity.Position.Latitude != 53.55 || entity.Position.Longitude != 9.99 {
		t.Errorf("position was altered: %v", entity.Position)
	}
	// Heading 511 means "not available"; falling back to the course is the documented
	// behaviour of this code and is not an invention.
	if entity.Position.Heading != 90.0 {
		t.Errorf("unavailable heading did not fall back to course: %v", entity.Position.Heading)
	}
}

// TestVesselIngestRejectsUnusableMessages covers the failure paths of the live feed. Each of
// these must produce nothing rather than a placed vessel.
func TestVesselIngestRejectsUnusableMessages(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"malformed json", `{"MetaData": `},
		{"zero mmsi", `{"MetaData": {"MMSI": 0, "latitude": 53.5, "longitude": 9.9}}`},
		{"null island", `{"MetaData": {"MMSI": 211234567, "latitude": 0, "longitude": 0}}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bus := NewGeoEntityBus()
			collector := NewVesselCollector(bus)

			if err := collector.IngestAISMessage([]byte(tc.raw)); err != nil {
				// A reported error is an acceptable outcome; it is not silent.
				return
			}
			if entities := bus.ListAll(0); len(entities) != 0 {
				t.Errorf("an unusable message produced %d entities", len(entities))
			}
		})
	}
}

// ── Hazards: NASA FIRMS ─────────────────────────────────────────────────────────────────

// TestFIRMSWithoutAKeyReportsAbsenceNotFabricatedFires covers the primary defect: with no
// key the collector answered with seven invented thermal anomalies attributed to NASA.
func TestFIRMSWithoutAKeyReportsAbsenceNotFabricatedFires(t *testing.T) {
	bus := NewGeoEntityBus()
	collector := NewHazardsCollector(bus, "") // no API key

	fires, err := collector.fetchFIRMSFires(context.Background())
	if err == nil {
		t.Fatal("no API key was configured, yet no error was reported")
	}
	if !errors.Is(err, errFIRMSNotConfigured) {
		t.Errorf("the error does not identify an absent source: %v", err)
	}
	if len(fires) != 0 {
		t.Fatalf("no key is configured, yet %d fire entities were produced", len(fires))
	}
}

// TestFIRMSFailurePathsReportTheirCause covers each of the five paths that used to return
// fabricated data with a nil error. The caller already had a DEGRADED branch and a
// LastError field; it could never fire because the error never arrived.
func TestFIRMSFailurePathsReportTheirCause(t *testing.T) {
	cases := []struct {
		name    string
		stub    stubTransport
		wantSub string
	}{
		{
			name:    "server error",
			stub:    stubTransport{status: http.StatusInternalServerError, contentType: "text/plain", body: "boom"},
			wantSub: "500",
		},
		{
			name:    "html error page served with 200",
			stub:    stubTransport{status: http.StatusOK, contentType: "text/html", body: "<html>not a csv</html>\n"},
			wantSub: "enthielt keine",
		},
		{
			name:    "empty body",
			stub:    stubTransport{status: http.StatusOK, contentType: "text/csv", body: ""},
			wantSub: "enthielt keine",
		},
		{
			name:    "no csv rows",
			stub:    stubTransport{status: http.StatusOK, contentType: "text/csv", body: "header,only\n"},
			wantSub: "enthielt keine",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bus := NewGeoEntityBus()
			collector := NewHazardsCollector(bus, "test-key")
			collector.client = &http.Client{Transport: tc.stub, Timeout: 5 * time.Second}

			fires, err := collector.fetchFIRMSFires(context.Background())
			if err == nil {
				t.Fatalf("the failure was swallowed and %d entities were returned", len(fires))
			}
			if len(fires) != 0 {
				t.Errorf("a failed request produced %d entities", len(fires))
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error %q does not identify the cause (want it to mention %q)", err, tc.wantSub)
			}
		})
	}
}

// TestFIRMSValidResponseIsParsed is the positive path: a real answer must still be used.
func TestFIRMSValidResponseIsParsed(t *testing.T) {
	// Columns as published by the FIRMS country CSV endpoint.
	body := "country_id,latitude,longitude,bright_ti4,scan,track,acq_date,acq_time,confidence,version,frp,daynight\n" +
		"DE,52.5000,13.4000,330.1,0.4,0.4,2026-10-06,1205,n,12.3,0.0,45.6\n" +
		"DE,48.1000,11.5000,310.7,0.4,0.4,2026-10-06,1207,h,12.4,0.0,52.1\n"

	bus := NewGeoEntityBus()
	collector := NewHazardsCollector(bus, "test-key")
	collector.client = &http.Client{
		Transport: stubTransport{status: http.StatusOK, contentType: "text/csv", body: body},
		Timeout:   5 * time.Second,
	}

	fires, err := collector.fetchFIRMSFires(context.Background())
	if err != nil {
		t.Fatalf("a valid response was rejected: %v", err)
	}
	if len(fires) != 2 {
		t.Fatalf("parsed %d fires from 2 rows", len(fires))
	}
	for _, fire := range fires {
		if fire.Source != "nasa_firms" {
			t.Errorf("fire published with source %q, want nasa_firms", fire.Source)
		}
		if fire.Type != TypeFire {
			t.Errorf("entity type is %q, want %q", fire.Type, TypeFire)
		}
		if fire.Position.Latitude == 0 && fire.Position.Longitude == 0 {
			t.Error("fire was placed at null island, so its coordinates were not parsed")
		}
		if fire.Timestamp.IsZero() {
			t.Error("fire carries no observation time")
		}
	}
}

// ── CCTV ────────────────────────────────────────────────────────────────────────────────

// TestCameraCatalogueIsNeverPreVerified covers the invariant that mattered most: the builder
// knows only the catalogue entry, so it must not assert that a camera is live. Refresh sets
// these three fields on the entries that actually answered.
func TestCameraCatalogueIsNeverPreVerified(t *testing.T) {
	bus := NewGeoEntityBus()
	collector := NewCCTVCollector(bus)

	catalogue := collector.buildStandardCameraMesh()
	if len(catalogue) == 0 {
		t.Fatal("the camera catalogue is empty, so this test proves nothing")
	}

	for _, camera := range catalogue {
		if camera.Freshness != 0 {
			t.Errorf("%s has freshness %v before any request was made", camera.ID, camera.Freshness)
		}
		if camera.Confidence != 0 {
			t.Errorf("%s has confidence %d before any request was made", camera.ID, camera.Confidence)
		}
		if !camera.Timestamp.IsZero() {
			t.Errorf("%s carries an observation time of %v that nothing established", camera.ID, camera.Timestamp)
		}
	}
}

// TestCameraCatalogueEntriesCarryAFrameURL is a composition invariant: a camera with no URL
// can never be verified, so it would sit in the catalogue failing every cycle.
func TestCameraCatalogueEntriesCarryAFrameURL(t *testing.T) {
	bus := NewGeoEntityBus()
	collector := NewCCTVCollector(bus)

	for _, camera := range collector.buildStandardCameraMesh() {
		frameURL, _ := camera.Metadata["frame_url"].(string)
		if strings.TrimSpace(frameURL) == "" {
			t.Errorf("%s has no frame_url and can never be verified", camera.ID)
		}
		if !strings.HasPrefix(frameURL, "https://") {
			t.Errorf("%s uses a non-HTTPS frame URL: %s", camera.ID, frameURL)
		}
	}
}

// TestCameraProbeRefusesLocalhost documents why the success path of the probe is not tested
// here: the guard is an allowlist of camera hosts with ports restricted to 80 and 443, so a
// local server is refused by design. SPH-223 forbids reaching the real feeds from a test.
func TestCameraProbeRefusesLocalhost(t *testing.T) {
	bus := NewGeoEntityBus()
	collector := NewCCTVCollector(bus)

	cases := []struct {
		name string
		url  string
	}{
		{"loopback with an arbitrary port", "http://127.0.0.1:8080/frame.jpg"},
		{"unlisted host", "https://example.com/frame.jpg"},
		{"unlisted host on a high port", "https://example.com:8443/frame.jpg"},
		{"no scheme", "//example.com/frame.jpg"},
		{"empty", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			verified, reason := collector.probeCameraFrame(context.Background(), tc.url)
			if verified {
				t.Fatalf("%q was accepted as a live camera", tc.url)
			}
			if strings.TrimSpace(reason) == "" {
				t.Error("the refusal gives no reason, so the operator cannot tell a dead camera from a rejected one")
			}
		})
	}
}

// TestCameraCatalogueHostsAreAllowlisted ties the catalogue to the guard. An entry whose host
// is not in allowedCameraFrameHosts would be rejected by the probe on every cycle forever,
// which is a silent permanent failure rather than a visible one.
func TestCameraCatalogueHostsAreAllowlisted(t *testing.T) {
	bus := NewGeoEntityBus()
	collector := NewCCTVCollector(bus)

	for _, camera := range collector.buildStandardCameraMesh() {
		frameURL, _ := camera.Metadata["frame_url"].(string)
		if frameURL == "" {
			continue
		}
		parsed, err := url.Parse(frameURL)
		if err != nil {
			t.Errorf("%s has an unparseable frame URL: %v", camera.ID, err)
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
		if _, allowed := allowedCameraFrameHosts[host]; !allowed {
			t.Errorf("%s points at %q, which the camera guard will always reject", camera.ID, host)
		}
	}
}
