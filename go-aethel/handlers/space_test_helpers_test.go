// STATUS: DIAMANT VGT SUPREME
// Shared fixtures for the source-attributed space weather contract tests.
// All payloads come from real captured SWPC/GFZ/IKI/NCSW responses under
// testdata/space/.
package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// spaceFixtureServer serves captured payloads by file name and records hits.
type spaceFixtureServer struct {
	URL  string
	mu   sync.Mutex
	hits map[string]int
	fail map[string]bool
	slow map[string]bool
}

func newSpaceFixtureServer(t *testing.T) *spaceFixtureServer {
	t.Helper()
	fixtures := &spaceFixtureServer{hits: map[string]int{}, fail: map[string]bool{}, slow: map[string]bool{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		fixtures.mu.Lock()
		fixtures.hits[name]++
		failed := fixtures.fail[name]
		slow := fixtures.slow[name]
		fixtures.mu.Unlock()
		if slow {
			time.Sleep(300 * time.Millisecond)
		}
		if failed {
			http.Error(w, "fixture failure", http.StatusServiceUnavailable)
			return
		}
		body, err := os.ReadFile(filepath.Join("testdata", "space", name))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		switch {
		case strings.HasSuffix(name, ".xml"):
			w.Header().Set("Content-Type", "text/xml; charset=utf-8")
		case strings.HasSuffix(name, ".txt"):
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		default:
			w.Header().Set("Content-Type", "application/json")
		}
		_, _ = w.Write(body)
	}))
	fixtures.URL = server.URL
	t.Cleanup(server.Close)
	return fixtures
}

func (s *spaceFixtureServer) setFail(name string, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail[name] = failed
}

func (s *spaceFixtureServer) setSlow(name string, slow bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.slow[name] = slow
}

func (s *spaceFixtureServer) resetHits() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hits = map[string]int{}
}

func (s *spaceFixtureServer) hitCount(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[name]
}

// allSpaceOverrides routes every catalog source at the loopback fixture server, so
// snapshot tests stay hermetic while exercising every verified parser including the
// RU/CN adapters.
func allSpaceOverrides(base string) map[string]string {
	return map[string]string{
		"noaa_kp":          base + "/noaa_kp_1m.json",
		"gfz_kp":           base + "/gfz_kp_nowcast.txt",
		"noaa_plasma":      base + "/rtsw_wind_1m.json",
		"noaa_mag":         base + "/rtsw_mag_1m.json",
		"noaa_xray":        base + "/xrays_3day.json",
		"noaa_proton":      base + "/protons_6h.json",
		"noaa_ssn":         base + "/solar_cycle_observed.json",
		"noaa_dst":         base + "/kyoto_dst.json",
		"noaa_ovation":     base + "/ovation_hemi_power.txt",
		"ru_space_weather": base + "/iki_auroral_oval_boundaries.txt",
		"cn_space_weather": base + "/ncsw_daily_report.xml",
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func failingSpaceClient() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network disabled by test")
	})}
}

func fixedNow() time.Time { return time.Date(2026, 11, 30, 13, 30, 0, 0, time.UTC) }

func marshalSpaceSnapshot(t *testing.T, snapshot SpaceWeatherResponse) map[string]json.RawMessage {
	t.Helper()
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(payload, &document); err != nil {
		t.Fatalf("snapshot is not valid JSON: %v", err)
	}
	return document
}

// every reported measurement, including derived classifications and the fields that
// have no verified upstream at all.
var spaceMeasurementFields = []string{
	"kp_index", "kp_status", "g_scale", "r_scale", "s_scale",
	"solar_wind_speed_km_s", "solar_wind_density_p_cm3", "bt_total_nt", "bz_vector_nt",
	"dst_index_nt", "dst_status",
	"solar_xray_flux_class", "xray_flux", "proton_flux_10mev", "sunspot_count",
	"flare_max_72h", "flare_last_class", "flare_last_time",
	"geomagnetic_field_status", "aurora_activity_level", "aurora_min_lat",
	"aurora_confidence", "aurora_hemispheric_power_gw", "aurora_north_power_gw",
	"aurora_south_power_gw", "prob_m_class", "prob_x_class", "prob_proton",
	"geo_forecast", "recent_flares",
}
