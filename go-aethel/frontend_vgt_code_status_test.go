// STATUS: DIAMANT VGT SUPREME
package main

// VGT CODE STATUS SURFACE
//
// The VGT Code panel shows the plan gate, the verification observation and the
// diff presence. This file verifies the surface in three layers, because a
// syntax check proves none of them:
//
//  1. the shipped module structure (safe DOM only, 500-line rule, no index.html
//     change, wiring from the shell and from renderSession),
//  2. the pure projection in a real JavaScript runtime (goja): plan status for a
//     session, verification statuses, diff presence and the approved-plan
//     continuation instruction,
//  3. node --check for every vgt_code module.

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
	vgtCodeStatusModulePath   = "frontend/modules/vgt_code_status.js"
	vgtCodeStatusModelPath    = "frontend/modules/vgt_code_status_model.js"
	vgtCodeStatusLineBudget   = 500
	vgtCodeStatusRunModule    = "frontend/modules/vgt_code_run.js"
	vgtCodeStatusInitModule   = "frontend/modules/vgt_code_init.js"
	vgtCodeStatusEntryModule  = "frontend/modules/vgt_code.js"
	vgtCodeStatusSafeDOMMsg   = "the status surface must be built from DOM text nodes only"
	vgtCodeStatusForbiddenDOM = "innerHTML,insertAdjacentHTML,outerHTML,document.write,eval(,new Function("
)

//go:embed frontend/modules/vgt_code_status_model.js
var vgtCodeStatusModelJS []byte

func readVGTStatusFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

func TestVGTStatusFrontendModuleContract(t *testing.T) {
	modules, err := filepath.Glob(filepath.FromSlash("frontend/modules/vgt_code*.js"))
	if err != nil || len(modules) == 0 {
		t.Fatalf("no vgt_code modules found: %v", err)
	}
	for _, module := range modules {
		source := readVGTStatusFile(t, filepath.ToSlash(module))
		if lines := strings.Count(source, "\n") + 1; lines > vgtCodeStatusLineBudget {
			t.Errorf("%s has %d lines, above the 500-line rule", module, lines)
		}
	}
	for _, path := range []string{vgtCodeStatusModulePath, vgtCodeStatusModelPath} {
		source := readVGTStatusFile(t, path)
		for _, forbidden := range strings.Split(vgtCodeStatusForbiddenDOM, ",") {
			if strings.Contains(source, forbidden) {
				t.Errorf("%s contains %q; %s", path, forbidden, vgtCodeStatusSafeDOMMsg)
			}
		}
	}

	model := readVGTStatusFile(t, vgtCodeStatusModelPath)
	if strings.Contains(model, "document.") || strings.Contains(model, "window.") || strings.Contains(model, "fetch(") {
		t.Error("the projection must stay pure (no DOM/window/fetch) so it is runtime-testable")
	}
	status := readVGTStatusFile(t, vgtCodeStatusModulePath)
	for _, marker := range []string{
		"export function initVGTStatusPanel",
		"export function renderVGTStatus",
		"import { state } from './state.js'",
		"from './vgt_code_status_model.js'",
		"planStatusView",
		"verificationView",
		"diffView",
		"executePlanInstruction",
		"'/v1/agent/plans?limit=10'",
		"'/v1/agent/plan?id='",
		"window.AethelPlanMode",
		"document.createElement",
		"textContent",
		"cachedHasPendingPlan",
		"setInterval",
		"vgt-code-status-panel",
		"vgt-code-plan-review",
		"vgt-code-plan-execute",
		"NICHT VERFÜGBAR",
	} {
		if !strings.Contains(status, marker) {
			t.Errorf("%s is missing %q", vgtCodeStatusModulePath, marker)
		}
	}

	// The panel mounts from the already-loaded VGT Code shell module; index.html
	// must not need a change for it.
	init := readVGTStatusFile(t, vgtCodeStatusInitModule)
	if !strings.Contains(init, "from './vgt_code_status.js'") || !strings.Contains(init, "initVGTStatusPanel();") {
		t.Error("vgt_code_init.js must import and initialise the status panel")
	}
	run := readVGTStatusFile(t, vgtCodeStatusRunModule)
	if !strings.Contains(run, "from './vgt_code_status.js'") || !strings.Contains(run, "renderVGTStatus(session);") {
		t.Error("vgt_code_run.js must render the status panel from renderSession")
	}
	entry := readVGTStatusFile(t, vgtCodeStatusEntryModule)
	for _, marker := range []string{"initVGTCode", "openVGTCodeTeam", "refreshVGTCode"} {
		if !strings.Contains(entry, marker) {
			t.Errorf("the public VGT Code entry lost %q", marker)
		}
	}
	index := readVGTStatusFile(t, "frontend/index.html")
	if strings.Contains(index, "vgt-code-status-panel") {
		t.Error("index.html must not need a status-panel change; the module mounts itself")
	}
}

