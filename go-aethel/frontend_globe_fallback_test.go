package main

// STATUS: DIAMANT VGT SUPREME
//
// The 3D globe regression gate.
//
// Reported defect: SHADOW OSINT and the Global Watch live globe ended in a black
// box because Cesium 1.122 needs a WebGL2 context that WebView2 refused
// ("The browser supports WebGL, but initialization failed."), and the only
// imagery provider was ArcGIS over the public internet. Three invariants must
// never regress:
//   1. a WebGL/Cesium failure mounts a visible 2D canvas fallback with a banner,
//      the real reason and a retry — via one shared helper for both views;
//   2. no globe module reaches an external tile/CDN host; imagery is local;
//   3. the Wails WebView2 GPU path stays explicit (hardware WebGL required).
//
// The pure scene adapters are executed with goja (real shipped JS), not grepped.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

func readGeoRendererFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("frontend", "modules", "geo_renderer", name)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

func readRepoFile(t *testing.T, relative string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.FromSlash(relative))
	if err != nil {
		t.Fatalf("read %s: %v", relative, err)
	}
	return string(content)
}

// TestEvery3DViewHasTheShared2DFallback is the structural half of the repair:
// both Cesium call sites must route through one helper and render the same
// banner/reason/retry contract.
func TestEvery3DViewHasTheShared2DFallback(t *testing.T) {
	fallback := readGeoRendererFile(t, "globe_fallback.js")
	shadow := readRepoFile(t, "frontend/modules/shadow_globe.js")
	manager := readGeoRendererFile(t, "geo_manager.js")
	liveGlue := readGeoRendererFile(t, "live_globe_fallback.js")

	// One visible contract: exact banner text, reason, retry action, data hooks.
	for _, required := range []string{
		"'3D NICHT VERFÜGBAR — 2D-FALLBACK'",
		"'3D ERNEUT VERSUCHEN'",
		"data-globe-fallback",
		"data-globe-fallback-banner",
		"data-globe-fallback-reason",
		"data-globe-fallback-retry",
		"GRUND: ",
	} {
		if !strings.Contains(fallback, required) {
			t.Fatalf("shared fallback is missing the visible contract marker %q", required)
		}
	}
	if !strings.Contains(fallback, "class Globe2DFallback") || !strings.Contains(fallback, "async retry()") {
		t.Fatal("shared fallback must expose Globe2DFallback with a retry action")
	}

	// SHADOW: the Cesium path must hand over to the fallback instead of dying.
	for _, required := range []string{
		"./geo_renderer/globe_fallback.js",
		"./geo_renderer/globe_fallback_scene.js",
		"showFallback(",
		"webglUnavailableReason()",
		"retryViewer",
		"sceneFromShadow(",
		"Cesium-Viewer-Initialisierung fehlgeschlagen",
	} {
		if !strings.Contains(shadow, required) {
			t.Fatalf("SHADOW globe does not wire the shared fallback (%q missing)", required)
		}
	}

	// Global Watch: GeoManager keeps the coordinator role and delegates to the
	// live wiring module, which mounts the same helper.
	for _, required := range []string{"./live_globe_fallback.js", "ensureFallback", "retryCesium", "syncFallbackScene"} {
		if !strings.Contains(manager, required) {
			t.Fatalf("GEO manager does not mount the shared fallback (%q missing)", required)
		}
	}
	for _, required := range []string{
		"./globe_fallback.js",
		"sceneFromGeoint",
		"activeFeedEvents",
		"cachedRiskMarkers",
		"webglUnavailableReason",
	} {
		if !strings.Contains(liveGlue, required) {
			t.Fatalf("live-globe fallback wiring is incomplete (%q missing)", required)
		}
	}
}

