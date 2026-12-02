// STATUS: DIAMANT VGT SUPREME
package main

// TESTS MUST NOT REGISTER TOOLS THAT REACH THE OPERATING SYSTEM
//
// This is the invariant behind three separate incidents, each found the hard way:
//
//   - a tool-contract sweep executed all 91 tools and opened eight ChatGPT windows,
//     because skills/agent_handoff.go fell through to `cmd /c start https://chatgpt.com`
//   - an agent test registered the real GUIControlSkill and asked it to press "alt+f4"
//   - two run-engine tests registered the real WebBrowserSkill to test the approval gate
//
// Registering a tool makes it reachable by the run engine, which means the only thing
// standing between a test and the operator's desktop is the policy verdict at that
// moment. A unit test that calls Execute directly on a deliberately refused payload is a
// different matter and stays allowed: the payload is chosen to be blocked, and the test
// asserts the refusal.
//
// The check reads code, not risk labels. A tool that launches a process is identified by
// what it does, because a label can be wrong and has been.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// osReachingToolTypes are the tool implementations that can reach the operating system
// by launching a process, driving the desktop, or capturing the screen.
var osReachingToolTypes = []string{
	"ExternalAgentHandoffSkill",
	"GUIControlSkill",
	"GUIWindowControlSkill",
	"MediaControlSkill",
	"WebBrowserSkill",
	"YouTubeControlSkill",
	"ExecuteCommandSkill",
}

// registeredToolDoubleAllowlist names tests that may register an OS-reaching tool, each
// with the reason. It is empty: a double carries the same tool name and cannot reach
// anything, so there is no case that needs the real one.
var registeredToolDoubleAllowlist = map[string]string{}

type dangerousRegistration struct {
	file   string
	line   int
	skill  string
	caller string
}

// scanDangerousRegistrations finds Register calls that pass an OS-reaching tool type.
func scanDangerousRegistrations(t *testing.T, root string) []dangerousRegistration {
	t.Helper()
	findings := []dangerousRegistration{}
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		name := info.Name()
		if !strings.HasSuffix(name, "_test.go") || strings.Contains(path, string(filepath.Separator)+"vendor"+string(filepath.Separator)) {
			return nil
		}
		fileSet := token.NewFileSet()
		parsed, parseErr := parser.ParseFile(fileSet, path, nil, 0)
		if parseErr != nil {
			return nil
		}
		relative, _ := filepath.Rel(root, path)
		for _, declaration := range parsed.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || function.Body == nil {
				continue
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, isCall := node.(*ast.CallExpr)
				if !isCall {
					return true
				}
				selector, isSelector := call.Fun.(*ast.SelectorExpr)
				if !isSelector || selector.Sel.Name != "Register" {
					return true
				}
				for _, argument := range call.Args {
					// The argument is &skills.Type{}, possibly wrapped in a call.
					inspected := argument
					if unary, isUnary := inspected.(*ast.UnaryExpr); isUnary {
						inspected = unary.X
					}
					if composite, isComposite := inspected.(*ast.CompositeLit); isComposite {
						if qualified, isQualified := composite.Type.(*ast.SelectorExpr); isQualified {
							for _, dangerous := range osReachingToolTypes {
								if qualified.Sel.Name == dangerous {
									findings = append(findings, dangerousRegistration{
										file:   relative,
										line:   fileSet.Position(call.Pos()).Line,
										skill:  dangerous,
										caller: function.Name.Name,
									})
								}
							}
						}
					}
				}
				return true
			})
		}
		return nil
	})
	return findings
}

// TestNoTestRegistersAnOSReachingTool is the invariant.
func TestNoTestRegistersAnOSReachingTool(t *testing.T) {
	findings := scanDangerousRegistrations(t, moduleRoot(t))
	if len(findings) == 0 {
		t.Log("no test registers an OS-reaching tool")
		return
	}
	sort.Slice(findings, func(left, right int) bool {
		if findings[left].file != findings[right].file {
			return findings[left].file < findings[right].file
		}
		return findings[left].line < findings[right].line
	})
	for _, finding := range findings {
		if _, allowed := registeredToolDoubleAllowlist[finding.caller]; allowed {
			continue
		}
		t.Errorf("%s:%d registers %s in %s\n"+
			"Registering it makes the run engine able to execute it. Use an inert double with the\n"+
			"same tool name: the policy classifies by name and arguments, so the double is treated\n"+
			"identically and reaches nothing.",
			finding.file, finding.line, finding.skill, finding.caller)
	}
}

// TestTheRegistrationScanFindsTheKnownPattern proves the scan sees the shape it exists
// for, including the qualified-type form the real defects used.
func TestTheRegistrationScanFindsTheKnownPattern(t *testing.T) {
	root := t.TempDir()
	const source = `package sample

import "go-aethel/skills"

func TestSomething(t *testing.T) {
	registry := skills.NewSkillRegistry()
	registry.Register(&skills.WebBrowserSkill{})
	registry.Register(&skills.GUIControlSkill{})
	registry.Register(inertDouble())
}
`
	if err := os.WriteFile(filepath.Join(root, "sample_test.go"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	findings := scanDangerousRegistrations(t, root)
	if len(findings) != 2 {
		t.Fatalf("the scan found %d dangerous registrations, want 2: %+v", len(findings), findings)
	}
	seen := map[string]bool{}
	for _, finding := range findings {
		seen[finding.skill] = true
	}
	for _, expected := range []string{"WebBrowserSkill", "GUIControlSkill"} {
		if !seen[expected] {
			t.Errorf("the scan missed %s", expected)
		}
	}
	// A non-registration must not be reported.
	if seen["inertDouble"] {
		t.Error("the scan reported a call that is not a registration of a real tool")
	}
}

// TestTheDangerousToolListStaysHonest checks that every name in the list is a real tool
// implementation, so a rename cannot silently empty the scan.
func TestTheDangerousToolListStaysHonest(t *testing.T) {
	root := moduleRoot(t)
	source := strings.Builder{}
	_ = filepath.Walk(filepath.Join(root, "skills"), func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || !strings.HasSuffix(path, ".go") ||
			strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr == nil {
			source.Write(content)
		}
		return nil
	})
	text := source.String()
	if len(text) == 0 {
		t.Fatal("the skills package could not be read, so this check is meaningless")
	}
	for _, dangerous := range osReachingToolTypes {
		if !regexp.MustCompile(`func \(\w+ \*` + dangerous + `\)`).MatchString(text) {
			t.Errorf("%s is listed as OS-reaching but no longer exists in the skills package; "+
				"the scan would silently stop covering it", dangerous)
		}
	}
}
