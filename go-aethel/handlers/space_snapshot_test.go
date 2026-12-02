// STATUS: DIAMANT VGT SUPREME
// Contract tests for the source-attributed space weather snapshot.
//
// Every test runs against httptest servers serving real captured SWPC/GFZ payloads
// (handlers/testdata/space/*). No test touches the external network.
package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSpaceSnapshotNoFabricatedDefaultsOnAllSourceFailure(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	overrides := map[string]string{}
	for _, spec := range spaceSourceCatalog {
		if spec.Role != "adapter" {
			overrides[spec.ID] = "https://upstream.invalid/" + spec.ID + ".json"
		}
	}
	snapshot := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       failingSpaceClient(),
		URLOverrides: overrides,
		Now:          fixedNow(),
	})

	document := marshalSpaceSnapshot(t, snapshot)
	for _, field := range spaceMeasurementFields {
		raw, present := document[field]
		if !present {
			t.Fatalf("field %q missing from snapshot; it must be explicit null, not absent", field)
		}
		if string(raw) != "null" {
			t.Fatalf("field %q = %s on total source failure; no plausible invented number is allowed", field, string(raw))
		}
	}
	if snapshot.SnapshotState != SpaceSnapshotUnavailable {
		t.Fatalf("snapshot state = %q, want %q", snapshot.SnapshotState, SpaceSnapshotUnavailable)
	}
	if !snapshot.Partial {
		t.Fatal("an unavailable snapshot must be flagged partial")
	}
	if len(snapshot.Sources) != len(spaceSourceCatalog) {
		t.Fatalf("sources map has %d entries, want one per catalog source (%d)", len(snapshot.Sources), len(spaceSourceCatalog))
	}
	for id, status := range snapshot.Sources {
		if status.State == SpaceSourceOK {
			t.Fatalf("source %q reported ok although every fetch failed", id)
		}
	}
	for _, id := range []string{"ru_space_weather", "cn_space_weather"} {
		status := snapshot.Sources[id]
		if status.State != SpaceSourceUnreachable {
			t.Fatalf("adapter %q state = %q, want unreachable (documented default URL, failing client)", id, status.State)
		}
		if !status.Configured {
			t.Fatalf("adapter %q must be configured from its documented default URL", id)
		}
	}
	// Derived values must not survive without their input.
	for _, field := range []string{"kp_status", "g_scale", "dst_status", "r_scale", "s_scale", "geo_forecast"} {
		if snapshot.Fields[field].State == SpaceSourceOK {
			t.Fatalf("derived field %q reported available without a measured input", field)
		}
	}
}