// TestGlobeImageryIsLocalOnly is the CDN gate. Aethel must run fully offline:
// the only imagery sources are the embedded Cesium Natural Earth II tileset and
// the embedded earth-day texture.
func TestGlobeImageryIsLocalOnly(t *testing.T) {
	changed := map[string]string{
		"shadow_globe.js":             readRepoFile(t, "frontend/modules/shadow_globe.js"),
		"local_imagery.js":            readGeoRendererFile(t, "local_imagery.js"),
		"geo_layer_manager.js":        readGeoRendererFile(t, "geo_layer_manager.js"),
		"globe_fallback.js":           readGeoRendererFile(t, "globe_fallback.js"),
		"globe_fallback_render.js":    readGeoRendererFile(t, "globe_fallback_render.js"),
		"enhanced_cesium_renderer.js": readGeoRendererFile(t, "enhanced_cesium_renderer.js"),
	}
	forbidden := []string{
		"services.arcgisonline.com",
		"server.arcgisonline.com",
		"basemaps.cartocdn.com",
		"cdnjs",
		"jsdelivr",
		"unpkg.com",
		"createGooglePhotorealistic3DTileset",
		"createWorldImageryAsync",
		"Ion.defaultAccessToken",
	}
	for name, source := range changed {
		for _, host := range forbidden {
			if strings.Contains(source, host) {
				t.Errorf("%s reaches an external imagery source %q; Aethel must route tiles via same-origin proxy or local assets", name, host)
			}
		}
		if strings.Contains(source, "http://") || strings.Contains(source, "https://") {
			t.Errorf("%s contains an absolute http(s) URL; same-origin or local assets only", name)
		}
	}
	if !strings.Contains(changed["local_imagery.js"], "/v1/geoint/tiles/") {
		t.Error("local_imagery.js must route high-resolution tiles strictly through same-origin /v1/geoint/tiles/")
	}

	localImagery := changed["local_imagery.js"]
	for _, required := range []string{
		"'Assets/Textures/NaturalEarthII'",
		"'assets/earth_day.jpg'",
		"TileMapServiceImageryProvider",
		"SingleTileImageryProvider",
		"buildModuleUrl",
	} {
		if !strings.Contains(localImagery, required) {
			t.Fatalf("local imagery module is missing %q", required)
		}
	}
	if !strings.Contains(changed["shadow_globe.js"], "createLocalImageryProvider") {
		t.Fatal("SHADOW globe does not use the local imagery provider")
	}
	if !strings.Contains(changed["geo_layer_manager.js"], "createLocalImageryProvider") {
		t.Fatal("Global Watch layer manager does not use the local imagery provider")
	}

	// The referenced local assets must exist in the repository (embedded).
	for _, asset := range []string{
		"frontend/vendor/cesium/Assets/Textures/NaturalEarthII/tilemapresource.xml",
		"frontend/assets/earth_day.jpg",
		"frontend/assets/world-atlas-110m.topojson",
	} {
		if _, err := os.Stat(filepath.FromSlash(asset)); err != nil {
			t.Fatalf("local globe asset %s is missing: %v", asset, err)
		}
	}
}

// TestFallbackGlobeUsesShippedProjectionAndLocalAtlas proves the fallback is the
// real existing 2D runtime (same projection helper, same local atlas decoder)
// and not a new separate projection with drift.
func TestFallbackGlobeUsesShippedProjectionAndLocalAtlas(t *testing.T) {
	fallback := readGeoRendererFile(t, "globe_fallback.js")
	render := readGeoRendererFile(t, "globe_fallback_render.js")
	for _, required := range []string{
		"../global_watch_projection.js",
		"createProjection",
		"./globe_fallback_diagnosis.js",
	} {
		if !strings.Contains(fallback, required) {
			t.Fatalf("fallback globe missing shipped projection helper marker %q", required)
		}
	}
	for _, required := range []string{
		"../global_watch_projection.js",
		"../osint/texture_atlas.js",
		"decodeWorldAtlas",
		"'./assets/world-atlas-110m.topojson'",
	} {
		if !strings.Contains(render, required) {
			t.Fatalf("fallback renderer missing local-atlas marker %q", required)
		}
	}

	// Keep the new modules reviewable: the fallback must stay split leaves.
	budget := map[string]int{
		"globe_fallback.js":           500,
		"globe_fallback_render.js":    500,
		"globe_fallback_scene.js":     500,
		"globe_fallback_diagnosis.js": 500,
		"local_imagery.js":            500,
		"live_globe_fallback.js":      500,
		"geo_manager.js":              500,
		"geo_layer_manager.js":        500,
	}
	for name, limit := range budget {
		source := readGeoRendererFile(t, name)
		lines := strings.Count(source, "\n") + 1
		if lines > limit {
			t.Errorf("%s has %d lines, budget is %d", name, lines, limit)
		}
	}
	if lines := strings.Count(readRepoFile(t, "frontend/modules/shadow_globe.js"), "\n") + 1; lines > 500 {
		t.Errorf("shadow_globe.js has %d lines, budget is 500", lines)
	}
}

