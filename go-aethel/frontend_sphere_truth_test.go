package main

// Static wiring tests for the "the UI states what is true" batch.
//
// There is no frontend test runner in this repository, and headless Chrome is blocked in
// the current sandbox (named pipes). These tests therefore assert on the shipped source:
// the endpoint a module calls, the field it reads, and the absence of the storage path that
// was wrong. They do not prove rendering; they prove the contract the Go tests exercise.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFrontendModule(t *testing.T, relative string) string {
	t.Helper()
	bytes, err := os.ReadFile(filepath.Join("frontend", filepath.FromSlash(relative)))
	if err != nil {
		t.Fatalf("read %s: %v", relative, err)
	}
	return string(bytes)
}

func TestNotesAppPersistsThroughTheServer(t *testing.T) {
	notes := readFrontendModule(t, "modules/sphere/apps/notes.js")
	if !strings.Contains(notes, "/v1/sphere/notes") {
		t.Fatal("notes app does not call /v1/sphere/notes")
	}
	// Match the storage calls, not the word: the module's header explains what it used
	// to do, and a comment must not satisfy or fail a wiring assertion.
	for _, retired := range []string{"localStorage.getItem", "localStorage.setItem"} {
		if strings.Contains(notes, retired) {
			t.Fatalf("notes app still uses %s; the server is the only copy", retired)
		}
	}
	// A failed save must be visible rather than silently discarded.
	if !strings.Contains(notes, "NICHT GESPEICHERT") {
		t.Fatal("notes app does not surface a failed save")
	}
	if strings.Contains(notes, "innerHTML") {
		t.Fatal("notes app must not interpolate note text into markup")
	}
}

func TestMailAppReadsThePreviewFieldTheAPISends(t *testing.T) {
	mail := readFrontendModule(t, "modules/sphere/apps/mail.js")
	// The property reads are what matter; the explanatory comment mentions the old names.
	for _, retired := range []string{"m.body_preview", "m.snippet"} {
		if strings.Contains(mail, retired) {
			t.Fatalf("mail app still reads %s, which the API does not send", retired)
		}
	}
	if !strings.Contains(mail, "latest.preview") {
		t.Fatal("mail app does not read the API's preview field")
	}
	if !strings.Contains(mail, "Keine Textvorschau") {
		t.Fatal("mail app does not state when no preview is available")
	}
}

func TestTerminalAppCallsTheRegisteredKernelTaskRoute(t *testing.T) {
	terminal := readFrontendModule(t, "modules/sphere/apps/terminal.js")
	if !strings.Contains(terminal, "'/v1/kernel/tasks/'") {
		t.Fatal("terminal app does not define the registered kernel task route")
	}
	// The request URL must be built from that constant; a bare /v1/tasks/ fetch was the
	// 404 defect.
	if !strings.Contains(terminal, "KERNEL_TASKS_PATH") {
		t.Fatal("terminal app does not use the kernel task path constant")
	}
	if strings.Contains(terminal, "state.API_BASE}/v1/tasks/") {
		t.Fatal("terminal app still builds a request to the unregistered /v1/tasks/ route")
	}
	if !strings.Contains(terminal, "KERNEL TASK UPLINK") {
		t.Fatal("terminal status still claims a local host shell")
	}
}

func TestSphereApplicationsDoNotInventStorageKeys(t *testing.T) {
	notes := readFrontendModule(t, "modules/sphere/apps/notes.js")
	if strings.Contains(notes, "setItem('aethel_sphere_notes'") {
		t.Fatal("the retired localStorage notes key is still written")
	}
}

func TestTravelRiskCardDoesNotInventAnAssessment(t *testing.T) {
	travel := readFrontendModule(t, "modules/sphere/apps/travel.js") +
		readFrontendModule(t, "modules/sphere/apps/travel_risk.js")
	for _, fabricated := range []string{
		"|| 'HIGH'",                // confidence fallback
		"Flugverspätung / Störung", // invented impact level
		"|| 'Anreise'",             // invented affected period
	} {
		if strings.Contains(travel, fabricated) {
			t.Fatalf("travel risk card still invents an assessment: %q", fabricated)
		}
	}
	if !strings.Contains(travel, "UNBEWERTET") {
		t.Fatal("travel risk card does not label an unassessed risk")
	}
	if !strings.Contains(travel, "Keine Auswirkungsbewertung vorhanden") {
		t.Fatal("travel risk card does not state that no impact assessment exists")
	}
}

