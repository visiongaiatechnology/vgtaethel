// STATUS: DIAMANT VGT SUPREME
package main

// GO-AETHEL GLOBAL WATCH CONTROL SPLIT
//
// frontend/modules/osint/ui_controls.js used to be one 1454-line module, above the
// repository's hard 500-line rule. It is now a thin public entry plus cohesive
// ui_controls_* modules (toast/modal, filters, panels, settings, actions, reader, bridge).
//
// Nothing here executes JavaScript: there is no frontend test runner and `node --check`
// cannot see a missing binding between modules. These tests assert the shipped source, so
// a future edit cannot silently drop a symbol an importer needs, forget an import while
// moving a function, duplicate a function into two files, or regrow the entry past the limit.

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const (
	uiControlsDir       = "frontend/modules/osint"
	uiControlsEntryFile = "ui_controls.js"
	uiControlsLineLimit = 500
)

// uiControlsLegacyExports is the exact named-export surface of the pre-split ui_controls.js
// (28 function exports + 4 thin re-exports). It must not shrink or grow.
var uiControlsLegacyExports = []string{
	"showAethelToast",
	"showAethelModal",
	"updateLayerCounts",
	"wireRegionChips",
	"wireGlobalSearch",
	"wireTimeline",
	"wireGwCollapsibles",
	"presentNewGlobeEvent",
	"scheduleGlobalWatchAutoRefresh",
	"scheduleGlobalWatchHazardAnimation",
	"wirePersonalImpactControls",
	"applyGlobalWatchPreferences",
	"wireGlobalWatchRuntimeSettings",
	"injectOSINTControls",
	"hazardSourceEnabled",
	"wireHazardSourcePreferences",
	"makeGwPanelDraggable",
	"wireGwFloatPanels",
	"wireGwSettingsModal",
	"loadGwSettingsSources",
	"wireGwTimeWindow",
	"wireGwReportReaderEvents",
	"wireGwAiCommand",
	"wireConnectorsPanel",
	"fetchConnector",
	"loadAndRenderConnectors",
	"initGlobalWatch",
	"wireHazardPanelSplitter",
	"refreshOSINTFeed",
	"loadAndRenderRegionalRisks",
	"forceGlobeResize",
	"focusRegionByKey",
}

// uiControlsEntryFunctions stay defined in the public entry: the existing static tests
// (TestOSINTModuleImportGraph) read frontend/modules/osint/ui_controls.js directly and
// extract these bodies from that file.
var uiControlsEntryFunctions = []string{
	"scheduleGlobalWatchAutoRefresh",
	"scheduleGlobalWatchHazardAnimation",
	"wirePersonalImpactControls",
	"applyGlobalWatchPreferences",
	"initGlobalWatch",
}

// uiControlsLegacyImportNames is the named-import set of the pre-split ui_controls.js
// header. Any identifier from this set that a moved function still references must be
// imported by the module that now owns the function; dropping one produces a runtime
// ReferenceError that no syntax check can catch.
var uiControlsLegacyImportNames = []string{
	"state",
	"globeContainer", "setGlobeContainer",
	"activeFeedEvents", "cameraData", "satData", "cachedRiskMarkers",
	"globalWatchPreferences", "updateGlobalWatchPreferences", "globalWatchDefaults",
	"REGION_GEO",
	"localGlobeSelectedIndex", "setLocalGlobeSelectedIndex",
	"localGlobeScale", "localGlobeCanvas",
	"globeKnownEventIDs", "setGlobeKnownEventIDs",
	"globeTransientEventTimer", "setGlobeTransientEventTimer",
	"globeTransientEventID", "setGlobeTransientEventID",
	"globeIdleRotationBlockedUntil", "setGlobeIdleRotationBlockedUntil",
	"localGlobeRotY", "localGlobeRotX",
	"globalWatchAutoRefreshTimer", "setGlobalWatchAutoRefreshTimer",
	"globalWatchHazardTimer", "setGlobalWatchHazardTimer",
	"safeExternalURL", "appendTextElement", "clampGwPanelPosition",
	"filterEventsByRegion", "filterEventsByTimeWindow", "eventMatchesRegion", "isGeoEvent",
	"visibleLayers",
	"requestGlobeRender", "focusGlobeOnLonLat", "highlightEventInList", "forceGlobeResize",
	"sharedGeoManager",
	"refreshOSINTFeed", "loadAndRenderRegionalRisks", "openExplainDrawer",
	"loadAndRenderPersonalImpact", "syncPersonalAndRefreshImpact", "loadAndRenderAlerts",
	"subscribeGlobalWatchCommands", "getGwTimeWindowHours", "setGwTimeWindowHours",
	"eventTimestampMs", "activeGlobalWatchDomain", "stableGlobeEventID", "focusRegionByKey",
	"showSelectionDetails", "showCameraDetails", "promoteCurrentSelection",
	"saveSelectionToNexus", "aiBriefingForSelection", "observeAtSelection",
	"wireSelectedEventAIActions",
	"triggerAIBriefing", "wireBriefingWorkspace", "openGwReportReader", "downloadTextFile",
}

