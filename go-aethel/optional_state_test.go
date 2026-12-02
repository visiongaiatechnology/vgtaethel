// STATUS: DIAMANT VGT SUPREME
package main

// OPTIONAL RUNTIME STATE
//
// Several packages carry a package-level `state` pointer that is wired during boot
// through an InitState function. The pointer is optional: a runtime that never
// initialised a subsystem still serves requests and still runs tools.
//
// Round 18 found the cost of getting this wrong. `skills.state` was dereferenced
// unguarded from three write-tool call sites while thirteen others checked it, so a
// successful file write was discarded by a panic in the diff-panel callback — the
// operator's "the agent simply aborts while writing".
//
// This scan generalises the check. It reports an exported function that dereferences
// its package's optional state without testing it for nil first, because an exported
// function is reachable from a handler, a tool or another package that cannot know
// whether initialisation happened.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// optionalStatePackages are the packages that expose an optional package-level state.
// Each is scanned for unguarded use from its exported surface.
var optionalStatePackages = []string{
	"agent", "osint", "personal", "security", "skills", "system", "voice",
}

// optionalStateAllowlist names exported functions that may dereference their optional
// state unguarded, each with the reason. It is empty: every such use is fixed.
var optionalStateAllowlist = map[string]string{}

type stateUse struct {
	file      string
	function  string
	line      int
	guarded   bool
	exported  bool
	viaMethod bool
}

// scanOptionalState reports every use of a package-level `state` in one package.
func scanOptionalState(t *testing.T, root, packageName string) []stateUse {
	t.Helper()
	directory := filepath.Join(root, packageName)
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil
	}
	uses := []stateUse{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fileSet := token.NewFileSet()
		path := filepath.Join(directory, name)
		parsed, parseErr := parser.ParseFile(fileSet, path, nil, 0)
		if parseErr != nil {
			continue
		}
		// Only packages that actually declare an optional state pointer.
		declares := false
		for _, declaration := range parsed.Decls {
			general, isGeneral := declaration.(*ast.GenDecl)
			if !isGeneral || general.Tok != token.VAR {
				continue
			}
			for _, spec := range general.Specs {
				value, isValue := spec.(*ast.ValueSpec)
				if !isValue {
					continue
				}
				for _, identifier := range value.Names {
					if identifier.Name == "state" {
						declares = true
					}
				}
			}
		}
		if !declares {
			continue
		}
		for _, declaration := range parsed.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			guarded := false
			usesState := false
			positions := []int{}
			viaMethod := function.Recv != nil

			// The initialiser assigns state and then fills its fields. Those writes
			// are provably safe because the pointer was just created, so a function
			// that assigns state counts as guarded for its own uses.
			ast.Inspect(function.Body, func(node ast.Node) bool {
				assignment, isAssignment := node.(*ast.AssignStmt)
				if !isAssignment {
					return true
				}
				for index, target := range assignment.Lhs {
					identifier, isIdent := target.(*ast.Ident)
					if !isIdent || identifier.Name != "state" {
						continue
					}
					if index < len(assignment.Rhs) {
						if right, isNil := assignment.Rhs[index].(*ast.Ident); !isNil || right.Name != "nil" {
							guarded = true
						}
					}
				}
				return true
			})

			ast.Inspect(function.Body, func(node ast.Node) bool {
				binary, isBinary := node.(*ast.BinaryExpr)
				if isBinary {
					if left, isIdent := binary.X.(*ast.Ident); isIdent && left.Name == "state" {
						if right, isNil := binary.Y.(*ast.Ident); isNil && right.Name == "nil" {
							guarded = true
						}
					}
					return true
				}
				selector, isSelector := node.(*ast.SelectorExpr)
				if !isSelector {
					return true
				}
				identifier, isIdent := selector.X.(*ast.Ident)
				if !isIdent || identifier.Name != "state" {
					return true
				}
				usesState = true
				positions = append(positions, fileSet.Position(selector.Pos()).Line)
				return true
			})
			if !usesState {
				continue
			}
			for _, line := range positions {
				uses = append(uses, stateUse{
					file:      name,
					function:  function.Name.Name,
					line:      line,
					guarded:   guarded,
					exported:  function.Name.IsExported(),
					viaMethod: viaMethod,
				})
			}
		}
	}
	return uses
}

// TestExportedFunctionsGuardTheOptionalState is the invariant.
func TestExportedFunctionsGuardTheOptionalState(t *testing.T) {
	root := moduleRoot(t)
	total, guarded := 0, 0
	unguardedByPackage := map[string][]string{}
	for _, packageName := range optionalStatePackages {
		for _, use := range scanOptionalState(t, root, packageName) {
			total++
			if use.guarded {
				guarded++
				continue
			}
			if !use.exported {
				continue
			}
			key := packageName + "." + use.function
			unguardedByPackage[packageName] = append(unguardedByPackage[packageName],
				key)
		}
	}
	if total == 0 {
		t.Fatal("the scan found no use of an optional package state; it is broken")
	}
	packages := make([]string, 0, len(unguardedByPackage))
	for name := range unguardedByPackage {
		packages = append(packages, name)
	}
	sort.Strings(packages)
	for _, name := range packages {
		entries := unguardedByPackage[name]
		sort.Strings(entries)
		unique := entries[:0]
		for _, entry := range entries {
			if len(unique) == 0 || unique[len(unique)-1] != entry {
				unique = append(unique, entry)
			}
		}
		reportable := make([]string, 0, len(unique))
		for _, entry := range unique {
			if _, allowed := optionalStateAllowlist[name+":"+entry]; allowed {
				continue
			}
			reportable = append(reportable, entry)
		}
		if len(reportable) == 0 {
			continue
		}
		t.Errorf("%s: %d exported functions dereference the optional state without testing it for nil:%s\n"+
			"An uninitialised subsystem must fail closed, not panic on the request or tool path.",
			name, len(reportable), "\n  "+strings.Join(reportable, "\n  "))
	}
	t.Logf("optional-state scan: %d uses, %d in guarded functions, %d packages with unguarded exported use",
		total, guarded, len(packages))
}

// TestTheScanDetectsTheRound18Defect proves the check sees the shape that threw away
// a successful file write.
func TestTheScanDetectsTheRound18Defect(t *testing.T) {
	const broken = `package sample

type runtimeState struct {
	RecordFileChange func(path string, added, removed int)
}

var state *runtimeState

func recordFileChange(path string, added, removed int) {
	state.RecordFileChange(path, added, removed)
}

func Guarded(path string) {
	if state == nil || state.RecordFileChange == nil {
		return
	}
	state.RecordFileChange(path, 1, 2)
}
`
	const directory = "samplepkg"
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, directory), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, directory, "context.go"), []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	uses := scanOptionalState(t, root, directory)
	if len(uses) == 0 {
		t.Fatal("the scan found no use of the package state at all")
	}
	unguarded := 0
	for _, use := range uses {
		if !use.guarded {
			unguarded++
		}
	}
	if unguarded == 0 {
		t.Fatal("the scan did not detect the unguarded recordFileChange shape")
	}
	guardedSeen := false
	for _, use := range uses {
		if use.guarded && use.function == "Guarded" {
			guardedSeen = true
		}
	}
	if !guardedSeen {
		t.Error("the scan did not recognise the guarded function as guarded")
	}
}