func TestTravelRiskCardHasAProductPathToGlobalWatch(t *testing.T) {
	travel := readFrontendModule(t, "modules/sphere/apps/travel.js")
	risk := readFrontendModule(t, "modules/sphere/apps/travel_risk.js")
	if !strings.Contains(travel, "renderTripRiskSection") || !strings.Contains(travel, "from './travel_risk.js'") {
		t.Fatal("travel app does not mount the extracted risk module")
	}
	for _, required := range []string{
		"/v1/sphere/trips/impact",
		"/v1/osint/feeds?domain=all&hours=${window.hours}&category=all",
		"LAGE PRÜFEN",
		"KEINE PASSENDE LAGE",
		"KORRELATION FEHLGESCHLAGEN",
		"/v1/sphere/trips?id=",
		// The window is derived from the trip's own dates when they exist; a future trip is
		// named as such instead of correlating the last 72 hours.
		"tripFeedWindow",
		"REISE LIEGT IN DER ZUKUNFT",
		"REISEZEITRAUM",
		"72H-FENSTER",
	} {
		if !strings.Contains(risk, required) {
			t.Fatalf("travel risk module has no product path (%q missing)", required)
		}
	}
	// The POST body may carry only facts the feed/trip already has. A confidence sent by
	// this client would be an invented assessment, so the body must not contain one.
	start := strings.Index(risk, "body: JSON.stringify({")
	if start < 0 {
		t.Fatal("travel risk module does not send an impact request")
	}
	end := strings.Index(risk[start:], "})")
	if end < 0 {
		t.Fatal("travel impact request body is not terminated")
	}
	body := risk[start : start+end+2]
	if strings.Contains(body, "confidence") {
		t.Fatalf("travel impact request invents a confidence: %q", body)
	}
	if strings.Contains(risk, "GLOBAL WATCH // REISE-LAGEWARNUNG") {
		t.Fatal("the risk section still renders only when a stored risk exists")
	}
	// Both modules stay under the repository's 500-line rule; this guard exists because the
	// extraction is the fix for travel.js having grown to 590 lines.
	for path, content := range map[string]string{
		"modules/sphere/apps/travel.js":      travel,
		"modules/sphere/apps/travel_risk.js": risk,
	} {
		if lines := strings.Count(content, "\n") + 1; lines > 500 {
			t.Fatalf("%s is %d lines, above the 500-line rule", path, lines)
		}
	}
}

func TestRelationsAreReachableOutsideTheWriter(t *testing.T) {
	relations := readFrontendModule(t, "modules/sphere/relations_section.js")
	for _, required := range []string{
		"/v1/sphere/relations",
		"/v1/sphere/search",
		"/v1/sphere/objects?ids=",
		"?object=",
		"method: 'DELETE'",
		"provenance: 'operator'",
		"UNBEWERTET",
		"WIRKLICH?",
		"VERKNÜPFEN",
		"Keine Verknüpfungen erfasst.",
		"evidence_ids",
		"BELEGE SUCHEN",
		"BELEG-KANDIDATEN",
		"input[type=\"checkbox\"]:checked",
	} {
		if !strings.Contains(relations, required) {
			t.Fatalf("shared relations section is missing %q", required)
		}
	}
	for _, relationType := range []string{"supports", "contradicts", "derived_from", "depends_on", "cites", "mentions", "relates_to", "supersedes"} {
		if !strings.Contains(relations, relationType) {
			t.Fatalf("shared relations section does not offer the type %q", relationType)
		}
	}
	if strings.Contains(relations, "innerHTML") {
		t.Fatal("shared relations section must not render operator data through innerHTML")
	}
	for path, module := range map[string]string{
		"modules/sphere/relations_section.js": relations,
		"modules/sphere/apps/travel.js":       readFrontendModule(t, "modules/sphere/apps/travel.js"),
		"modules/sphere/apps/planner.js":      readFrontendModule(t, "modules/sphere/apps/planner.js"),
		"modules/sphere/apps/research.js":     readFrontendModule(t, "modules/sphere/apps/research.js"),
	} {
		if lines := strings.Count(module, "\n") + 1; lines > 500 {
			t.Fatalf("%s is %d lines, above the 500-line rule", path, lines)
		}
	}
	for path, anchor := range map[string]string{
		"modules/sphere/apps/travel.js":   "createRelationsSection({ objectId: activeTrip.id",
		"modules/sphere/apps/planner.js":  "createRelationsSection({ objectId: activePlan.id",
		"modules/sphere/apps/research.js": "createRelationsSection({ objectId: activeProject.id",
		"modules/sphere/apps/notes.js":    "createRelationsSection({ objectId: noteObjectID",
	} {
		if !strings.Contains(readFrontendModule(t, path), anchor) {
			t.Fatalf("%s does not mount the shared relations section", path)
		}
	}
}