// uiControlsBehaviourMarkers pin the moved code itself: API paths, DOM ids/classes, the
// bridge globals and the safe modal node path must still be present somewhere in the split.
var uiControlsBehaviourMarkers = []string{
	"/v1/osint/collectors",
	"/v1/intelligence/events",
	"/v1/intelligence/sources",
	"/v1/intelligence/connectors",
	"/v1/intelligence/connectors/fetch",
	"window.AETHEL_NAVIGATE_VIEW",
	"window.AETHEL_GW_COMMAND",
	"aethel-toast",
	"aethel-custom-modal",
	"gw-global-search",
	"gw-timeline-range",
	"gw-feed-search",
	"gw-settings-modal",
	"gw-report-reader",
	"gw-hazard-splitter",
	"gw-personal-sync",
	"gw-personal-refresh",
	"gw-selection-panel",
	"gw-risk-hud",
	"body.innerHTML = contentHtml",
}

func uiControlsModuleFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(uiControlsDir)
	if err != nil {
		t.Fatalf("read %s: %v", uiControlsDir, err)
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "ui_controls") || !strings.HasSuffix(name, ".js") {
			continue
		}
		files = append(files, name)
	}
	sort.Strings(files)
	return files
}

func uiControlsRead(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(uiControlsDir, name))
	if err != nil {
		t.Fatalf("read %s/%s: %v", uiControlsDir, name, err)
	}
	return string(content)
}

// TestUIControlsModulesStayUnderLineLimit enforces the hard repository rule after the split.
func TestUIControlsModulesStayUnderLineLimit(t *testing.T) {
	files := uiControlsModuleFiles(t)
	if len(files) < 8 {
		t.Fatalf("expected the public entry plus the cohesive ui_controls_* modules, found %d file(s): %v",
			len(files), files)
	}
	entryFound := false
	for _, name := range files {
		if name == uiControlsEntryFile {
			entryFound = true
		}
		lines := strings.Count(uiControlsRead(t, name), "\n") + 1
		if lines > uiControlsLineLimit {
			t.Fatalf("%s/%s is %d lines, above the %d-line rule",
				uiControlsDir, name, lines, uiControlsLineLimit)
		}
	}
	if !entryFound {
		t.Fatalf("public entry %s/%s is missing", uiControlsDir, uiControlsEntryFile)
	}
}

