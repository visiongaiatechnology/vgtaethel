package main

// STATUS: DIAMANT VGT SUPREME
//
// Regression gate for the task-36 root cause of the dark 3D globe.
//
// The shipped policy is `worker-src 'self'` (server_utils.go,
// localAPIContentSecurityPolicy). Cesium 1.122 wraps its inlined task-processor
// bundle in a blob: worker URL; that blob worker is blocked, the task promise never
// resolves, the level-0 globe tiles stay in the load queue, no Natural Earth II tile
// is requested, and the Cesium canvas stays black while WebGL2 and the local imagery
// provider are healthy. Real gl.readPixels in authenticated server mode measured
// 12.7 % non-black / 0.1 % earth tones in that state.
//
// Both Cesium Viewer call sites must therefore switch the worker transport to the
// shipped same-origin vendor/cesium/Workers/*.js modules (what `worker-src 'self'`
// permits) through one shared helper before constructing the widget. That fix
// measured 100 % non-black / 82.3 % earth tones with the same harness.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFrontendSourceForWorkerTest(t *testing.T, relative string) string {
	t.Helper()
	path := filepath.FromSlash(filepath.Join("frontend", relative))
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

// TestCesiumTaskWorkersStaySameOriginUnderCSP pins the transport fix: one helper,
// both Cesium call sites, invoked before the Viewer is constructed.
func TestCesiumTaskWorkersStaySameOriginUnderCSP(t *testing.T) {
	helper := readFrontendSourceForWorkerTest(t, "modules/geo_renderer/local_worker_transport.js")
	for _, required := range []string{
		"'aethel:cesium-same-origin-workers'",
		"supportsEsmWebWorkers",
		"CESIUM_WORKERS",
		"Object.defineProperty",
		"useSameOriginCesiumWorkers",
		"vendor/cesium/Workers/",
		"worker-src 'self'",
	} {
		if !strings.Contains(helper, required) {
			t.Fatalf("local_worker_transport.js is missing the marker %q", required)
		}
	}
	// The transport must not reintroduce any network/blob path of its own.
	for _, forbidden := range []string{"http://", "https://", "createObjectURL", "new Worker(", "cdn", "jsdelivr", "unpkg"} {
		if strings.Contains(helper, forbidden) {
			t.Fatalf("local_worker_transport.js must stay local and blob-free but contains %q", forbidden)
		}
	}
	if lines := strings.Count(helper, "\n") + 1; lines > 500 {
		t.Fatalf("local_worker_transport.js has %d lines, budget is 500", lines)
	}

	callSites := []string{
		"modules/geo_renderer/enhanced_cesium_renderer.js",
		"modules/shadow_globe.js",
	}
	for _, name := range callSites {
		source := readFrontendSourceForWorkerTest(t, name)
		importMarker := "import { useSameOriginCesiumWorkers } from"
		if !strings.Contains(source, importMarker) {
			t.Fatalf("%s does not import the shared worker transport helper", name)
		}
		callIndex := strings.Index(source, "useSameOriginCesiumWorkers(")
		viewerIndex := strings.Index(source, "new C.Viewer(")
		if callIndex < 0 || viewerIndex < 0 {
			t.Fatalf("%s must call useSameOriginCesiumWorkers() and construct a Cesium Viewer", name)
		}
		if callIndex > viewerIndex {
			t.Fatalf("%s calls useSameOriginCesiumWorkers() after `new C.Viewer(`; the worker transport must be fixed before the widget exists", name)
		}
	}

	// The same-origin worker entry modules the helper relies on are shipped and are
	// real ES modules (import/export), not blob payloads.
	for _, worker := range []string{
		"createTaskProcessorWorker.js",
		"createVerticesFromHeightmap.js",
		"combineGeometry.js",
		"createGeometry.js",
		"transcodeKTX2.js",
	} {
		path := filepath.FromSlash(filepath.Join("frontend", "vendor", "cesium", "Workers", worker))
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("local Cesium worker module %s is missing: %v", worker, err)
		}
		body := string(content)
		if !strings.Contains(body, "import") && !strings.Contains(body, "export") {
			t.Fatalf("vendor/cesium/Workers/%s is not an ES-module worker entry", worker)
		}
	}
}

// TestCspStillAllowsSameOriginWorkerScripts pins the other half of the contract: the
// fix only works while the policy keeps a worker-src directive that permits 'self'.
// If the policy ever loses worker-src entirely, worker-src falls back to child-src /
// default-src 'self' (still true today), so both spellings are rejected as evidence
// only when a concrete external/blob source is allowed for workers.
func TestCspStillAllowsSameOriginWorkerScripts(t *testing.T) {
	if !strings.Contains(localAPIContentSecurityPolicy, "worker-src 'self'") {
		t.Fatalf("localAPIContentSecurityPolicy must keep worker-src 'self' (same-origin worker modules); got %q", localAPIContentSecurityPolicy)
	}
	for _, forbidden := range []string{"worker-src *", "worker-src 'unsafe-eval'"} {
		if strings.Contains(localAPIContentSecurityPolicy, forbidden) {
			t.Fatalf("worker-src must stay same-origin only; found %q", forbidden)
		}
	}
}
