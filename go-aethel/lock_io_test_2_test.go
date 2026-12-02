// STATUS: DIAMANT VGT SUPREME
package main

import (
	"go/ast"
	"go/token"
	"strings"
	"testing"
)

// calledKeys resolves the calls in a body to function keys.
//
// A call is attributed only when it is unambiguous: an unqualified call is a
// package-level function, and `recv.Method()` inside a method is a call on that
// method's own receiver. Anything else — a call on a local variable, a field, or
// a package — is left unresolved rather than guessed, because guessing by simple
// name is what made `time.Time.Add` resolve to `TaskEngine.Add`.
func calledKeys(body *ast.BlockStmt, receiverVar, receiverKey string) []string {
	receiverType := receiverKey
	if index := strings.Index(receiverKey, methodSeparator); index >= 0 {
		receiverType = receiverKey[:index]
	}
	keys := []string{}
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch typed := call.Fun.(type) {
		case *ast.Ident:
			keys = append(keys, typed.Name)
		case *ast.SelectorExpr:
			identifier, isIdent := typed.X.(*ast.Ident)
			if isIdent && receiverVar != "" && identifier.Name == receiverVar {
				keys = append(keys, receiverType+methodSeparator+typed.Sel.Name)
				return true
			}
			keys = append(keys, unresolvedCall)
		default:
			keys = append(keys, unresolvedCall)
		}
		return true
	})
	return keys
}

// mutexField returns the field name a lock is taken on, so `s.mu.Lock()` and
// `s.persistMu.Lock()` can be told apart.
func mutexField(expression ast.Expr) string {
	selector, ok := expression.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	return selector.Sel.Name
}

// functionPerformsIO reports whether a body calls a disk-touching function.
func functionPerformsIO(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isDiskCall(call) {
			found = true
			return false
		}
		return true
	})
	return found
}

// isDiskCall recognizes a call that touches the disk. Bare method names are not
// enough — `Create`, `Open`, `Remove`, `Save` and `Add` are ordinary method names
// here — so a call counts only when it is qualified by an I/O package, or when it
// is an fsync, which has no other meaning.
func isDiskCall(call *ast.CallExpr) bool {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if selector.Sel.Name == "Sync" {
		return true
	}
	qualifier, ok := selector.X.(*ast.Ident)
	if !ok {
		return false
	}
	return ioPackages[qualifier.Name] && ioMethodsInPackage[selector.Sel.Name]
}

// lockRegionOf records how a method locks and the calls that happen while the lock
// is held.
func lockRegionOf(fileSet *token.FileSet, function *ast.FuncDecl, receiverVar string) *methodLocks {
	info := newMethodLocks()
	key := receiverName(function.Recv.List[0].Type) + methodSeparator + function.Name.Name

	// A deferred unlock runs at function exit, not where it is written.
	deferred := map[token.Pos]bool{}
	ast.Inspect(function.Body, func(node ast.Node) bool {
		statement, isDefer := node.(*ast.DeferStmt)
		if !isDefer {
			return true
		}
		if selector, isSelector := statement.Call.Fun.(*ast.SelectorExpr); isSelector {
			if baseIdentifier(selector.X) == receiverVar && isUnlockName(selector.Sel.Name) {
				deferred[statement.Call.Pos()] = true
			}
		}
		return true
	})

	lastLock := token.NoPos
	lastUnlock := token.NoPos
	var calls []sameTypeCall
	ast.Inspect(function.Body, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		if selector, isSelector := call.Fun.(*ast.SelectorExpr); isSelector {
			if baseIdentifier(selector.X) == receiverVar {
				// A write-serialisation mutex exists to be held across the write, so
				// it is not a state lock. Reading the field name is what separates
				// `s.persistMu.Lock()` from `s.mu.Lock()`.
				if mutexField(selector.X) != "" && writeSerialisationMutexes[mutexField(selector.X)] {
					return true
				}
				switch selector.Sel.Name {
				case "Lock":
					info.locks[key] = lockInfo{takesWrite: true}
					lastLock = call.Pos()
					return true
				case "RLock":
					info.locks[key] = lockInfo{takesRead: true}
					lastLock = call.Pos()
					return true
				case "Unlock", "RUnlock":
					if !deferred[call.Pos()] {
						lastUnlock = call.Pos()
					}
					return true
				}
			}
		}
		lines := fileSet.Position(call.Pos()).Line
		switch typed := call.Fun.(type) {
		case *ast.Ident:
			calls = append(calls, sameTypeCall{method: typed.Name, line: lines, position: call.Pos(), lastLockAt: lastLock, lastUnlockAt: lastUnlock})
		case *ast.SelectorExpr:
			if identifier, isIdent := typed.X.(*ast.Ident); isIdent && identifier.Name == receiverVar {
				calls = append(calls, sameTypeCall{
					method:       receiverName(function.Recv.List[0].Type) + methodSeparator + typed.Sel.Name,
					line:         lines,
					position:     call.Pos(),
					lastLockAt:   lastLock,
					lastUnlockAt: lastUnlock,
				})
			}
		}
		return true
	})
	info.calls[key] = calls
	return info
}

func isUnlockName(name string) bool {
	return name == "Unlock" || name == "RUnlock"
}

// lockedIOFindings reports every call that reaches disk I/O while a lock acquired
// earlier in the same method is still held.
func lockedIOFindings(packageName string, analysis *packageAnalysis) []string {
	findings := []string{}
	for method, info := range analysis.methods {
		if _, locks := info.locks[method]; !locks {
			continue
		}
		key := packageName + ":" + method
		seen := map[string]bool{}
		for _, call := range info.calls[method] {
			if !call.lastLockAt.IsValid() || call.lastLockAt > call.position {
				continue
			}
			if call.lastUnlockAt.IsValid() && call.lastUnlockAt > call.lastLockAt {
				continue
			}
			if !analysis.reachesIO(call.method, 0) {
				continue
			}
			callee := call.method
			if index := strings.Index(callee, methodSeparator); index >= 0 {
				callee = callee[index+1:]
			}
			description := key + " calls " + callee + " (line " + itoa(call.line) + ")"
			if seen[description] {
				continue
			}
			seen[description] = true
			findings = append(findings, description)
		}
	}
	return findings
}

// declaredUnderLock reports whether a finding is covered by ioUnderLockDeclared.
// A finding reads `package:Type.Method calls helper (line N)`, so a declaration
// for `package:Type` covers every method of that type.
func declaredUnderLock(finding string) bool {
	for prefix := range ioUnderLockDeclared {
		if strings.HasPrefix(finding, prefix+".") || strings.HasPrefix(finding, prefix+":") {
			return true
		}
	}
	return false
}

func TestLockIODeclarationsCarryReasons(t *testing.T) {
	for name, reason := range ioUnderLockDeclared {
		if len(strings.TrimSpace(reason)) < 25 {
			t.Errorf("declaration for %q needs a substantive reason, got %q", name, reason)
		}
	}
}

// TestLockIODeclarationsAreNotStale keeps the list honest: an entry that no longer
// matches any finding must be removed, or it silently widens the allowance.
func TestLockIODeclarationsAreNotStale(t *testing.T) {
	findings, _, _ := scanPackagesForLockedIO(t, moduleRoot(t))
	for prefix := range ioUnderLockDeclared {
		matched := false
		for _, finding := range findings {
			if strings.HasPrefix(finding, prefix+".") || strings.HasPrefix(finding, prefix+":") {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("declaration %q matches no finding; remove it", prefix)
		}
	}
}
