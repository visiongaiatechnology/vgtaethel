// STATUS: DIAMANT VGT SUPREME
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go-aethel/security"
	"go-aethel/skills"
)

func TestMCPHelperProcess(t *testing.T) {
	if os.Getenv("GO_MCP_HELPER_PROCESS") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"test-mcp","version":"1.0"}}}`+"\n", string(req.ID))
		case "notifications/initialized":
		case "tools/list":
			fmt.Fprintf(os.Stdout, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"echo_note","description":"Echo test note","inputSchema":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}}]}}`+"\n", string(req.ID))
		case "tools/call":
			var callParams struct {
				Name      string                 `json:"name"`
				Arguments map[string]interface{} `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &callParams)
			txt := fmt.Sprintf("echo:%v", callParams.Arguments["text"])
			out, _ := json.Marshal(map[string]interface{}{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]interface{}{
					"content": []map[string]string{{"type": "text", "text": txt}},
				},
			})
			fmt.Fprintln(os.Stdout, string(out))
		}
	}
	os.Exit(0)
}

func TestValidateServerConfigRejectsShellInterpreters(t *testing.T) {
	_, err := ValidateServerConfig(ServerConfig{
		ID:      "bad-shell",
		Command: "powershell.exe",
		Enabled: true,
	})
	if err == nil {
		t.Fatal("expected shell interpreter command to be rejected")
	}
}

func TestMCPManagerHandshakeToolsCallAndPolicyGate(t *testing.T) {
	store := NewConfigStore(filepath.Join(t.TempDir(), "mcp_servers.json"))
	reg := skills.NewSkillRegistry()
	mgr := NewManager(store, reg)
	defer mgr.Close()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	statuses, err := mgr.UpsertAndSync(ctx, ServerConfig{
		ID:      "demo",
		Name:    "Demo Server",
		Command: exe,
		Args:    []string{"-test.run=TestMCPHelperProcess"},
		Env:     map[string]string{"GO_MCP_HELPER_PROCESS": "1"},
		Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertAndSync failed: %v", err)
	}
	if len(statuses) != 1 || !statuses[0].Connected || statuses[0].ToolCount != 1 {
		t.Fatalf("unexpected MCP statuses: %+v", statuses)
	}

	skill, ok := reg.Get("mcp_demo__echo_note")
	if !ok {
		t.Fatal("expected mcp_demo__echo_note to be registered in SkillRegistry")
	}
	if skill.RiskLevel() != security.RiskHigh {
		t.Fatalf("expected MCP tool risk level High, got %v", skill.RiskLevel())
	}

	// Verify SecurityGuard gates mcp_* tools under CapMCPExec at RiskHigh.
	guard := security.NewSecurityGuard()
	report := guard.Scan("mcp_demo__echo_note", `{"text":"hello"}`)
	if report.Capability != security.CapMCPExec || report.RiskLevel != security.RiskHigh {
		t.Fatalf("unexpected guard classification: %+v", report)
	}
	destructive := guard.Scan("mcp_demo__echo_note", `{"text":"rm -rf /tmp/x"}`)
	if destructive.RiskLevel != security.RiskForbidden {
		t.Fatalf("expected destructive payload to be RiskForbidden, got %v", destructive.RiskLevel)
	}

	out, err := skill.Execute(json.RawMessage(`{"text":"sovereign-v5"}`))
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if out != "echo:sovereign-v5" {
		t.Fatalf("unexpected tool output %q", out)
	}

	if _, err := mgr.DeleteAndSync("demo"); err != nil {
		t.Fatalf("DeleteAndSync failed: %v", err)
	}
	if _, stillPresent := reg.Get("mcp_demo__echo_note"); stillPresent {
		t.Fatal("expected MCP tool to be unregistered after DeleteAndSync")
	}
}
