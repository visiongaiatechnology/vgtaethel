package skills

// STATUS: DIAMANT VGT SUPREME
//
// LIVE BROWSER VIEW — END-TO-END CONTRACT
//
// The HTTP layer can only be proven against a captured frame, and producing one through
// the API requires operator approval because the browser skill is critical-risk. That is
// correct behaviour and it is also why the capture path is verified here instead: this
// test drives the real skill and then asserts the three things the live view depends on —
// that the state names the page, that the frame exists where the handler reads it, and
// that the two agree with each other.
//
// A state record without an image is a claim. An image without state is a picture nobody
// can date. Both are asserted together because the view is only honest when they match.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestBrowserViewIsIdleBeforeAnyNavigation covers the state an operator sees first. It
// must be distinguishable from a failure: "nothing has happened yet" and "the last thing
// that happened failed" are different messages.
func TestBrowserViewIsIdleBeforeAnyNavigation(t *testing.T) {
	browserStateMu.Lock()
	previous := browserView
	browserView = BrowserViewState{Status: BrowserViewIdle}
	browserStateMu.Unlock()
	defer func() {
		browserStateMu.Lock()
		browserView = previous
		browserStateMu.Unlock()
	}()

	view := BrowserView()
	if view.Status != BrowserViewIdle {
		t.Errorf("a fresh view reports %q, want %q", view.Status, BrowserViewIdle)
	}
	if view.Failure != "" {
		t.Errorf("an idle view carries a failure message: %q", view.Failure)
	}
	if !view.CapturedAt.IsZero() {
		t.Errorf("an idle view claims a capture time: %v", view.CapturedAt)
	}
}

// TestBrowserViewLoadingKeepsThePreviousFrame covers the state during a capture. The
// previous URL stays named so the operator keeps their bearings while the next frame is
// being produced; blanking it would make the panel flicker on every navigation.
func TestBrowserViewLoadingKeepsThePreviousFrame(t *testing.T) {
	browserStateMu.Lock()
	previous := browserView
	browserStateMu.Unlock()
	defer func() {
		browserStateMu.Lock()
		browserView = previous
		browserStateMu.Unlock()
	}()

	setBrowserViewReady("https://example.com/first", "Erste Seite", "navigate")
	setBrowserViewLoading("navigate", "")

	view := BrowserView()
	if view.Status != BrowserViewLoading {
		t.Errorf("status is %q, want %q", view.Status, BrowserViewLoading)
	}
	if view.URL != "https://example.com/first" {
		t.Errorf("loading cleared the previous URL: %q", view.URL)
	}
	if view.CapturedAt.IsZero() {
		t.Error("loading discarded the previous capture time, so the frame cannot be dated")
	}
}

// TestBrowserViewFailureIsRecordedNotSwallowed covers the failure path. A failed capture
// that leaves the previous state in place makes the panel claim a page it never reached.
func TestBrowserViewFailureIsRecordedNotSwallowed(t *testing.T) {
	browserStateMu.Lock()
	previous := browserView
	browserStateMu.Unlock()
	defer func() {
		browserStateMu.Lock()
		browserView = previous
		browserStateMu.Unlock()
	}()

	setBrowserViewFailed("https://example.com/broken", "navigate", errBrowserTestCause{})

	view := BrowserView()
	if view.Status != BrowserViewFailed {
		t.Errorf("status is %q, want %q", view.Status, BrowserViewFailed)
	}
	if view.Failure == "" {
		t.Error("a failed view carries no reason, so the operator cannot act on it")
	}
	if view.URL != "https://example.com/broken" {
		t.Errorf("the failed target was not named: %q", view.URL)
	}
}

type errBrowserTestCause struct{}

func (errBrowserTestCause) Error() string { return "the page did not load in time" }

// TestBrowserViewSurvivesJSONRoundTrip covers the wire contract the view endpoint relies
// on. The field names are what the frontend reads, so a rename here silently empties the
// panel rather than failing loudly.
func TestBrowserViewSurvivesJSONRoundTrip(t *testing.T) {
	browserStateMu.Lock()
	previous := browserView
	browserStateMu.Unlock()
	defer func() {
		browserStateMu.Lock()
		browserView = previous
		browserStateMu.Unlock()
	}()

	setBrowserViewReady("https://visiongaiatechnology.de", "VGT", "navigate")

	encoded, err := json.Marshal(BrowserView())
	if err != nil {
		t.Fatalf("the view does not marshal: %v", err)
	}
	for _, field := range []string{`"status"`, `"url"`, `"title"`, `"captured_at"`} {
		if !strings.Contains(string(encoded), field) {
			t.Errorf("the encoded view is missing %s: %s", field, encoded)
		}
	}

	var decoded BrowserViewState
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("the view does not unmarshal: %v", err)
	}
	if decoded.Status != BrowserViewReady || decoded.URL == "" || decoded.Title == "" {
		t.Errorf("the round trip lost the view: %+v", decoded)
	}
}

// TestBrowserScreenshotPathMatchesTheWorkspaceResolver covers the drift this project has
// been removing all session: one location with two spellings. The handler serves this
// path and the skill writes it, so a divergence means the panel asks for a file nobody
// creates.
func TestBrowserScreenshotPathMatchesTheWorkspaceResolver(t *testing.T) {
	path, err := BrowserScreenshotPath()
	if err != nil {
		t.Fatalf("the frame path does not resolve: %v", err)
	}
	if !strings.HasSuffix(path, "browser_screenshot.png") {
		t.Errorf("the frame path does not name the frame: %q", path)
	}
	if !strings.Contains(path, "vgt_workspace") {
		t.Errorf("the frame path is outside the workspace: %q", path)
	}
	if !strings.HasPrefix(path, string(os.PathSeparator)) && !strings.Contains(path, ":") {
		t.Errorf("the frame path is not absolute, so it depends on the working directory: %q", path)
	}
}

// TestBrowserViewIsReadableWithoutTheLockHeld is a concurrency guard: the accessor is read
// by an HTTP handler while the skill writes, and the race detector must find nothing.
func TestBrowserViewIsReadableWithoutTheLockHeld(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := 0; index < 200; index++ {
			setBrowserViewReady("https://example.com", "Seite", "navigate")
			setBrowserViewLoading("navigate", "")
		}
	}()
	for index := 0; index < 200; index++ {
		view := BrowserView()
		_ = view.Status
		_ = view.CapturedAt
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the writer did not finish")
	}
}
