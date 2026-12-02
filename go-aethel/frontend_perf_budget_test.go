package main

// Frontend performance budget & runtime-lifecycle guard.
//
// The user-visible defect behind this file: the shell booted at ~5–10 FPS because
// large glass surfaces carried expensive `backdrop-filter` radii and full-viewport
// overlays blurred the whole window while the boot field animated over them.
// Measured before/after (headless Chrome, 1600x1000, software raster):
// go-aethel/docs/evidence/perf_baseline.json and perf_after3.json.
//
// These tests are intentionally static: they fail when someone re-introduces a
// full-window blur, an animated star field over the boot screen, or a motion path
// that ignores prefers-reduced-motion / document.hidden. They complement
// frontend_static_test.go and do not replace the rendered-DOM verification.

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// maxBackdropBlurRadius is the performance budget for backdrop-filter radii in
// stylesheets owned by the performance workstream. Large radii are sampled over
// every composited frame; small chips/dialogs may keep an 8–14px frost.
const maxBackdropBlurRadius = 16

// fullViewportGlassSelectors must never carry a backdrop blur: they cover large
// areas of the window and were measured as the dominant boot/idle cost.
var fullViewportGlassSelectors = []string{
	"modal-overlay",
	"aethel-auth-gate",
	"startup-briefing-overlay",
	"top-system-bar",
	"sidebar",
	"neural-core-welcome",
	"neural-core-hud",
	"neural-module",
	"vgt-view-header",
}

// governedStyles are the stylesheets this workstream owns that are actually loaded by
// frontend/index.html.
// global-watch.css is owned by the Global Watch workstream and intentionally excluded
// from this radius budget (its remaining large blurs were reported to that agent).
func governedStyles(t *testing.T) []string {
	t.Helper()
	out := []string{"style.css", "aethel-ui-production.css"}
	styles, err := filepath.Glob(filepath.Join("frontend", "styles", "*.css"))
	if err != nil {
		t.Fatalf("glob styles: %v", err)
	}
	sort.Strings(styles)
	for _, path := range styles {
		base := filepath.Base(path)
		if strings.EqualFold(base, "global-watch.css") {
			continue
		}
		out = append(out, "styles/"+base)
	}
	return out
}

