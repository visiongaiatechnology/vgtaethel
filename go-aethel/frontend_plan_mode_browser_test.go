package main

// STATUS: DIAMANT VGT SUPREME
//
// PLAN-MODE BROWSER DOM HARNESS
//
// The task rendered in a real headless browser with a mocked operator API:
// Python http.server serves a temporary copy of the shipped modules, Chrome
// loads the page, the module fetches a pending plan, the harness clicks approve
// or reject, and the test asserts on the rendered DOM and on the exact API calls.
// This proves the user-visible flow (loading → plan text → status → decision),
// which node --check and static string checks cannot.
//
// Only processes started by this test are stopped: the Python server through its
// context, Chrome exits by itself after --dump-dom. No process is ever killed by
// name (AGENTS.md rule 1).

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

//go:embed frontend/modules/plan_mode.js
var planModeModuleJS []byte

const planModeHarnessID = "plan-harness01"
const planModeHarnessMarkdown = "# SICHERHEITSPLAN\n\n## Ziel\n\nDie Ausgangslage pruefen und jeden Schritt verifizieren.\n\n- Erster Schritt\n- Zweiter Schritt\n\n```\ngo test ./...\n```\n\n<img src=x onerror=\"window.__planXss=1\">\n\n<script>window.__planXss=2</script>\n"

func planModeHarnessHTML(port int) string {
	page := `<!DOCTYPE html>
<html lang="de"><head><meta charset="utf-8"><title>PLAN HARNESS</title></head>
<body>
<div id="chat-output"></div>
<script>
window.__calls = [];
window.__errors = [];
window.addEventListener('error', (event) => window.__errors.push(String(event.message || event.error)));
window.addEventListener('unhandledrejection', (event) => window.__errors.push('unhandledrejection: ' + String(event.reason)));
const planFixture = {
  id: '__PLAN_ID__',
  objective: 'Sicherheitsplan fuer den Harness',
  plan_markdown: __PLAN_MARKDOWN_JSON__,
  status: 'pending',
  created_at: '2026-11-30T12:00:00Z',
  updated_at: '2026-11-30T12:00:00Z'
};
const jsonResponse = (payload, status = 200) => ({
  ok: status >= 200 && status < 300,
  status,
  json: async () => payload,
  text: async () => JSON.stringify(payload)
});
window.fetch = async (url, options = {}) => {
  const requestURL = String(url);
  window.__calls.push({ url: requestURL, method: options.method || 'GET', body: options.body || '' });
  if (requestURL.includes('/v1/agent/plan/approve')) {
    return jsonResponse({ status: 'success', plan: Object.assign({}, planFixture, { status: 'approved', reviewed_at: '2026-11-30T12:05:00Z' }) });
  }
  if (requestURL.includes('/v1/agent/plan/reject')) {
    const parsed = JSON.parse(options.body || '{}');
    return jsonResponse({ status: 'success', plan: Object.assign({}, planFixture, { status: 'rejected', rejection_reason: String(parsed.reason || ''), reviewed_at: '2026-11-30T12:05:00Z' }) });
  }
  if (requestURL.includes('/v1/agent/plan?id=')) {
    return jsonResponse({ status: 'success', plan: planFixture });
  }
  if (requestURL.includes('/v1/agent/plans')) {
    return jsonResponse({ status: 'success', plans: [{
      id: planFixture.id, objective: planFixture.objective, status: 'pending',
      created_at: planFixture.created_at, updated_at: planFixture.updated_at
    }] });
  }
  return jsonResponse({ status: 'error', error: 'unexpected url ' + requestURL }, 404);
};
</script>
<script type="module">
import { initPlanMode, openPlan } from '/modules/plan_mode.js';
const wait = (milliseconds) => new Promise((resolve) => setTimeout(resolve, milliseconds));
const params = new URLSearchParams(window.location.search);
const scenario = params.get('scenario') || 'view';
initPlanMode();
await openPlan('__PLAN_ID__');
await wait(150);
if (scenario === 'approve') {
  document.getElementById('plan-mode-approve-btn').click();
} else if (scenario === 'reject') {
  const reason = document.getElementById('plan-mode-reject-reason');
  reason.value = 'Bitte Schritt 2 konkretisieren.';
  document.getElementById('plan-mode-reject-btn').click();
}
await wait(700);
const calls = window.__calls || [];
const approveCalls = calls.filter((call) => call.url.includes('/v1/agent/plan/approve'));
const rejectCalls = calls.filter((call) => call.url.includes('/v1/agent/plan/reject'));
document.body.dataset.planStatus = document.getElementById('plan-mode-status').textContent;
document.body.dataset.approveCalls = String(approveCalls.length);
document.body.dataset.rejectCalls = String(rejectCalls.length);
document.body.dataset.rejectBody = rejectCalls.length ? String(rejectCalls[0].body) : '';
document.body.dataset.planText = document.getElementById('plan-mode-plan-body').textContent;
document.body.dataset.xssElements = String(document.querySelectorAll('#plan-mode-plan-body script, #plan-mode-plan-body img, #plan-mode-plan-body iframe').length);
document.body.dataset.harnessErrors = JSON.stringify(window.__errors);
document.body.dataset.ready = 'true';
</script>
</body></html>`
	page = strings.ReplaceAll(page, "__PLAN_ID__", planModeHarnessID)
	encodedMarkdown, err := json.Marshal(planModeHarnessMarkdown)
	if err != nil {
		panic(err)
	}
	page = strings.ReplaceAll(page, "__PLAN_MARKDOWN_JSON__", string(encodedMarkdown))
	_ = port
	return page
}

func planModeFreePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func planModePythonPath(t *testing.T) string {
	t.Helper()
	for _, candidate := range []string{"python", "python3", "py"} {
		if path, err := exec.LookPath(candidate); err == nil {
			return path
		}
	}
	t.Skip("python is not installed; the browser harness cannot be served")
	return ""
}

func planModeChromePath(t *testing.T) string {
	t.Helper()
	candidates := []string{os.Getenv("CHROME_PATH")}
	if runtime.GOOS == "windows" {
		candidates = append(candidates,
			filepath.Join(os.Getenv("ProgramFiles"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("ProgramFiles"), "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(os.Getenv("ProgramFiles(x86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
		)
	} else {
		candidates = append(candidates, "/usr/bin/google-chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome")
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	if path, err := exec.LookPath("chrome"); err == nil {
		return path
	}
	t.Skip("Chrome/Chromium is not installed; the rendered-DOM proof cannot run")
	return ""
}

func startPlanModeServer(t *testing.T, directory string, pythonPath string) (int, func()) {
	t.Helper()
	port := planModeFreePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	command := exec.CommandContext(ctx, pythonPath, "-m", "http.server", strconv.Itoa(port), "--bind", "127.0.0.1", "--directory", directory)
	var serverOut, serverErr bytes.Buffer
	command.Stdout = &serverOut
	command.Stderr = &serverErr
	if err := command.Start(); err != nil {
		cancel()
		t.Fatalf("start python http.server: %v", err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		_, _ = command.Process.Wait()
	}
	// The server is ready when the harness page is served; polling is bounded so a
	// dead server fails the test instead of hanging it.
	client := &http.Client{
		Timeout:   750 * time.Millisecond,
		Transport: &http.Transport{Proxy: nil},
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/index.html", port)
	for attempt := 0; attempt < 200; attempt++ {
		response, err := client.Get(url)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return port, stop
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	stop()
	t.Fatalf("python http.server did not serve %s within 20s: %s %s", url, serverOut.String(), serverErr.String())
	return 0, func() {}
}

func runPlanModeHarness(t *testing.T, port int, chromePath string, scenario string) string {
	t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d/index.html?scenario=%s", port, scenario)
	profileDirectory := filepath.Join(t.TempDir(), "chrome-profile-"+scenario)
	timeoutContext, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	command := exec.CommandContext(timeoutContext, chromePath,
		"--headless=new",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-background-networking",
		"--user-data-dir="+profileDirectory,
		"--virtual-time-budget=9000",
		"--dump-dom",
		url,
	)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("headless browser dump failed for %s: %v\nstderr: %s", scenario, err, stderr.String())
	}
	if timeoutContext.Err() != nil {
		t.Fatalf("headless browser timed out for %s", scenario)
	}
	return stdout.String()
}

func writePlanModeHarnessFiles(t *testing.T, directory string) {
	t.Helper()
	for _, target := range []struct {
		path    string
		content []byte
	}{
		{filepath.Join(directory, "index.html"), []byte(planModeHarnessHTML(0))},
		{filepath.Join(directory, "modules", "plan_mode.js"), planModeModuleJS},
		{filepath.Join(directory, "modules", "a11y.js"), []byte(readPlanModeFile(t, a11yModulePath))},
		{filepath.Join(directory, "modules", "plan_mode_safe_markdown.js"), []byte(readPlanModeFile(t, planModeMarkdownPath))},
		{filepath.Join(directory, "modules", "state.js"), []byte(readPlanModeFile(t, "frontend/modules/state.js"))},
		{filepath.Join(directory, "styles", "plan_mode.css"), []byte(readPlanModeFile(t, planModeStylesheetPath))},
	} {
		if err := os.MkdirAll(filepath.Dir(target.path), 0o755); err != nil {
			t.Fatalf("create harness directory: %v", err)
		}
		if err := os.WriteFile(target.path, target.content, 0o600); err != nil {
			t.Fatalf("write harness file %s: %v", target.path, err)
		}
	}
}

func assertPlanModeHarness(t *testing.T, dom string, scenario string) {
	t.Helper()
	if !strings.Contains(dom, `id="plan-mode-modal"`) {
		t.Fatalf("%s: the plan-review modal was not rendered; DOM head:\n%s", scenario, domHead(dom))
	}
	if !strings.Contains(dom, "SICHERHEITSPLAN") {
		t.Fatalf("%s: the plan markdown heading was not rendered", scenario)
	}
	if !strings.Contains(dom, "Erster Schritt") || !strings.Contains(dom, "Zweiter Schritt") {
		t.Fatalf("%s: plan list items were not rendered", scenario)
	}
	if !strings.Contains(dom, "data-xss-elements=\"0\"") {
		t.Fatalf("%s: hostile plan markup created DOM elements", scenario)
	}
	planBodyText := extractDomAttribute(dom, "data-plan-text")
	if !strings.Contains(planBodyText, "&lt;img") && !strings.Contains(planBodyText, "<img") {
		t.Fatalf("%s: hostile img markup was not rendered as literal text in the plan body (text=%q body=%s)", scenario, planBodyText, extractDomTag(dom, "body"))
	}
	if !strings.Contains(planBodyText, "&lt;script") && !strings.Contains(planBodyText, "<script") {
		t.Fatalf("%s: hostile script markup was not rendered as literal text in the plan body (text=%q)", scenario, planBodyText)
	}
	if !strings.Contains(dom, "data-harness-errors=\"[]\"") && !strings.Contains(dom, "data-harness-errors=\"\"") {
		t.Fatalf("%s: the page recorded a runtime error: %s", scenario, domHead(dom))
	}
	switch scenario {
	case "approve":
		if !strings.Contains(dom, "data-approve-calls=\"1\"") {
			t.Fatalf("approve: the approve API was not called exactly once")
		}
		if !strings.Contains(dom, "data-reject-calls=\"0\"") {
			t.Fatalf("approve: the reject API was called")
		}
		if !strings.Contains(dom, "data-plan-status=\"FREIGEGEBEN\"") {
			t.Fatalf("approve: the approved status is not visible in the card")
		}
	case "reject":
		if !strings.Contains(dom, "data-reject-calls=\"1\"") {
			t.Fatalf("reject: the reject API was not called exactly once")
		}
		if !strings.Contains(dom, "data-approve-calls=\"0\"") {
			t.Fatalf("reject: the approve API was called")
		}
		if !strings.Contains(dom, "data-plan-status=\"ABGELEHNT\"") {
			t.Fatalf("reject: the rejected status is not visible in the card")
		}
		if !strings.Contains(extractDomAttribute(dom, "data-reject-body"), "konkretisieren") {
			t.Fatalf("reject: the operator reason did not reach the API (body=%q)", extractDomAttribute(dom, "data-reject-body"))
		}
	}
}

func extractDomAttribute(dom, name string) string {
	needle := name + `="`
	start := strings.Index(dom, needle)
	if start < 0 {
		return ""
	}
	start += len(needle)
	end := strings.Index(dom[start:], `"`)
	if end < 0 {
		return ""
	}
	return dom[start : start+end]
}

func extractDomTag(dom, tag string) string {
	start := strings.Index(dom, "<"+tag)
	if start < 0 {
		return ""
	}
	end := strings.Index(dom[start:], ">")
	if end < 0 {
		return ""
	}
	return dom[start : start+end+1]
}

func domHead(dom string) string {
	if len(dom) > 2000 {
		return dom[:2000]
	}
	return dom
}

func TestPlanModeRenderedDomApproveAndReject(t *testing.T) {
	pythonPath := planModePythonPath(t)
	chromePath := planModeChromePath(t)
	directory := t.TempDir()
	writePlanModeHarnessFiles(t, directory)
	port, stopServer := startPlanModeServer(t, directory, pythonPath)
	defer stopServer()

	approveDOM := runPlanModeHarness(t, port, chromePath, "approve")
	assertPlanModeHarness(t, approveDOM, "approve")
	rejectDOM := runPlanModeHarness(t, port, chromePath, "reject")
	assertPlanModeHarness(t, rejectDOM, "reject")
}
