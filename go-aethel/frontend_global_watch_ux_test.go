// STATUS: DIAMANT VGT SUPREME
package main

// GLOBAL WATCH PANEL UX (resizable/collapsible panels, complete information).
//
// There is no frontend test runner; the contract of this task is the shipped source plus
// the browser DOM smoke harness that was run against this file set. These tests keep the
// contract from silently regressing:
//
//   - every panel surface has one layout owner (panel_layout.js + panel_layout_wiring.js),
//   - geometry/collapse state is persisted with a versioned, validated localStorage schema,
//   - resize handles are keyboard/aria complete and have >=24px pointer targets,
//   - content is rendered completely (wrapping/scroll/expand) instead of truncated,
//   - missing data is labelled NICHT VERFÜGBAR / KEINE DATEN with a reason,
//   - the ui_controls.js public export surface is untouched (pinned by the split test too).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	gwPanelLayoutFile      = "modules/osint/panel_layout.js"
	gwPanelLayoutWiring    = "modules/osint/panel_layout_wiring.js"
	gwGlobalWatchCSS       = "styles/global-watch.css"
	gwPanelModuleLineLimit = 500
)

func readGWFrontendFile(t *testing.T, relative string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("frontend", filepath.FromSlash(relative)))
	if err != nil {
		t.Fatalf("read frontend/%s: %v", relative, err)
	}
	return string(content)
}

func gwAssertContains(t *testing.T, source, file string, markers ...string) {
	t.Helper()
	for _, marker := range markers {
		if !strings.Contains(source, marker) {
			t.Errorf("%s is missing %q", file, marker)
		}
	}
}

// TestGlobalWatchPanelLayoutModuleShape pins the single owner of panel geometry and the
// versioned, validated persistence schema.
func TestGlobalWatchPanelLayoutModuleShape(t *testing.T) {
	layout := readGWFrontendFile(t, gwPanelLayoutFile)
	wiring := readGWFrontendFile(t, gwPanelLayoutWiring)
	for file, source := range map[string]string{gwPanelLayoutFile: layout, gwPanelLayoutWiring: wiring} {
		lines := strings.Count(source, "\n") + 1
		if lines > gwPanelModuleLineLimit {
			t.Errorf("%s is %d lines, above the %d-line repository rule", file, lines, gwPanelModuleLineLimit)
		}
	}
	gwAssertContains(t, layout, gwPanelLayoutFile,
		"GW_PANEL_STATE_VERSION = 1",
		"'aethel.gw.panel.'",
		"window.localStorage",
		"sanitizeGwPanelState",
		"if (finiteNumber(raw.v) !== GW_PANEL_STATE_VERSION) return null;",
		"clampGwPanelSize",
		"function readGwPanelState",
		"function writeGwPanelState",
		"createGwResizeHandle",
		"createGwCollapseControl",
		"role', 'separator",
		"tabindex', '0'",
		"aria-valuemin",
		"aria-valuemax",
		"aria-valuenow",
		"aria-valuetext",
		"setPointerCapture",
		"pointermove",
		"pointerup",
		"ArrowLeft",
		"ArrowRight",
		"ArrowUp",
		"ArrowDown",
		"'Home'",
		"'End'",
		"'Enter'",
		"aria-expanded",
		"aria-controls",
		"gw-panel-sized",
	)
	// The layout primitives must not depend on the heavy geo/intel graph: the browser
	// harness imports them standalone.
	if strings.Contains(layout, "import ") {
		t.Error("panel_layout.js must stay import-free so the DOM harness can load it standalone")
	}
	gwAssertContains(t, wiring, gwPanelLayoutWiring,
		"from './panel_layout.js'",
		"wireGwPanelLayout",
		"wireGwHazardSplitter",
		"wireGwModalCard",
		"wireFloatingPanel",
		"wireSelectionPanel",
		"wireFeedDock",
		"wireBriefingOverlay",
		"wireSettingsPanel",
		"wireReaderShell",
		"#gw-risk-hud",
		"#gw-contact-hud",
		"#gw-selection-panel",
		"#gw-explain-drawer",
		"#gw-feed-panel",
		"#gw-hazard-splitter",
		"#gw-briefing-overlay",
		"#gw-settings-modal",
		"#gw-report-reader",
		"gw-dock-managed",
		"gw-hazard-row-collapsed",
		"gw-overlay-windowed",
		"aethel-modal",
	)
}

