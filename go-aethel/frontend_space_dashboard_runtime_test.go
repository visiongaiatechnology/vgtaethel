package main

// Runtime tests for the shipped space dashboard honesty helpers, executed with goja.
//
// node --check proves syntax, not behaviour. These tests run the real module from
// frontend/modules/space_dashboard_shared.js (ES module syntax stripped; the module is
// deliberately import-free) and prove that a missing value is never rendered as a
// plausible number.

import (
	_ "embed"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

//go:embed frontend/modules/space_dashboard_shared.js
var spaceSharedRuntimeJS []byte

func loadSpaceSharedModule(t *testing.T, vm *goja.Runtime) *goja.Object {
	t.Helper()
	source := strings.ReplaceAll(string(spaceSharedRuntimeJS), "export ", "")
	var builder strings.Builder
	builder.WriteString("(function(){\n")
	builder.WriteString(source)
	builder.WriteString("\nreturn {")
	builder.WriteString(strings.Join([]string{
		"SPACE_STATE", "NO_DATA", "UPLINK_NA", "fieldInfo", "metricText", "unavailableText",
		"fieldStateLabel", "snapshotCounts", "snapshotSummary", "failedSourceCount",
		"retryFailedQuery", "snapshotStateText", "sourceState", "formatNumber",
	}, ","))
	builder.WriteString("};\n})()")
	value, err := vm.RunString(builder.String())
	if err != nil {
		t.Fatalf("load space shared module: %v", err)
	}
	return value.ToObject(vm)
}

func TestSpaceSharedRuntimeNoInventedValues(t *testing.T) {
	vm := goja.New()
	shared := loadSpaceSharedModule(t, vm)
	if err := vm.Set("shared", shared); err != nil {
		t.Fatal(err)
	}

	// A complete snapshot: the measured value is rendered.
	fixture := `{
        "sources": {
            "noaa_kp": {"id":"noaa_kp","state":"ok","updated_at":"2026-11-30T13:26:00Z"},
            "noaa_plasma": {"id":"noaa_plasma","state":"unreachable"},
            "ru_space_weather": {"id":"ru_space_weather","state":"not_configured","configured":false}
        },
        "fields": {
            "kp_index": {"source":"noaa_kp","state":"ok","updated_at":"2026-11-30T13:26:00Z"},
            "solar_wind_speed_km_s": {"source":"noaa_plasma","state":"unreachable"},
            "prob_m_class": {"state":"not_configured","detail":"keine Prognosequelle"}
        },
        "kp_index": 0.67,
        "solar_wind_speed_km_s": null,
        "prob_m_class": null,
        "snapshot_state": "partial",
        "failed_sources": ["noaa_plasma"]
    }`
	if err := vm.Set("fixture", fixture); err != nil {
		t.Fatal(err)
	}

	// Rendered measurement: real value plus unit.
	text := runSpaceJS(t, vm, `shared.metricText(shared.fieldInfo(JSON.parse(fixture), 'kp_index'), {decimals: 2, unit: 'Kp'})`)
	if text != "0.67 Kp" {
		t.Fatalf("measured Kp rendered as %q, want %q", text, "0.67 Kp")
	}

	// Null measurement with an "ok" field state must still be unavailable.
	nullText := runSpaceJS(t, vm, `shared.metricText(shared.fieldInfo(JSON.parse(fixture), 'solar_wind_speed_km_s'), {decimals: 0, unit: 'km/s'})`)
	if nullText != "UPLINK N/A" {
		t.Fatalf("null measurement rendered as %q, want UPLINK N/A", nullText)
	}

	// Missing source: explicit KEINE DATEN, no zero and no percentage.
	if got := runSpaceJS(t, vm, `shared.metricText(shared.fieldInfo(JSON.parse(fixture), 'prob_m_class'), {decimals: 0})`); got != "KEINE DATEN" {
		t.Fatalf("unconfigured probability rendered as %q, want KEINE DATEN", got)
	}

	// A field absent from fields and payload is unavailable, never zero.
	if got := runSpaceJS(t, vm, `shared.metricText(shared.fieldInfo(JSON.parse(fixture), 'dst_index_nt'), {decimals: 0})`); got != "KEINE DATEN" {
		t.Fatalf("absent field rendered as %q, want KEINE DATEN", got)
	}

	if got := runSpaceJS(t, vm, `shared.unavailableText(shared.SPACE_STATE.TIMEOUT)`); got != "UPLINK N/A" {
		t.Fatalf("timeout label = %q", got)
	}
	if got := runSpaceJS(t, vm, `shared.fieldStateLabel(shared.SPACE_STATE.NOT_CONFIGURED)`); got != "NICHT KONFIGURIERT" {
		t.Fatalf("not_configured label = %q", got)
	}

	// Counts and summary are derived from the source map, not hardcoded.
	if got := runSpaceJS(t, vm, `String(shared.snapshotCounts(JSON.parse(fixture)).ok)`); got != "1" {
		t.Fatalf("ok source count = %q, want 1", got)
	}
	if got := runSpaceJS(t, vm, `String(shared.snapshotCounts(JSON.parse(fixture)).notConfigured)`); got != "1" {
		t.Fatalf("not_configured count = %q, want 1", got)
	}
	if got := runSpaceJS(t, vm, `String(shared.failedSourceCount(JSON.parse(fixture)))`); got != "1" {
		t.Fatalf("failed source count = %q, want 1", got)
	}
	if got := runSpaceJS(t, vm, `shared.snapshotStateText(JSON.parse(fixture))`); !strings.Contains(got, "TEILWEISE") {
		t.Fatalf("partial snapshot label = %q", got)
	}
	if got := runSpaceJS(t, vm, `shared.retryFailedQuery()`); got != "?refresh=1&retry=failed" {
		t.Fatalf("retry query = %q", got)
	}

	// An empty snapshot yields no ok sources and no fabricated numbers.
	if got := runSpaceJS(t, vm, `shared.metricText(shared.fieldInfo({}, 'kp_index'), {decimals: 1})`); got != "KEINE DATEN" {
		t.Fatalf("empty snapshot Kp rendered as %q", got)
	}
	if got := runSpaceJS(t, vm, `String(shared.snapshotCounts({}).ok)`); got != "0" {
		t.Fatalf("empty snapshot ok count = %q", got)
	}
	if got := runSpaceJS(t, vm, `shared.snapshotStateText({})`); !strings.Contains(got, "OHNE DATEN") {
		t.Fatalf("empty snapshot state label = %q", got)
	}
}

func runSpaceJS(t *testing.T, vm *goja.Runtime, expression string) string {
	t.Helper()
	value, err := vm.RunString(expression)
	if err != nil {
		t.Fatalf("run JS %q: %v", expression, err)
	}
	return value.String()
}