// TestFallbackSceneHasNoDOMPer3DDependency keeps the pure scene adapter runnable
// by goja and free of any Cesium/DOM coupling.
func TestFallbackSceneHasNoDOMPer3DDependency(t *testing.T) {
	scene := readGeoRendererFile(t, "globe_fallback_scene.js")
	for _, forbidden := range []string{"document.", "window.", "window.Cesium", "Cesium.", "getContext", "addEventListener"} {
		if strings.Contains(scene, forbidden) {
			t.Fatalf("fallback scene adapter must stay pure but references %q", forbidden)
		}
	}
	for _, required := range []string{"sceneFromShadow", "sceneFromGeoint", "riskBandColor", "entityLayer"} {
		if !strings.Contains(scene, required) {
			t.Fatalf("fallback scene adapter missing %q", required)
		}
	}
}

// TestWebviewGpuOptionStaysExplicit pins the intended WebView2 GPU behaviour:
// Cesium needs hardware WebGL2, so the option must be explicit and never true.
func TestWebviewGpuOptionStaysExplicit(t *testing.T) {
	source := readRepoFile(t, "desktop_windows.go")
	if !strings.Contains(source, "WebviewGpuIsDisabled: false") {
		t.Fatal("desktop_windows.go must set WebviewGpuIsDisabled: false explicitly (Cesium needs hardware WebGL2)")
	}
	if strings.Contains(source, "WebviewGpuIsDisabled: true") {
		t.Fatal("desktop_windows.go disables the WebView2 GPU; Cesium 3D cannot initialise without hardware WebGL2")
	}
	lower := strings.ToLower(source)
	if !strings.Contains(lower, "cesium") || !strings.Contains(lower, "webgl") {
		t.Fatal("desktop_windows.go must document why the GPU path is required (Cesium/WebGL)")
	}
}

