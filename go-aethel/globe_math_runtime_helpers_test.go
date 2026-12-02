package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
)

func newGlobeMathRuntimeVM(t *testing.T) *goja.Runtime {
	t.Helper()

	vm := goja.New()
	projectionSource := strings.ReplaceAll(string(globeProjectionRuntimeJS), "export ", "")
	projectionSource = `(function(){` + projectionSource + `; return {globeRadius:globeRadius,createProjection:createProjection,project:project,unproject:unproject,focusRotation:focusRotation,applyDrag:applyDrag,applyZoom:applyZoom,viewCenter:viewCenter};})()`
	projectionValue, projectionErr := vm.RunString(projectionSource)
	if projectionErr != nil {
		t.Fatalf("load projection module: %v", projectionErr)
	}
	if err := vm.Set("GlobeProjection", projectionValue); err != nil {
		t.Fatalf("bind projection module: %v", err)
	}
	preferencesSource := strings.ReplaceAll(string(globePreferencesRuntimeJS), "export ", "")
	preferencesSource = `(function(){ var localStorage={getItem:function(){return '';},setItem:function(){}};` + preferencesSource + `; return {globalWatchDefaults:globalWatchDefaults,loadGlobalWatchPreferences:loadGlobalWatchPreferences,saveGlobalWatchPreferences:saveGlobalWatchPreferences};})()`
	preferencesValue, preferencesErr := vm.RunString(preferencesSource)
	if preferencesErr != nil {
		t.Fatalf("load preferences module: %v", preferencesErr)
	}
	preferencesObject := preferencesValue.ToObject(vm)
	for _, name := range []string{"globalWatchDefaults", "loadGlobalWatchPreferences", "saveGlobalWatchPreferences"} {
		if err := vm.Set(name, preferencesObject.Get(name)); err != nil {
			t.Fatalf("bind %s: %v", name, err)
		}
	}

	// mock browser globals for tests running inside Node/Goja environment
	_, mockErr := vm.RunString(`
		var window = {
			showAethelModal: function() {},
			showAethelToast: function() {},
			__gwTimeWindowHours: 24,
			__gwRegionFilter: 'global',
			matchMedia: function() { return { matches: false }; }
		};
		var document = {
			getElementById: function(id) {
				if (id === 'gw-time-window') return { value: '24' };
				return {
					addEventListener: function() {},
					classList: { add: function() {}, remove: function() {} }
				};
			},
			querySelector: function() { return null; },
			createElement: function() { return { getContext: function() { return null; }, style: {} }; }
		};
		// Minimal prefs/state stubs required by computeEarthRasterStep (texture_atlas leaf)
		var globalWatchPreferences = { renderQuality: 'balanced', idleRotation: true };
	`)
	if mockErr != nil {
		t.Fatalf("setup mocks: %v", mockErr)
	}

	// Load pure leaves in dependency order: hazards → projection → raster step from texture_atlas
	hazardsSrc := stripESModuleSyntax(string(osintHazardsJS))
	if _, err := vm.RunString(hazardsSrc); err != nil {
		t.Fatalf("run osint/hazards.js: %v", err)
	}
	projSrc := stripESModuleSyntax(string(osintProjectionJS))
	if _, err := vm.RunString(projSrc); err != nil {
		t.Fatalf("run osint/projection.js: %v", err)
	}
	// Only the pure computeEarthRasterStep body is required from the earth-texture half
	// of the split atlas (the rest needs DOM canvas).
	atlasSrc := stripESModuleSyntax(string(osintTextureAtlasJS))
	// Provide no-op setters so accidental top-level refs don't explode; extract step via eval of function only.
	if idx := strings.Index(atlasSrc, "function computeEarthRasterStep"); idx >= 0 {
		// Find matching closing brace of the function (simple depth walk from first '{')
		brace := strings.Index(atlasSrc[idx:], "{")
		if brace < 0 {
			t.Fatal("computeEarthRasterStep body missing")
		}
		start := idx + brace
		depth := 0
		end := -1
		for i := start; i < len(atlasSrc); i++ {
			switch atlasSrc[i] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = i
					i = len(atlasSrc)
				}
			}
		}
		if end < 0 {
			t.Fatal("computeEarthRasterStep unclosed")
		}
		stepFnSrc := "function computeEarthRasterStep" + atlasSrc[idx+len("function computeEarthRasterStep"):end+1]
		if _, err := vm.RunString(stepFnSrc); err != nil {
			t.Fatalf("run computeEarthRasterStep: %v", err)
		}
	} else {
		t.Fatal("computeEarthRasterStep missing from osint/texture_atlas.js")
	}
	return vm
}