// TestGlobalWatchPanelWiringIsReachableFromThePublicEntry proves the layout is actually
// mounted by initGlobalWatch and not an orphan module.
func TestGlobalWatchPanelWiringIsReachableFromThePublicEntry(t *testing.T) {
	panels := readGWFrontendFile(t, "modules/osint/ui_controls_panels.js")
	gwAssertContains(t, panels, "modules/osint/ui_controls_panels.js",
		"from './panel_layout_wiring.js'",
		"wireGwPanelLayout()",
		"wireGwHazardSplitter()",
		"wireGwFloatPanels",
	)
	toast := readGWFrontendFile(t, "modules/osint/ui_controls_toast.js")
	gwAssertContains(t, toast, "modules/osint/ui_controls_toast.js",
		"from './panel_layout_wiring.js'",
		"wireGwModalCard(card)",
		"body.innerHTML = contentHtml",
	)
	// The public entry must still import the split module that mounts the layout.
	entry := readGWFrontendFile(t, "modules/osint/ui_controls.js")
	gwAssertContains(t, entry, "modules/osint/ui_controls.js",
		"from './ui_controls_panels.js'",
		"wireGwFloatPanels",
		"wireHazardPanelSplitter",
	)
}

// TestGlobalWatchPanelCSSProvidesResizeCollapseAndStacking pins the shipped styles that make
// the panel UX readable at 1024x700 and keep the existing V4 feed/hazard layout marker.
func TestGlobalWatchPanelCSSProvidesResizeCollapseAndStacking(t *testing.T) {
	css := readGWFrontendFile(t, gwGlobalWatchCSS)
	lines := strings.Count(css, "\n") + 1
	if lines > gwPanelModuleLineLimit {
		t.Errorf("%s is %d lines, above the %d-line repository rule", gwGlobalWatchCSS, lines, gwPanelModuleLineLimit)
	}
	gwAssertContains(t, css, gwGlobalWatchCSS,
		".gw-news-panel",
		".gw-hazard-panel",
		"gw-news-collapsed",
		"gw-news-row-collapsed",
		".gw-splitter-v.gw-splitter-active",
		".cesium-tactical-hud",
		".gw-panel-resizer",
		".gw-panel-resizer-both",
		"width:24px; height:24px",
		".gw-panel-toggle",
		"min-width:24px; min-height:24px",
		"gw-dock-managed",
		"gw-hazard-row-collapsed",
		"gw-dock-collapsed",
		"gw-feed-width-resizer",
		"gw-overlay-windowed",
		"gw-panel-collapsed",
		"gw-panel-sized",
		"gw-section-collapsed",
		"gw-event-toggle",
		"gw-risk-more",
		"gw-selection-fields",
		"gw-source-meta-card",
		"aethel-custom-modal",
		"overflow-y:auto",
		"@media (max-width:1100px)",
		"-webkit-line-clamp:unset",
	)
	indexHTML := readGWFrontendFile(t, "index.html")
	if !strings.Contains(indexHTML, "styles/global-watch.css") {
		t.Error("frontend/index.html must explicitly load styles/global-watch.css")
	}
	// Truncation guards: the old single-line ellipsis rules must be overridden for feed and
	// risk text, and the 1024px stacked layout must give the feed/hazard rows a real bound.
	if !strings.Contains(css, "grid-template-rows:auto minmax(150px,1fr) minmax(150px,34%) !important") {
		t.Error("1024px stacked Global Watch layout is missing its bounded grid rows")
	}
}