func TestLiveFlowStopsPollingWhenWindowCloses(t *testing.T) {
	manager := readFrontendModule(t, "modules/sphere/window_manager.js")
	if !strings.Contains(manager, "export function registerWindowCleanup") {
		t.Fatal("window manager exposes no teardown hook")
	}
	if !strings.Contains(manager, "runWindowCleanups(windowEl)") {
		t.Fatal("closing a window does not run its registered cleanups")
	}

	live := readFrontendModule(t, "modules/sphere/apps/live.js")
	if !strings.Contains(live, "registerWindowCleanup") {
		t.Fatal("live flow does not register a teardown")
	}
	if !strings.Contains(live, "clearInterval(livePollTimer)") || !strings.Contains(live, "livePollTimer = null") {
		t.Fatal("live flow teardown does not stop and forget its poll timer")
	}
}

// assertNoFabricatedConfidence pins the absence of invented assessment values in one
// shipped module. These are source assertions: there is no frontend test runner, and the
// browser is blocked in this sandbox, so the contract is the shipped text plus the Go
// tests for what the backend stores.
func assertNoFabricatedConfidence(t *testing.T, module string, forbidden []string) {
	t.Helper()
	source := readFrontendModule(t, module)
	for _, fragment := range forbidden {
		if strings.Contains(source, fragment) {
			t.Fatalf("%s still invents a confidence value: %q", module, fragment)
		}
	}
}

func TestIntelligenceSurfaceDoesNotInventConfidence(t *testing.T) {
	assertNoFabricatedConfidence(t, "modules/geo_renderer/geo_entity_renderer.js", []string{
		"Number(ev.confidence || 80)",
		"confidence: 100",
		"confidence: Number(m.confidence || 0), assessment_status: 'ASSESSED'",
		"Number(relation.confidence) || 0",
	})
	assertNoFabricatedConfidence(t, "modules/osint/feed_and_risks.js", []string{
		"|| 0.75",
		"Math.round((ev.confidence",
	})
	assertNoFabricatedConfidence(t, "modules/osint/selection_and_chat.js", []string{
		"confidence: 80",
		"confidence: 70",
	})
	assertNoFabricatedConfidence(t, "modules/osint/ui_controls.js", []string{
		"|| 0.75",
		"Math.round((ev.confidence",
	})
	assertNoFabricatedConfidence(t, "modules/intelligence.js", []string{
		"confidence:50",
		"confidence: 50",
		"a.confidence||a.Confidence||0",
	})
	assertNoFabricatedConfidence(t, "modules/case_workspace.js", []string{
		"confidence: 70",
		"value: '65'",
		"value: '70'",
		"kind: 'geo_point'",
		"clampConfidence(item.confidence, 0)}%",
	})
	assertNoFabricatedConfidence(t, "modules/intelligence_alert_monitor.js", []string{
		"alert.severity || 'medium'",
		"Number(alert.confidence || 0)",
	})
}

func TestMailAppHasAReadingPane(t *testing.T) {
	mail := readFrontendModule(t, "modules/sphere/apps/mail.js")
	support := readFrontendModule(t, "modules/sphere/apps/mail_support.js")
	if !strings.Contains(mail, "/v1/mail/message") {
		t.Fatal("mail app does not read a full message; there is no reading pane without it")
	}
	if !strings.Contains(mail, "text_body") {
		t.Fatal("mail app does not use the stored text body")
	}
	if !strings.Contains(support, "DOMParser") || !strings.Contains(mail, "Aus dem HTML-Body als Text extrahiert") {
		t.Fatal("mail app does not extract HTML bodies as inert text with a visible notice")
	}
	if strings.Contains(mail, "innerHTML") || strings.Contains(support, "innerHTML") {
		t.Fatal("mail app must not render message data through innerHTML")
	}
	if strings.Contains(mail, "body_preview") || strings.Contains(mail, "m.snippet") {
		t.Fatal("mail app reads a preview field the API does not send")
	}
	for _, failureState := range []string{"NACHRICHT NICHT LADBAR", "POSTFACH NICHT VERFÜGBAR"} {
		if !strings.Contains(mail, failureState) {
			t.Fatalf("mail app does not surface %q", failureState)
		}
	}
	if !strings.Contains(mail, "HEURISTIK") {
		t.Fatal("mail app presents calendar candidates without naming them a heuristic")
	}
}

