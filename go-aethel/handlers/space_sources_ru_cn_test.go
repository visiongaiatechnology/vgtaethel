// STATUS: DIAMANT VGT SUPREME
// Contract tests for the verified RU (IKI RAS) and CN (NCSW/CMA) adapters.
// Every payload comes from handlers/testdata/space/*; no test touches the network.
package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readSpaceFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "space", name))
	if err != nil {
		t.Fatalf("read fixture %q: %v", name, err)
	}
	return body
}

func TestParseIKIAuroralOvalBoundariesRejectsInvalidPayloads(t *testing.T) {
	valid := string(readSpaceFixture(t, "iki_auroral_oval_boundaries.txt"))
	withoutTimestamp := valid
	if index := strings.Index(withoutTimestamp, "Updated at:"); index >= 0 {
		withoutTimestamp = withoutTimestamp[:index]
	}
	cases := []struct {
		name string
		body string
	}{
		{"empty", ""},
		{"foreign weather JSON", string(readSpaceFixture(t, "noaa_kp_1m.json"))},
		{"missing equatorward section", strings.Replace(valid, "Equatorward boundary of the auroral oval", "Equatorward boundary", 1)},
		{"missing latitude row", strings.Replace(valid, "Geomagnetic latitude, degrees: 62 62", "Breiten: 62 62", 1)},
		{"23 stations only", strings.Replace(valid,
			"62 62 63 63 64 65 66 67 68 69 71 72 72 72 72 71 70 69 68 67 66 65 64 63",
			"62 62 63 63 64 65 66 67 68 69 71 72 72 72 72 71 70 69 68 67 66 65 64", 1)},
		{"latitude out of range", strings.Replace(valid,
			"62 62 63 63 64 65 66 67 68 69 71 72 72 72 72 71 70 69 68 67 66 65 64 63",
			"62 62 63 63 64 65 66 67 68 69 71 72 500 72 72 71 70 69 68 67 66 65 64 63", 1)},
		{"missing updated timestamp", withoutTimestamp},
		{"unparsable updated timestamp", strings.Replace(valid, "UT  15:05, 30.11.2026", "UT  15:05, 30-11-2026", 1)},
	}
	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			data, err := parseIKIAuroralOvalBoundaries([]byte(testCase.body))
			if err == nil {
				t.Fatalf("payload accepted: %+v", data)
			}
			if data.AuroraMinLat != nil {
				t.Fatalf("rejected payload still produced a value: %v", *data.AuroraMinLat)
			}
		})
	}
}

func TestParseNCSWDailyReportRejectsInvalidPayloads(t *testing.T) {
	valid := string(readSpaceFixture(t, "ncsw_daily_report.xml"))
	cases := []struct {
		name string
		body string
	}{
		{"empty", ""},
		{"foreign weather JSON", string(readSpaceFixture(t, "noaa_kp_1m.json"))},
		{"wrong root element", strings.Replace(valid, "<DailyReport>", "<WeeklyReport>", 1)},
		{"missing probabilities", "<DailyReport><VERIFY_TIME_UTC>2026-11-30 01:03</VERIFY_TIME_UTC></DailyReport>"},
		{"probability above 100", strings.Replace(valid, "<SOLAR_FORECAST_CN_YBFX_FLARE_M_24_T1>1<", "<SOLAR_FORECAST_CN_YBFX_FLARE_M_24_T1>150<", 1)},
		{"probability not an integer", strings.Replace(valid, "<SOLAR_FORECAST_CN_YBFX_FLARE_X_24_T1>1<", "<SOLAR_FORECAST_CN_YBFX_FLARE_X_24_T1>1.5<", 1)},
		{"missing UTC timestamp", strings.Replace(strings.Replace(valid,
			"<VERIFY_TIME_UTC>2026-11-30 01:03</VERIFY_TIME_UTC>", "", 1),
			"<EDIT_DATE_UTC>2026-11-30 01:03</EDIT_DATE_UTC>", "", 1)},
	}
	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			data, err := parseNCSWDailyReport([]byte(testCase.body))
			if err == nil {
				t.Fatalf("payload accepted: %+v", data)
			}
			if data.ProbMClass != nil || data.ProbXClass != nil || data.ProbProton != nil {
				t.Fatal("rejected payload still produced probabilities")
			}
		})
	}
}