func TestSpaceSnapshotPartialKeepsOnlyDeliveredFields(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	server := newSpaceFixtureServer(t)
	overrides := allSpaceOverrides(server.URL)
	client := &http.Client{Timeout: 2 * time.Second}

	snapshot := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       client,
		URLOverrides: overrides,
		Now:          fixedNow(),
	})
	if snapshot.SnapshotState != SpaceSnapshotOK {
		t.Fatalf("state = %q, want ok (all NOAA fixtures served)", snapshot.SnapshotState)
	}
	if snapshot.KpIndex == nil || *snapshot.KpIndex != 0.67 {
		t.Fatalf("kp = %v, want measured 0.67 from the SWPC fixture", snapshot.KpIndex)
	}
	if snapshot.SolarWindSpeed == nil || *snapshot.SolarWindSpeed != 403.49 {
		t.Fatalf("solar wind speed = %v, want measured 403.49", snapshot.SolarWindSpeed)
	}
	if snapshot.BzVector == nil || *snapshot.BzVector != -1.62 {
		t.Fatalf("bz = %v, want measured -1.62", snapshot.BzVector)
	}
	if snapshot.DstIndex == nil || *snapshot.DstIndex != -9 {
		t.Fatalf("dst = %v, want measured -9", snapshot.DstIndex)
	}
	if snapshot.SunspotCount == nil || *snapshot.SunspotCount != 46 {
		t.Fatalf("ssn = %v, want measured 46", snapshot.SunspotCount)
	}
	if snapshot.Sources["noaa_kp"].State != SpaceSourceOK || snapshot.Sources["noaa_kp"].UpdatedAt == "" {
		t.Fatalf("kp source must be ok with a timestamp: %+v", snapshot.Sources["noaa_kp"])
	}
	if snapshot.Fields["kp_index"].State != SpaceSourceOK {
		t.Fatalf("kp_index field state = %q, want ok", snapshot.Fields["kp_index"].State)
	}
	if !snapshot.Fields["g_scale"].Derived {
		t.Fatal("g_scale is derived from Kp and must be flagged derived")
	}
	if snapshot.Fields["prob_m_class"].State != SpaceSourceOK || snapshot.ProbMClass == nil {
		t.Fatalf("probability field must be filled by the verified CN adapter: %+v", snapshot.Fields["prob_m_class"])
	}
	if snapshot.Fields["aurora_min_lat"].State != SpaceSourceOK || snapshot.AuroraMinLat == nil {
		t.Fatalf("aurora_min_lat must be filled by the verified RU adapter: %+v", snapshot.Fields["aurora_min_lat"])
	}

	// Partial run: only Kp is served, everything else fails.
	resetSpaceSnapshotCache()
	server.setFail("gfz_kp_nowcast.txt", true)
	server.setFail("rtsw_wind_1m.json", true)
	server.setFail("rtsw_mag_1m.json", true)
	server.setFail("xrays_3day.json", true)
	server.setFail("protons_6h.json", true)
	server.setFail("solar_cycle_observed.json", true)
	server.setFail("kyoto_dst.json", true)
	server.setFail("ovation_hemi_power.txt", true)

	partial := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       client,
		URLOverrides: overrides,
		Now:          fixedNow(),
	})
	if partial.SnapshotState != SpaceSnapshotPartial {
		t.Fatalf("state = %q, want partial", partial.SnapshotState)
	}
	if partial.KpIndex == nil {
		t.Fatal("Kp must survive when its source is served")
	}
	if partial.SolarWindSpeed != nil || partial.BtTotal != nil || partial.DstIndex != nil {
		t.Fatal("failed sources must not produce values")
	}
	if len(partial.FailedSources) != 8 {
		t.Fatalf("failed sources = %v, want the 8 failed NOAA/GFZ sources", partial.FailedSources)
	}
	document := marshalSpaceSnapshot(t, partial)
	if string(document["solar_wind_speed_km_s"]) != "null" {
		t.Fatalf("wind field = %s, want null", string(document["solar_wind_speed_km_s"]))
	}
	if string(document["dst_index_nt"]) != "null" {
		t.Fatalf("dst field = %s, want null", string(document["dst_index_nt"]))
	}
	// The RU/CN products are independent of NOAA/GFZ and must survive the failure.
	if partial.ProbMClass == nil || partial.AuroraMinLat == nil {
		t.Fatal("adapter values must survive a NOAA/GFZ partial failure")
	}
	if string(document["prob_m_class"]) != "1" {
		t.Fatalf("adapter probability in partial snapshot = %s, want 1", string(document["prob_m_class"]))
	}
}

func TestSpaceSnapshotStaleFallbackKeepsTimestamps(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	server := newSpaceFixtureServer(t)
	overrides := allSpaceOverrides(server.URL)
	okClient := &http.Client{Timeout: 2 * time.Second}
	first := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       okClient,
		URLOverrides: overrides,
		Now:          fixedNow(),
	})
	if first.SnapshotState != SpaceSnapshotOK {
		t.Fatalf("first snapshot state = %q", first.SnapshotState)
	}

	// Upstreams now fail; the cached measurement must be reused, marked, and timestamped.
	staleNow := fixedNow().Add(25 * time.Minute)
	stale := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       failingSpaceClient(),
		URLOverrides: overrides,
		Now:          staleNow,
	})
	if stale.KpIndex == nil || *stale.KpIndex != *first.KpIndex {
		t.Fatalf("cached Kp not reused: %v", stale.KpIndex)
	}
	source := stale.Sources["noaa_kp"]
	if source.State != SpaceSourceUnreachable {
		t.Fatalf("failed source state = %q, want unreachable", source.State)
	}
	if !source.UsingCached || !source.Stale {
		t.Fatalf("cached source must be marked using_cached+stale: %+v", source)
	}
	if source.UpdatedAt != first.Sources["noaa_kp"].UpdatedAt {
		t.Fatalf("cached source timestamp changed: %q -> %q", first.Sources["noaa_kp"].UpdatedAt, source.UpdatedAt)
	}
	if !stale.Fields["kp_index"].Stale {
		t.Fatal("field must be flagged stale when it comes from the cache")
	}
	if !stale.Stale || stale.SnapshotState != SpaceSnapshotPartial {
		t.Fatalf("stale snapshot flags wrong: stale=%v state=%q", stale.Stale, stale.SnapshotState)
	}
}

