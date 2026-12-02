// STATUS: DIAMANT VGT SUPREME
package main

// LOCK RECURSION INVARIANT
//
// Go's sync.RWMutex documents that a goroutine holding the read lock must not
// expect to acquire it again: a writer blocked between the two acquisitions also
// blocks the second one, which the first never releases. The result is a deadlock
// that needs no unusual timing — only one writer arriving at the wrong moment.
//
// A real instance was found in the Sphere object store: Search took the read lock
// and then called List, which took it again. That deadlocked the entire store
// permanently, reachable from the UI search box and from the agent's own tool. It
// is reproduced by TestSearchWithEmptyQueryDoesNotDeadlock.
//
// This analysis walks every method that acquires a lock and reports the ones that
// call another locking method of the same receiver before releasing it. It is
// position-based rather than flow-based: a call that appears after an explicit
// unlock is not reported, which keeps the common "lock, read, unlock, then call a
// helper" shape quiet.
//
// TestLockRecursionScannerDetectsTheKnownDefect runs the analysis against the
// exact code that deadlocked the store, so a silent scan cannot be mistaken for a
// clean one.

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

type lockInfo struct {
	takesRead  bool
	takesWrite bool
}

type sameTypeCall struct {
	method string
	line   int
	// position is where the call appears; the call is only nested when a lock was
	// acquired before it and no unlock happened in between.
	position     token.Pos
	lastLockAt   token.Pos
	lastUnlockAt token.Pos
}

type methodLocks struct {
	// locks records how each method acquires the mutex.
	locks map[string]lockInfo
	// calls records the same-receiver method calls with the position of the last
	// unlock that precedes them, so a call outside the critical section is quiet.
	calls map[string][]sameTypeCall
}

func newMethodLocks() *methodLocks {
	return &methodLocks{locks: map[string]lockInfo{}, calls: map[string][]sameTypeCall{}}
}

// TestNoMethodReacquiresItsOwnLock is the invariant.
func TestNoMethodReacquiresItsOwnLock(t *testing.T) {
	sources := collectLockSources(t, moduleRoot(t))
	if len(sources) < 20 {
		t.Fatalf("the scan covered only %d receiver groups; it is broken", len(sources))
	}
	violations, checked := analyzeLockRecursion(sources)
	sort.Strings(violations)
	for _, violation := range violations {
		t.Errorf("%s\nA second acquisition of the same lock deadlocks when a writer is queued. "+
			"Extract an unlocked helper and call that instead.", violation)
	}
	t.Logf("lock recursion scan: %d receiver groups, %d nested acquisition sites", len(sources), checked)
}

// TestLockRecursionScannerDetectsTheKnownDefect proves the scan can see what it
// looks for. A scanner reporting zero findings is worthless unless it is shown to
// detect a real instance.
func TestLockRecursionScannerDetectsTheKnownDefect(t *testing.T) {
	const broken = `package sample

import "sync"

type Store struct {
	mu      sync.RWMutex
	objects map[string]string
}

func (s *Store) List() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.objects))
	for _, v := range s.objects {
		out = append(out, v)
	}
	return out
}

func (s *Store) Search(query string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if query == "" {
		return s.List()
	}
	return nil
}
`
	const repaired = `package sample

import "sync"

type Store struct {
	mu      sync.RWMutex
	objects map[string]string
}

func (s *Store) listLocked() []string {
	out := make([]string, 0, len(s.objects))
	for _, v := range s.objects {
		out = append(out, v)
	}
	return out
}

func (s *Store) List() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listLocked()
}

func (s *Store) Search(query string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if query == "" {
		return s.listLocked()
	}
	return nil
}
`
	// A call made after an explicit unlock is not nested and must stay quiet.
	const unlockedBeforeCall = `package sample

import "sync"

type Store struct {
	mu      sync.RWMutex
	objects map[string]string
}

func (s *Store) snapshot() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return nil
}

func (s *Store) Report() []string {
	s.mu.RLock()
	count := len(s.objects)
	s.mu.RUnlock()
	_ = count
	return s.snapshot()
}
`
	cases := []struct {
		name        string
		source      string
		wantFinding bool
	}{
		{"the defect that deadlocked the Sphere store", broken, true},
		{"the same code with an unlocked helper", repaired, false},
		{"a call made after the lock was released", unlockedBeforeCall, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			sources := parseLockSources(t, map[string]string{"sample.go": testCase.source})
			violations, _ := analyzeLockRecursion(sources)
			if testCase.wantFinding && len(violations) == 0 {
				t.Fatal("the scanner did not detect a known recursive lock acquisition")
			}
			if !testCase.wantFinding && len(violations) != 0 {
				t.Fatalf("the scanner reported a clean pattern as recursive: %v", violations)
			}
		})
	}
}

// analyzeLockRecursion reports every same-receiver method call that acquires a
// lock the caller still holds. It also returns how many nested acquisition sites
// it examined, so a silent scan is distinguishable from a broken one.
func analyzeLockRecursion(sources map[string]*methodLocks) ([]string, int) {
	violations := make([]string, 0, 8)
	checked := 0
	for key, info := range sources {
		for method, callSites := range info.calls {
			outer, locksOuter := info.locks[method]
			if !locksOuter {
				continue
			}
			for _, call := range callSites {
				// A lock must have been acquired before the call, and not released
				// again: a call made before any acquisition is not nested, and a
				// call after an explicit unlock is outside the critical section.
				if !call.lastLockAt.IsValid() || call.lastLockAt > call.position {
					continue
				}
				if call.lastUnlockAt.IsValid() && call.lastUnlockAt > call.lastLockAt {
					continue
				}
				inner, locksInner := info.locks[call.method]
				if !locksInner {
					continue
				}
				checked++
				// A read lock followed by any acquisition is the deadlock case.
				if outer.takesRead || inner.takesRead {
					violations = append(violations, key+" : "+method+" calls "+call.method+
						" while holding its own lock (line "+itoa(call.line)+")")
				}
			}
		}
	}
	return violations, checked
}

