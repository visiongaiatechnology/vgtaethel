package main

// STATUS: DIAMANT VGT SUPREME
//
// P12c ACCESSIBILITY CONTRACT
//
// Keyboard and screen-reader behaviour is invisible to `node --check` and easy to remove in
// a later split. This file pins the shipped attributes and the wiring that makes them
// behave, so a refactor that drops role/aria-modal/focus handling turns red:
//
//  1. every central dialog carries role, aria-modal and an accessible name,
//  2. the shell exposes a skip link, a main landmark, a chat log and live regions,
//  3. the shared a11y module owns focus trap, Escape dismissal and focus return,
//  4. non-native controls (Global-Watch cards, sidebar disclosures) are keyboard-operable,
//  5. the browser harness keeps asserting the behaviour against the rendered DOM.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const a11yModulePath = "frontend/modules/a11y.js"

func readA11yFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

// openingTag returns the literal opening tag of the element with the given id.
func openingTag(t *testing.T, html, id string) string {
	t.Helper()
	pattern := regexp.MustCompile(`(?s)<[a-z][^>]*\bid="` + regexp.QuoteMeta(id) + `"[^>]*>`)
	tag := pattern.FindString(html)
	if tag == "" {
		t.Fatalf("index.html has no element with id=%q", id)
	}
	return tag
}

func hasAttr(tag, attribute string) bool {
	// Matches both value attributes (aria-modal="true") and boolean ones (data-a11y-dismiss).
	pattern := regexp.MustCompile(`\s` + regexp.QuoteMeta(attribute) + `(?:[\s=/>])`)
	return pattern.MatchString(tag)
}

func attrValue(tag, attribute string) string {
	pattern := regexp.MustCompile(`\b` + regexp.QuoteMeta(attribute) + `="([^"]*)"`)
	match := pattern.FindStringSubmatch(tag)
	if len(match) != 2 {
		return ""
	}
	return match[1]
}

// TestA11yCentralDialogsHaveSemantics: every dialog named in the task brief must be a
// dialog for assistive technology, and its accessible name must resolve to a real node.
func TestA11yCentralDialogsHaveSemantics(t *testing.T) {
	html := readA11yFile(t, "frontend/index.html")

	modalDialogs := map[string]string{
		"aethel-auth-gate":      "auth-gate-title",
		"setup-wizard":          "setup-wizard-title",
		"permission-gate-modal": "permission-gate-title",
		"handoff-modal":         "handoff-modal-title",
		"full-machine-modal":    "full-machine-title",
		"new-chat-mount-modal":  "new-chat-mount-title",
		"startup-warning-modal": "startup-warning-title",
		"donation-modal":        "donation-title",
	}
	for id, labelID := range modalDialogs {
		tag := openingTag(t, html, id)
		if attrValue(tag, "role") != "dialog" {
			t.Errorf("#%s must have role=\"dialog\", tag=%q", id, tag)
		}
		if attrValue(tag, "aria-modal") != "true" {
			t.Errorf("#%s must have aria-modal=\"true\", tag=%q", id, tag)
		}
		labelledBy := attrValue(tag, "aria-labelledby")
		if labelledBy == "" {
			t.Errorf("#%s has no aria-labelledby", id)
			continue
		}
		if !strings.Contains(html, `id="`+labelledBy+`"`) {
			t.Errorf("#%s points aria-labelledby at missing id %q", id, labelledBy)
		}
		if labelledBy != labelID {
			t.Errorf("#%s should be labelled by %q, got %q", id, labelID, labelledBy)
		}
	}

	// Non-modal floating dialogs: role dialog plus a name, but no aria-modal lie.
	for id, nameAttr := range map[string]string{
		"gw-selection-panel":  "aria-label",
		"gw-explain-drawer":   "aria-label",
		"gw-briefing-overlay": "aria-labelledby",
		"gw-report-reader":    "aria-label",
	} {
		tag := openingTag(t, html, id)
		if attrValue(tag, "role") != "dialog" {
			t.Errorf("#%s must have role=\"dialog\", tag=%q", id, tag)
		}
		if attrValue(tag, nameAttr) == "" {
			t.Errorf("#%s must carry %s", id, nameAttr)
		}
	}

	// Every dismissable modal exposes one control the shared Escape handler can click.
	for _, id := range []string{
		"gate-btn-reject",
		"handoff-btn-close",
		"full-machine-btn-cancel",
		"new-chat-btn-skip",
		"donation-btn-close",
		"gw-selection-close",
		"gw-explain-close",
		"gw-briefing-close",
		"gw-report-close",
	} {
		tag := openingTag(t, html, id)
		if !hasAttr(tag, "data-a11y-dismiss") {
			t.Errorf("#%s is the visible dismiss control but has no data-a11y-dismiss", id)
		}
	}

	// Initial focus is explicit for form gates and destructive confirmations.
	for _, id := range []string{"auth-gate-password", "api-key", "gate-btn-approve-once", "full-machine-btn-cancel", "startup-warning-btn-accept"} {
		tag := openingTag(t, html, id)
		if !hasAttr(tag, "data-a11y-initial-focus") {
			t.Errorf("#%s should declare data-a11y-initial-focus", id)
		}
	}
}

