// STATUS: DIAMANT VGT SUPREME
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOSINTFrontendGlobeNoCDNAndInlinedMath(t *testing.T) { // BETA V4 - structural proof of shipped Global Watch (split under osint/*)

	entry, watch := loadShippedOSINTGraph(t)
	mathBytes, err := osintFrontend.ReadFile("frontend/modules/globe_math.js")
	if err != nil {
		t.Fatalf("missing globe_math.js: %v", err)
	}
	projectionBytes, err := osintFrontend.ReadFile("frontend/modules/global_watch_projection.js")
	if err != nil {
		t.Fatalf("missing global_watch_projection.js: %v", err)
	}
	math := string(mathBytes)

	// Public entry must re-export the split (not still be a 4k-line monolith).
	if !strings.Contains(entry, "./osint/") || !strings.Contains(entry, "initGlobalWatch") {
		t.Error("osint_watch.js must re-export initGlobalWatch from ./osint/")
	}
	if strings.Count(entry, "\n") > 120 && strings.Contains(entry, "async function initGlobalWatch") {
		t.Error("osint_watch.js still looks like a monolith; expected thin re-export entry")
	}

	// No CDN or external three
	if strings.Contains(watch, "cdnjs") || strings.Contains(watch, "three.js") || strings.Contains(watch, "resium") || strings.Contains(watch, "cesium") {
		t.Error("CDN or three.js reference found in shipped OSINT graph")
	}
	if strings.Contains(math, "cdnjs") || strings.Contains(math, "three.js") {
		t.Error("CDN or three.js reference found in globe_math.js")
	}

	// No duplicate top-level let localGlobe* (the bug)
	dupeCount := strings.Count(watch, "\nexport let localGlobeCanvas") + strings.Count(watch, "\nlet localGlobeCanvas")
	if dupeCount > 1 {
		t.Errorf("duplicate localGlobeCanvas declarations: %d", dupeCount)
	}

	// Math helpers live in pure leaf modules (projection/hazards) after the split
	if !strings.Contains(watch, "function projectLatLon(") || !strings.Contains(watch, "function buildGlobePins(") {
		t.Error("OSINT graph missing projectLatLon / buildGlobePins definitions")
	}
	if !strings.Contains(watch, "function applyDomainFilter(") {
		t.Error("OSINT graph missing applyDomainFilter")
	}

	// The public OSINT command surface must target the sole Cesium manager.
	if !strings.Contains(watch, "sharedGeoManager.flyTo") || !strings.Contains(watch, "renderer.setData") {
		t.Error("OSINT globe commands must be routed exclusively through the Cesium manager")
	}
	if strings.Contains(watch, "drawPureLocalGlobe") || strings.Contains(watch, "SovereignGlobeRenderer") {
		t.Error("retired canvas/sovereign globe remains in the shipped OSINT graph")
	}

	// globe_math.js is no longer required for the draw (kept for reference only)
	_ = math

	// no external CDN in camera layer (sovereign)
	if strings.Contains(watch, "picsum.photos") || strings.Contains(watch, "cdn.") {
		t.Error("external image cdn in OSINT for cameras")
	}

	// Broken prefs import must not reappear (was ./global_watch_preferences inside osint/)
	if strings.Contains(watch, "from './global_watch_preferences.js'") {
		t.Error("osint package must import prefs from ../global_watch_preferences.js, not a missing sibling")
	}

	// Global Watch epistemic layers + safe DOM (criterion 2 + 4)
	if !strings.Contains(watch, "function epistemicLayer(") {
		t.Error("OSINT graph missing epistemicLayer for RAW/INFERENCE/VERIFIED UI")
	}
	if !strings.Contains(watch, "textContent") {
		t.Error("osint_watch must use textContent for user/event strings")
	}
	if !strings.Contains(watch, "gw-risk-item") && !strings.Contains(watch, "loadAndRenderRegionalRisks") {
		t.Error("risk HUD renderer missing")
	}
	// Feed cards must not assign untrusted event fields via innerHTML template injection
	if strings.Contains(watch, "innerHTML = `\n                <div style=\"display:flex") {
		t.Error("legacy innerHTML event card template must not return")
	}
	// risks layer must be top-level (not nested under cameras) and draw real markers
	if !strings.Contains(watch, "cachedRiskMarkers") {
		t.Error("risks layer must use cachedRiskMarkers from SharedIntelStore-backed HUD fetch")
	}
	if strings.Contains(watch, "Stub risk overlay") || strings.Contains(watch, "placeholder circle for high risk") {
		t.Error("risks layer must not remain a decorative stub")
	}
	// Country/region polygon overlay for risk color (not only circle markers)
	if !strings.Contains(watch, "m.ring") || !strings.Contains(watch, "band.fill") {
		t.Error("risks layer must draw semi-transparent region polygon fill from marker rings")
	}
	if !strings.Contains(watch, "openRegionalRiskDetailPopup") {
		t.Error("single-click regional risk detail popup missing")
	}
	if !strings.Contains(watch, "mergeRiskReferences") {
		t.Error("risk popup must use mergeRiskReferences so feed URLs upgrade title-only API refs")
	}
	if !strings.Contains(watch, "gw-risk-detail-narrative") || !strings.Contains(watch, "gw-risk-detail-references") {
		t.Error("risk detail popup must expose narrative + references containers")
	}
	if !strings.Contains(watch, "RUSSIA") || !strings.Contains(watch, "IRAN") {
		t.Error("frontend REGION_GEO/catalog must include RUSSIA and IRAN")
	}
	if !strings.Contains(watch, "REGIONAL_RISK_CATALOG_IDS") {
		t.Error("frontend must define REGIONAL_RISK_CATALOG_IDS for stable HUD list")
	}
	// Toast must not inject message via innerHTML
	if strings.Contains(watch, "toast.innerHTML = `") {
		t.Error("showAethelToast must not use innerHTML for message body")
	}
	if strings.Contains(watch, "contentHtml: `<div>Möchtest du die RSS-Quelle <strong>${name}</strong>") {
		t.Error("collector delete must not interpolate name into contentHtml")
	}

	// WWV maximal: gazetteer not in JS but geo correct via backend; has_geo respected; new layers + overlays present
	if !strings.Contains(watch, "has_geo") || !strings.Contains(watch, "visibleLayers") {
		t.Error("osint_watch missing has_geo / visibleLayers handling for correct news placement + toggles")
	}
	if !strings.Contains(watch, "citiesData") || !strings.Contains(watch, "CITIES") {
		t.Error("missing cities layer or data for graphic overlay")
	}
	if !strings.Contains(watch, "subsolarLon") || !strings.Contains(watch, "terminator") {
		t.Error("day/night terminator not using real UTC subsolar calc")
	}
	// Corrected orthographic: east = +X now lives in the single-source module
	// consumed by every Global Watch layer.
	projection := string(projectionBytes)
	if !strings.Contains(watch, "GlobeProjection.project(") || !strings.Contains(projection, "cosPhi * Math.sin(lambda)") {
		t.Error("projectLatLon must use east=+X geographic formula (was mirrored)")
	}
	if !strings.Contains(watch, "function focusGlobeOnLonLat(") && !strings.Contains(watch, "export function focusGlobeOnLonLat(") {
		t.Error("globe focus helper required for feed/risk/map linkage")
	}
	// U3 personal impact surface + U5 promote event id plumbing
	if !strings.Contains(watch, "loadAndRenderPersonalImpact") || !strings.Contains(watch, "syncPersonalAndRefreshImpact") {
		t.Error("personal impact strip handlers missing from osint_watch")
	}
	if !strings.Contains(watch, "/v1/intelligence/personal/impact") || !strings.Contains(watch, "/v1/intelligence/personal/sync") {
		t.Error("personal impact/sync API paths must be present")
	}
	if !strings.Contains(watch, "AETHEL_PROMOTE_TO_CASE(title, summary, source, pLat, pLon, eventId)") &&
		!strings.Contains(watch, "AETHEL_PROMOTE_TO_CASE(ev.title, ev.summary, ev.source, ev.lat, ev.lon, eventId)") {
		t.Error("promote must pass source event id for case audit provenance")
	}
	// Command-center UI: connectors + intel detail + clustering
	if !strings.Contains(watch, "loadAndRenderConnectors") || !strings.Contains(watch, "/v1/intelligence/connectors") {
		t.Error("connectors panel wiring missing")
	}
	if !strings.Contains(watch, "fillIntelDetailPanel") || !strings.Contains(watch, "wireRegionChips") {
		t.Error("intel detail / region chips missing")
	}
	if !strings.Contains(watch, "__globeClusters") {
		t.Error("news pin clustering expected for dense feeds")
	}
	// Earth texture path (local JPG + API + atlas bake + orthographic sample)
	if !strings.Contains(watch, "drawEarthGlobeTexture") || !strings.Contains(watch, "earth_day.jpg") {
		t.Error("earth texture globe renderer / local asset path missing")
	}
	if !strings.Contains(watch, "buildEarthTextureFromAtlas") {
		t.Error("atlas-baked earth texture fallback missing")
	}
	if !strings.Contains(watch, "/v1/assets/earth-texture") {
		t.Error("earth texture API fallback path missing in frontend loader")
	}
	// High-res local maps: must not reintroduce the old 1536px quality cap
	if strings.Contains(watch, "maxW = 1536") || strings.Contains(watch, "maxW=1536") {
		t.Error("earth texture must not downscale to 1536px; local 4k–8k maps are intended")
	}
	if !strings.Contains(watch, "EARTH_TEX_MAX_W") {
		t.Error("earth texture max width constant missing")
	}
	if !strings.Contains(watch, "sampleEarthTex") {
		t.Error("earth texture sampler missing")
	}
	// Geometry / focus / time window (goal gating)
	if !strings.Contains(watch, "computeGlobeFocusRotation") || !strings.Contains(watch, "REGION_FOCUS_TABLE") {
		t.Error("shared focus table/math missing")
	}
	if !strings.Contains(watch, "filterEventsByTimeWindow") || !strings.Contains(watch, "gw-time-window") {
		// time control is in HTML; JS must filter
		if !strings.Contains(watch, "filterEventsByTimeWindow") {
			t.Error("time window filter helper missing")
		}
	}
	if !strings.Contains(watch, "AETHEL_NAVIGATE_VIEW") || !strings.Contains(watch, "AETHEL_GW_COMMAND") {
		t.Error("AI GW control bridge missing")
	}
	// Perf + shared inverse (this goal)
	if !strings.Contains(watch, "computeEarthRasterStep") || !strings.Contains(watch, "EARTH_TEX_WORK_MAX_W") {
		t.Error("adaptive raster step / texture work cap missing")
	}
	if strings.Contains(watch, "nightPoints.forEach") || !strings.Contains(watch, "ctx.createLinearGradient(") {
		t.Error("day/night layer regressed to a visible point/cell raster")
	}
	if !strings.Contains(watch, "runGlobeIdleRotation") || !strings.Contains(watch, "setInterval") {
		t.Error("reliable idle globe rotation heartbeat missing")
	}
	if !strings.Contains(watch, "GLOBE_IDLE_ROTATION_FRAME_MS = 40") ||
		!strings.Contains(watch, "GLOBE_IDLE_ROTATION_RADIANS_PER_SECOND = 0.022") {
		t.Error("idle globe rotation must retain the smooth Beta V4 cadence and speed")
	}
	if strings.Contains(watch, "GEO:${geoCount}") {
		t.Error("duplicate canvas diagnostics overlap the single globe hint")
	}
	if !strings.Contains(watch, "presentNewGlobeEvent") || !strings.Contains(watch, "performance.now() + 10000") {
		t.Error("ten-second new-event focus/resume lifecycle missing")
	}
	if !strings.Contains(watch, "unprojectScreenToLatLon") || !strings.Contains(watch, "projectUnprojectRoundTrip") {
		t.Error("shared unproject / round-trip helpers missing for N/S drift fix")
	}
	if !strings.Contains(watch, "makeGwPanelDraggable") || !strings.Contains(watch, "clampGwPanelPosition") {
		t.Error("GW panel drag helpers missing")
	}
	if !strings.Contains(watch, "wireGwFloatPanels") {
		t.Error("wireGwFloatPanels missing")
	}
	// Hazard globe layers + article reader helpers
	if !strings.Contains(watch, "function magnitudeColorBand(") || !strings.Contains(watch, "function volcanoMarkerColor(") {
		t.Error("hazard color helpers missing")
	}
	if !strings.Contains(watch, "function formatArticleDateTime(") {
		t.Error("article datetime formatter missing")
	}
	if !strings.Contains(watch, "earthquakes:") || !strings.Contains(watch, "volcanoes:") {
		t.Error("earthquake/volcano globe layers missing")
	}
	if !strings.Contains(watch, "openGwReportReader") {
		t.Error("report/article reader open path missing")
	}
}

