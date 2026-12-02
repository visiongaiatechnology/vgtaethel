// STATUS: DIAMANT VGT SUPREME
package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// assertLagebriefingTriggerBody enforces the structural contract for the shipped
// Global Watch briefing trigger body (extracted from real JS, or synthetic fixtures).
func assertLagebriefingTriggerBody(t briefingFataler, body string) {
	t.Helper()

	localDefIdx := strings.Index(body, "const setTxt")
	if localDefIdx < 0 {
		localDefIdx = strings.Index(body, "function setTxt")
	}
	if localDefIdx < 0 {
		localDefIdx = strings.Index(body, "let setTxt")
	}
	if localDefIdx < 0 {
		t.Fatal("triggerAIBriefing must define a local setTxt (const/let/function) before status DOM updates")
	}

	statusWrite := strings.Index(body, "setTxt('gw-briefing-status'")
	if statusWrite < 0 {
		statusWrite = strings.Index(body, `setTxt("gw-briefing-status"`)
	}
	if statusWrite < 0 {
		t.Fatal("triggerAIBriefing must update gw-briefing-status via setTxt")
	}
	if localDefIdx > statusWrite {
		t.Fatal("local setTxt definition must appear before the first gw-briefing-status write")
	}

	for _, id := range []string{"gw-briefing-window", "gw-briefing-observations", "gw-briefing-model"} {
		idx := strings.Index(body, "setTxt('"+id+"'")
		if idx < 0 {
			idx = strings.Index(body, `setTxt("`+id+`"`)
		}
		if idx < 0 {
			t.Fatalf("triggerAIBriefing must setTxt %s", id)
		}
		if idx < localDefIdx {
			t.Fatalf("setTxt(%s) must not run before local setTxt is defined", id)
		}
	}

	fetchIdx := strings.Index(body, "/v1/osint/briefing")
	if fetchIdx < 0 {
		t.Fatal("triggerAIBriefing must POST/fetch /v1/osint/briefing")
	}
	if !strings.Contains(body, "fetch(") {
		t.Fatal("triggerAIBriefing must call fetch for the briefing API")
	}
	if fetchIdx < localDefIdx || fetchIdx < statusWrite {
		t.Fatal("briefing fetch must run after local setTxt definition and status context updates")
	}

	tryIdx := strings.Index(body, "try {")
	if tryIdx < 0 {
		tryIdx = strings.Index(body, "try{")
	}
	catchIdx := strings.Index(body, "catch")
	finallyIdx := strings.Index(body, "finally")
	if tryIdx < 0 || catchIdx < 0 || finallyIdx < 0 {
		t.Fatal("triggerAIBriefing must use try/catch/finally around the briefing fetch")
	}
	if !(tryIdx < fetchIdx && fetchIdx < catchIdx && catchIdx < finallyIdx) {
		t.Fatal("fetch must sit inside try before catch/finally")
	}
	if !strings.Contains(body[catchIdx:], "replaceChildren") && !strings.Contains(body[catchIdx:], "Briefing abgebrochen") {
		t.Fatal("catch path must clear the loader/content and surface a failure message")
	}
	if !strings.Contains(body[finallyIdx:], `classList.remove("loading")`) && !strings.Contains(body[finallyIdx:], "classList.remove('loading')") {
		t.Fatal("finally must remove the briefing button loading class")
	}
	if !strings.Contains(body, "INTELLIGENCE STREAMS WERDEN KORRELIERT") {
		t.Fatal("loader correlating copy must remain on the shipped path")
	}
}