func loadVGTStatusModel(t *testing.T, vm *goja.Runtime) *goja.Object {
	t.Helper()
	source := strings.ReplaceAll(string(vgtCodeStatusModelJS), "export ", "")
	var builder strings.Builder
	builder.WriteString("(function(){\n")
	builder.WriteString(source)
	builder.WriteString("\nreturn {PLAN_STATUS_LABELS, planStatusView, verificationView, diffView, executePlanInstruction};\n})()")
	value, err := vm.RunString(builder.String())
	if err != nil {
		t.Fatalf("load vgt_code_status_model.js: %v", err)
	}
	return value.ToObject(vm)
}

func runVGTStatusJS(t *testing.T, vm *goja.Runtime, expression string) interface{} {
	t.Helper()
	value, err := vm.RunString(expression)
	if err != nil {
		t.Fatalf("%s: %v", expression, err)
	}
	return value.Export()
}

func vgtStatusPlanJSON(t *testing.T, id, status, objective, createdAt string) string {
	t.Helper()
	return `{"id":"` + id + `","status":"` + status + `","objective":"` + objective + `","created_at":"` + createdAt + `"}`
}

func TestVGTStatusPlanProjection(t *testing.T) {
	vm := goja.New()
	model := loadVGTStatusModel(t, vm)
	if err := vm.Set("model", model); err != nil {
		t.Fatal(err)
	}
	pending := vgtStatusPlanJSON(t, "plan-0123456789abcdef0123", "pending", "Parser refaktorieren", "2026-11-30T12:00:00Z")
	approved := vgtStatusPlanJSON(t, "plan-fedcba9876543210fedc", "approved", "Parser refaktorieren", "2026-11-30T12:05:00Z")
	old := vgtStatusPlanJSON(t, "plan-aaaaaaaaaaaaaaaaaaaa", "pending", "Alte Aufgabe", "2026-11-29T08:00:00Z")
	if err := vm.Set("pendingPlan", "["+pending+"]"); err != nil {
		t.Fatal(err)
	}
	view, ok := runVGTStatusJS(t, vm, `model.planStatusView(JSON.parse(pendingPlan), "2026-11-30T11:55:00Z")`).(map[string]interface{})
	if !ok {
		t.Fatal("planStatusView did not return an object")
	}
	if view["state"] != "pending" || view["label"] != "WARTET AUF FREIGABE" || view["canReview"] != true || view["canExecute"] != false {
		t.Fatalf("pending plan view = %#v", view)
	}
	if view["planId"] != "plan-0123456789abcdef0123" || !strings.Contains(view["detail"].(string), "Parser refaktorieren") {
		t.Fatalf("pending plan detail = %#v", view)
	}

	if err := vm.Set("approvedPlan", "["+approved+"]"); err != nil {
		t.Fatal(err)
	}
	view, _ = runVGTStatusJS(t, vm, `model.planStatusView(JSON.parse(approvedPlan), "2026-11-30T11:55:00Z")`).(map[string]interface{})
	if view["state"] != "approved" || view["label"] != "FREIGEGEBEN" || view["canExecute"] != true || view["canReview"] != false {
		t.Fatalf("approved plan view = %#v", view)
	}

	if err := vm.Set("oldPlan", "["+old+"]"); err != nil {
		t.Fatal(err)
	}
	view, _ = runVGTStatusJS(t, vm, `model.planStatusView(JSON.parse(oldPlan), "2026-11-30T11:55:00Z")`).(map[string]interface{})
	if view["state"] != "none" || view["label"] != "KEIN PLAN" {
		t.Fatalf("a plan from before the session was treated as current: %#v", view)
	}

	view, _ = runVGTStatusJS(t, vm, `model.planStatusView([])`).(map[string]interface{})
	if view["state"] != "none" || view["label"] != "KEIN PLAN" {
		t.Fatalf("empty plan list = %#v", view)
	}
	view, _ = runVGTStatusJS(t, vm, `model.planStatusView(null)`).(map[string]interface{})
	if view["state"] != "unknown" || view["label"] != "NICHT VERFÜGBAR" {
		t.Fatalf("unavailable plan list = %#v", view)
	}
	if err := vm.Set("unknownStatus", `[{"id":"plan-0123456789abcdef0123","status":"teleported","created_at":"2026-11-30T12:00:00Z"}]`); err != nil {
		t.Fatal(err)
	}
	view, _ = runVGTStatusJS(t, vm, `model.planStatusView(JSON.parse(unknownStatus), "2026-11-30T11:55:00Z")`).(map[string]interface{})
	if view["state"] != "unknown" || view["label"] != "UNBEKANNT" {
		t.Fatalf("unknown plan status = %#v", view)
	}
}

