package main

import (
	"embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

//go:embed frontend/modules/osint_watch.js frontend/modules/globe_math.js frontend/modules/global_watch_projection.js frontend/modules/osint/*.js
var osintFrontend embed.FS

// loadShippedOSINTGraph returns the public entry plus all split modules under osint/.
func loadShippedOSINTGraph(t *testing.T) (entry, graph string) {
	t.Helper()
	entryBytes, err := osintFrontend.ReadFile("frontend/modules/osint_watch.js")
	if err != nil {
		t.Fatalf("missing osint_watch.js: %v", err)
	}
	var b strings.Builder
	b.Write(entryBytes)
	b.WriteByte('\n')
	entries, err := osintFrontend.ReadDir("frontend/modules/osint")
	if err != nil {
		t.Fatalf("read osint package: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".js") {
			continue
		}
		chunk, err := osintFrontend.ReadFile("frontend/modules/osint/" + e.Name())
		if err != nil {
			t.Fatalf("read osint/%s: %v", e.Name(), err)
		}
		b.Write(chunk)
		b.WriteByte('\n')
	}
	return string(entryBytes), b.String()
}

func TestGlobalWatchSeparatesNewsFromNaturalHazards(t *testing.T) {
	indexBytes, err := os.ReadFile(filepath.Join("frontend", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	_, graph := loadShippedOSINTGraph(t)
	index := string(indexBytes)
	for _, required := range []string{"gw-feed-list", "gw-hazard-list", "Naturereignisse", "NUR AUF EXPLIZITE ANFRAGE AN AETHEL"} {
		if !strings.Contains(index, required) {
			t.Fatalf("Global Watch missing isolated hazard UI marker %q", required)
		}
	}
	for _, required := range []string{"category=all", "renderNaturalHazards", "isEarthquakeEvent(ev) || isVolcanoEvent(ev)"} {
		if !strings.Contains(graph, required) {
			t.Fatalf("Global Watch feed isolation missing %q", required)
		}
	}
}

func TestModelRegistryHasDirectWailsFallback(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("frontend", "modules", "api.js"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(content)
	if !strings.Contains(source, "GetAvailableModels") || !strings.Contains(source, "window.go?.main?.App") {
		t.Fatal("model registry lost its direct Wails fallback")
	}
}

func TestModelRegistryRetriesTransientEmptyBootstrapState(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("frontend", "modules", "ui.js"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(content)
	for _, required := range []string{
		"CORE_READINESS_RETRY_DELAYS_MS",
		"MODEL_REGISTRY_RETRY_DELAYS_MS",
		"applyModelRegistryPendingState",
		"return loadModels(retryCount + 1)",
		"return checkSystemStatus(retryCount + 1)",
	} {
		if !strings.Contains(source, required) {
			t.Fatalf("bootstrap recovery lost required marker %q", required)
		}
	}
}

// jsExportNames returns local export bindings for a JS module source.
// Handles: export function/const/let/async function/class, export { a, b as c },
// and export * from './x.js' (star re-exports are expanded via starTargets).
func jsExportNames(src string) (names map[string]bool, starTargets []string) {
	names = map[string]bool{}
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		trim := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trim, "export ") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(trim, "export "))
		if strings.HasPrefix(rest, "default ") {
			continue
		}
		if strings.HasPrefix(rest, "*") {
			// export * from './x.js'
			fromIdx := strings.Index(rest, "from ")
			if fromIdx < 0 {
				continue
			}
			pathPart := strings.TrimSpace(rest[fromIdx+len("from "):])
			pathPart = strings.Trim(pathPart, ";")
			pathPart = strings.Trim(pathPart, `"'`)
			if pathPart != "" {
				starTargets = append(starTargets, pathPart)
			}
			continue
		}
		if strings.HasPrefix(rest, "{") {
			// export { a, b as c }  possibly multi-line
			block := rest
			for !strings.Contains(block, "}") && i+1 < len(lines) {
				i++
				block += " " + strings.TrimSpace(lines[i])
			}
			inner := block
			if lb := strings.Index(inner, "{"); lb >= 0 {
				if rb := strings.Index(inner[lb:], "}"); rb >= 0 {
					inner = inner[lb+1 : lb+rb]
				}
			}
			for _, part := range strings.Split(inner, ",") {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
				// b as c → exported name is c; a → a
				if asIdx := strings.Index(part, " as "); asIdx >= 0 {
					part = strings.TrimSpace(part[asIdx+4:])
				}
				part = strings.TrimSpace(strings.TrimSuffix(part, ";"))
				if part != "" {
					names[part] = true
				}
			}
			continue
		}
		// export async function name / export function name / export const name / export let name / export class name
		for _, prefix := range []string{"async function ", "function ", "const ", "let ", "var ", "class "} {
			if strings.HasPrefix(rest, prefix) {
				ident := strings.TrimSpace(rest[len(prefix):])
				// cut at (, =, {, space
				for _, cut := range []string{"(", "=", "{", " ", "\t"} {
					if j := strings.Index(ident, cut); j >= 0 {
						ident = ident[:j]
					}
				}
				ident = strings.TrimSpace(ident)
				if ident != "" {
					names[ident] = true
				}
				break
			}
		}
	}
	return names, starTargets
}

// jsNamedImportsFromRelative returns map[importSpec][]localNames for relative named imports.
func jsNamedImportsFromRelative(src string) map[string][]string {
	out := map[string][]string{}
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		trim := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trim, "import ") {
			continue
		}
		// Accumulate multi-line import until we see from '...'
		block := trim
		for !strings.Contains(block, " from ") && i+1 < len(lines) {
			i++
			block += " " + strings.TrimSpace(lines[i])
		}
		fromIdx := strings.Index(block, " from ")
		if fromIdx < 0 {
			continue
		}
		clause := strings.TrimSpace(block[len("import "):fromIdx])
		pathPart := strings.TrimSpace(block[fromIdx+len(" from "):])
		pathPart = strings.TrimSuffix(pathPart, ";")
		pathPart = strings.TrimSpace(pathPart)
		if len(pathPart) < 3 {
			continue
		}
		quote := pathPart[0]
		if quote != '\'' && quote != '"' {
			continue
		}
		end := strings.IndexByte(pathPart[1:], quote)
		if end < 0 {
			continue
		}
		spec := pathPart[1 : 1+end]
		if !strings.HasPrefix(spec, ".") {
			continue
		}
		// Only named imports { a, b as c }; skip default/namespace for binding check
		lb := strings.Index(clause, "{")
		rb := strings.LastIndex(clause, "}")
		if lb < 0 || rb <= lb {
			// side-effect or default import — path existence checked separately
			if _, ok := out[spec]; !ok {
				out[spec] = nil
			}
			continue
		}
		inner := clause[lb+1 : rb]
		var names []string
		for _, part := range strings.Split(inner, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			// original export name is left of " as "
			if asIdx := strings.Index(part, " as "); asIdx >= 0 {
				part = strings.TrimSpace(part[:asIdx])
			}
			if part != "" && part != "type" {
				names = append(names, part)
			}
		}
		out[spec] = append(out[spec], names...)
	}
	return out
}

