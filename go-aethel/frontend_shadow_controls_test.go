package main

// STATUS: DIAMANT VGT SUPREME

// SHADOW OSINT read-surface guards.
//
// These tests protect the properties the expansion added, not just file existence:
//   - the UI queries the bounded /query/* endpoints instead of dumping the retained
//     buffer through /snapshot,
//   - filter query strings and honest empty-state texts are produced by the shipped
//     pure helper (executed here through goja, so a broken helper fails the suite),
//   - every list renders its authority and evidence status, and
//   - the module split stays below the repository's 500-line rule.
//
// The 2D fallback itself belongs to the globe agent and is NOT modified here; it is
// verified by the real-browser harness and by confirming the SHADOW entry still
// mounts ShadowCommandGlobe into the same host.

import (
	"strings"
	"testing"

	"github.com/dop251/goja"
)

const shadowModuleLineBudget = 500

func shadowModule(t *testing.T, name string) string {
	t.Helper()
	return readRepoFile(t, "frontend/modules/"+name)
}

func TestShadowOSINTUsesBoundedStructuredQueries(t *testing.T) {
	ui := shadowModule(t, "shadow_osint.js")
	panels := shadowModule(t, "shadow_panels.js")
	store := shadowModule(t, "shadow_store.js")
	filters := shadowModule(t, "shadow_filters.js")

	for _, marker := range []string{
		"/query/regions", "/query/links", "/query/items", "/query/reports", "/query/cache",
		"/report?id=", "/export/report", "/export/links", "/status", "/sources", "/prompt",
		"SHADOW_PAGE_SIZE", "shadowState.archiveOffset", "shadowState.streamOffset",
	} {
		if !strings.Contains(ui, marker) && !strings.Contains(store, marker) {
			t.Errorf("SHADOW UI does not use the bounded/structured read surface %q", marker)
		}
	}
	if strings.Contains(ui, "'/snapshot'") || strings.Contains(panels, "'/snapshot'") {
		t.Error("SHADOW UI must not dump the complete retained buffer through /snapshot")
	}
	if strings.Contains(ui, "innerHTML") || strings.Contains(panels, "innerHTML") || strings.Contains(store, "innerHTML") || strings.Contains(filters, "innerHTML") {
		t.Error("SHADOW modules must render data through DOM/textContent APIs")
	}
	for _, marker := range []string{"readTacticalFilters", "readArchiveFilters", "readStreamFilters", "shadowRegionQuery", "shadowLinkQuery", "shadowItemQuery", "shadowReportQuery"} {
		if !strings.Contains(ui, marker) && !strings.Contains(panels, marker) {
			t.Errorf("SHADOW filter wiring missing %q", marker)
		}
	}
	for _, marker := range []string{"shadowAuthorityLabel", "shadowEvidenceLabel", "shadowEmptyState", "shadowPagerLabel", "data_gaps"} {
		if !strings.Contains(ui, marker) && !strings.Contains(filters, marker) {
			t.Errorf("SHADOW honesty rendering missing %q", marker)
		}
	}
	for _, marker := range []string{"INSPECT", "provenance", "caveat", "EXPORT MARKDOWN"} {
		if !strings.Contains(ui, marker) && !strings.Contains(panels, marker) {
			t.Errorf("SHADOW detail/export surface missing %q", marker)
		}
	}
}

func TestShadowModulesStayBelowTheLineRule(t *testing.T) {
	for _, name := range []string{"shadow_osint.js", "shadow_panels.js", "shadow_store.js", "shadow_filters.js"} {
		source := shadowModule(t, name)
		if lines := strings.Count(source, "\n") + 1; lines > shadowModuleLineBudget {
			t.Errorf("%s is %d lines, above the %d-line rule", name, lines, shadowModuleLineBudget)
		}
	}
}

func TestShadowEntryStillMountsTheCommandGlobeAndItsFallback(t *testing.T) {
	ui := shadowModule(t, "shadow_osint.js")
	globe := shadowModule(t, "shadow_globe.js")
	for _, marker := range []string{"import { ShadowCommandGlobe }", "new ShadowCommandGlobe(mapWrap", ".setData(", "#shadow-conflict-globe"} {
		if !strings.Contains(ui, marker) {
			t.Errorf("SHADOW entry no longer mounts the command globe (%q)", marker)
		}
	}
	// The globe module is owned by the globe agent; the SHADOW change must only rely on
	// its existing API. Its fallback wiring is asserted here as an unmodified contract.
	for _, marker := range []string{"Globe2DFallback", "sceneFromShadow", "showFallback", "setData(regions, links)"} {
		if !strings.Contains(globe, marker) {
			t.Errorf("SHADOW command globe lost its 2D fallback contract (%q)", marker)
		}
	}
	if strings.Contains(ui, "globe_fallback") {
		t.Error("SHADOW UI must not reach into the globe agent's fallback internals; use the ShadowCommandGlobe API")
	}
}