// TestGlobalWatchFeedAndRiskShowCompleteInformation pins per-surface completeness fixes.
func TestGlobalWatchFeedAndRiskShowCompleteInformation(t *testing.T) {
	// feed_and_risks.js was split below the 500-line rule into a thin public entry plus
	// feed_fields/feed_shared/risk_hud/risk_references/risk_signals modules. The completeness
	// contract is asserted over the shipped family so no surface can silently lose it.
	feed := readGWFrontendFile(t, "modules/osint/feed_and_risks.js") + "\n" +
		readGWFrontendFile(t, "modules/osint/feed_fields.js") + "\n" +
		readGWFrontendFile(t, "modules/osint/risk_hud.js") + "\n" +
		readGWFrontendFile(t, "modules/osint/risk_signals.js")
	gwAssertContains(t, feed, "modules/osint/feed_and_risks.js (split family)",
		"rawCutoff != null && Number.isFinite(Number(rawCutoff))",
		"gw-event-badges",
		"statusText.toLowerCase() !== layer",
		"MEHR ANZEIGEN",
		"WENIGER ANZEIGEN",
		"gwEventFieldRows",
		"appendGwEventFields",
		"safeExternalURL(ev.url || ev.source_url)",
		"gw-risk-more",
		"gw-risk-driver-list",
		"gw-risk-dimension-list",
		"PRIMARY DRIVERS",
		"REFERENZEN (",
		"KEINE DATEN · Keine Nachrichten im Zeitfenster",
		"KEINE DATEN · Keine KI-bewertete Region",
		"KEINE DATEN · Keine Erdbeben/Vulkane im Zeitfenster",
		"NICHT VERFÜGBAR · Risiko-API nicht erreichbar",
		"NICHT VERFÜGBAR · Alert-API nicht erreichbar",
		"NICHT VERFÜGBAR · Personal Impact nicht erreichbar",
		"NICHT VERFÜGBAR · Explain-API nicht erreichbar",
		"KEINE DATEN · Keine evidenzgestützten gerichteten Beziehungen",
	)
	// The old hard truncation of the AI narrative must not return.
	for _, truncated := range []string{
		"String(r.ai_narrative).slice(0, 160)",
		"drivers.slice(0, 8)",
		"mergeRiskReferences(14,",
	} {
		if strings.Contains(feed, truncated) {
			t.Errorf("feed_and_risks.js split family still truncates risk data: %q", truncated)
		}
	}
}

// TestGlobalWatchSelectionAndBriefingShowAllFields pins the selection/detail rendering and
// the briefing model/source fidelity.
func TestGlobalWatchSelectionAndBriefingShowAllFields(t *testing.T) {
	selection := readGWFrontendFile(t, "modules/osint/selection_and_chat.js")
	fields := readGWFrontendFile(t, "modules/osint/selection_fields.js")
	gwAssertContains(t, selection, "modules/osint/selection_and_chat.js",
		"appendGwSelectionFields(bodyEl, ev)",
		"safeExternalURL(ev.url || ev.source_url)",
		"gw-selection-summary",
		"QUELLE NICHT VERFÜGBAR",
	)
	gwAssertContains(t, fields, "modules/osint/selection_fields.js",
		"GW_SELECTION_FIELD_LABELS",
		"GW_SELECTION_CONSUMED_KEYS",
		"NICHT VERFÜGBAR",
		"NICHT BEWERTET",
		"gw-selection-fields",
		"Object.keys(ev).sort()",
	)
	if lines := strings.Count(selection, "\n") + 1; lines > gwPanelModuleLineLimit {
		t.Errorf("selection_and_chat.js is %d lines, above the %d-line rule", lines, gwPanelModuleLineLimit)
	}
	briefing := readGWFrontendFile(t, "modules/osint/briefing_and_reader.js")
	gwAssertContains(t, briefing, "modules/osint/briefing_and_reader.js",
		"content.scrollTop = content.scrollHeight",
		"renderIntelligenceMarkdown",
	)
}

// TestGlobalWatchSettingsShowAllSourceAndConnectorFields pins data completeness for the two
// configuration surfaces whose rows are built from API objects.
func TestGlobalWatchSettingsShowAllSourceAndConnectorFields(t *testing.T) {
	settings := readGWFrontendFile(t, "modules/osint/ui_controls_settings.js")
	gwAssertContains(t, settings, "modules/osint/ui_controls_settings.js",
		"gw-source-meta-card",
		"gw-source-meta-fields",
		"'ADAPTER', source.adapter",
		"'FRISCHE', source.freshness",
		"'ZULETZT GESAMMELT', source.last_collected_at",
		"'LETZTER FEHLER', source.last_error",
		"NICHT VERFÜGBAR · Quellen-Registry nicht erreichbar",
	)
	actions := readGWFrontendFile(t, "modules/osint/ui_controls_actions.js")
	gwAssertContains(t, actions, "modules/osint/ui_controls_actions.js",
		"gw-connector-meta",
		"'AKTIVIERT'",
		"'RATE LIMIT/MIN'",
		"'POLICY'",
		"data.as_of",
		"NICHT VERFÜGBAR · Connector-API nicht erreichbar",
	)
	// The health string used to be cut to 18 characters with no way to read the rest.
	if strings.Contains(actions, ".slice(0, 18)") {
		t.Error("connector health is still truncated to 18 characters")
	}
}