func TestWriterExposesTypedRelations(t *testing.T) {
	panel := readFrontendModule(t, "modules/sphere/apps/writer_relations.js")
	if !strings.Contains(panel, "/v1/sphere/relations") {
		t.Fatal("writer relation panel does not use the relations API")
	}
	if strings.Contains(panel, "innerHTML") {
		t.Fatal("writer relation panel must not interpolate external data into markup")
	}
	if !strings.Contains(panel, "UNBEWERTET") {
		t.Fatal("writer relation panel does not label an unassessed relation")
	}
	if !strings.Contains(panel, "NICHT GELADEN") || !strings.Contains(panel, "NICHT VERKNÜPFT") {
		t.Fatal("writer relation panel does not surface load/link failures")
	}
	writer := readFrontendModule(t, "modules/sphere/apps/writer.js")
	if !strings.Contains(writer, "mountWriterRelations") || !strings.Contains(writer, "relationsPanel.refresh") {
		t.Fatal("writer does not mount and refresh the relations panel")
	}
}

func TestMailAppGroupsThreadsFromEvidence(t *testing.T) {
	mail := readFrontendModule(t, "modules/sphere/apps/mail.js")
	for _, required := range []string{
		"data.threads",
		"renderThread(",
		"fallbackThreads(",
		"thread.messages",
		"UNGELESEN",
		"NACHRICHTEN",
	} {
		if !strings.Contains(mail, required) {
			t.Fatalf("mail app does not render the backend's grouped threads (%q missing)", required)
		}
	}
	// The client must not regroup by subject: a thread is only a conversation when the
	// backend proved it via In-Reply-To/Message-ID.
	if strings.Contains(mail, "normalizeSubject") || strings.Contains(mail, "subject.trim().toLowerCase()") {
		t.Fatal("mail app invents conversations by subject on the client")
	}
	if !strings.Contains(mail, "single-message") && !strings.Contains(mail, "single") {
		t.Fatal("mail app does not state its single-message fallback")
	}
}

func TestMailAttachmentsCanBeImportedIntoSphere(t *testing.T) {
	mail := readFrontendModule(t, "modules/sphere/apps/mail.js")
	panel := readFrontendModule(t, "modules/sphere/apps/mail_attachments_panel.js")
	for _, required := range []string{
		"/v1/mail/attachments",
		"IN SPHERE IMPORTIEREN",
		"IMPORTIERT:",
		"IMPORT FEHLGESCHLAGEN",
		"ANHÄNGE NICHT LADBAR",
		"ZU GROSS (max. 16 MB)",
		"object_id: target",
	} {
		if !strings.Contains(panel, required) {
			t.Fatalf("mail attachment import is missing %q", required)
		}
	}
	if !strings.Contains(mail, "buildMailAttachmentNodes") {
		t.Fatal("mail reading pane does not mount the attachment panel")
	}
	if strings.Contains(panel, "innerHTML") || strings.Contains(mail, "innerHTML") {
		t.Fatal("mail attachment list must not interpolate sender data into markup")
	}
	for path, module := range map[string]string{
		"modules/sphere/apps/mail.js":                   mail,
		"modules/sphere/apps/mail_attachments_panel.js": panel,
		"modules/sphere/apps/mail_support.js":           readFrontendModule(t, "modules/sphere/apps/mail_support.js"),
	} {
		if lines := strings.Count(module, "\n") + 1; lines > 500 {
			t.Fatalf("%s grew to %d lines, above the 500-line rule", path, lines)
		}
	}
}