func TestShadowBetaV3CommandGlobeUsesCesiumAndEvidenceBoundVectors(t *testing.T) {
	uiBytes, err := os.ReadFile(filepath.Join("frontend", "modules", "shadow_osint.js"))
	if err != nil {
		t.Fatal(err)
	}
	globeBytes, err := os.ReadFile(filepath.Join("frontend", "modules", "shadow_globe.js"))
	if err != nil {
		t.Fatal(err)
	}
	cssBytes, err := os.ReadFile(filepath.Join("frontend", "shadow-osint.css"))
	if err != nil {
		t.Fatal(err)
	}
	ui, globe, css := string(uiBytes), string(globeBytes), string(cssBytes)
	for _, marker := range []string{"ShadowCommandGlobe", "conflict_links", "shadow-conflict-globe", "CESIUM // 3D GEOINT", "renderConflictLinks", "toggleShadowAutonomy", "'/autonomy'", "shadow-analysis-state", "LATEST INTERCEPTS", "renderLatestDossiers", "renderForecastMatrix", "market_snapshot", "intake_window_hours", "CONTEXT DOSSIERS", "context_dossiers", "ALLES LÖSCHEN", "clearShadowData", "'/data'"} {
		if !strings.Contains(ui, marker) {
			t.Errorf("SHADOW UI missing %q", marker)
		}
	}
	for _, marker := range []string{"new C.Viewer", "requestRenderMode: true", "baseLayer: false", "generateArcPositions", "PolylineArrowMaterialProperty", "link.evidence_ids", "attacker_latitude", "target_latitude", "#b84dff"} {
		if !strings.Contains(globe, marker) {
			t.Errorf("SHADOW command globe missing %q", marker)
		}
	}
	if strings.Contains(ui, "innerHTML") || strings.Contains(globe, "cdn.") {
		t.Error("SHADOW UI must render data through safe DOM APIs and use the locally bundled Cesium runtime")
	}
	for _, marker := range []string{"body.shadow-osint-active .sidebar", "body.shadow-osint-active .header-bar", ".shadow-map .cesium-viewer"} {
		if !strings.Contains(css, marker) {
			t.Errorf("SHADOW shell skin missing %q", marker)
		}
	}
}

