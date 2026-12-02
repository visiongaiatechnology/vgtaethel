// STATUS: DIAMANT VGT SUPREME
package main

// D5 (P12b): Sphere-shell horizontal-overflow guards.
//
// The QA harness (qa_ui_harness/run_qa.py + qa_driver.js) measured #view-sphere's
// scrollWidth above its clientWidth at all three QA viewports even though the shell
// clips with overflow:hidden: 1154/1144 (desktop 1440x900), 992/802 (tablet 1024x768)
// and 832/378 (mobile 390x844). The shell itself was not the defect; the non-wrapping
// topbar (brand + 471px virtual-desktop switcher + actions) and the 15-app dock were
// wider than the shell, so their right edges spilt past it.
//
// The repair is pure CSS, which a Go unit test cannot execute. This file therefore pins
// the containment guards and the harness contract that measures them: if a later edit
// drops flex-wrap, min-width:0, the desktop flex row or the dock scroll container, the
// test fails here instead of D5 silently returning. It also pins the mechanical
// texture_atlas split that closed the last frontend module above the 500-line rule.

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sphereShellStylesheet = "frontend/styles/shell.css"

// layoutCSSCompacted collapses all whitespace so the guards can be asserted without
// depending on line wrapping/indentation.
func layoutCSSCompacted(src string) string {
	return strings.Join(strings.Fields(src), " ")
}

// layoutCSSRule returns the declaration block (text between '{' and '}') of the first
// exact selector occurrence in the compacted stylesheet.
func layoutCSSRule(t *testing.T, css, selector string) string {
	t.Helper()
	compact := layoutCSSCompacted(css)
	idx := strings.Index(compact, selector+" {")
	if idx < 0 {
		t.Fatalf("rule %q is missing from %s; the D5 containment guard was removed", selector, sphereShellStylesheet)
	}
	open := idx + len(selector) + 1
	close := strings.Index(compact[open:], "}")
	if close < 0 {
		t.Fatalf("rule %q has no closing brace", selector)
	}
	return compact[open : open+close]
}

func layoutRequireDeclarations(t *testing.T, selector, block string, declarations ...string) {
	t.Helper()
	for _, declaration := range declarations {
		if !strings.Contains(block, declaration) {
			t.Errorf("%s must contain %q to keep the sphere shell inside its own width (D5)", selector, declaration)
		}
	}
}

// TestSphereShellHorizontalOverflowGuards pins the CSS containment that makes the
// rendered #view-sphere scrollWidth equal to its clientWidth at every QA viewport.
func TestSphereShellHorizontalOverflowGuards(t *testing.T) {
	css := readRepoFile(t, sphereShellStylesheet)

	// Topbar: wraps instead of spilling its min-content width past the shell.
	topbar := layoutCSSRule(t, css, "#view-sphere .sphere-topbar")
	layoutRequireDeclarations(t, "#view-sphere .sphere-topbar", topbar, "flex-wrap: wrap;", "row-gap: 6px;")

	brand := layoutCSSRule(t, css, "#view-sphere .sphere-brand")
	layoutRequireDeclarations(t, "#view-sphere .sphere-brand", brand, "min-width: 0;")

	actions := layoutCSSRule(t, css, "#view-sphere .sphere-topbar .sphere-topbar-actions")
	layoutRequireDeclarations(t, ".sphere-topbar-actions", actions, "min-width: 0;", "margin-left: auto;")

	// Virtual-desktop switcher: a shrinkable, internally scrollable flex item. Without
	// min-width:0 the item refuses to shrink below its 471px content and re-opens D5.
	switcher := layoutCSSRule(t, css, "#view-sphere .sphere-topbar .sphere-virtual-desktop-switcher")
	layoutRequireDeclarations(t, ".sphere-virtual-desktop-switcher", switcher,
		"flex: 0 1 auto;", "min-width: 0;", "overflow-x: auto;", "overflow-y: hidden;", "overscroll-behavior-x: contain;")

	// The legacy sheet pins position:absolute + inset:58px !important. The desktop
	// surface must stay a flex child so it starts below the real (wrapping) topbar.
	desktop := layoutCSSRule(t, css, "#view-sphere .sphere-desktop")
	layoutRequireDeclarations(t, "#view-sphere .sphere-desktop", desktop,
		"position: relative !important;", "inset: auto !important;", "flex: 1 1 auto;", "min-height: 0;")

	// Dock: 15 apps never fit the shell width; scroll them instead of clipping, and never
	// centre an overflowing row (centring pushes apps to negative, unreachable offsets).
	dock := layoutCSSRule(t, css, "#view-sphere .sphere-dock")
	layoutRequireDeclarations(t, "#view-sphere .sphere-dock", dock,
		"justify-content: flex-start !important;", "overflow-x: auto;", "overflow-y: hidden;",
		"overscroll-behavior-x: contain;")

	// At the exact desktop QA viewport the compacted items fit again and are re-centred.
	compact := layoutCSSCompacted(css)
	for _, mediaGuard := range []string{
		"@media (min-width: 1440px) { #view-sphere .sphere-dock { justify-content: center !important; } }",
		"@media (min-width: 861px) { #view-sphere .sphere-dock-app { min-width: 64px; padding: 5px 6px; } }",
	} {
		if !strings.Contains(compact, mediaGuard) {
			t.Errorf("missing responsive dock guard %q", mediaGuard)
		}
	}

	// The dock markup stays a single row of 15 apps; the guard above is only meaningful
	// while that count cannot fit. Fewer apps should make this line reconsidered, not
	// silently dropped.
	index := readRepoFile(t, "frontend/index.html")
	if got := strings.Count(index, "sphere-dock-item sphere-dock-app"); got != 15 {
		t.Errorf("sphere dock has %d apps, expected 15; re-derive the D5 dock containment budget", got)
	}
}

