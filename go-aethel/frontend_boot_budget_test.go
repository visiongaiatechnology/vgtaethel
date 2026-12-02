package main

// Guards the boot budget measured in docs/evidence/qa/PERFORMANCE_REPORT.md: the startup splash
// used to force 3.2 s of choreography plus 0.8 s removal (~4.1 s) before the operator could
// enter. The splash keeps its identity and the explicit START press, but must not add seconds
// of dead time on top of the actual page init.

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestStartupSplashDoesNotForceSlowBoot(t *testing.T) {
	source := readFrontendFile(t, "app.js")

	minimum := regexp.MustCompile(`minimumSplashDuration\s*=\s*(\d+)`).FindStringSubmatch(source)
	if minimum == nil {
		t.Fatal("minimumSplashDuration constant missing from app.js")
	}
	minimumMs, err := strconv.Atoi(minimum[1])
	if err != nil {
		t.Fatalf("parse minimumSplashDuration: %v", err)
	}
	if minimumMs > 1500 {
		t.Errorf("minimumSplashDuration = %d ms; boot budget is <= 1500 ms (was 3200 ms)", minimumMs)
	}

	removal := regexp.MustCompile(`splash\.remove\(\),\s*(\d+)\)`).FindStringSubmatch(source)
	if removal == nil {
		t.Fatal("splash removal timeout missing from app.js")
	}
	removalMs, err := strconv.Atoi(removal[1])
	if err != nil {
		t.Fatalf("parse splash removal timeout: %v", err)
	}
	if removalMs > 450 {
		t.Errorf("splash removal timeout = %d ms; budget is <= 450 ms (was 800 ms)", removalMs)
	}

	style := readFrontendCSSBundle(t, "style.css")
	if !strings.Contains(style, "transition: opacity .45s ease, filter .45s ease;") {
		t.Error("startup splash exit transition must stay at .45s; longer transitions hide the actual boot work")
	}
}