// TestA11yLandmarksAndLiveRegions pins the shell-level affordances.
func TestA11yLandmarksAndLiveRegions(t *testing.T) {
	html := readA11yFile(t, "frontend/index.html")

	if !strings.Contains(html, `<a class="aethel-skip-link" href="#main-content">`) {
		t.Error("index.html must start the body with the #main-content skip link")
	}
	main := openingTag(t, html, "main-content")
	if attrValue(main, "role") != "main" {
		t.Errorf("#main-content must be role=\"main\", tag=%q", main)
	}
	if attrValue(main, "tabindex") != "-1" {
		t.Errorf("#main-content must be tabindex=\"-1\" so the skip link can focus it, tag=%q", main)
	}
	chat := openingTag(t, html, "chat-output")
	if attrValue(chat, "role") != "log" || attrValue(chat, "aria-live") == "" {
		t.Errorf("#chat-output must be a live log, tag=%q", chat)
	}
	aside := regexp.MustCompile(`(?s)<aside[^>]*class="[^"]*sidebar[^"]*"[^>]*>`).FindString(html)
	if aside == "" || !strings.Contains(aside, "aria-label=") {
		t.Errorf("sidebar <aside> must expose a navigation landmark name, tag=%q", aside)
	}
	for id, want := range map[string]string{"auth-gate-error": "alert", "setup-error": "alert"} {
		tag := openingTag(t, html, id)
		if attrValue(tag, "role") != want && attrValue(tag, "aria-live") == "" {
			t.Errorf("#%s must announce errors (role=alert or aria-live), tag=%q", id, tag)
		}
	}
	feedback := openingTag(t, html, "settings-save-feedback")
	if attrValue(feedback, "aria-live") == "" {
		t.Errorf("#settings-save-feedback must be an aria-live status, tag=%q", feedback)
	}
	if attrValue(openingTag(t, html, "current-mode-label"), "aria-live") == "" {
		t.Error("#current-mode-label must announce mode changes (aria-live)")
	}

	// The generative surfaces that create DOM at runtime must carry the live attributes too.
	toast := readA11yFile(t, "frontend/modules/osint/ui_controls_toast.js")
	for _, marker := range []string{"toast.setAttribute('role'", "toast.setAttribute('aria-live'", `toast.setAttribute('role', urgent ? 'alert' : 'status')`} {
		if !strings.Contains(toast, marker) {
			t.Errorf("ui_controls_toast.js is missing %q", marker)
		}
	}
}

// TestA11yFormFieldsAreLabelled: password/api-key/search/chat fields need a real label.
func TestA11yFormFieldsAreLabelled(t *testing.T) {
	html := readA11yFile(t, "frontend/index.html")
	for _, id := range []string{
		"user-input",
		"agent-user-input",
		"gw-global-search",
		"gw-feed-search",
		"gw-feed-layer-filter",
		"gw-timeline-range",
		"gw-ai-command",
		"new-chat-mount-input",
	} {
		tag := openingTag(t, html, id)
		if attrValue(tag, "aria-label") == "" && attrValue(tag, "aria-labelledby") == "" {
			t.Errorf("#%s needs an accessible name (aria-label/aria-labelledby)", id)
		}
	}
	for _, id := range []string{"auth-gate-password", "api-key", "settings-groq-input", "settings-deepseek-input"} {
		if !strings.Contains(html, `for="`+id+`"`) {
			t.Errorf("#%s has no <label for=...>", id)
		}
	}
}