func TestShadowQuerySurfaceIsWiredIntoTheCompositionRoot(t *testing.T) {
	app := readRepoFile(t, "app.go")
	if !strings.Contains(app, "handlers.RegisterShadowQueryRoutes(APIRouter)") {
		t.Fatal("the additive SHADOW query/detail/export routes are not registered in app.go")
	}
	handlerSource := readRepoFile(t, "handlers/shadow_query_handlers.go")
	for _, route := range []string{
		`"/v1/shadow/query/regions"`, `"/v1/shadow/query/links"`, `"/v1/shadow/query/items"`,
		`"/v1/shadow/query/reports"`, `"/v1/shadow/query/cache"`, `"/v1/shadow/report"`,
		`"/v1/shadow/export/report"`, `"/v1/shadow/export/links"`,
	} {
		if !strings.Contains(handlerSource, route) {
			t.Errorf("SHADOW query surface does not register %s", route)
		}
	}
	// The new routes must be exact registrations; a trailing-slash registration would
	// swallow the legacy /v1/shadow/ dispatcher paths.
	if strings.Contains(handlerSource, `"/v1/shadow/query/regions/"`) {
		t.Error("SHADOW query routes must stay exact paths, not path prefixes")
	}
}

func TestShadowFilterHelpersProduceBoundedHonestQueries(t *testing.T) {
	source := strings.ReplaceAll(shadowModule(t, "shadow_filters.js"), "export ", "")
	vm := goja.New()
	if _, err := vm.RunString(source); err != nil {
		t.Fatalf("load shipped SHADOW filter helper: %v", err)
	}
	if _, err := vm.RunString(`
		var __tactical = createShadowFilterState({window:'7d', level:'WAR', region:'Baltic Arc', evidenceOnly:true});
		var __archive = createShadowFilterState({window:'30d', kind:'batch', threat:'HIGH', search:'Baltic'});
		var __stream = createShadowFilterState({window:'24h', status:'pending', source:'Alpha'});
		var __invalid = createShadowFilterState({window:'99y', level:'SUNNY', action:'DANCE'});
		var __regionQuery = shadowRegionQuery(__tactical);
		var __allWindowQuery = shadowRegionQuery(createShadowFilterState({window:'all'}));
		var __linkQuery = shadowLinkQuery(createShadowFilterState({window:'24h', actor:'Actor A', action:'STRIKE'}));
		var __itemQuery = shadowItemQuery(__stream, 20, 40);
		var __reportQuery = shadowReportQuery(__archive, 20, 0);
		var __emptyFiltered = shadowEmptyState('regions', {total:0, data_gaps:['No sealed dossier exists yet.']}, __tactical);
		var __emptyFailure = shadowEmptyState('items', null, __stream);
		var __pager = shadowPagerLabel({offset:20, limit:20, total:55});
		var __authority = shadowAuthorityLabel('unassessed_collected_intel');
	`); err != nil {
		t.Fatalf("run SHADOW filter fixtures: %v", err)
	}
	expect := func(name, want string) {
		t.Helper()
		got := vm.Get(name).String()
		if got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	expect("__regionQuery", "?window=7d&conflict_level=WAR&region=Baltic%20Arc&evidence_only=1")
	expect("__allWindowQuery", "?window=all&scope=history")
	expect("__linkQuery", "?window=24h&actor=Actor%20A&action=STRIKE")
	expect("__itemQuery", "?window=24h&source=Alpha&status=pending&limit=20&offset=40")
	expect("__reportQuery", "?window=30d&kind=batch&threat_level=HIGH&q=Baltic&limit=20&offset=0")
	expect("__pager", "21-40 OF 55")
	expect("__authority", "UNASSESSED COLLECTOR OUTPUT")

	if filtered := vm.Get("__emptyFiltered").String(); !strings.Contains(filtered, "NO EVIDENCE-BOUND REGION ASSESSMENT") || !strings.Contains(filtered, "No sealed dossier exists yet.") {
		t.Errorf("filtered empty state does not name the gap: %q", filtered)
	}
	if failure := vm.Get("__emptyFailure").String(); !strings.Contains(failure, "RETURNED NO RESULT") || !strings.Contains(failure, "STALE DATA") {
		t.Errorf("failed query empty state does not fail closed: %q", failure)
	}
	if fallback := vm.Get("__invalid").ToObject(vm); fallback.Get("window").String() != "24h" || fallback.Get("level").String() != "" || fallback.Get("action").String() != "" {
		t.Errorf("invalid filter values were not cleared: window=%q level=%q action=%q", fallback.Get("window").String(), fallback.Get("level").String(), fallback.Get("action").String())
	}
}