// TestQAHarnessMeasuresD5AtEveryShippedViewport pins the harness that produced the D5
// evidence: exactly the three contract viewports plus the explicit shell assertions.
func TestQAHarnessMeasuresD5AtEveryShippedViewport(t *testing.T) {
	harness := readRepoFile(t, "../qa_ui_harness/run_qa.py")
	for _, want := range []string{
		`"width": 1440`, `"height": 900`, `"mobile": False`,
		`"width": 1024`, `"height": 768`, `"mobile": False`,
		`"width": 390`, `"height": 844`, `"mobile": True`,
		// The injection marker must tolerate cache-buster bumps from other workstreams.
		`app\.js\?v=\d+`,
	} {
		if !strings.Contains(harness, want) {
			t.Errorf("qa_ui_harness/run_qa.py no longer contains %q", want)
		}
	}

	driver := readRepoFile(t, "../qa_ui_harness/qa_driver.js")
	for _, want := range []string{
		"'layout.shell_contained'",
		"'layout.no_page_horizontal_scroll'",
		"panel.scrollWidth > panel.clientWidth + 2",
		"'.viewport-panel'",
	} {
		if !strings.Contains(driver, want) {
			t.Errorf("qa_ui_harness/qa_driver.js no longer asserts D5: %q missing", want)
		}
	}
}

// TestTextureAtlasSplitStaysBelowLineBudgetAndKeepsExports pins the mechanical split of
// the last frontend module above 500 lines: the original path stays the public entry and
// every named export that existed before the split is still reachable through it.
func TestTextureAtlasSplitStaysBelowLineBudgetAndKeepsExports(t *testing.T) {
	entry := readRepoFile(t, "frontend/modules/osint/texture_atlas.js")
	if !strings.Contains(entry, "export * from './texture_atlas_earth.js';") ||
		!strings.Contains(entry, "export * from './texture_atlas_borders.js';") {
		t.Fatalf("osint/texture_atlas.js must stay the public re-export entry for both split modules")
	}

	earth := readRepoFile(t, "frontend/modules/osint/texture_atlas_earth.js")
	borders := readRepoFile(t, "frontend/modules/osint/texture_atlas_borders.js")
	publicExports := []string{
		"computeEarthRasterStep", "markGlobeInteraction", "shouldRotateGlobe",
		"runGlobeIdleRotation", "startGlobeIdleRotation", "earthRasterDPRCap",
		"earthTexWorkingMaxW", "buildEarthTextureFromAtlas", "cacheEarthImageData",
		"sampleEarthTexNearest", "sampleEarthTex", "drawEarthGlobeTexture",
		"drawEarthAtmosphereRim", "tryLoadEarthImageFromURL", "loadEarthTexture",
		"decodeTopoArc", "stitchTopoRing", "decodeWorldAtlas", "loadLocalWorldAtlas",
		"projectAtlasPoint", "getProjectedAtlasPaths", "getProjectedGridPaths",
		"drawLocalAtlasBorders",
	}
	for _, name := range publicExports {
		if !strings.Contains(earth, "export function "+name+"(") &&
			!strings.Contains(earth, "export async function "+name+"(") &&
			!strings.Contains(borders, "export function "+name+"(") &&
			!strings.Contains(borders, "export async function "+name+"(") {
			t.Errorf("public texture-atlas export %q disappeared in the split", name)
		}
	}

	for _, module := range []struct{ path, source string }{
		{"frontend/modules/osint/texture_atlas.js", entry},
		{"frontend/modules/osint/texture_atlas_earth.js", earth},
		{"frontend/modules/osint/texture_atlas_borders.js", borders},
	} {
		if lines := strings.Count(module.source, "\n") + 1; lines > 500 {
			t.Errorf("%s has %d lines, above the 500-line rule", module.path, lines)
		}
	}
}

// TestEveryFrontendModuleStaysBelowLineBudget keeps the repository's 500-line rule
// enforced for the whole shipped module tree after the texture_atlas split.
func TestEveryFrontendModuleStaysBelowLineBudget(t *testing.T) {
	root := filepath.Join("frontend", "modules")
	checked := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".js") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		checked++
		if lines := strings.Count(string(content), "\n") + 1; lines > 500 {
			t.Errorf("%s has %d lines, above the 500-line rule", filepath.ToSlash(path), lines)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if checked == 0 {
		t.Fatal("no frontend module was checked; the walk root is wrong")
	}
}