func TestParseNCSWDailyReportKeepsAbsentProbabilitiesAbsent(t *testing.T) {
	body := "<DailyReport>" +
		"<VERIFY_TIME_UTC>2026-11-30 01:03</VERIFY_TIME_UTC>" +
		"<SOLAR_FORECAST_CN_YBFX_FLARE_M_24_T1>5</SOLAR_FORECAST_CN_YBFX_FLARE_M_24_T1>" +
		"<SOLAR_FORECAST_CN_YBFX_FLARE_X_24_T1></SOLAR_FORECAST_CN_YBFX_FLARE_X_24_T1>" +
		"</DailyReport>"
	data, err := parseNCSWDailyReport([]byte(body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if data.ProbMClass == nil || *data.ProbMClass != 5 {
		t.Fatalf("published probability lost: %v", data.ProbMClass)
	}
	if data.ProbXClass != nil || data.ProbProton != nil {
		t.Fatalf("absent probabilities must stay nil, got %v/%v", data.ProbXClass, data.ProbProton)
	}
}

func TestSpaceSnapshotRUAndCNProvenance(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	server := newSpaceFixtureServer(t)
	snapshot := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       &http.Client{Timeout: 2 * time.Second},
		URLOverrides: allSpaceOverrides(server.URL),
		Now:          fixedNow(),
	})
	if snapshot.SnapshotState != SpaceSnapshotOK {
		t.Fatalf("snapshot state = %q, want ok", snapshot.SnapshotState)
	}

	ru := snapshot.Sources["ru_space_weather"]
	if ru.State != SpaceSourceOK || !ru.Configured || ru.UpdatedAt != "2026-11-30T15:05:00Z" || ru.Bytes == 0 {
		t.Fatalf("RU source status incomplete: %+v", ru)
	}
	if !strings.Contains(ru.Provider, "IKI") {
		t.Fatalf("RU provider must name IKI RAS, got %q", ru.Provider)
	}
	cn := snapshot.Sources["cn_space_weather"]
	if cn.State != SpaceSourceOK || !cn.Configured || cn.UpdatedAt != "2026-11-30T01:03:00Z" || cn.Bytes == 0 {
		t.Fatalf("CN source status incomplete: %+v", cn)
	}
	if !strings.Contains(cn.Provider, "NCSW") {
		t.Fatalf("CN provider must name NCSW/CMA, got %q", cn.Provider)
	}

	if snapshot.AuroraMinLat == nil || *snapshot.AuroraMinLat != "62° geomagn." {
		t.Fatalf("aurora_min_lat = %v, want the measured 62 deg boundary minimum", snapshot.AuroraMinLat)
	}
	if snapshot.ProbMClass == nil || *snapshot.ProbMClass != 1 ||
		snapshot.ProbXClass == nil || *snapshot.ProbXClass != 1 ||
		snapshot.ProbProton == nil || *snapshot.ProbProton != 1 {
		t.Fatalf("probabilities = %v/%v/%v, want 1/1/1",
			snapshot.ProbMClass, snapshot.ProbXClass, snapshot.ProbProton)
	}

	auroraField := snapshot.Fields["aurora_min_lat"]
	if auroraField.Source != "ru_space_weather" || auroraField.State != SpaceSourceOK || !auroraField.Derived || auroraField.UpdatedAt == "" {
		t.Fatalf("aurora_min_lat provenance wrong: %+v", auroraField)
	}
	for _, field := range []string{"prob_m_class", "prob_x_class", "prob_proton"} {
		state := snapshot.Fields[field]
		if state.Source != "cn_space_weather" || state.State != SpaceSourceOK || state.Derived {
			t.Fatalf("%s provenance wrong: %+v", field, state)
		}
	}

	// Adapters must not override NOAA measurements.
	if snapshot.KpIndex == nil || *snapshot.KpIndex != 0.67 {
		t.Fatalf("Kp changed by adapter: %v", snapshot.KpIndex)
	}
	if snapshot.SolarWindSpeed == nil || *snapshot.SolarWindSpeed != 403.49 {
		t.Fatalf("solar wind speed changed by adapter: %v", snapshot.SolarWindSpeed)
	}

	// The JSON payload carries the values, not just the provenance map.
	document := marshalSpaceSnapshot(t, snapshot)
	if string(document["prob_m_class"]) != "1" || string(document["aurora_min_lat"]) != `"62° geomagn."` {
		t.Fatalf("adapter values missing from JSON: prob=%s aurora=%s",
			string(document["prob_m_class"]), string(document["aurora_min_lat"]))
	}
}

func TestSpaceSnapshotAdapterStaleProductIsMarked(t *testing.T) {
	resetSpaceSnapshotCache()
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	server := newSpaceFixtureServer(t)
	// Far past both products' freshness windows: the values stay visible but the
	// source and its fields are flagged stale instead of pretending to be current.
	now := fixedNow().Add(72 * time.Hour)
	snapshot := buildSpaceWeatherSnapshot(context.Background(), spaceBuildOptions{
		Client:       &http.Client{Timeout: 2 * time.Second},
		URLOverrides: allSpaceOverrides(server.URL),
		Now:          now,
	})
	for _, id := range []string{"ru_space_weather", "cn_space_weather"} {
		status := snapshot.Sources[id]
		if status.State != SpaceSourceOK {
			t.Fatalf("%s state = %q, want ok with stale marker", id, status.State)
		}
		if !status.Stale || !strings.Contains(status.Detail, "veraltet") {
			t.Fatalf("%s not marked stale: %+v", id, status)
		}
	}
	if !snapshot.Fields["prob_m_class"].Stale || !snapshot.Fields["aurora_min_lat"].Stale {
		t.Fatalf("adapter fields not flagged stale: prob=%+v aurora=%+v",
			snapshot.Fields["prob_m_class"], snapshot.Fields["aurora_min_lat"])
	}
	if snapshot.ProbMClass == nil || snapshot.AuroraMinLat == nil {
		t.Fatal("stale values must stay visible with their marker, not be dropped")
	}
	var decoded map[string]interface{}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("snapshot JSON invalid: %v", err)
	}
}