// extractJSFunctionBody returns the body of the first function/async function
// named name found in source (brace-balanced, string/comment aware enough for our JS).
func extractJSFunctionBody(source, name string) (string, bool) {
	markers := []string{
		"async function " + name + "(",
		"function " + name + "(",
		"export async function " + name + "(",
		"export function " + name + "(",
	}
	start := -1
	for _, m := range markers {
		if i := strings.Index(source, m); i >= 0 {
			start = i
			break
		}
	}
	if start < 0 {
		return "", false
	}
	brace := strings.Index(source[start:], "{")
	if brace < 0 {
		return "", false
	}
	i := start + brace
	depth := 0
	inSingle, inDouble, inTemplate, inLineComment, inBlockComment := false, false, false, false, false
	escape := false
	for j := i; j < len(source); j++ {
		c := source[j]
		if inLineComment {
			if c == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			if c == '*' && j+1 < len(source) && source[j+1] == '/' {
				inBlockComment = false
				j++
			}
			continue
		}
		if inSingle {
			if escape {
				escape = false
				continue
			}
			if c == '\\' {
				escape = true
				continue
			}
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if escape {
				escape = false
				continue
			}
			if c == '\\' {
				escape = true
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		if inTemplate {
			if escape {
				escape = false
				continue
			}
			if c == '\\' {
				escape = true
				continue
			}
			if c == '`' {
				inTemplate = false
			}
			continue
		}
		if c == '/' && j+1 < len(source) {
			switch source[j+1] {
			case '/':
				inLineComment = true
				j++
				continue
			case '*':
				inBlockComment = true
				j++
				continue
			}
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '`':
			inTemplate = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return source[i+1 : j], true
			}
		}
	}
	return "", false
}

// briefingFataler is the minimal surface assertLagebriefingTriggerBody needs
// so negative fixtures can prove failure without failing the parent *testing.T.
type briefingFataler interface {
	Helper()
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

type briefingFailProbe struct {
	failed bool
	msg    string
}

func (p *briefingFailProbe) Helper() {}
func (p *briefingFailProbe) Fatal(args ...any) {
	p.failed = true
	p.msg = strings.TrimSpace(strings.Join(func() []string {
		out := make([]string, len(args))
		for i, a := range args {
			out[i] = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(fmt.Sprint(a), "\n", " "), "\r", ""))
		}
		return out
	}(), " "))
}
func (p *briefingFailProbe) Fatalf(format string, args ...any) {
	p.failed = true
	p.msg = strings.TrimSpace(fmt.Sprintf(format, args...))
}