// resolveJSExports expands export * from chains within root (one hop recursive with memo).
func resolveJSExports(root, file string, memo map[string]map[string]bool) map[string]bool {
	if m, ok := memo[file]; ok {
		return m
	}
	// prevent cycles
	memo[file] = map[string]bool{}
	raw, err := os.ReadFile(file)
	if err != nil {
		return memo[file]
	}
	names, stars := jsExportNames(string(raw))
	for k := range names {
		memo[file][k] = true
	}
	dir := filepath.Dir(file)
	for _, star := range stars {
		target := filepath.Clean(filepath.Join(dir, star))
		// only expand package-local stars (osint/* and parent modules under frontend/modules)
		if !strings.Contains(filepath.ToSlash(target), "/frontend/modules/") &&
			!strings.Contains(filepath.ToSlash(target), `\frontend\modules\`) {
			// still try
		}
		for k := range resolveJSExports(root, target, memo) {
			memo[file][k] = true
		}
	}
	return memo[file]
}

// TestOSINTModuleImportGraph verifies every relative import under osint/ resolves
// to an existing file AND that named import bindings exist as exports of the target
// (catches briefing_and_reader importing appendTextElement/epistemicLayer from the wrong module).
func TestOSINTModuleImportGraph(t *testing.T) {
	root := filepath.Join("frontend", "modules", "osint")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	memo := map[string]map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".js") {
			continue
		}
		path := filepath.Join(root, e.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		imports := jsNamedImportsFromRelative(string(raw))
		for spec, names := range imports {
			target := filepath.Clean(filepath.Join(root, spec))
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s imports missing path %s (resolved %s)", e.Name(), spec, target)
				continue
			}
			exports := resolveJSExports(root, target, memo)
			for _, name := range names {
				if !exports[name] {
					t.Errorf("%s imports %q from %s but that module does not export it", e.Name(), name, spec)
				}
			}
		}
	}
	// Entry surface
	app, err := os.ReadFile(filepath.Join("frontend", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(app), "modules/osint_watch.js") || !strings.Contains(string(app), "initGlobalWatch") {
		t.Fatal("app.js must load osint_watch.js / initGlobalWatch")
	}
	ui, err := os.ReadFile(filepath.Join("frontend", "modules", "ui.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ui), "osint_watch.js") || !strings.Contains(string(ui), "refreshOSINTFeed") {
		t.Fatal("ui.js must obtain refreshOSINTFeed from osint_watch.js")
	}
	entry, err := os.ReadFile(filepath.Join("frontend", "modules", "osint_watch.js"))
	if err != nil {
		t.Fatal(err)
	}
	es := string(entry)
	for _, sym := range []string{"initGlobalWatch", "refreshOSINTFeed", "forceGlobeResize"} {
		if !strings.Contains(es, sym) {
			t.Errorf("public entry missing re-export of %s", sym)
		}
	}
	// Explicit regression: briefing must bind appendTextElement + epistemicLayer correctly
	briefing, err := os.ReadFile(filepath.Join(root, "briefing_and_reader.js"))
	if err != nil {
		t.Fatal(err)
	}
	bImports := jsNamedImportsFromRelative(string(briefing))
	// appendTextElement from projection
	foundAppend := false
	foundEpistemic := false
	for spec, names := range bImports {
		for _, n := range names {
			if n == "appendTextElement" {
				foundAppend = true
				target := filepath.Clean(filepath.Join(root, spec))
				if !resolveJSExports(root, target, memo)["appendTextElement"] {
					t.Errorf("briefing_and_reader appendTextElement from %s not exported", spec)
				}
				if !strings.Contains(spec, "projection") {
					t.Errorf("appendTextElement should come from projection.js, got %s", spec)
				}
			}
			if n == "epistemicLayer" {
				foundEpistemic = true
				target := filepath.Clean(filepath.Join(root, spec))
				if !resolveJSExports(root, target, memo)["epistemicLayer"] {
					t.Errorf("briefing_and_reader epistemicLayer from %s not exported", spec)
				}
			}
		}
	}
	if !foundAppend {
		t.Error("briefing_and_reader must import appendTextElement")
	}
	if !foundEpistemic {
		t.Error("briefing_and_reader must import epistemicLayer")
	}

	// Cesium owns animation/render scheduling; the retired canvas hazard loop must stay absent.
	uiCtrl, err := os.ReadFile(filepath.Join(root, "ui_controls.js"))
	if err != nil {
		t.Fatal(err)
	}
	uiSrc := string(uiCtrl)
	hazardBody, ok := extractJSFunctionBody(uiSrc, "scheduleGlobalWatchHazardAnimation")
	if !ok {
		t.Fatal("scheduleGlobalWatchHazardAnimation compatibility hook missing")
	}
	if strings.Contains(hazardBody, "setInterval") || strings.Contains(hazardBody, "requestAnimationFrame") {
		t.Error("retired canvas hazard renderer must not create a permanent animation loop")
	}
	body, ok := extractJSFunctionBody(uiSrc, "initGlobalWatch")
	if !ok {
		t.Fatal("initGlobalWatch missing from ui_controls.js")
	}
	if !strings.Contains(body, "scheduleGlobalWatchHazardAnimation") {
		t.Error("initGlobalWatch must call scheduleGlobalWatchHazardAnimation (DEFAULTS.hazardAnimation=true)")
	}
	if !strings.Contains(body, "scheduleGlobalWatchAutoRefresh") {
		t.Error("initGlobalWatch must call scheduleGlobalWatchAutoRefresh")
	}
	if !strings.Contains(uiSrc, "function wirePersonalImpactControls") && !strings.Contains(uiSrc, "wirePersonalImpactControls()") {
		t.Error("wirePersonalImpactControls must exist and be invoked")
	}
	if !strings.Contains(body, "wirePersonalImpactControls") {
		t.Error("initGlobalWatch must wire personal impact controls")
	}
	if !strings.Contains(uiSrc, "gw-personal-sync") || !strings.Contains(uiSrc, "gw-personal-refresh") {
		t.Error("personal impact buttons #gw-personal-sync / #gw-personal-refresh must be bound in UI code")
	}
	if !strings.Contains(uiSrc, "syncPersonalAndRefreshImpact") || !strings.Contains(uiSrc, "loadAndRenderPersonalImpact") {
		t.Error("personal impact handlers must be referenced from ui_controls")
	}
	html, err := os.ReadFile(filepath.Join("frontend", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	htmlS := string(html)
	if !strings.Contains(htmlS, `id="gw-personal-sync"`) || !strings.Contains(htmlS, `id="gw-personal-refresh"`) {
		t.Error("index.html must still expose personal impact buttons")
	}
}
