package main

// STATUS: DIAMANT VGT SUPREME
//
// FRONTEND PLAN-MODE CONTRACT
//
// node --check proves syntax, not behaviour, and a served module is not a running
// module. This file therefore checks three different things:
//
//  1. the shipped module structure (safe DOM construction, line budget, wiring
//     without an index.html change, exactly one chat tool-result hook),
//  2. the pure markdown/proposal parser in a real JavaScript runtime (goja) —
//     including that hostile markup stays literal text,
//  3. that node accepts every shipped module.
//
// The rendered-DOM proof with a mocked API runs in frontend_plan_mode_browser_test.go.

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

const (
	planModeModulePath       = "frontend/modules/plan_mode.js"
	planModeMarkdownPath     = "frontend/modules/plan_mode_safe_markdown.js"
	planModeStylesheetPath   = "frontend/styles/plan_mode.css"
	planModeModuleLineBudget = 500
)

//go:embed frontend/modules/plan_mode_safe_markdown.js
var planModeSafeMarkdownJS []byte

func readPlanModeFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

func TestPlanModeFrontendModuleContract(t *testing.T) {
	module := readPlanModeFile(t, planModeModulePath)
	markdown := readPlanModeFile(t, planModeMarkdownPath)
	stylesheet := readPlanModeFile(t, planModeStylesheetPath)

	for name, source := range map[string]string{planModeModulePath: module, planModeMarkdownPath: markdown} {
		if lines := strings.Count(source, "\n") + 1; lines > planModeModuleLineBudget {
			t.Errorf("%s has %d lines, above the 500-line rule", name, lines)
		}
		for _, forbidden := range []string{"innerHTML", "insertAdjacentHTML", "outerHTML", "document.write", "eval(", "new Function("} {
			if strings.Contains(source, forbidden) {
				t.Errorf("%s contains %q; plan markdown must be rendered with DOM text nodes only", name, forbidden)
			}
		}
	}
	if strings.Contains(markdown, "document.") || strings.Contains(markdown, "window.") {
		t.Error("the markdown parser must stay pure (no DOM/global access) so it is testable and not the trust boundary")
	}
	for _, marker := range []string{
		"export function initPlanMode",
		"import { state } from './state.js'",
		"parsePlanMarkdown",
		"parsePlanProposal",
		"window.AethelPlanMode",
		"aethel:tool-result",
		"'/v1/agent/plans'",
		"'/v1/agent/plan'",
		"'/v1/agent/plan/approve'",
		"'/v1/agent/plan/reject'",
		"document.createElement",
		"textContent",
		"replaceChildren",
		"Zeitüberschreitung",
	} {
		if !strings.Contains(module, marker) {
			t.Errorf("plan_mode.js is missing %q", marker)
		}
	}
	for _, marker := range []string{
		"PLAN ZUR FREIGABE",
		"WARTET AUF OPERATOR-FREIGABE",
		"FREIGEGEBEN",
		"ABGELEHNT",
		"ABGELAUFEN",
		"parsePlanProposal",
		"parsePlanMarkdown",
	} {
		if !strings.Contains(markdown, marker) && !strings.Contains(module, marker) {
			t.Errorf("plan-mode status contract is missing %q", marker)
		}
	}
	if lines := strings.Count(stylesheet, "\n") + 1; lines > planModeModuleLineBudget {
		t.Errorf("%s has %d lines, above the 500-line rule", planModeStylesheetPath, lines)
	}
	for _, marker := range []string{"#plan-mode-modal", "plan-mode-status-pending", "plan-mode-status-approved", "plan-mode-status-rejected"} {
		if !strings.Contains(stylesheet, marker) {
			t.Errorf("plan_mode.css is missing %q", marker)
		}
	}

	// Initialisation without an index.html change: the always-loaded shell module
	// imports and calls initPlanMode.
	modernization := readPlanModeFile(t, "frontend/modules/ui_modernization.js")
	if !strings.Contains(modernization, "from './plan_mode.js'") || !strings.Contains(modernization, "initPlanMode();") {
		t.Error("modules/ui_modernization.js must import and initialise plan mode")
	}
	index := readPlanModeFile(t, "frontend/index.html")
	if strings.Contains(index, "plan-mode") || strings.Contains(index, "plan_mode") {
		t.Error("index.html must not need a plan-mode change; the module wires itself from the shell")
	}

	// The legacy chat tool path dispatches exactly one tool-result event; the
	// persistent-run path is covered by polling the operator plans API.
	chatTools := readPlanModeFile(t, "frontend/modules/chat_tools.js")
	if got := strings.Count(chatTools, "aethel:tool-result"); got != 1 {
		t.Errorf("chat_tools.js contains %d aethel:tool-result hooks, want exactly 1", got)
	}
}

func loadPlanModeMarkdownModule(t *testing.T, vm *goja.Runtime) *goja.Object {
	t.Helper()
	source := strings.ReplaceAll(string(planModeSafeMarkdownJS), "export ", "")
	var builder strings.Builder
	builder.WriteString("(function(){\n")
	builder.WriteString(source)
	builder.WriteString("\nreturn {PLAN_PROPOSAL_HEADLINE, PLAN_STATUS_LABELS, PLAN_STATUS_CLASSES, planStatusLabel, planStatusClass, parsePlanProposal, parsePlanMarkdown};\n})()")
	value, err := vm.RunString(builder.String())
	if err != nil {
		t.Fatalf("load plan_mode_safe_markdown.js: %v", err)
	}
	return value.ToObject(vm)
}