func collectLockSources(t *testing.T, root string) map[string]*methodLocks {
	t.Helper()
	sources := map[string]*methodLocks{}
	walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			switch entry.Name() {
			case "vendor", "node_modules", ".git", "frontend", "build", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			relative = path
		}
		for key, info := range parseLockSources(t, map[string]string{filepath.ToSlash(relative): string(content)}) {
			sources[key] = info
		}
		return nil
	})
	if walkErr != nil {
		t.Fatalf("lock recursion scan failed: %v", walkErr)
	}
	return sources
}

func parseLockSources(t *testing.T, files map[string]string) map[string]*methodLocks {
	t.Helper()
	result := map[string]*methodLocks{}
	for name, content := range files {
		fileSet := token.NewFileSet()
		parsed, parseErr := parser.ParseFile(fileSet, name, content, 0)
		if parseErr != nil {
			t.Fatalf("cannot parse %s: %v", name, parseErr)
		}
		for _, declaration := range parsed.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv == nil || len(function.Recv.List) == 0 || function.Body == nil {
				continue
			}
			receiverType := receiverName(function.Recv.List[0].Type)
			if receiverType == "" || len(function.Recv.List[0].Names) == 0 {
				continue
			}
			// The receiver TYPE keys the method set; the receiver VARIABLE is what
			// a same-receiver call is written against. Comparing the type name
			// against the variable name matches nothing at all, which is how a
			// scan can report a clean module while being entirely blind.
			receiverVar := function.Recv.List[0].Names[0].Name
			if receiverVar == "" {
				continue
			}
			key := name + ":" + receiverType
			info, exists := result[key]
			if !exists {
				info = newMethodLocks()
				result[key] = info
			}
			methodName := function.Name.Name
			// A deferred unlock runs at function exit, not where it is written.
			// Treating its lexical position as the end of the critical section
			// made the scan blind to the `defer s.mu.RUnlock()` idiom — which is
			// the dominant shape in this codebase, and exactly how the Sphere
			// store deadlocked.
			deferred := map[token.Pos]bool{}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				statement, isDefer := node.(*ast.DeferStmt)
				if !isDefer {
					return true
				}
				if call, isCall := statement.Call.Fun.(*ast.SelectorExpr); isCall {
					if baseIdentifier(call.X) == receiverVar {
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
				selector, isSelector := call.Fun.(*ast.SelectorExpr)
				if !isSelector {
					return true
				}
				// A lock is taken through a field: `s.mu.RLock()`. The selector's
				// base is therefore `s.mu`, not `s` — matching only a bare
				// identifier made the scan blind to every lock in the module.
				if baseIdentifier(selector.X) == receiverVar {
					switch selector.Sel.Name {
					case "Lock":
						info.locks[methodName] = lockInfo{takesRead: info.locks[methodName].takesRead, takesWrite: true}
						lastLock = call.Pos()
						return true
					case "RLock":
						info.locks[methodName] = lockInfo{takesRead: true, takesWrite: info.locks[methodName].takesWrite}
						lastLock = call.Pos()
						return true
					case "Unlock", "RUnlock":
						if deferred[call.Pos()] {
							// Still held for the whole body.
							return true
						}
						lastUnlock = call.Pos()
						return true
					}
				}
				// A same-receiver method call is written directly against the
				// receiver variable. Requiring that exact shape keeps
				// `s.store.Get()` from being mistaken for a call on `s`.
				identifier, isIdent := selector.X.(*ast.Ident)
				if !isIdent || identifier.Name != receiverVar {
					return true
				}
				calls = append(calls, sameTypeCall{
					method:       selector.Sel.Name,
					line:         fileSet.Position(call.Pos()).Line,
					position:     call.Pos(),
					lastLockAt:   lastLock,
					lastUnlockAt: lastUnlock,
				})
				return true
			})
			info.calls[methodName] = append(info.calls[methodName], calls...)
		}
	}
	return result
}

// baseIdentifier returns the identifier an expression is rooted at, so `s.mu`
// and `s` both resolve to the receiver variable.
func baseIdentifier(expression ast.Expr) string {
	switch typed := expression.(type) {
	case *ast.Ident:
		return typed.Name
	case *ast.SelectorExpr:
		return baseIdentifier(typed.X)
	case *ast.IndexExpr:
		return baseIdentifier(typed.X)
	default:
		return ""
	}
}

// receiverName renders the receiver type, stripping a pointer and any type
// parameters so methods on T and *T share one key.
func receiverName(expression ast.Expr) string {
	switch typed := expression.(type) {
	case *ast.StarExpr:
		return receiverName(typed.X)
	case *ast.Ident:
		return typed.Name
	case *ast.IndexExpr:
		return receiverName(typed.X)
	case *ast.IndexListExpr:
		return receiverName(typed.X)
	default:
		return ""
	}
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}
	return digits
}