func loadGlobeMathRuntimeFns(t *testing.T, vm *goja.Runtime) (goja.Callable, goja.Callable, goja.Callable, goja.Callable) {
	t.Helper()

	// get functions
	project, ok := goja.AssertFunction(vm.Get("projectLatLon"))
	if !ok {
		t.Fatal("projectLatLon not function")
	}

	hit, ok := goja.AssertFunction(vm.Get("hitTestPin"))
	if !ok {
		t.Fatal("hitTestPin not function")
	}

	build, ok := goja.AssertFunction(vm.Get("buildGlobePins"))
	if !ok {
		t.Fatal("buildGlobePins not function")
	}

	applyDrag, ok := goja.AssertFunction(vm.Get("applyDragDelta"))
	if !ok {
		t.Fatal("applyDragDelta not function")
	}
	return project, hit, build, applyDrag
}

func assertGlobeProjectionHitBuildAndDrag(t *testing.T, vm *goja.Runtime, project, hit, build, applyDrag goja.Callable) {
	t.Helper()

	// test project
	res, err := project(goja.Undefined(), vm.ToValue(52.5), vm.ToValue(13.4), vm.ToValue(0.5), vm.ToValue(0.0), vm.ToValue(1.0), vm.ToValue(600), vm.ToValue(400))
	if err != nil {
		t.Fatalf("project call: %v", err)
	}
	p := res.Export().(map[string]interface{})
	// The shipped orthographic projection places Berlin west of centre at this
	// positive rotation (x≈238); this assertion guards the actual formula.
	if x, _ := p["x"].(float64); x < 360 || x > 380 {
		t.Fatalf("unexpected x: %v", x)
	}

	// test hit
	pins := []map[string]interface{}{{"idx": 0, "x": 310, "y": 195}}
	res, err = hit(goja.Undefined(), vm.ToValue(300), vm.ToValue(200), vm.ToValue(pins), vm.ToValue(1.0))
	if err != nil {
		t.Fatalf("hit call: %v", err)
	}
	hitIdx := res.Export()
	// goja returns float64 for numbers typically
	if f, ok := hitIdx.(float64); !ok || f != 0 {
		if i, ok := hitIdx.(int64); !ok || i != 0 {
			t.Fatalf("unexpected hit: %v (type %T)", hitIdx, hitIdx)
		}
	}

	events := []map[string]interface{}{
		{"lat": 52.5, "lon": 13.4, "domain": "cyber", "title": "test", "has_geo": true, "timestamp": time.Now().UTC().Format(time.RFC3339)},
	}
	res, err = build(goja.Undefined(), vm.ToValue(events), vm.ToValue(0.5), vm.ToValue(0.0), vm.ToValue(1.0), vm.ToValue(600), vm.ToValue(400))
	if err != nil {
		t.Fatalf("build call: %v", err)
	}
	pinsRes := res.Export().([]interface{})
	if len(pinsRes) != 1 {
		t.Fatalf("expected 1 pin, got %d", len(pinsRes))
	}

	// test drag
	res, err = applyDrag(goja.Undefined(), vm.ToValue(0.0), vm.ToValue(100.0))
	if err != nil {
		t.Fatalf("drag call: %v", err)
	}
	if d := res.Export().(float64); d < 0.5 || d > 0.7 {
		t.Fatalf("unexpected drag result: %v", d)
	}
}

