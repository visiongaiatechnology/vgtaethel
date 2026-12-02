// STATUS: DIAMANT VGT SUPREME
// Adapter configuration, strict URL validation and verified NOAA fixture parsers.
// No test in this file touches the external network.
package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSpaceSourceAdapterConfiguration(t *testing.T) {
	resetSpaceSnapshotCache()

	// Both adapters ship a documented public HTTPS default product; no operator
	// environment variable is required for them to become configured.
	for _, id := range []string{"ru_space_weather", "cn_space_weather"} {
		spec, ok := spaceSpecByID(id)
		if !ok {
			t.Fatalf("source %q missing from catalog", id)
		}
		t.Setenv(spec.EnvKey, "")
		url, detail, configured := spaceSourceURL(spec, nil)
		if !configured || detail != "" {
			t.Fatalf("%s default must be configured without env URL: configured=%v detail=%q", id, configured, detail)
		}
		if url != spec.URL || !strings.HasPrefix(url, "https://") {
			t.Fatalf("%s default URL = %q, want the documented HTTPS catalog URL %q", id, url, spec.URL)
		}
		if _, err := validateSpaceSourceURL(spec.URL); err != nil {
			t.Fatalf("%s default URL fails the strict gate: %v", id, err)
		}
	}

	// An insecure explicit override is refused, and the diagnostic names the env
	// key instead of silently falling back to the public default.
	ruSpec, _ := spaceSpecByID("ru_space_weather")
	t.Setenv("AETHEL_SPACE_RU_URL", "http://example.com/feed.json")
	url, detail, configured := spaceSourceURL(ruSpec, map[string]string{})
	if configured || url != "" {
		t.Fatalf("insecure RU override accepted: configured=%v url=%q", configured, url)
	}
	if !strings.Contains(detail, "AETHEL_SPACE_RU_URL") || !strings.Contains(detail, "HTTPS") {
		t.Fatalf("RU override rejection must name the env key and the HTTPS rule, got %q", detail)
	}

	// A valid loopback override still wins over a broken env value (test/operator
	// mirror path) and is the only way an adapter ever leaves HTTPS upstreams.
	url, detail, configured = spaceSourceURL(ruSpec, map[string]string{"ru_space_weather": "http://127.0.0.1:9/feed.txt"})
	if !configured || detail != "" || url != "http://127.0.0.1:9/feed.txt" {
		t.Fatalf("loopback override not honoured: configured=%v detail=%q url=%q", configured, detail, url)
	}
}

func TestSpaceSourceAdaptersDeliverVerifiedMeasurements(t *testing.T) {
	server := newSpaceFixtureServer(t)
	client := &http.Client{Timeout: 2 * time.Second}
	ctx := context.Background()

	ruSpec, ok := spaceSpecByID("ru_space_weather")
	if !ok {
		t.Fatal("ru_space_weather missing from catalog")
	}
	ru := fetchSpaceSource(ctx, ruSpec, server.URL+"/iki_auroral_oval_boundaries.txt", client, fixedNow())
	if ru.Status.State != SpaceSourceOK || !ru.HasData {
		t.Fatalf("RU adapter state = %q detail=%q, want ok with data", ru.Status.State, ru.Status.Detail)
	}
	if ru.Data.AuroraMinLat == nil || *ru.Data.AuroraMinLat != 62 {
		t.Fatalf("RU aurora minimum latitude = %v, want the measured 62 deg", ru.Data.AuroraMinLat)
	}
	if ru.Status.UpdatedAt != "2026-11-30T15:05:00Z" {
		t.Fatalf("RU updated_at = %q, want the product's own UT stamp", ru.Status.UpdatedAt)
	}
	if strings.Contains(ru.Status.Detail, "kein verifizierter Parser") {
		t.Fatalf("RU adapter still claims to have no parser: %q", ru.Status.Detail)
	}

	cnSpec, ok := spaceSpecByID("cn_space_weather")
	if !ok {
		t.Fatal("cn_space_weather missing from catalog")
	}
	cn := fetchSpaceSource(ctx, cnSpec, server.URL+"/ncsw_daily_report.xml", client, fixedNow())
	if cn.Status.State != SpaceSourceOK || !cn.HasData {
		t.Fatalf("CN adapter state = %q detail=%q, want ok with data", cn.Status.State, cn.Status.Detail)
	}
	if cn.Data.ProbMClass == nil || *cn.Data.ProbMClass != 1 ||
		cn.Data.ProbXClass == nil || *cn.Data.ProbXClass != 1 ||
		cn.Data.ProbProton == nil || *cn.Data.ProbProton != 1 {
		t.Fatalf("CN probabilities = %v/%v/%v, want the published 1/1/1 percent",
			cn.Data.ProbMClass, cn.Data.ProbXClass, cn.Data.ProbProton)
	}
	if cn.Status.UpdatedAt != "2026-11-30T01:03:00Z" {
		t.Fatalf("CN updated_at = %q, want the report's UTC verification time", cn.Status.UpdatedAt)
	}

	// An adapter override that serves a foreign product is invalid — never a
	// fabricated "ok" that pretends the payload was understood.
	foreign := fetchSpaceSource(ctx, ruSpec, server.URL+"/noaa_kp_1m.json", client, fixedNow())
	if foreign.Status.State != SpaceSourceInvalid || foreign.HasData {
		t.Fatalf("foreign RU payload state = %q hasData=%v, want invalid without data", foreign.Status.State, foreign.HasData)
	}
}