// TestLagebriefingSetTxtGuardRejectsMissingLocalDef proves the assertion fails
// on the pre-fix pattern (setTxt used without a function-local definition).
func TestLagebriefingSetTxtGuardRejectsMissingLocalDef(t *testing.T) {
	broken := `
async function triggerAIBriefing() {
    content.appendChild(loader);
    loaderText.textContent = 'INTELLIGENCE STREAMS WERDEN KORRELIERT…';
    setTxt('gw-briefing-window', '24H');
    setTxt('gw-briefing-observations', '0');
    setTxt('gw-briefing-model', 'AUTO');
    setTxt('gw-briefing-status', 'ANALYSE LÄUFT');
    try {
        await fetch(API + '/v1/osint/briefing', { method: 'POST' });
    } catch (e) {
        content.replaceChildren();
        error.textContent = 'Briefing abgebrochen';
    } finally {
        briefingBtn.classList.remove("loading");
    }
}
`
	body, ok := extractJSFunctionBody(broken, "triggerAIBriefing")
	if !ok {
		t.Fatal("fixture extract failed")
	}
	if strings.Contains(body, "const setTxt") || strings.Contains(body, "let setTxt") || strings.Contains(body, "function setTxt") {
		t.Fatal("broken fixture must not define local setTxt")
	}
	probe := &briefingFailProbe{}
	assertLagebriefingTriggerBody(probe, body)
	if !probe.failed {
		t.Fatal("assertLagebriefingTriggerBody must FAIL when local setTxt is missing")
	}
	if !strings.Contains(probe.msg, "local setTxt") {
		t.Fatalf("expected local setTxt failure message, got %q", probe.msg)
	}
}

// TestShippedLagebriefingDefinesLocalSetTxt guards the Global Watch briefing
// regression: a missing in-function setTxt threw after the correlating loader
// was shown, so POST /v1/osint/briefing never ran and the UI hung.
func TestShippedLagebriefingDefinesLocalSetTxt(t *testing.T) {
	// Shipped entry path (same module app.js dynamic-imports for Global Watch).
	appBytes, err := os.ReadFile(filepath.Join("frontend", "app.js"))
	if err != nil {
		t.Fatalf("read app.js: %v", err)
	}
	app := string(appBytes)
	if !strings.Contains(app, "modules/osint_watch.js") || !strings.Contains(app, "initGlobalWatch") {
		t.Fatal("frontend/app.js must load modules/osint_watch.js and call initGlobalWatch")
	}

	// After the split, briefing lives in osint/briefing_and_reader.js and is
	// re-exported from the public entry.
	entry, graph := loadShippedOSINTGraph(t)
	if !strings.Contains(entry, "triggerAIBriefing") {
		t.Fatal("public osint_watch.js must re-export triggerAIBriefing")
	}

	body, ok := extractJSFunctionBody(graph, "triggerAIBriefing")
	if !ok {
		t.Fatal("shipped OSINT graph missing triggerAIBriefing definition")
	}
	assertLagebriefingTriggerBody(t, body)

	// Positive synthetic fixture must also pass the same contract (proves guard is not vacuous).
	good := `
async function triggerAIBriefing() {
    const loader = document.createElement('div');
    loaderText.textContent = 'INTELLIGENCE STREAMS WERDEN KORRELIERT…';
    content.appendChild(loader);
    const setTxt = (id, v) => { const el = document.getElementById(id); if (el) el.textContent = String(v); };
    setTxt('gw-briefing-window', '24H');
    setTxt('gw-briefing-observations', '3');
    setTxt('gw-briefing-model', 'AUTO');
    setTxt('gw-briefing-status', 'ANALYSE LÄUFT');
    try {
        await fetch(API + '/v1/osint/briefing', { method: 'POST' });
    } catch (e) {
        content.replaceChildren();
        error.textContent = 'Briefing abgebrochen';
    } finally {
        briefingBtn.classList.remove("loading");
    }
}
`
	goodBody, ok := extractJSFunctionBody(good, "triggerAIBriefing")
	if !ok {
		t.Fatal("good fixture extract failed")
	}
	assertLagebriefingTriggerBody(t, goodBody)
}

func mustRead(path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return b
}