func TestAttachmentPanelIsSharedAcrossApplications(t *testing.T) {
	panel := readFrontendModule(t, "modules/sphere/attachment_section.js")
	for _, required := range []string{
		"/v1/sphere/attachments",
		"FormData",
		"download=1",
		"method: 'DELETE'",
		"WIRKLICH?",
		"LÖSCHEN FEHLGESCHLAGEN",
		"prune=1",
		"BLOBS BEREINIGEN",
		"BEREINIGUNG FEHLGESCHLAGEN",
		"NICHT HOCHGELADEN",
		"NICHT GELADEN",
		"LEERE DATEI wird nicht angehängt.",
		"?stats=1",
		"SPEICHER:",
		"quota_bytes",
	} {
		if !strings.Contains(panel, required) {
			t.Fatalf("shared attachment panel is missing %q", required)
		}
	}
	if strings.Contains(panel, "innerHTML") {
		t.Fatal("shared attachment panel must not interpolate data into markup")
	}
	writer := readFrontendModule(t, "modules/sphere/apps/writer.js")
	if !strings.Contains(writer, "mountAttachmentSection(attachmentsHost") || !strings.Contains(writer, "attachmentsPanel.refresh") {
		t.Fatal("writer does not mount and refresh the shared attachment panel")
	}
	if !strings.Contains(writer, "prune: true") {
		t.Fatal("the writer lost the orphan-blob maintenance button")
	}
	if !strings.Contains(writer, "stats: true") {
		t.Fatal("the writer lost the measured store-size line")
	}
	research := readFrontendModule(t, "modules/sphere/apps/research.js")
	if !strings.Contains(research, "mountAttachmentSection(attachmentsHost") || !strings.Contains(research, "PROJEKT-DATEIEN") {
		t.Fatal("research does not mount the shared attachment panel for its project")
	}
	for path, anchor := range map[string]string{
		"modules/sphere/apps/travel.js":  "mountAttachmentSection(tripFilesHost",
		"modules/sphere/apps/planner.js": "mountAttachmentSection(planFilesHost",
		"modules/sphere/apps/notes.js":   "mountAttachmentSection(filesHost",
	} {
		app := readFrontendModule(t, path)
		if !strings.Contains(app, anchor) {
			t.Fatalf("%s does not mount the shared attachment panel", path)
		}
	}
	// The Writer-specific copy is superseded by the shared module; a lingering file would mean
	// two implementations of the same panel again.
	if _, err := os.Stat(filepath.Join("frontend", "modules", "sphere", "apps", "writer_attachments.js")); err == nil {
		t.Fatal("the superseded writer_attachments.js still exists")
	}
	for path, module := range map[string]string{
		"modules/sphere/attachment_section.js": panel,
		"modules/sphere/apps/research.js":      research,
		"modules/sphere/apps/travel.js":        readFrontendModule(t, "modules/sphere/apps/travel.js"),
		"modules/sphere/apps/planner.js":       readFrontendModule(t, "modules/sphere/apps/planner.js"),
		"modules/sphere/apps/notes.js":         readFrontendModule(t, "modules/sphere/apps/notes.js"),
	} {
		if lines := strings.Count(module, "\n") + 1; lines > 500 {
			t.Fatalf("%s is %d lines, above the 500-line rule", path, lines)
		}
	}
}

func TestDashboardWidgetsDeepLinkToTheirEntity(t *testing.T) {
	dashboard := readFrontendModule(t, "modules/sphere/apps/dashboard.js")
	if !strings.Contains(dashboard, "openApp(widget.app_id, widget.object_id)") {
		t.Fatal("dashboard cards do not pass the widget's entity id to the launcher")
	}
	if !strings.Contains(dashboard, "window.openSphereApp(appId, objectId ? { objectId } : undefined)") {
		t.Fatal("dashboard does not hand the entity id to openSphereApp")
	}
	launcher := readFrontendModule(t, "modules/sphere/index.js")
	for _, required := range []string{"__aethelSphereSelection", "delete win.dataset.rendered", "selection.objectId"} {
		if !strings.Contains(launcher, required) {
			t.Fatalf("sphere launcher is missing deep-link behaviour %q", required)
		}
	}
	for _, app := range []string{"modules/sphere/apps/travel.js", "modules/sphere/apps/planner.js", "modules/sphere/apps/research.js"} {
		module := readFrontendModule(t, app)
		if !strings.Contains(module, "__aethelSphereSelection") || !strings.Contains(module, "delete window.__aethelSphereSelection") {
			t.Fatalf("%s does not consume the deep-link selection", app)
		}
	}
}