func TestSpaceSourceURLValidation(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"https official", "https://services.swpc.noaa.gov/json/x.json", false},
		{"http loopback v4", "http://127.0.0.1:8080/feed", false},
		{"http localhost", "http://localhost:9999/feed", false},
		{"http public refused", "http://example.com/feed", true},
		{"ftp refused", "ftp://example.com/feed", true},
		{"file refused", "file:///etc/passwd", true},
		{"javascript refused", "javascript:alert(1)", true},
		{"credentials refused", "https://user:pass@example.com/feed", true},
		{"fragment refused", "https://example.com/feed#x", true},
		{"no host refused", "https:///feed", true},
		{"empty refused", "   ", true},
	}
	for _, testCase := range cases {
		_, err := validateSpaceSourceURL(testCase.raw)
		if testCase.wantErr && err == nil {
			t.Fatalf("%s: expected rejection of %q", testCase.name, testCase.raw)
		}
		if !testCase.wantErr && err != nil {
			t.Fatalf("%s: expected acceptance of %q, got %v", testCase.name, testCase.raw, err)
		}
	}
}

func TestSpaceFixtureParsers(t *testing.T) {
	server := newSpaceFixtureServer(t)
	t.Setenv("AETHEL_SPACE_RU_URL", "")
	t.Setenv("AETHEL_SPACE_CN_URL", "")
	client := &http.Client{Timeout: 2 * time.Second}
	ctx := context.Background()

	type expectation struct {
		id    string
		file  string
		check func(t *testing.T, data SpaceSourceData)
	}
	expectations := []expectation{
		{"noaa_kp", "noaa_kp_1m.json", func(t *testing.T, data SpaceSourceData) {
			if data.Kp == nil || *data.Kp != 0.67 {
				t.Fatalf("SWPC Kp = %v, want 0.67", data.Kp)
			}
			if data.UpdatedAt != "2026-11-30T13:26:00" {
				t.Fatalf("SWPC Kp updated_at = %q", data.UpdatedAt)
			}
		}},
		{"gfz_kp", "gfz_kp_nowcast.txt", func(t *testing.T, data SpaceSourceData) {
			// Negative Kp placeholders in the tail must be skipped; last valid row is 12:00.
			if data.Kp == nil || *data.Kp != 0 {
				t.Fatalf("GFZ Kp = %v, want 0.0 from the last valid row", data.Kp)
			}
			if len(data.KpSeries) != 5 {
				t.Fatalf("GFZ Kp series = %d points, want 5 (negative placeholders skipped)", len(data.KpSeries))
			}
			if data.UpdatedAt != "2026-11-30T12:00:00Z" {
				t.Fatalf("GFZ Kp updated_at = %q", data.UpdatedAt)
			}
		}},
		{"noaa_plasma", "rtsw_wind_1m.json", func(t *testing.T, data SpaceSourceData) {
			if data.WindSpeed == nil || *data.WindSpeed != 403.49 || data.WindDensity == nil || *data.WindDensity != 1.13 {
				t.Fatalf("plasma = %v / %v, want 403.49 / 1.13", data.WindSpeed, data.WindDensity)
			}
			// The capture is newest-first: the newest row must win.
			if data.UpdatedAt != "2026-11-30T13:26:00" {
				t.Fatalf("plasma updated_at = %q, want newest row", data.UpdatedAt)
			}
			if len(data.WindSeries) != 3 {
				t.Fatalf("plasma series = %d, want 3", len(data.WindSeries))
			}
		}},
		{"noaa_mag", "rtsw_mag_1m.json", func(t *testing.T, data SpaceSourceData) {
			if data.Bt == nil || *data.Bt != 3.79 || data.Bz == nil || *data.Bz != -1.62 {
				t.Fatalf("mag = %v / %v, want 3.79 / -1.62", data.Bt, data.Bz)
			}
		}},
		{"noaa_xray", "xrays_3day.json", func(t *testing.T, data SpaceSourceData) {
			if data.XRayClass == nil || *data.XRayClass != "C3.0" {
				t.Fatalf("latest X-ray class = %v, want C3.0", data.XRayClass)
			}
			if data.FlareMaxClass == nil || *data.FlareMaxClass != "C3.9" {
				t.Fatalf("max flare class = %v, want C3.9", data.FlareMaxClass)
			}
			if data.FlareLastClass == nil || *data.FlareLastClass != "C3.9" {
				t.Fatalf("last flare class = %v, want C3.9", data.FlareLastClass)
			}
			// The 0.05-0.4 nm row must be filtered out: 5 flare-channel samples remain.
			if len(data.XRaySeries) != 5 {
				t.Fatalf("xray series = %d, want 5 flare-channel samples", len(data.XRaySeries))
			}
			if data.UpdatedAt != "2026-11-27T18:51:00Z" {
				t.Fatalf("xray updated_at = %q", data.UpdatedAt)
			}
		}},
		{"noaa_proton", "protons_6h.json", func(t *testing.T, data SpaceSourceData) {
			if data.ProtonFlux == nil || *data.ProtonFlux != 0.2332661896944046 {
				t.Fatalf("proton ≥10 MeV = %v, want the captured 0.2333", data.ProtonFlux)
			}
			if data.UpdatedAt != "2026-11-30T13:20:00Z" {
				t.Fatalf("proton updated_at = %q", data.UpdatedAt)
			}
		}},
		{"noaa_ssn", "solar_cycle_observed.json", func(t *testing.T, data SpaceSourceData) {
			if data.Sunspot == nil || *data.Sunspot != 46 {
				t.Fatalf("ssn = %v, want 46", data.Sunspot)
			}
			if data.UpdatedAt != "2026-10-01" {
				t.Fatalf("ssn updated_at = %q", data.UpdatedAt)
			}
		}},
		{"noaa_dst", "kyoto_dst.json", func(t *testing.T, data SpaceSourceData) {
			if data.Dst == nil || *data.Dst != -9 {
				t.Fatalf("dst = %v, want -9", data.Dst)
			}
			if len(data.DstSeries) != 4 {
				t.Fatalf("dst series = %d, want 4", len(data.DstSeries))
			}
		}},
		{"noaa_ovation", "ovation_hemi_power.txt", func(t *testing.T, data SpaceSourceData) {
			if data.AuroraNorth == nil || *data.AuroraNorth != 19 || data.AuroraSouth == nil || *data.AuroraSouth != 17 {
				t.Fatalf("ovation = %v / %v, want 19 / 17 GW", data.AuroraNorth, data.AuroraSouth)
			}
			if data.UpdatedAt != "2026-11-30T13:25:00Z" {
				t.Fatalf("ovation updated_at = %q", data.UpdatedAt)
			}
		}},
		{"ru_space_weather", "iki_auroral_oval_boundaries.txt", func(t *testing.T, data SpaceSourceData) {
			if data.AuroraMinLat == nil || *data.AuroraMinLat != 62 {
				t.Fatalf("RU aurora min lat = %v, want 62 (equatorward boundary minimum)", data.AuroraMinLat)
			}
			if data.UpdatedAt != "2026-11-30T15:05:00Z" {
				t.Fatalf("RU updated_at = %q", data.UpdatedAt)
			}
		}},
		{"cn_space_weather", "ncsw_daily_report.xml", func(t *testing.T, data SpaceSourceData) {
			if data.ProbMClass == nil || *data.ProbMClass != 1 || data.ProbXClass == nil || *data.ProbXClass != 1 || data.ProbProton == nil || *data.ProbProton != 1 {
				t.Fatalf("CN probabilities = %v/%v/%v, want 1/1/1 %%", data.ProbMClass, data.ProbXClass, data.ProbProton)
			}
			if data.UpdatedAt != "2026-11-30T01:03:00Z" {
				t.Fatalf("CN updated_at = %q", data.UpdatedAt)
			}
		}},
	}
	for _, item := range expectations {
		item := item
		t.Run(item.id, func(t *testing.T) {
			spec, ok := spaceSpecByID(item.id)
			if !ok {
				t.Fatalf("source %q missing from catalog", item.id)
			}
			outcome := fetchSpaceSource(ctx, spec, server.URL+"/"+item.file, client, fixedNow())
			if outcome.Status.State != SpaceSourceOK {
				t.Fatalf("%s state = %q detail=%q", item.id, outcome.Status.State, outcome.Status.Detail)
			}
			item.check(t, outcome.Data)
		})
	}
}

func spaceSpecByID(id string) (spaceSourceSpec, bool) {
	for _, spec := range spaceSourceCatalog {
		if spec.ID == id {
			return spec, true
		}
	}
	return spaceSourceSpec{}, false
}