func readFrontendFile(t *testing.T, rel string) string {
	t.Helper()
	path := filepath.Join("frontend", filepath.FromSlash(rel))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

var cssImportPattern = regexp.MustCompile(`@import\s+url\(\s*["']([^"']+)["']\s*\)\s*;`)

// readFrontendCSSBundle expands local @import declarations inside a frontend stylesheet
// so modular split stylesheets preserve full static-contract and budget coverage.
func readFrontendCSSBundle(t *testing.T, rel string) string {
	t.Helper()
	seen := make(map[string]bool)
	var visit func(string) string
	visit = func(cur string) string {
		norm := filepath.ToSlash(filepath.Clean(cur))
		if seen[norm] {
			return ""
		}
		seen[norm] = true
		content := readFrontendFile(t, norm)
		baseDir := filepath.ToSlash(filepath.Dir(norm))
		var b strings.Builder
		b.WriteString(content)
		for _, m := range cssImportPattern.FindAllStringSubmatch(content, -1) {
			imp := m[1]
			if baseDir != "." && !strings.HasPrefix(imp, "styles/") {
				imp = baseDir + "/" + imp
			}
			b.WriteByte('\n')
			b.WriteString(visit(imp))
		}
		return b.String()
	}
	return visit(rel)
}

var backdropDeclPattern = regexp.MustCompile(`backdrop-filter\s*:\s*blur\(\s*(\d+(?:\.\d+)?)px`)

// backdropOccurrences returns (selector, radius px) for every backdrop blur declaration.
// Selector resolution walks back to the opening brace of the enclosing rule, so
// multi-line selector lists and rules nested in @media still resolve correctly.
func backdropOccurrences(css string) []struct {
	selector string
	radius   float64
	line     int
} {
	var out []struct {
		selector string
		radius   float64
		line     int
	}
	lineAt := func(pos int) int { return strings.Count(css[:pos], "\n") + 1 }
	for _, loc := range backdropDeclPattern.FindAllStringSubmatchIndex(css, -1) {
		radius, _ := strconv.ParseFloat(css[loc[2]:loc[3]], 64)
		open := strings.LastIndex(css[:loc[0]], "{")
		selector := ""
		if open >= 0 {
			start := strings.LastIndexAny(css[:open], "};")
			selector = strings.TrimSpace(css[start+1 : open])
		}
		out = append(out, struct {
			selector string
			radius   float64
			line     int
		}{selector: selector, radius: radius, line: lineAt(loc[0])})
	}
	return out
}

func isGlobalWatchSelector(selector string) bool {
	return strings.Contains(selector, "gw-") || strings.Contains(selector, "global-watch")
}

func selectorHasToken(selector, token string) bool {
	pattern := regexp.MustCompile(`(^|[^\w-])` + regexp.QuoteMeta(token) + `($|[^\w-])`)
	return pattern.MatchString(selector)
}

// TestBackdropBlurRadiusBudget asserts no governed stylesheet re-introduces a large
// backdrop blur. This is the direct cause of the measured boot FPS collapse.
func TestBackdropBlurRadiusBudget(t *testing.T) {
	for _, rel := range governedStyles(t) {
		css := readFrontendFile(t, rel)
		for _, occurrence := range backdropOccurrences(css) {
			if occurrence.radius <= maxBackdropBlurRadius {
				continue
			}
			if isGlobalWatchSelector(occurrence.selector) {
				continue // owned by the Global Watch workstream; reported, not enforced here
			}
			t.Errorf("%s:%d: backdrop blur %.0fpx exceeds the %dpx budget (selector %q)",
				rel, occurrence.line, occurrence.radius, maxBackdropBlurRadius, occurrence.selector)
		}
	}
}

// TestNoFullViewportBackdropBlur asserts the large always-on glass surfaces use
// layered translucent gradients instead of a full-window backdrop pass.
func TestNoFullViewportBackdropBlur(t *testing.T) {
	for _, rel := range governedStyles(t) {
		css := readFrontendFile(t, rel)
		for _, occurrence := range backdropOccurrences(css) {
			if isGlobalWatchSelector(occurrence.selector) {
				continue
			}
			for _, token := range fullViewportGlassSelectors {
				if selectorHasToken(occurrence.selector, token) {
					t.Errorf("%s:%d: %q must not use backdrop-filter (use a layered gradient instead)",
						rel, occurrence.line, occurrence.selector)
					break
				}
			}
		}
	}
}

// TestSplashDecorationIsStatic guards the boot screen: the full-viewport star layers
// must not animate and the keyframes must not animate paint properties.
func TestSplashDecorationIsStatic(t *testing.T) {
	operations := readFrontendFile(t, "styles/operations.css")
	if strings.Contains(operations, "animation:starfield-drift") {
		t.Error("boot star layers must not animate: a viewport-sized transform animation costs a full compositor pass per frame")
	}
	if strings.Contains(operations, "@keyframes starfield-drift") {
		t.Error("obsolete starfield-drift keyframes must not remain (dead animation budget)")
	}
	if regexp.MustCompile(`\.splash-stars\.near\s*\{[^}]*filter\s*:`).MatchString(operations) {
		t.Error("splash star layer must not carry a filter (full-layer blur/drop-shadow is paint-expensive)")
	}

	base := readFrontendCSSBundle(t, "style.css")
	emblem := regexp.MustCompile(`@keyframes splashEmblemPulse\s*\{[^}]*\}`).FindString(base)
	if emblem == "" {
		t.Fatal("splashEmblemPulse keyframes missing: boot identity block")
	}
	if strings.Contains(emblem, "filter") {
		t.Error("splashEmblemPulse must animate transform/opacity only, not filter (repaint per frame)")
	}
	if !strings.Contains(base, ".startup-splash {") {
		t.Error("startup splash CSS identity must remain present")
	}
}

// TestMotionReducedAndHiddenGuards asserts the global lifecycle guard ships in the
// last loaded stylesheet so it wins over earlier !important animation shorthands.
func TestMotionReducedAndHiddenGuards(t *testing.T) {
	html := readFrontendFile(t, "index.html")
	linkPattern := regexp.MustCompile(`<link[^>]+rel="stylesheet"[^>]+href="([^"]+)"`)
	matches := linkPattern.FindAllStringSubmatch(html, -1)
	if len(matches) == 0 {
		t.Fatal("index.html has no stylesheet links")
	}
	last := matches[len(matches)-1][1]
	if !strings.Contains(last, "styles/browser-live.css") {
		t.Fatalf("motion guard must live in the last loaded stylesheet; last is %q", last)
	}
	guard := readFrontendFile(t, "styles/browser-live.css")
	for _, marker := range []string{
		"html.aethel-motion-paused",
		`html[data-aethel-visibility="hidden"]`,
		`[data-aethel-inactive="1"]`,
		"@media (prefers-reduced-motion: reduce)",
		"animation-play-state: paused !important",
	} {
		if !strings.Contains(guard, marker) {
			t.Errorf("global motion guard missing marker %q", marker)
		}
	}
}

// TestPerfLifecycleModule asserts the runtime lifecycle module ships and is wired
// into the shell boot path without touching index.html.
func TestPerfLifecycleModule(t *testing.T) {
	js := readFrontendFile(t, "modules/perf_lifecycle.js")
	for _, marker := range []string{
		"export function initPerfLifecycle",
		"export function pauseRuntime",
		"export function resumeRuntime",
		"export function createFrameLoop",
		"export function registerVisibilityPausable",
		"export function watchViewActivity",
		"export function isPageHidden",
		"visibilitychange",
		"aethel-motion-paused",
		"aethel:visibility",
		"prefers-reduced-motion",
		"window.AethelLifecycle",
	} {
		if !strings.Contains(js, marker) {
			t.Errorf("perf_lifecycle.js missing %q", marker)
		}
	}
	if strings.Contains(js, "setInterval(") {
		t.Error("perf_lifecycle.js must not introduce unbounded intervals; use createFrameLoop")
	}
	modernization := readFrontendFile(t, "modules/ui_modernization.js")
	if !strings.Contains(modernization, "perf_lifecycle.js") || !strings.Contains(modernization, "initPerfLifecycle()") {
		t.Error("perf_lifecycle must be initialised from the shell (modules/ui_modernization.js)")
	}
}

// TestAnimationDeclarationBudget caps always-on decorative animations in the shell
// CSS so the boot field cannot silently grow back to dozens of infinite loops.
func TestAnimationDeclarationBudget(t *testing.T) {
	infinite := regexp.MustCompile(`(?m)^\s*(?:-webkit-)?animation\s*:[^;]*\binfinite\b`)
	// style.css still owns a handful of status pulses (dots, borders) that are
	// small-element, composited-only or hidden-view animations. The budget is the
	// measured post-fix count plus a small headroom, not an open door.
	const styleBudget = 30
	style := readFrontendCSSBundle(t, "style.css")
	if got := len(infinite.FindAllString(style, -1)); got > styleBudget {
		t.Errorf("style.css has %d infinite animation declarations; budget is %d", got, styleBudget)
	}
	operations := readFrontendFile(t, "styles/operations.css")
	// The boot/splash decorations must stay under a tight budget: orbit rings plus the
	// (now transform-only) emblem/progress/readout pulses. Anything more is a regression.
	bootAnimations := 0
	for _, line := range strings.Split(operations, "\n") {
		if strings.Contains(line, "splash") && strings.Contains(line, "infinite") {
			bootAnimations++
		}
	}
	if bootAnimations > 2 {
		t.Errorf("boot screen has %d infinite splash animations; budget is 2 (orbit rings only)", bootAnimations)
	}
}