// TestFullAppProductionUILayer drives shipped frontend files for the whole-app UI overhaul.
func TestFullAppProductionUILayer(t *testing.T) {
	htmlBytes, err := os.ReadFile(filepath.Join("frontend", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	prodOnly := readFrontendCSSBundle(t, "aethel-ui-production.css")
	css := readFrontendCSSBundle(t, "style.css") + "\n" + prodOnly
	appBytes, err := os.ReadFile(filepath.Join("frontend", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	modernizationBytes, err := os.ReadFile(filepath.Join("frontend", "modules", "ui_modernization.js"))
	if err != nil {
		t.Fatal(err)
	}
	app := string(appBytes)
	modernization := string(modernizationBytes)

	// Splash frozen
	if !strings.Contains(html, `id="startup-splash-screen"`) || !strings.Contains(css, ".startup-splash {") {
		t.Error("startup splash must remain present")
	}
	// Production stylesheet linked after style.css
	if !strings.Contains(html, `href="aethel-ui-production.css"`) {
		t.Error("production UI stylesheet must be linked from index.html")
	}
	// Design system tokens + primitives
	for _, tok := range []string{
		"--radius-md", "--space-4", "--ds-panel", "--control-h", "--ease-out",
		".ds-section-title", ".ds-page", "#view-chat .input-wrapper",
		"#view-agent #agent-workspace-grid", "#view-settings", ".vgt-view-header",
		".vgt-mobile-nav-toggle", ":focus-visible", "prefers-reduced-motion",
	} {
		if !strings.Contains(css, tok) {
			t.Errorf("design system primitive/token missing: %s", tok)
		}
	}
	if !strings.Contains(app, "setupUIModernization") || !strings.Contains(modernization, "setupResponsiveNavigation") {
		t.Error("product UI modernization must be initialized by the shipped app")
	}
	for _, view := range []string{"chat", "agent", "security", "memory", "personal", "tasks", "personas", "archive"} {
		if !strings.Contains(modernization, view+":") {
			t.Errorf("modern view header metadata missing: %s", view)
		}
	}
	if strings.Contains(modernization, "innerHTML") || strings.Contains(modernization, "insertAdjacentHTML") {
		t.Error("UI modernization must render through safe DOM construction")
	}
	// All primary views still navigable
	for _, id := range []string{
		"view-core", "view-chat", "view-agent", "view-control", "view-sphere",
		"view-memory", "view-personal", "view-global-watch", "view-tasks",
		"view-case", "view-security", "view-archive", "view-settings", "view-personas",
	} {
		if !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("primary view missing: %s", id)
		}
	}
	for _, nav := range []string{
		"nav-btn-core", "nav-btn-chat", "nav-btn-control",
		"nav-btn-sphere", "nav-btn-memory", "nav-btn-personal", "nav-btn-global-watch",
		"nav-btn-tasks", "nav-btn-case", "nav-btn-security", "nav-btn-archive",
		"nav-btn-settings", "nav-btn-personas",
	} {
		if !strings.Contains(html, `id="`+nav+`"`) {
			t.Errorf("nav button missing: %s", nav)
		}
	}
	// Chat / Agent / Settings depth
	if !strings.Contains(html, `id="chat-output"`) || !strings.Contains(html, `id="user-input"`) || !strings.Contains(html, `id="btn-send"`) {
		t.Error("chat composer/output structure missing")
	}
	if !strings.Contains(html, `id="model-dropdown"`) || !strings.Contains(html, `id="orchestrator-model-dropdown"`) {
		t.Error("domain-model and orchestrator-model selectors must both be visible")
	}
	if !strings.Contains(html, `id="agent-workspace-grid"`) || !strings.Contains(html, `id="agent-btn-launch-team"`) {
		t.Error("agent workspace structure missing")
	}
	if strings.Contains(html, `id="nav-btn-agent"`) || !strings.Contains(html, `data-code-tab="team"`) {
		t.Error("agent team must be integrated into VGT Code without a separate navigation entry")
	}
	if !strings.Contains(html, `id="settings-btn-save"`) || !strings.Contains(html, `id="settings-groq-input"`) {
		t.Error("settings key management structure missing")
	}
	// Chat message path (shipped JS class names used by CSS). FIND-013: the dead
	// chat_addmessage.js blocklist builder is gone; chat_message.js is the productive path.
	chatJS, err := os.ReadFile(filepath.Join("frontend", "modules", "chat_message.js"))
	if err != nil {
		t.Fatal(err)
	}
	cjs := string(chatJS)
	if !strings.Contains(cjs, "message ${role}") {
		t.Error("chat_message must still emit message role classes")
	}
	if !strings.Contains(cjs, "msg-header") || !strings.Contains(cjs, "msg-body") {
		t.Error("chat message structure classes missing")
	}
	if !strings.Contains(cjs, "AETHEL // CORTEX") || !strings.Contains(cjs, "thinking-details") {
		t.Error("chat headers/thinking UI hooks missing")
	}
	// Shell primitives
	if !strings.Contains(html, `class="glass-card header-bar"`) && !strings.Contains(html, "header-bar") {
		t.Error("header-bar shell missing")
	}
	if !strings.Contains(html, `class="glass-card sidebar"`) && !strings.Contains(html, "sidebar") {
		t.Error("sidebar shell missing")
	}

	// Cascade regression: production CSS must use :not(.hidden) and explicit .hidden rules.
	// Bare #view-chat { display:flex !important } beats .hidden and stacks panels over switchMode().
	for _, sel := range []string{
		"#view-chat:not(.hidden)",
		"#view-agent:not(.hidden)",
		"#view-control:not(.hidden)",
		"#view-sphere:not(.hidden)",
		"#view-chat.hidden",
		"#view-agent.hidden",
		"#view-control.hidden",
		"#view-sphere.hidden",
	} {
		if !strings.Contains(prodOnly, sel) {
			t.Errorf("production CSS missing hide-safe selector: %s", sel)
		}
	}
	// Forbid cascade-breaking bare ID display:!important blocks
	for _, f := range []string{
		"#view-chat {\n  display: flex !important",
		"#view-agent {\n  display: flex !important",
		"#view-control {\n  display: flex !important",
	} {
		if strings.Contains(prodOnly, f) {
			t.Errorf("forbidden cascade-breaking rule present: %q", f)
		}
	}
	// Also catch single-line form
	if strings.Contains(prodOnly, "#view-chat { display: flex !important") {
		t.Error("forbidden: #view-chat display flex !important without :not(.hidden)")
	}

	// Agent role density: shared classes, no legacy 9px/4px on orchestrator select
	agentSlice := html
	if i := strings.Index(html, `id="view-agent"`); i >= 0 {
		agentSlice = html[i:]
		if j := strings.Index(agentSlice, `id="view-control"`); j > 0 {
			agentSlice = agentSlice[:j]
		}
	}
	if !strings.Contains(agentSlice, `agent-role-card`) || !strings.Contains(agentSlice, `agent-role-prompt`) {
		t.Error("agent role cards must use shared agent-role-* classes")
	}
	if strings.Contains(agentSlice, `padding: 4px; font-size: 9px`) {
		t.Error("agent role selects/textareas still use legacy 9px/4px inline density")
	}
	// Settings provider section: ds-section-title immediately before health list
	idx := strings.Index(html, `id="settings-provider-health-list"`)
	if idx < 0 {
		t.Error("settings-provider-health-list missing")
	} else {
		start := idx - 500
		if start < 0 {
			start = 0
		}
		chunk := html[start:idx]
		if !strings.Contains(chunk, `ds-section-title`) || !strings.Contains(chunk, `Provider-Gesundheit`) {
			t.Error("Provider-Gesundheit heading must use ds-section-title (not bespoke inline h4)")
		}
	}
}

// TestSidebarExpandAndSettingsModernUI pins the flex-shrink sidebar fix and modern Settings surface.
func TestSidebarExpandAndSettingsModernUI(t *testing.T) {
	htmlBytes, err := os.ReadFile(filepath.Join("frontend", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	cssBase := readFrontendCSSBundle(t, "style.css")
	prod := readFrontendCSSBundle(t, "aethel-ui-production.css")
	css := cssBase + "\n" + prod

	// Sidebar expand fix: section content must not flex-shrink under flex .sidebar-scroll
	if !strings.Contains(prod, "flex-shrink: 0") {
		t.Error("production CSS must set flex-shrink: 0 on sidebar section blocks")
	}
	if !strings.Contains(prod, ".nav-section-content.collapsed") {
		t.Error("production CSS must keep .nav-section-content.collapsed hide rule")
	}
	// Hard requirement: direct child flex-shrink rule on section content (the clip fix)
	if !strings.Contains(prod, ".sidebar-scroll > .nav-section-content") {
		t.Error("sidebar expand fix requires .sidebar-scroll > .nav-section-content { flex-shrink:0 }")
	}
	// Expanded content must allow full height (max-height none or equivalent)
	if !strings.Contains(prod, "max-height: none") && !strings.Contains(cssBase, "max-height: none") {
		t.Error("expanded .nav-section-content must use max-height: none (not clip to one row)")
	}
	// Collapsed still hides
	if !strings.Contains(css, ".nav-section-content.collapsed") {
		t.Error("collapsed rule for nav-section-content missing")
	}
	if !strings.Contains(prod, "max-height: 0 !important") && !strings.Contains(cssBase, "max-height: 0") {
		t.Error("collapsed max-height:0 missing")
	}

	// All primary nav IDs intact
	for _, id := range []string{
		"nav-btn-core", "nav-btn-chat", "nav-btn-personas", "nav-btn-control",
		"nav-btn-sphere", "nav-btn-memory", "nav-btn-personal",
		"nav-btn-global-watch", "nav-btn-tasks",
		"nav-btn-case", "nav-btn-security", "nav-btn-archive", "nav-btn-settings",
	} {
		if !strings.Contains(html, `id="`+id+`"`) {
			t.Errorf("nav button missing: %s", id)
		}
	}
	// Section content hosts multiple buttons (assistant has chat+agent etc.)
	for _, pair := range []struct{ section, btn string }{
		{"nav-section-assistant", "nav-btn-chat"},
		{"nav-section-workspace", "nav-btn-memory"},
		{"nav-section-global-watch", "nav-btn-tasks"},
		{"nav-section-case-workspace", "nav-btn-security"},
	} {
		si := strings.Index(html, `id="`+pair.section+`"`)
		if si < 0 {
			t.Errorf("section missing: %s", pair.section)
			continue
		}
		// next section or sidebar-controls ends the block roughly
		end := si + 2500
		if end > len(html) {
			end = len(html)
		}
		chunk := html[si:end]
		if !strings.Contains(chunk, `id="`+pair.btn+`"`) {
			t.Errorf("expected %s inside/near %s", pair.btn, pair.section)
		}
	}

	// Modern Settings surface
	if !strings.Contains(html, `id="view-settings"`) || !strings.Contains(html, `settings-view`) {
		t.Error("view-settings must use settings-view class")
	}
	if !strings.Contains(html, `settings-page-header`) || !strings.Contains(html, `settings-layout`) {
		t.Error("settings modern page header/layout missing")
	}
	for _, needle := range []string{
		`settings-card`,
		`id="settings-groq-input"`,
		`id="settings-btn-save"`,
		`id="settings-btn-force-setup"`,
		`id="settings-btn-reset"`,
		`id="settings-provider-health-list"`,
		`id="settings-mounted-dirs"`,
		`ds-section-title`,
	} {
		if !strings.Contains(html, needle) {
			t.Errorf("settings structure missing: %s", needle)
		}
	}
	if !strings.Contains(prod, ".settings-layout") || !strings.Contains(prod, ".settings-page-title") {
		t.Error("settings production CSS layout rules missing")
	}

	// Splash frozen
	if !strings.Contains(html, `id="startup-splash-screen"`) || !strings.Contains(css, ".startup-splash {") {
		t.Error("splash must remain present")
	}
}