func TestSpaceSnapshotReportsTimeoutState(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	server := newSpaceFixtureServer(t)
	server.setSlow("noaa_kp_1m.json", true)
	overrides := allSpaceOverrides(server.URL)
	snapshot := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       &http.Client{Timeout: 2 * time.Second},
		URLOverrides: overrides,
		Now:          fixedNow(),
		Timeout:      40 * time.Millisecond,
	})
	status := snapshot.Sources["noaa_kp"]
	if status.State != SpaceSourceTimeout {
		t.Fatalf("slow source state = %q detail=%q, want timeout", status.State, status.Detail)
	}
	// The GFZ fallback still delivered Kp, so the value exists — but its provenance
	// must switch to the source that actually answered.
	if snapshot.KpSource != "gfz_kp" {
		t.Fatalf("Kp source = %q, want gfz_kp fallback", snapshot.KpSource)
	}
	if snapshot.KpIndex == nil {
		t.Fatal("GFZ fallback Kp must be present when SWPC timed out")
	}
	if snapshot.SnapshotState != SpaceSnapshotPartial {
		t.Fatalf("state = %q, want partial", snapshot.SnapshotState)
	}
}

func TestSpaceSnapshotRetryFailedRefetchesOnlyFailedSources(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	server := newSpaceFixtureServer(t)
	overrides := allSpaceOverrides(server.URL)
	client := &http.Client{Timeout: 2 * time.Second}
	server.setFail("rtsw_wind_1m.json", true)
	first := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       client,
		URLOverrides: overrides,
		Now:          fixedNow(),
	})
	if first.SolarWindSpeed != nil {
		t.Fatal("failed plasma source must not deliver a wind value")
	}

	server.setFail("rtsw_wind_1m.json", false)
	server.resetHits()
	retried := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       client,
		URLOverrides: overrides,
		RetryFailed:  true,
		Now:          fixedNow().Add(time.Minute),
	})
	if retried.SolarWindSpeed == nil || *retried.SolarWindSpeed != 403.49 {
		t.Fatalf("retry did not refill the failed source: %v", retried.SolarWindSpeed)
	}
	for _, file := range []string{"noaa_kp_1m.json", "rtsw_mag_1m.json", "xrays_3day.json", "protons_6h.json", "solar_cycle_observed.json", "kyoto_dst.json", "ovation_hemi_power.txt", "gfz_kp_nowcast.txt"} {
		if hits := server.hitCount(file); hits != 0 {
			t.Fatalf("retry=failed refetched healthy source %q (%d hits)", file, hits)
		}
	}
	if hits := server.hitCount("rtsw_wind_1m.json"); hits != 1 {
		t.Fatalf("failed source fetched %d times, want exactly 1", hits)
	}
}