// TestA11yKeyboardControlsAreWired: a custom click-only control must also answer Enter/Space.
func TestA11yKeyboardControlsAreWired(t *testing.T) {
	html := readA11yFile(t, "frontend/index.html")
	for _, id := range []string{"nav-section-hdr-assistant", "nav-section-hdr-workspace", "nav-section-hdr-global-watch", "nav-section-hdr-case-workspace", "sidebar-full-machine-row"} {
		tag := openingTag(t, html, id)
		if attrValue(tag, "role") != "button" || attrValue(tag, "tabindex") != "0" {
			t.Errorf("#%s must be a focusable role=button, tag=%q", id, tag)
		}
	}
	for _, id := range []string{"nav-section-hdr-assistant", "nav-section-hdr-global-watch"} {
		tag := openingTag(t, html, id)
		if attrValue(tag, "aria-expanded") == "" || attrValue(tag, "aria-controls") == "" {
			t.Errorf("#%s disclosure needs aria-expanded and aria-controls, tag=%q", id, tag)
		}
	}

	app := readA11yFile(t, "frontend/app.js")
	for _, marker := range []string{
		"import { initAccessibility } from './modules/a11y.js'",
		"initAccessibility();",
		`header.setAttribute("aria-expanded"`,
	} {
		if !strings.Contains(app, marker) {
			t.Errorf("app.js is missing %q", marker)
		}
	}
	// The a11y layer must be installed before the auth gate blocks the application.
	initIndex := strings.Index(app, "initAccessibility();")
	gateIndex := strings.Index(app, "await ensureServerAuthGate();")
	if initIndex < 0 || gateIndex < 0 || initIndex > gateIndex {
		t.Error("app.js must call initAccessibility() before awaiting ensureServerAuthGate()")
	}

	riskHud := readA11yFile(t, "frontend/modules/osint/risk_hud.js")
	for _, marker := range []string{
		`item.setAttribute('role', 'button')`,
		`item.setAttribute('tabindex', '0')`,
		`event.key === 'Enter' || event.key === ' '`,
		`tabTensions.setAttribute('aria-selected', 'true')`,
	} {
		if !strings.Contains(riskHud, marker) {
			t.Errorf("risk_hud.js is missing %q (custom risk rows must be keyboard-operable)", marker)
		}
	}
	feed := readA11yFile(t, "frontend/modules/osint/feed_and_risks.js")
	for _, marker := range []string{`card.setAttribute('tabindex', '0')`, `card.addEventListener('keydown'`} {
		if !strings.Contains(feed, marker) {
			t.Errorf("feed_and_risks.js is missing %q", marker)
		}
	}
}

// TestA11yFocusTrapModuleContract: the shared module owns trap, Escape and focus return.
func TestA11yFocusTrapModuleContract(t *testing.T) {
	module := readA11yFile(t, a11yModulePath)
	for _, marker := range []string{
		"export function initAccessibility",
		"export function registerDialog",
		"export function announce",
		"export function activateOnKeyboard",
		`attributeFilter: ['class', 'hidden', 'style', 'aria-hidden', 'role', 'aria-modal']`,
		"event.key === 'Tab'",
		"event.key !== 'Escape'",
		"trapTab(event, modal)",
		"data-a11y-dismiss",
		"previous",
		"focus({ preventScroll: true })",
		"aria-modal",
	} {
		if !strings.Contains(module, marker) {
			t.Errorf("a11y.js is missing %q", marker)
		}
	}
	for _, forbidden := range []string{"innerHTML", "eval(", "new Function("} {
		if strings.Contains(module, forbidden) {
			t.Errorf("a11y.js must not use %q", forbidden)
		}
	}
	if lines := strings.Count(module, "\n") + 1; lines > 500 {
		t.Errorf("a11y.js has %d lines, above the 500-line rule", lines)
	}

	plan := readA11yFile(t, "frontend/modules/plan_mode.js")
	for _, marker := range []string{
		"from './a11y.js'",
		"registerDialog(modal, { modal: true, initialFocus: title, onDismiss: closePlanMode })",
	} {
		if !strings.Contains(plan, marker) {
			t.Errorf("plan_mode.js is missing %q", marker)
		}
	}
	modal := readA11yFile(t, "frontend/modules/osint/ui_controls_toast.js")
	for _, marker := range []string{"registerDialog(overlay, { modal: true, initialFocus: titleEl, onDismiss: close })", `overlay.setAttribute('aria-modal', 'true')`, `errEl.setAttribute('role', 'alert')`} {
		if !strings.Contains(modal, marker) {
			t.Errorf("ui_controls_toast.js is missing %q", marker)
		}
	}
	serverAuth := readA11yFile(t, "frontend/modules/server_auth.js")
	if !strings.Contains(serverAuth, "announce(message || 'Authentifizierung fehlgeschlagen.', true)") {
		t.Error("server_auth.js must announce auth errors urgently")
	}
}