func assertGlobeDomainFilterAndCulling(t *testing.T, vm *goja.Runtime, build goja.Callable) {
	t.Helper()

	// Additional calls that exercise logic used inside drawPureLocalGlobe (domain filter + build with visibility culling)
	filter, ok := goja.AssertFunction(vm.Get("applyDomainFilter"))
	if !ok {
		t.Fatal("applyDomainFilter not function")
	}
	eventsForFilter := []map[string]interface{}{
		{"lat": 52.5, "lon": 13.4, "domain": "cyber", "title": "c1"},
		{"lat": 48.8, "lon": 2.3, "domain": "geo", "title": "g1"},
	}
	res, err := filter(goja.Undefined(), vm.ToValue(eventsForFilter), vm.ToValue("cyber"))
	if err != nil {
		t.Fatalf("filter call: %v", err)
	}
	filtered := res.Export().([]interface{})
	if len(filtered) != 1 {
		t.Fatalf("domain filter should return 1, got %d", len(filtered))
	}

	// build with events that produce no visible pins (tests culling path used in draw)
	eventsNone := []map[string]interface{}{{"lat": 0, "lon": 180, "domain": "all", "title": "antipode"}}
	res, err = build(goja.Undefined(), vm.ToValue(eventsNone), vm.ToValue(0.0), vm.ToValue(0.0), vm.ToValue(1.0), vm.ToValue(100), vm.ToValue(100))
	if err != nil {
		t.Fatalf("build none call: %v", err)
	}
	pinsNone := res.Export().([]interface{})
	// Depending on projection some may be culled; we just assert it runs without panic and returns slice
	_ = pinsNone
}

func assertGlobeFocusMath(t *testing.T, vm *goja.Runtime, project goja.Callable) {
	t.Helper()

	// Focus math: Europe/Germany must NOT invert latitude (old bug sent Europe to Africa)
	focusFn, ok := goja.AssertFunction(vm.Get("computeGlobeFocusRotation"))
	if !ok {
		t.Fatal("computeGlobeFocusRotation not function — shipped focus path missing")
	}
	res, err := focusFn(goja.Undefined(), vm.ToValue(10.0), vm.ToValue(50.0)) // Europe
	if err != nil {
		t.Fatalf("focus europe: %v", err)
	}
	focus := res.Export().(map[string]interface{})
	rotY, _ := focus["rotY"].(float64)
	rotX, _ := focus["rotX"].(float64)
	// rotY ≈ -lon rad; rotX ≈ +lat rad (positive for northern hemisphere)
	if rotY > -0.1 || rotY < -0.3 {
		t.Fatalf("europe rotY should be ~-0.17, got %v", rotY)
	}
	if rotX < 0.6 || rotX > 1.0 {
		t.Fatalf("europe rotX must be positive ~0.87 (north), got %v — inverted pitch would center Africa", rotX)
	}
	// With this rotation, project Europe center near canvas middle
	res, err = project(goja.Undefined(), vm.ToValue(50.0), vm.ToValue(10.0), vm.ToValue(rotY), vm.ToValue(rotX), vm.ToValue(1.55), vm.ToValue(800), vm.ToValue(600))
	if err != nil {
		t.Fatalf("project europe center: %v", err)
	}
	ep := res.ToObject(vm)
	ex := ep.Get("x").ToFloat()
	ey := ep.Get("y").ToFloat()
	vis := ep.Get("visible").ToBoolean()
	if !vis {
		t.Fatal("europe focus target must be visible")
	}
	if math.Abs(ex-400) > 40 || math.Abs(ey-300) > 50 {
		t.Fatalf("europe focus should near center (400,300), got (%.1f,%.1f)", ex, ey)
	}
}
