package main

import (
	_ "embed"
	"strings"
	"testing"
)

// Pure OSINT leaf modules (post-split). Goja has no ES module loader, so tests
// drive the real shipped pure helpers after stripping import/export syntax.
//
//go:embed frontend/modules/osint/hazards.js
var osintHazardsJS []byte

//go:embed frontend/modules/osint/projection.js
var osintProjectionJS []byte

//go:embed frontend/modules/osint/texture_atlas_earth.js
var osintTextureAtlasJS []byte

//go:embed frontend/modules/global_watch_projection.js
var globeProjectionRuntimeJS []byte

//go:embed frontend/modules/global_watch_preferences.js
var globePreferencesRuntimeJS []byte

//go:embed testdata/rss_berlin.xml
var rssBerlinXML []byte

func stripESModuleSyntax(src string) string {
	// Remove single-line import statements (multi-line forms are not used in pure leaves).
	out := make([]string, 0, 64)
	for _, line := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "import ") {
			continue
		}
		out = append(out, line)
	}
	return strings.ReplaceAll(strings.Join(out, "\n"), "export ", "")
}

func TestGlobeMathRuntimeFromShippedJS(t *testing.T) { // BETA V4 real JS execution via goja — drives shipped pure osint/* modules

	vm := newGlobeMathRuntimeVM(t)
	project, hit, build, applyDrag := loadGlobeMathRuntimeFns(t, vm)

	assertGlobeProjectionHitBuildAndDrag(t, vm, project, hit, build, applyDrag)
	assertGlobeDomainFilterAndCulling(t, vm, build)
	assertGlobeFocusMath(t, vm, project)
	assertGlobeTimeWindowAndRegionTable(t, vm)
	assertGlobeRasterStep(t, vm)
	assertGlobeProjectionRoundTrip(t, vm)
	assertGlobeHazardHelpers(t, vm)
	assertGlobePanelClampAndContinentProjection(t, vm, project)
	assertGlobeCamProjection(t, vm, project)
	assertGlobeRSSFixtureAndVerticalChain(t, vm, build)
	assertGlobeNumericAndGazetteerFeedPins(t, vm, build)

	t.Log("goja executed shipped globe_math.js successfully (incl domain filter + build culling paths used by draw)")
	// Post-edit run attempt recorded in scratch/tests.log (harness limitation noted)
	// This test drives the exact math functions called from the shipped drawPureLocalGlobe in osint_watch.js (now inlined in the single shipped file per hardened plan).
}