func TestVGTStatusVerificationProjection(t *testing.T) {
	vm := goja.New()
	model := loadVGTStatusModel(t, vm)
	if err := vm.Set("model", model); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		session string
		state   string
		label   string
	}{
		{"passed", `{"verification":{"status":"PASSED","required":true,"command":"go test ./..."},"changed_files":[{"path":"main.go"}]}`, "passed", "BESTÄTIGT"},
		{"pending", `{"verification":{"status":"UNVERIFIED","required":true},"changed_files":[{"path":"main.go"}]}`, "pending", "AUSSTEHEND"},
		{"failed", `{"verification":{"status":"FAILED","required":true,"command":"go test ./..."},"changed_files":[{"path":"main.go"}]}`, "failed", "FEHLGESCHLAGEN"},
		{"not required", `{"verification":{"status":"NOT_REQUIRED","required":false},"changed_files":[]}`, "not-required", "NICHT ERFORDERLICH"},
		{"legacy validation", `{"validation_results":[{"status":"PASS","command":"go build ./..."}],"changed_files":[{"path":"main.go"}]}`, "passed", "BESTÄTIGT"},
		{"missing status with changes", `{"changed_files":[{"path":"main.go"}]}`, "unknown", "UNBEKANNT"},
		{"no changes", `{"changed_files":[]}`, "not-required", "NICHT ERFORDERLICH"},
	}
	for _, test := range cases {
		if err := vm.Set("session", test.session); err != nil {
			t.Fatal(err)
		}
		view, ok := runVGTStatusJS(t, vm, `model.verificationView(JSON.parse(session))`).(map[string]interface{})
		if !ok {
			t.Fatalf("%s: verificationView did not return an object", test.name)
		}
		if view["state"] != test.state || view["label"] != test.label {
			t.Errorf("%s: view = %#v, want state=%s label=%s", test.name, view, test.state, test.label)
		}
	}
	if err := vm.Set("session", "null"); err != nil {
		t.Fatal(err)
	}
	view, _ := runVGTStatusJS(t, vm, `model.verificationView(JSON.parse(session))`).(map[string]interface{})
	if view["state"] != "idle" {
		t.Fatalf("no session = %#v", view)
	}
}

func TestVGTStatusDiffProjection(t *testing.T) {
	vm := goja.New()
	model := loadVGTStatusModel(t, vm)
	if err := vm.Set("model", model); err != nil {
		t.Fatal(err)
	}
	if err := vm.Set("withDiff", `{"changed_files":[{"path":"a.go"},{"path":"b.go"}],"stats":{"lines_added":7,"lines_deleted":2}}`); err != nil {
		t.Fatal(err)
	}
	view, _ := runVGTStatusJS(t, vm, `model.diffView(JSON.parse(withDiff))`).(map[string]interface{})
	if view["state"] != "present" || view["count"] != int64(2) || view["label"] != "2 DATEIEN" || view["detail"] != "+7 −2" {
		t.Fatalf("diff view = %#v", view)
	}
	if err := vm.Set("noDiff", `{"changed_files":[]}`); err != nil {
		t.Fatal(err)
	}
	view, _ = runVGTStatusJS(t, vm, `model.diffView(JSON.parse(noDiff))`).(map[string]interface{})
	if view["state"] != "none" || view["label"] != "KEINE ÄNDERUNGEN" {
		t.Fatalf("empty diff view = %#v", view)
	}
}

func TestVGTStatusExecutePlanInstruction(t *testing.T) {
	vm := goja.New()
	model := loadVGTStatusModel(t, vm)
	if err := vm.Set("model", model); err != nil {
		t.Fatal(err)
	}
	if err := vm.Set("plan", `{"id":"plan-0123456789abcdef0123","objective":"Parser reparieren","plan_markdown":"# Plan\n\n1. Datei lesen\n2. Test ausführen"}`); err != nil {
		t.Fatal(err)
	}
	instruction, _ := runVGTStatusJS(t, vm, `model.executePlanInstruction(JSON.parse(plan))`).(string)
	for _, marker := range []string{"PLAN APPROVED: plan-0123456789abcdef0123", "# Plan", "Parser reparieren"} {
		if !strings.Contains(instruction, marker) {
			t.Errorf("approved-plan instruction misses %q: %s", marker, instruction)
		}
	}
	for _, invalid := range []string{
		`{"id":"../escape","plan_markdown":"# Plan"}`,
		`{"id":"plan-0123456789abcdef0123","plan_markdown":"kein heading"}`,
		`{"id":"plan-0123456789abcdef0123"}`,
		`{}`,
	} {
		if err := vm.Set("plan", invalid); err != nil {
			t.Fatal(err)
		}
		if got := runVGTStatusJS(t, vm, `model.executePlanInstruction(JSON.parse(plan))`); got != "" {
			t.Errorf("invalid plan %q produced an instruction: %v", invalid, got)
		}
	}
}

func TestVGTStatusModulesPassNodeSyntaxCheck(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the syntax gate cannot run")
	}
	modules, globErr := filepath.Glob(filepath.FromSlash("frontend/modules/vgt_code*.js"))
	if globErr != nil || len(modules) == 0 {
		t.Fatalf("no vgt_code modules found: %v", globErr)
	}
	for _, module := range modules {
		command := exec.Command(nodePath, "--check", module)
		output, checkErr := command.CombinedOutput()
		if checkErr != nil {
			t.Errorf("node --check %s failed: %v\n%s", module, checkErr, output)
		}
	}
}