func TestHandleSpaceWeatherStatusContract(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	original := spaceSnapshotBuilder
	t.Cleanup(func() { spaceSnapshotBuilder = original })
	calls := 0
	retrySeen := false
	spaceSnapshotBuilder = func(_ context.Context, opts spaceBuildOptions) SpaceWeatherResponse {
		calls++
		if opts.RetryFailed {
			retrySeen = true
		}
		return SpaceWeatherResponse{
			Timestamp:     fixedNow().Format(time.RFC3339),
			GeneratedAt:   fixedNow().Format(time.RFC3339),
			SnapshotState: SpaceSnapshotPartial,
			Partial:       true,
			FailedSources: []string{"noaa_plasma"},
			Sources: map[string]SpaceSourceStatus{
				"noaa_kp": {ID: "noaa_kp", State: SpaceSourceOK, Configured: true},
			},
			Fields: map[string]SpaceFieldState{
				"kp_index": {Source: "noaa_kp", State: SpaceSourceOK},
			},
		}
	}

	methodReq := httptest.NewRequest(http.MethodPost, "/v1/space/weather", nil)
	methodRec := httptest.NewRecorder()
	HandleSpaceWeather(methodRec, methodReq)
	if methodRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", methodRec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/space/weather", nil)
	rec := httptest.NewRecorder()
	HandleSpaceWeather(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 even for a partial snapshot", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("content-type = %q", got)
	}
	if got := rec.Header().Get("X-Weather-Cache"); got != SpaceCacheMiss {
		t.Fatalf("cache header = %q, want miss", got)
	}
	if got := rec.Header().Get("X-Snapshot-State"); got != SpaceSnapshotPartial {
		t.Fatalf("snapshot state header = %q", got)
	}
	var document map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &document); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	for _, key := range []string{"sources", "fields", "snapshot_state", "failed_sources"} {
		if _, ok := document[key]; !ok {
			t.Fatalf("response missing contract key %q", key)
		}
	}

	// Fresh cache: the builder must not run twice within the TTL.
	callsBefore := calls
	rec = httptest.NewRecorder()
	HandleSpaceWeather(rec, httptest.NewRequest(http.MethodGet, "/v1/space/weather", nil))
	if got := rec.Header().Get("X-Weather-Cache"); got != SpaceCacheHit {
		t.Fatalf("second request cache header = %q, want hit", got)
	}
	if calls != callsBefore {
		t.Fatalf("fresh cache must not rebuild the snapshot (calls %d -> %d)", callsBefore, calls)
	}

	// refresh=1 forces a rebuild; retry=failed propagates to the builder.
	rec = httptest.NewRecorder()
	HandleSpaceWeather(rec, httptest.NewRequest(http.MethodGet, "/v1/space/weather?refresh=1", nil))
	if got := rec.Header().Get("X-Weather-Cache"); got != SpaceCacheMiss {
		t.Fatalf("refresh cache header = %q", got)
	}
	rec = httptest.NewRecorder()
	HandleSpaceWeather(rec, httptest.NewRequest(http.MethodGet, "/v1/space/weather?retry=failed", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("retry status = %d", rec.Code)
	}
	if !retrySeen {
		t.Fatal("retry=failed was not propagated to the snapshot builder")
	}
}

func TestHandleSpaceWeatherAllSourcesDownIsExplicit(t *testing.T) {
	resetSpaceSnapshotCache()
	original := spaceSnapshotBuilder
	t.Cleanup(func() { spaceSnapshotBuilder = original })
	spaceSnapshotBuilder = func(_ context.Context, _ spaceBuildOptions) SpaceWeatherResponse {
		failing := SpaceWeatherResponse{
			Timestamp:     fixedNow().Format(time.RFC3339),
			GeneratedAt:   fixedNow().Format(time.RFC3339),
			SnapshotState: SpaceSnapshotUnavailable,
			Partial:       true,
			FailedSources: []string{"noaa_kp"},
			Sources: map[string]SpaceSourceStatus{
				"noaa_kp": {ID: "noaa_kp", State: SpaceSourceUnreachable, Configured: true},
			},
			Fields: map[string]SpaceFieldState{
				"kp_index": {Source: "noaa_kp", State: SpaceSourceUnreachable},
			},
		}
		return failing
	}
	rec := httptest.NewRecorder()
	HandleSpaceWeather(rec, httptest.NewRequest(http.MethodGet, "/v1/space/weather", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (partial snapshot contract)", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"snapshot_state":"unavailable"`) {
		t.Fatalf("missing unavailable state: %s", body)
	}
	if !strings.Contains(body, `"kp_index":null`) {
		t.Fatalf("Kp must be explicit null when no source delivered it: %s", body)
	}
}