// TestA11yReducedMotionIsNotRegressed: the P12c focus plumbing must obey the motion setting.
func TestA11yReducedMotionIsNotRegressed(t *testing.T) {
	base := readA11yFile(t, "frontend/styles/base.css")
	if !strings.Contains(base, ".aethel-skip-link") || !strings.Contains(base, "a11y-live-region") {
		t.Error("base.css must style the skip link and the live-region container")
	}
	if !strings.Contains(base, "@media (prefers-reduced-motion: reduce) { .aethel-skip-link { transition: none; } }") {
		t.Error("the skip-link transition must be disabled under prefers-reduced-motion")
	}
	responsive := readA11yFile(t, "frontend/styles/responsive.css")
	if !strings.Contains(responsive, "@media (prefers-reduced-motion: reduce)") {
		t.Error("the global reduced-motion guard in responsive.css disappeared")
	}
	lifecycle := readA11yFile(t, "frontend/modules/perf_lifecycle.js")
	if !strings.Contains(lifecycle, "prefers-reduced-motion: reduce") {
		t.Error("perf_lifecycle.js must keep reacting to prefers-reduced-motion")
	}
}

// TestA11yHarnessAssertsRenderedBehaviour: the Chrome harness must keep covering what a
// static test cannot: tab reachability, Escape close, focus return, aria-expanded, labels.
func TestA11yHarnessAssertsRenderedBehaviour(t *testing.T) {
	driver := readA11yFile(t, "../qa_ui_harness/qa_driver.js")
	for _, marker := range []string{
		"assertPrimaryControlsReachable",
		"a11y.tab_reachable.",
		"a11y.tab_order.sidebar_before_composer",
		"a11y.sidebar_disclosure.aria_expanded",
		"a11y.no_unlabeled_buttons.chat",
		"a11y.no_unlabeled_buttons.global_watch",
		"a11y.risk_item_keyboard",
		"a11y.risk_modal_escape_closes",
		"a11y.risk_modal_focus_returned",
		"a11y.plan_modal_escape_closes",
		"a11y.plan_modal_focus_returned",
		"a11y.toast_live_region",
		"a11y.skip_link_moves_focus",
		"a11y.static_modal_escape_closes",
		"a11y.static_modal_focus_returned",
	} {
		if !strings.Contains(driver, marker) {
			t.Errorf("qa_driver.js is missing the a11y assertion %q", marker)
		}
	}
}

// TestA11yModulesPassNodeSyntaxCheck keeps the syntax gate local to the touched modules.
func TestA11yModulesPassNodeSyntaxCheck(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the syntax gate cannot run")
	}
	for _, module := range []string{
		a11yModulePath,
		"frontend/app.js",
		"frontend/modules/plan_mode.js",
		"frontend/modules/server_auth.js",
		"frontend/modules/osint/ui_controls_toast.js",
		"frontend/modules/osint/risk_hud.js",
		"frontend/modules/osint/feed_and_risks.js",
	} {
		command := exec.Command(nodePath, "--check", filepath.FromSlash(module))
		output, checkErr := command.CombinedOutput()
		if checkErr != nil {
			t.Errorf("node --check %s failed: %v\n%s", module, checkErr, output)
		}
	}
}
