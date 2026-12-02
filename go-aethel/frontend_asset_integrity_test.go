// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/frontend_asset_integrity_test.go
// Purpose: Every local asset that index.html references must exist in the frontend tree.
//
// A missing vendor asset is silent: the page still loads, the element stays empty, and the only
// trace is a console line nobody reads. That is exactly how the Cesium globe and the Shadow
// OSINT view shipped with no 3D earth: index.html loaded vendor/cesium/Cesium.js, the file was
// not there, window.Cesium stayed undefined and both renderers returned early. This test turns
// that class of failure into a red gate.

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// assetReferencePattern matches local src/href references with an asset extension.
//
// Query strings are dropped by the capture group: "app.js?v=415" still names the file app.js,
// and the cache-buster is not part of the path that has to exist.
var assetReferencePattern = regexp.MustCompile(`(?:src|href)=["']([^"']+\.(?:js|mjs|css|png|webp|jpg|jpeg|svg|ico|woff2?|ttf|json))(?:\?[^"']*)?["']`)

// TestEveryReferencedFrontendAssetExists fails when a local asset referenced by index.html is
// absent. Only references that resolve inside frontend/ are checked; absolute URLs and data
// URIs are external by design.
func TestEveryReferencedFrontendAssetExists(t *testing.T) {
	frontendIndex := filepath.Join("frontend", "index.html")
	content, err := os.ReadFile(frontendIndex)
	if err != nil {
		t.Fatalf("read %s: %v", frontendIndex, err)
	}

	matches := assetReferencePattern.FindAllStringSubmatch(string(content), -1)
	if len(matches) == 0 {
		t.Fatal("found no asset references in index.html; the extraction pattern is stale")
	}

	seen := make(map[string]bool)
	for _, match := range matches {
		reference := strings.TrimSpace(match[1])
		if reference == "" || strings.HasPrefix(reference, "//") || strings.Contains(reference, "://") {
			continue
		}
		if strings.HasPrefix(reference, "data:") || strings.HasPrefix(reference, "#") {
			continue
		}
		if seen[reference] {
			continue
		}
		seen[reference] = true

		// References are relative to frontend/index.html; index.html itself is not an asset.
		resolved := filepath.Clean(filepath.Join("frontend", filepath.FromSlash(reference)))
		info, statErr := os.Stat(resolved)
		if statErr != nil {
			t.Errorf("index.html references %q, but %s does not exist: %v", reference, resolved, statErr)
			continue
		}
		if info.IsDir() {
			t.Errorf("index.html references %q, but %s is a directory", reference, resolved)
		}
	}
}

// TestCesiumIsEmbeddedInTheBinary checks the other half of the delivery: a file on disk is not
// a file in the shipped executable. The frontend is baked in with go:embed, and a vendor
// directory added after the last embed change would be invisible to the running app.
func TestCesiumIsEmbeddedInTheBinary(t *testing.T) {
	if _, err := fs.Stat(frontendFS, "frontend/vendor/cesium/Cesium.js"); err != nil {
		t.Fatalf("the binary does not embed frontend/vendor/cesium/Cesium.js: %v", err)
	}
	if _, err := fs.Stat(frontendFS, "frontend/vendor/cesium/Workers"); err != nil {
		t.Fatalf("the binary does not embed the Cesium Workers directory: %v", err)
	}
}

// The Cesium runtime needs its Workers, Assets and Widgets beside Cesium.js: a bare Cesium.js
// starts and then fails to create tiles or the ion credit, which looks like "the globe is
// broken" rather than "an asset is missing". All four are asserted together.
func TestCesiumBuildIsComplete(t *testing.T) {
	cesiumDir := filepath.Join("frontend", "vendor", "cesium")
	required := []string{
		"Cesium.js",
		filepath.Join("Widgets", "widgets.css"),
		"Workers",
		"Assets",
	}
	for _, relative := range required {
		target := filepath.Join(cesiumDir, relative)
		if _, err := os.Stat(target); err != nil {
			t.Fatalf("Cesium build is incomplete: %s is missing (%v). "+
				"The globe and Shadow OSINT render nothing without it.", target, err)
		}
	}
}
