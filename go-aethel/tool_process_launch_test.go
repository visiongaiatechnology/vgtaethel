// STATUS: DIAMANT VGT SUPREME
package main

// PROCESS-LAUNCHING TOOL SCAN
//
// A tool whose Execute reaches exec.Command can start a browser, a shell or an
// application on the operator's machine. That is not a risk level, it is a
// capability, and the two are independent: agent_handoff is declared RiskModerate
// and opens https://chatgpt.com through `cmd /c start`.
//
// This scan parses every skill implementation and reports the ones whose methods can
// launch a process. The tool-contract sweep uses it as a hard exclusion alongside the
// read-only capability check, so a tool can never be executed by a test just because
// someone classified it as safe.
//
// It exists because of a real incident: the first version of that sweep executed all
// 91 tools with hostile input, and agent_handoff falls through to its `default`
// branch when agent_name is empty — which opened eight ChatGPT windows on the
// operator's desktop. Classifying risk by intent does not bound what a tool does.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// processLaunchQualified are the package-qualified calls that can start a program.
var processLaunchQualified = map[string]bool{
	"exec.Command":        true,
	"exec.CommandContext": true,
	"os.StartProcess":     true,
}

// processLaunchBareMethod are method names that start a program on their own. They
// are matched regardless of qualifier because `cmd.Start()` is unambiguous here.
var processLaunchBareMethod = map[string]bool{
	"StartProcess": true,
}

// processLaunchTextMarkers are the shell constructs that start a program even when
// no exec call is visible in the same file.
var processLaunchTextMarkers = []string{
	`"/c", "start"`,
	"url.dll,FileProtocolHandler",
	"cmd.exe",
	"powershell",
	"SendKeys",
}

// processLaunchingToolTypes returns every skill type whose methods can start a
// process, either through a launch call or through a shell construct.
func processLaunchingToolTypes(t *testing.T) map[string]bool {
	t.Helper()
	directory := filepath.Join(moduleRoot(t), "skills")
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("the skills package is unreadable: %v", err)
	}
	launchers := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			continue
		}
		fileSet := token.NewFileSet()
		parsed, parseErr := parser.ParseFile(fileSet, path, content, 0)
		if parseErr != nil {
			continue
		}
		for _, declaration := range parsed.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil || function.Recv == nil || len(function.Recv.List) == 0 {
				continue
			}
			receiver := receiverTypeName(function.Recv.List[0].Type)
			if receiver == "" {
				continue
			}
			start, end := fileSet.Position(function.Pos()).Offset, fileSet.Position(function.End()).Offset
			if start < 0 || end > len(content) || start >= end {
				continue
			}
			body := string(content[start:end])
			if bodyLaunchesProcess(function.Body, body) {
				launchers[receiver] = true
			}
		}
	}
	return launchers
}

func bodyLaunchesProcess(body *ast.BlockStmt, source string) bool {
	launches := false
	ast.Inspect(body, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		selector, isSelector := call.Fun.(*ast.SelectorExpr)
		if !isSelector {
			return true
		}
		if processLaunchBareMethod[selector.Sel.Name] {
			launches = true
			return false
		}
		if qualifier, isIdent := selector.X.(*ast.Ident); isIdent {
			if processLaunchQualified[qualifier.Name+"."+selector.Sel.Name] {
				launches = true
				return false
			}
		}
		return true
	})
	if launches {
		return true
	}
	for _, marker := range processLaunchTextMarkers {
		if strings.Contains(source, marker) {
			return true
		}
	}
	return false
}

func receiverTypeName(expression ast.Expr) string {
	switch typed := expression.(type) {
	case *ast.StarExpr:
		return receiverTypeName(typed.X)
	case *ast.Ident:
		return typed.Name
	case *ast.IndexExpr:
		return receiverTypeName(typed.X)
	default:
		return ""
	}
}

// TestProcessLaunchingToolsAreIdentified proves the scan sees what it looks for,
// using the two tools that actually opened windows on the operator's desktop.
func TestProcessLaunchingToolsAreIdentified(t *testing.T) {
	launchers := processLaunchingToolTypes(t)
	if len(launchers) == 0 {
		t.Fatal("the scan found no process-launching tool at all; it is broken")
	}
	for _, required := range []string{
		"ExternalAgentHandoffSkill", // cmd /c start https://chatgpt.com — eight windows
		"YouTubeControlSkill",       // rundll32 url.dll,FileProtocolHandler
	} {
		if !launchers[required] {
			t.Errorf("%s launches a process but the scan did not report it", required)
		}
	}
	names := make([]string, 0, len(launchers))
	for name := range launchers {
		names = append(names, name)
	}
	sort.Strings(names)
	t.Logf("process-launching tool types (%d): %s", len(names), strings.Join(names, ", "))
}

// TestExecutableToolsAreNotProcessLaunchers is the boundary the incident proved is
// necessary. It does not trust the risk classification; it checks the implementation.
func TestExecutableToolsAreNotProcessLaunchers(t *testing.T) {
	registry := composedRegistry(t)
	guard := newSecurityGuardForContract()
	launchers := processLaunchingToolTypes(t)
	confirmed := 0
	withheldLaunchers := 0
	for _, name := range registeredToolNames(t) {
		skill, exists := registry.Get(name)
		if !exists {
			continue
		}
		typeName := concreteTypeName(skill)
		if launchers[typeName] {
			if executableTool(name, skill, guard) {
				t.Errorf("%s is executable by the sweep but %s can launch a process", name, typeName)
				continue
			}
			withheldLaunchers++
			continue
		}
		if executableTool(name, skill, guard) {
			confirmed++
		}
	}
	if confirmed == 0 {
		t.Fatal("no executable tool was confirmed process-free; the boundary checked nothing")
	}
	if withheldLaunchers == 0 {
		t.Fatal("no process-launching tool was withheld; the boundary is not doing its job")
	}
	t.Logf("boundary: %d executable tools confirmed process-free, %d process launchers withheld",
		confirmed, withheldLaunchers)
}

// concreteTypeName renders the concrete type behind an interface value.
func concreteTypeName(value interface{}) string {
	rendered := fmt.Sprintf("%T", value)
	rendered = strings.TrimPrefix(rendered, "*")
	if index := strings.LastIndex(rendered, "."); index >= 0 {
		rendered = rendered[index+1:]
	}
	return rendered
}