// TestUIControlsEntryPreservesLegacyExportSurface proves that no importer has to change:
// the entry exports exactly the pre-split names and every one of them resolves to a real
// implementation (locally declared, or exported by the module the entry imports it from).
func TestUIControlsEntryPreservesLegacyExportSurface(t *testing.T) {
	entry := uiControlsRead(t, uiControlsEntryFile)
	exported, _ := jsExportNames(entry)

	sortedLegacy := append([]string(nil), uiControlsLegacyExports...)
	sort.Strings(sortedLegacy)
	var got []string
	for name := range exported {
		got = append(got, name)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(sortedLegacy, ",") {
		var missing, extra []string
		for _, name := range sortedLegacy {
			if !exported[name] {
				missing = append(missing, name)
			}
		}
		for _, name := range got {
			if !containsString(uiControlsLegacyExports, name) {
				extra = append(extra, name)
			}
		}
		t.Fatalf("ui_controls.js export surface changed: missing=%v extra=%v", missing, extra)
	}

	imports := jsNamedImportsFromRelative(entry)
	memo := map[string]map[string]bool{}
	for _, name := range uiControlsLegacyExports {
		if _, ok := extractJSFunctionBody(entry, name); ok {
			continue
		}
		resolved := false
		for spec, names := range imports {
			if !containsString(names, name) {
				continue
			}
			target := filepath.Clean(filepath.Join(uiControlsDir, spec))
			if _, err := os.Stat(target); err != nil {
				t.Errorf("ui_controls.js imports %q from %q, which does not exist: %v", name, spec, err)
				continue
			}
			if resolveJSExports(uiControlsDir, target, memo)[name] {
				resolved = true
			}
		}
		if !resolved {
			t.Errorf("ui_controls.js no longer resolves legacy export %q", name)
		}
	}
}

// TestUIControlsMovedFunctionsKeepTheirImports catches an import that was lost while a
// function moved to another file: the shipped code would still parse and only fail in the
// browser, usually inside an event handler nobody sees during boot.
func TestUIControlsMovedFunctionsKeepTheirImports(t *testing.T) {
	files := uiControlsModuleFiles(t)
	namePatterns := make(map[string]*regexp.Regexp, len(uiControlsLegacyImportNames))
	for _, name := range uiControlsLegacyImportNames {
		namePatterns[name] = regexp.MustCompile(`(?:^|[^\w$])` + regexp.QuoteMeta(name) + `(?:[^\w$]|$)`)
	}
	defPattern := regexp.MustCompile(`(?m)^(?:export )?(?:async )?function (\w+)\(`)

	for _, file := range files {
		source := uiControlsRead(t, file)
		imported := map[string]bool{}
		for _, names := range jsNamedImportsFromRelative(source) {
			for _, name := range names {
				imported[name] = true
			}
		}
		defined := map[string]bool{}
		for _, match := range defPattern.FindAllStringSubmatch(source, -1) {
			defined[match[1]] = true
		}
		exportedPattern := regexp.MustCompile(`(?m)^export (?:async )?function (\w+)\(`)
		for _, match := range exportedPattern.FindAllStringSubmatch(source, -1) {
			function := match[1]
			body, ok := extractJSFunctionBody(source, function)
			if !ok {
				t.Errorf("%s: could not extract the body of %s", file, function)
				continue
			}
			for _, name := range uiControlsLegacyImportNames {
				if imported[name] || defined[name] {
					continue
				}
				if namePatterns[name].MatchString(body) {
					t.Errorf("%s: function %s still references the pre-split import %q, "+
						"but the module neither imports nor defines it",
						file, function, name)
				}
			}
		}
	}
}

// TestUIControlsFunctionsAreDefinedExactlyOnce forbids the "copy instead of move" failure
// mode: two divergent copies of the same handler in different modules.
func TestUIControlsFunctionsAreDefinedExactlyOnce(t *testing.T) {
	owners := map[string][]string{}
	defPattern := regexp.MustCompile(`(?m)^export (?:async )?function (\w+)\(`)
	for _, file := range uiControlsModuleFiles(t) {
		for _, match := range defPattern.FindAllStringSubmatch(uiControlsRead(t, file), -1) {
			owners[match[1]] = append(owners[match[1]], file)
		}
	}
	for _, function := range uiControlsLegacyExports {
		where, isFunction := owners[function]
		if !isFunction {
			continue
		}
		if len(where) != 1 {
			t.Errorf("%s is defined in %d modules (%v); it must be defined exactly once",
				function, len(where), where)
		}
	}
	for _, function := range uiControlsEntryFunctions {
		where := owners[function]
		if len(where) != 1 || where[0] != uiControlsEntryFile {
			t.Errorf("%s must stay defined in %s (the existing static tests extract it from there), got %v",
				function, uiControlsEntryFile, where)
		}
	}
}

// TestUIControlsEntryReachesEverySplitModule fails on orphan logic files: a module that
// exists but is never imported is never evaluated in the browser.
func TestUIControlsEntryReachesEverySplitModule(t *testing.T) {
	entry := uiControlsRead(t, uiControlsEntryFile)
	for _, file := range uiControlsModuleFiles(t) {
		if file == uiControlsEntryFile {
			continue
		}
		if !strings.Contains(entry, "'./"+file+"'") {
			t.Errorf("%s is not imported by the public entry %s; its side effects would never run",
				file, uiControlsEntryFile)
		}
	}
}

// TestUIControlsImportersResolveThroughEntry pins the external surface. osint_watch.js is the
// stable import path for app.js/ui.js and names entry symbols explicitly; the osint/ barrels
// re-export the whole entry.
func TestUIControlsImportersResolveThroughEntry(t *testing.T) {
	exported, _ := jsExportNames(uiControlsRead(t, uiControlsEntryFile))

	watch, err := os.ReadFile(filepath.Join("frontend", "modules", "osint_watch.js"))
	if err != nil {
		t.Fatalf("read osint_watch.js: %v", err)
	}
	block := regexp.MustCompile(`export\s*\{([^}]*)\}\s*from\s*'\./osint/ui_controls\.js'`).
		FindStringSubmatch(string(watch))
	if block == nil {
		t.Fatal("osint_watch.js no longer re-exports from ./osint/ui_controls.js")
	}
	for _, name := range strings.Split(block[1], ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !exported[name] {
			t.Errorf("osint_watch.js re-exports %q, but ui_controls.js no longer exports it", name)
		}
	}

	for _, barrel := range []string{
		filepath.Join("frontend", "modules", "osint", "index.js"),
		filepath.Join("frontend", "modules", "osint", "controls.js"),
		filepath.Join("frontend", "modules", "osint", "runtime_settings.js"),
	} {
		content, err := os.ReadFile(barrel)
		if err != nil {
			t.Fatalf("read %s: %v", barrel, err)
		}
		if !strings.Contains(string(content), "export * from './ui_controls.js'") {
			t.Errorf("%s must keep re-exporting the unchanged ui_controls.js surface", barrel)
		}
	}
}

// TestUIControlsSplitKeepsBehaviourMarkers pins the moved behaviour: API URLs, DOM ids, the
// window bridge and the safe modal node path are all still in the split modules.
func TestUIControlsSplitKeepsBehaviourMarkers(t *testing.T) {
	var union strings.Builder
	for _, file := range uiControlsModuleFiles(t) {
		union.WriteString(uiControlsRead(t, file))
		union.WriteByte('\n')
	}
	source := union.String()
	for _, marker := range uiControlsBehaviourMarkers {
		if !strings.Contains(source, marker) {
			t.Errorf("ui_controls split no longer contains behaviour marker %q", marker)
		}
	}
}

func containsString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