// TestFallbackSceneRuntimeFromShippedJS executes the shipped adapter in goja so
// a regression in the region/link mapping fails the suite, not just the browser.
func TestFallbackSceneRuntimeFromShippedJS(t *testing.T) {
	vm := goja.New()
	source := strings.ReplaceAll(readGeoRendererFile(t, "globe_fallback_scene.js"), "export ", "")
	if _, err := vm.RunString(source); err != nil {
		t.Fatalf("load shipped fallback scene adapter: %v", err)
	}
	fixtures := `
		var __shadowScene = sceneFromShadow([
			{region_name:'BALTIC ARC',latitude:56.5,longitude:22,conflict_level:'WAR',evidence_ids:['ev-1']},
			{region_name:'NO EVIDENCE',latitude:50,longitude:10,conflict_level:'WAR',evidence_ids:[]},
			{region_name:'NULL ISLAND',latitude:0,longitude:0,conflict_level:'TENSION',evidence_ids:['ev-2']}
		],[
			{attacker_name:'A',target_name:'B',action:'CYBER_ATTACK',attacker_latitude:55,attacker_longitude:37,target_latitude:50,target_longitude:30,evidence_ids:['ev-3']},
			{attacker_name:'C',target_name:'D',action:'MILITARY_SUPPORT',attacker_latitude:1,attacker_longitude:1,target_latitude:0,target_longitude:0,evidence_ids:['ev-4']}
		]);
		var __geointScene = sceneFromGeoint([
			{id:'ac-1',type:'AIRCRAFT',label:'DLH1',position:{lat:50,lon:8}},
			{id:'mil-1',type:'MIL_AIRCRAFT',label:'TACTICAL',position:{lat:52,lon:20}},
			{id:'v-1',type:'VESSEL',label:'MV TEST',position:{lat:54,lon:8}},
			{id:'nil',type:'SATELLITE',label:'NIL',position:{lat:0,lon:0}}
		],[
			{category:'CYBER',origin:{lat:50,lon:8},target:{lat:52,lon:20},evidence_ids:['r-1']}
		],{
			layers:{aircraft:true,military:false,vessels:true,satellites:true,news:true,risks:true},
			events:[
				{has_geo:true,lat:48,lon:2,domain:'cyber',title:'Feed event'},
				{has_geo:false,lat:40,lon:-3,domain:'geo',title:'No geo'}
			],
			riskMarkers:[
				{overall_risk:82,ring:[[8,50],[9,50],[9,51],[8,50]]},
				{overall_risk:12,ring:[[2,48],[3,48],[3,49],[2,48]]}
			]
		});
		var __band70 = riskBandColor(70);
		var __milLayer = entityLayer('MIL_AIRCRAFT');
	`
	if _, err := vm.RunString(fixtures); err != nil {
		t.Fatalf("run shipped fallback scene fixtures: %v", err)
	}

	shadow := vm.Get("__shadowScene").ToObject(vm)
	shadowRegions := shadow.Get("regions").Export().([]any)
	if len(shadowRegions) != 1 {
		t.Fatalf("SHADOW scene must keep exactly the evidence-bound, non-null region, got %d", len(shadowRegions))
	}
	region := shadowRegions[0].(map[string]any)
	if region["color"] != "#ff244d" {
		t.Fatalf("WAR region must be red, got %v", region["color"])
	}
	if radius, ok := region["radiusM"].(float64); !ok || radius != 420000 {
		if radiusInt, ok := region["radiusM"].(int64); !ok || radiusInt != 420000 {
			t.Fatalf("WAR region radius must be 420000 m, got %v", region["radiusM"])
		}
	}
	shadowArcs := shadow.Get("arcs").Export().([]any)
	if len(shadowArcs) != 1 {
		t.Fatalf("SHADOW scene must keep exactly the evidence-bound, valid vector, got %d", len(shadowArcs))
	}
	if color := shadowArcs[0].(map[string]any)["color"]; color != "#b84dff" {
		t.Fatalf("CYBER vector must be violet, got %v", color)
	}

	geoint := vm.Get("__geointScene").ToObject(vm)
	points := geoint.Get("points").Export().([]any)
	// aircraft + vessel + event; the hidden MIL layer, the 0/0 satellite and the
	// non-geo event must not appear.
	if len(points) != 3 {
		t.Fatalf("GEOINT scene must draw 3 points (layer/geo filtered), got %d", len(points))
	}
	categories := map[string]bool{}
	for _, entry := range points {
		categories[entry.(map[string]any)["category"].(string)] = true
	}
	if !categories["AIRCRAFT"] || !categories["VESSEL"] || categories["MIL_AIRCRAFT"] {
		t.Fatalf("GEOINT scene layer filtering is wrong: %v", categories)
	}
	arcs := geoint.Get("arcs").Export().([]any)
	if len(arcs) != 1 || arcs[0].(map[string]any)["color"] != "#b84dff" {
		t.Fatalf("GEOINT relation arcs missing or mis-coloured: %v", arcs)
	}
	rings := geoint.Get("rings").Export().([]any)
	if len(rings) != 2 {
		t.Fatalf("GEOINT risk rings missing, got %d", len(rings))
	}
	if stroke, _ := rings[0].(map[string]any)["stroke"].(string); !strings.Contains(stroke, "255,0,79") {
		t.Fatalf("risk ring > 60 must be red, got %v", rings[0].(map[string]any)["stroke"])
	}

	band := vm.Get("__band70").ToObject(vm)
	if stroke := band.Get("stroke").String(); !strings.Contains(stroke, "255,0,79") {
		t.Fatalf("riskBandColor(70) must be red, got %q", stroke)
	}
	if got := vm.Get("__milLayer").String(); got != "military" {
		t.Fatalf("entityLayer(MIL_AIRCRAFT) = %q, want military", got)
	}
}

// TestFallbackStylesAreExternalForCSP pins the FIND-012 follow-up: the fallback CSS must be a
// normal same-origin stylesheet. A runtime-injected <style> element is blocked by the shipped
// CSP (`style-src-elem 'self'`) and left the fallback unstyled in server/desktop mode.
func TestFallbackStylesAreExternalForCSP(t *testing.T) {
	render := readGeoRendererFile(t, "globe_fallback_render.js")
	for _, forbidden := range []string{"createElement('style')", "createElement(\"style\")", "style.textContent"} {
		if strings.Contains(render, forbidden) {
			t.Errorf("globe_fallback_render.js must not inject inline styles (%q); link styles/globe_fallback.css instead", forbidden)
		}
	}
	index := readFrontendFile(t, "index.html")
	if !strings.Contains(index, "styles/globe_fallback.css") {
		t.Error("index.html must link styles/globe_fallback.css")
	}
	css := readFrontendFile(t, "styles/globe_fallback.css")
	for _, required := range []string{".globe-fallback{", ".globe-fallback-banner{", ".globe-fallback-retry{"} {
		if !strings.Contains(css, required) {
			t.Errorf("globe_fallback.css missing selector %q", required)
		}
	}
}