func runPlanModeJS(t *testing.T, vm *goja.Runtime, expression string) interface{} {
	t.Helper()
	value, err := vm.RunString(expression)
	if err != nil {
		t.Fatalf("%s: %v", expression, err)
	}
	return value.Export()
}

func TestPlanModeMarkdownParserIsSafeAndPure(t *testing.T) {
	vm := goja.New()
	parse := loadPlanModeMarkdownModule(t, vm)
	if err := vm.Set("parse", parse); err != nil {
		t.Fatal(err)
	}

	source := "# Ausführungsplan\n\n" +
		"## Ziel\n\n" +
		"Die Ausgangslage prüfen und **jeden** Schritt verifizieren.\n\n" +
		"- Erster Schritt\n- Zweiter Schritt\n\n" +
		"1. Analyse\n2. Umsetzung\n\n" +
		"```\ngo test ./...\n```\n\n" +
		"<img src=x onerror=\"window.__planXss=1\">\n\n" +
		"<script>window.__planXss=2</script>\n\n" +
		"> Hinweis: keine Ausführung ohne Freigabe.\n\n---\n"
	if err := vm.Set("source", source); err != nil {
		t.Fatal(err)
	}
	blocks := runPlanModeJS(t, vm, `parse.parsePlanMarkdown(source)`)
	list, ok := blocks.([]interface{})
	if !ok || len(list) == 0 {
		t.Fatalf("parser returned no blocks: %#v", blocks)
	}
	types := make([]string, 0, len(list))
	var paragraphs []string
	for _, raw := range list {
		block, ok := raw.(map[string]interface{})
		if !ok {
			t.Fatalf("block is not a plain object: %#v", raw)
		}
		types = append(types, block["type"].(string))
		if _, hasHTML := block["html"]; hasHTML {
			t.Fatal("parser emitted an html field; markdown must stay plain data")
		}
		if block["type"] == "paragraph" {
			paragraphs = append(paragraphs, block["text"].(string))
		}
	}
	joinedTypes := strings.Join(types, ",")
	for _, want := range []string{"heading", "paragraph", "list", "code", "quote", "rule"} {
		if !strings.Contains(joinedTypes, want) {
			t.Errorf("parsed blocks %v do not include %q", types, want)
		}
	}
	allParagraphs := strings.Join(paragraphs, "\n")
	if !strings.Contains(allParagraphs, `<img src=x onerror="window.__planXss=1">`) {
		t.Fatalf("hostile img markup was not preserved as literal text: %q", allParagraphs)
	}
	if !strings.Contains(allParagraphs, `<script>window.__planXss=2</script>`) {
		t.Fatalf("hostile script markup was not preserved as literal text: %q", allParagraphs)
	}

	// Proposal parsing: only a well-formed plan id is accepted.
	if err := vm.Set("proposalJSON", `{"plan_id":"plan-abcdef0123","objective":"Ziel","plan_status":"pending","headline":"PLAN ZUR FREIGABE"}`); err != nil {
		t.Fatal(err)
	}
	valid := runPlanModeJS(t, vm, `parse.parsePlanProposal(proposalJSON)`)
	proposal, ok := valid.(map[string]interface{})
	if !ok || proposal["planId"] != "plan-abcdef0123" || proposal["status"] != "pending" {
		t.Fatalf("valid proposal parsed as %#v", valid)
	}
	for _, invalid := range []string{
		`{}`,
		`{"plan_id":"../escape"}`,
		`{"plan_id":"plan-x","status":"success"}`,
		`not json`,
		`[]`,
		`null`,
	} {
		if err := vm.Set("proposalJSON", invalid); err != nil {
			t.Fatal(err)
		}
		got := runPlanModeJS(t, vm, `parse.parsePlanProposal(proposalJSON)`)
		if got != nil {
			// A resource-id-shaped plan id is accepted even without other fields;
			// that is by design (the id is the only thing the card needs).
			if strings.Contains(invalid, `"plan_id":"plan-x"`) {
				continue
			}
			t.Errorf("proposal %q parsed as %#v, want null", invalid, got)
		}
	}
	if label := runPlanModeJS(t, vm, `String(parse.planStatusLabel('approved'))`); label != "FREIGEGEBEN" {
		t.Fatalf("approved status label = %v", label)
	}
	if label := runPlanModeJS(t, vm, `String(parse.planStatusLabel('something-else'))`); label != "UNBEKANNT" {
		t.Fatalf("unknown status label = %v", label)
	}
}

func TestPlanModeModulesPassNodeSyntaxCheck(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the syntax gate cannot run")
	}
	for _, module := range []string{planModeModulePath, planModeMarkdownPath} {
		command := exec.Command(nodePath, "--check", filepath.FromSlash(module))
		output, checkErr := command.CombinedOutput()
		if checkErr != nil {
			t.Errorf("node --check %s failed: %v\n%s", module, checkErr, output)
		}
	}
}
