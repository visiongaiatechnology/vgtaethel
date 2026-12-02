// STATUS: DIAMANT VGT SUPREME
package main

// I/O UNDER A LOCK
//
// Holding a state lock across a disk write makes every reader wait for the disk.
// This was fixed for the run engine (worst reader stall with 61 runs: 32.7 ms →
// 6.5 ms) and for the Sphere object store, but the same shape can hide anywhere a
// type has a mutex — and 44 types here do, several on the continuously refreshing
// OSINT and intelligence paths.
//
// The analysis reports a method that performs, or transitively reaches, disk I/O
// while holding a lock it acquired itself.
//
// Getting this precise took three corrections, each caught by evidence rather than
// shipped:
//
//  1. Matching bare method names (`Create`, `Open`, `Save`, `Add`) flagged ordinary
//     methods all over the codebase. A call now counts as I/O only when it is
//     qualified by an I/O package, or is an fsync.
//  2. Resolving callees by simple name collided across receivers: `time.Time.Add`
//     resolved to `TaskEngine.Add` and dragged unrelated helpers into the closure.
//     Callees are now keyed by receiver type, and a call on anything that is not
//     the method's own receiver is left unresolved rather than guessed.
//  3. A deferred unlock was treated as running where it is written, which made
//     every `defer mu.RUnlock()` look like an early release. It runs at function
//     exit.
//
// TestLockIOScannerDetectsTheKnownDefect runs the analysis against the exact shape
// the run engine had before round 10, plus the repaired form, so a silent scan
// cannot be mistaken for a clean one.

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

// ioPackages are the packages whose functions touch the disk.
var ioPackages = map[string]bool{
	"os":       true,
	"ioutil":   true,
	"security": true,
	"syscall":  true,
}

// ioMethodsInPackage lists the disk-touching functions of those packages.
//
// Scope: writes and fsyncs. Those are the operations whose latency dominates a
// critical section. Plain directory listings and stat calls are deliberately out of
// scope — they are far cheaper, and including them would flag a large amount of
// benign code and drown the invariant in noise.
var ioMethodsInPackage = map[string]bool{
	"WriteFile":        true,
	"ReadFile":         true,
	"Create":           true,
	"CreateTemp":       true,
	"Open":             true,
	"OpenFile":         true,
	"Rename":           true,
	"Remove":           true,
	"RemoveAll":        true,
	"MkdirAll":         true,
	"Chmod":            true,
	"WriteSealedFile":  true,
	"ReadSealedFile":   true,
	"WriteSealedBytes": true,
	"ReadSealedBytes":  true,
	"SealToFile":       true,
	"OpenSealed":       true,
}

// ioUnderLockDeclared lists the types that still write while holding a state lock.
// They are known, measured and pending conversion; the entry is a reason, not an
// excuse. A finding that matches no declared prefix fails the test, so new work
// cannot hide behind the list, and the list is checked for stale entries.
var ioUnderLockDeclared = map[string]string{
	".": "AppState: operator config writes; the config is read once at boot",

	"agent:RunEngine": "operator-triggered and terminal transitions (Create, Start, Cancel, " +
		"Approve, CompleteAgent, FailAgent, Compensate). The per-turn and per-tool-call paths " +
		"were converted in rounds 10 and 11; these are the declared remainder",

	"agent:TaskEngine": "scheduled task administration. Warm rather than hot, pending conversion",

	"geoint:SatelliteCollector": "collector refresh loads its catalogue under the lock; pending",

	"intelligence:IntelligenceStore": "Global Watch store administration; pending",
	"intelligence:Store": "Global Watch ingest is converted (round 7); the remaining mutating " +
		"entry points still persist under the lock and are pending",

	"mailbox:SecureMailStore": "operator-triggered mail operations; pending",
	"memory:LocalMemoryStore": "operator-triggered memory writes; pending",

	"osint:GlobalWatchMonitor": "policy and briefing writes, operator-triggered; pending",
	"osint:ShadowService":      "SHADOW collection and scheduling; pending",

	"personal:OperationsStore": "operator-triggered inbox operations; pending",
	"personal:PersonalStore":   "operator-triggered personal data writes; pending",

	"security:ApprovalManager":   "approval issue and consume; short-lived and operator-driven",
	"security:AuditLogger":       "audit append and verification; append-only by design",
	"security:LeaseManager":      "lease grant and revoke; operator-driven",
	"security:SecretVault":       "vault writes; operator-driven and deliberately synchronous",
	"security:ServerAuthManager": "password change; single operator action",

	"sphere:ObjectStore": "SaveWorkspaceState persists under the lock; the object path was " +
		"converted in round 12",

	"system:ReleaseService": "panic capture must not be deferred; it writes the crash record " +
		"before the process can die",

	"voice:SherpaVoiceEngine": "the model load reads and hashes the voice assets while the " +
		"engine lock is held. This is the one-time warm path per voice (operator-triggered), " +
		"and the lock prevents two native model instances for the same voice; the provenance " +
		"hash (FIND-010) makes the read intentional rather than incidental",
}

// writeSerialisationMutexes are mutexes whose whole purpose is to be held across a
// write. A method that takes one of these is serialising writers, not blocking
// readers, so holding it during the write is correct.
var writeSerialisationMutexes = map[string]bool{
	"persistMu": true,
	"writeMu":   true,
	"ioMu":      true,
	"flushMu":   true,
}

const (
	// unresolvedCall is the key for a call that cannot be attributed to a known
	// function. Such calls are never followed, which keeps the analysis free of
	// guesses at the cost of missing I/O reached only through an interface.
	unresolvedCall = "\x00unresolved"
	// methodSeparator joins a receiver type and a method name.
	methodSeparator = "."
)

type packageAnalysis struct {
	// ioFunctions holds every function or method that performs disk I/O itself or
	// reaches one that does.
	ioFunctions map[string]bool
	// calls maps a function key to the keys it calls.
	calls map[string][]string
	// methods maps a method key to its lock usage and call sites.
	methods map[string]*methodLocks
}

func newPackageAnalysis() *packageAnalysis {
	return &packageAnalysis{
		ioFunctions: map[string]bool{},
		calls:       map[string][]string{},
		methods:     map[string]*methodLocks{},
	}
}

// reachesIO reports reachability against the fully resolved set.
func (analysis *packageAnalysis) reachesIO(key string, depth int) bool {
	return analysis.reachesIOIn(key, depth, analysis.ioFunctions)
}

func TestNoDiskWriteRunsUnderAnEngineLock(t *testing.T) {
	root := moduleRoot(t)
	findings, packages, methods := scanPackagesForLockedIO(t, root)
	if packages < 10 {
		t.Fatalf("the scan covered only %d packages; it is broken", packages)
	}
	sort.Strings(findings)
	undeclared := 0
	for _, finding := range findings {
		if declaredUnderLock(finding) {
			continue
		}
		undeclared++
		t.Errorf("%s\nA lock held across a disk write makes every reader wait for the disk. "+
			"Encode under the lock, release it, then write.", finding)
	}
	t.Logf("locked-I/O scan: %d packages, %d locking methods, %d findings (%d undeclared)",
		packages, methods, len(findings), undeclared)
}

// TestLockIOScannerDetectsTheKnownDefect proves the scan detects the shape the run
// engine had before round 10, stays quiet once the write moved outside the lock,
// and understands a deferred unlock.
func TestLockIOScannerDetectsTheKnownDefect(t *testing.T) {
	const broken = `package sample

import (
	"encoding/json"
	"os"
	"sync"
)

type Engine struct {
	mu   sync.RWMutex
	runs map[string]string
	path string
}

func (e *Engine) persistData(data []byte) error {
	return os.WriteFile(e.path, data, 0600)
}

func (e *Engine) Update(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.runs[id] = "changed"
	data, err := json.Marshal(e.runs)
	if err != nil {
		return err
	}
	return e.persistData(data)
}
`
	const repaired = `package sample

import (
	"encoding/json"
	"os"
	"sync"
)

type Engine struct {
	mu   sync.RWMutex
	runs map[string]string
	path string
}

func (e *Engine) persistData(data []byte) error {
	return os.WriteFile(e.path, data, 0600)
}

func (e *Engine) Update(id string) error {
	e.mu.Lock()
	e.runs[id] = "changed"
	data, err := json.Marshal(e.runs)
	if err != nil {
		e.mu.Unlock()
		return err
	}
	e.mu.Unlock()
	return e.persistData(data)
}
`
	// A lock released before the write is not a finding.
	const unlockedBeforeWrite = `package sample

import (
	"os"
	"sync"
)

type Store struct {
	mu   sync.RWMutex
	path string
}

func (s *Store) Snapshot() error {
	s.mu.RLock()
	count := 1
	s.mu.RUnlock()
	_ = count
	return os.WriteFile(s.path, nil, 0600)
}
`
	// An unrelated method that happens to share a name with a real writer must not
	// be dragged into the analysis.
	const unrelatedSameName = `package sample

import (
	"sync"
	"time"
)

type Engine struct {
	mu sync.RWMutex
}

func (e *Engine) Save() error {
	return nil
}

func (e *Engine) nextTime(t time.Time) time.Time {
	return t.Add(time.Minute)
}

func (e *Engine) Update(t time.Time) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.nextTime(t)
}
`
	cases := []struct {
		name        string
		source      string
		wantFinding bool
	}{
		{"the run engine shape before round 10", broken, true},
		{"the same write moved outside the lock", repaired, false},
		{"a write after the lock was released", unlockedBeforeWrite, false},
		{"an unrelated method sharing a name with a writer", unrelatedSameName, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			findings := analyzePackageForLockedIO(t, "sample.go", testCase.source)
			if testCase.wantFinding && len(findings) == 0 {
				t.Fatal("the scanner did not detect a write performed under a lock")
			}
			if !testCase.wantFinding && len(findings) != 0 {
				t.Fatalf("the scanner reported clean code as a finding: %v", findings)
			}
		})
	}
}

func analyzePackageForLockedIO(t *testing.T, name, source string) []string {
	t.Helper()
	fileSet := token.NewFileSet()
	parsed, err := parser.ParseFile(fileSet, name, source, 0)
	if err != nil {
		t.Fatalf("cannot parse %s: %v", name, err)
	}
	analysis := newPackageAnalysis()
	collectPackageFacts(t, fileSet, []*ast.File{parsed}, analysis)
	analysis.resolveIO()
	return lockedIOFindings(name, analysis)
}

// resolveIO computes which functions reach disk I/O, following the call graph to a
// fixed point.
//
// The first version wrote into ioFunctions while iterating it, so whether a callee
// was already marked depended on map iteration order — the scan reported 132 or 133
// findings for the same source across runs. Each round now reads a frozen snapshot
// and grows the set from it, so the result is order-independent.
func (analysis *packageAnalysis) resolveIO() {
	for {
		frozen := make(map[string]bool, len(analysis.ioFunctions))
		for key, value := range analysis.ioFunctions {
			frozen[key] = value
		}
		grown := false
		for key := range analysis.calls {
			if frozen[key] {
				continue
			}
			if analysis.reachesIOIn(key, 0, frozen) {
				analysis.ioFunctions[key] = true
				grown = true
			}
		}
		if !grown {
			return
		}
	}
}

// reachesIOIn reports reachability against a frozen snapshot of the known set.
func (analysis *packageAnalysis) reachesIOIn(key string, depth int, known map[string]bool) bool {
	if depth > 8 || key == unresolvedCall {
		return false
	}
	if known[key] {
		return true
	}
	for _, callee := range analysis.calls[key] {
		if analysis.reachesIOIn(callee, depth+1, known) {
			return true
		}
	}
	return false
}

func scanPackagesForLockedIO(t *testing.T, root string) ([]string, int, int) {
	t.Helper()
	byDirectory := map[string]map[string]string{}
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
		directory := filepath.Dir(path)
		if byDirectory[directory] == nil {
			byDirectory[directory] = map[string]string{}
		}
		byDirectory[directory][filepath.Base(path)] = string(content)
		return nil
	})
	if walkErr != nil {
		t.Fatalf("locked-I/O scan failed: %v", walkErr)
	}

	findings := []string{}
	methodCount := 0
	for directory, files := range byDirectory {
		fileSet := token.NewFileSet()
		parsedFiles := make([]*ast.File, 0, len(files))
		for name, content := range files {
			parsed, parseErr := parser.ParseFile(fileSet, name, content, 0)
			if parseErr != nil {
				continue
			}
			parsedFiles = append(parsedFiles, parsed)
		}
		analysis := newPackageAnalysis()
		collectPackageFacts(t, fileSet, parsedFiles, analysis)
		analysis.resolveIO()
		methodCount += len(analysis.methods)
		relative, relErr := filepath.Rel(root, directory)
		if relErr != nil {
			relative = directory
		}
		findings = append(findings, lockedIOFindings(filepath.ToSlash(relative), analysis)...)
	}
	return findings, len(byDirectory), methodCount
}

// collectPackageFacts records direct I/O, the call graph and the lock regions of
// every function in one package.
func collectPackageFacts(t *testing.T, fileSet *token.FileSet, files []*ast.File, analysis *packageAnalysis) {
	t.Helper()
	for _, file := range files {
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Body == nil {
				continue
			}
			key := function.Name.Name
			receiverVar := ""
			if function.Recv != nil && len(function.Recv.List) > 0 {
				receiverType := receiverName(function.Recv.List[0].Type)
				if receiverType == "" {
					continue
				}
				key = receiverType + methodSeparator + function.Name.Name
				if len(function.Recv.List[0].Names) > 0 {
					receiverVar = function.Recv.List[0].Names[0].Name
				}
			}
			if functionPerformsIO(function.Body) {
				analysis.ioFunctions[key] = true
			}
			analysis.calls[key] = append(analysis.calls[key], calledKeys(function.Body, receiverVar, key)...)
			if receiverVar == "" {
				continue
			}
			// Two files that define the same method — a cgo implementation and its
			// stub, for example — must not overwrite each other. Overwriting made the
			// scan depend on file iteration order and silently dropped a real finding:
			// the cgo SherpaVoiceEngine.Init cleans old audio under its lock, while the
			// stub returns immediately.
			region := lockRegionOf(fileSet, function, receiverVar)
			if existing, present := analysis.methods[key]; present {
				mergeLockRegions(existing, region, key)
				continue
			}
			analysis.methods[key] = region
		}
	}
}

// mergeLockRegions unions two analyses of the same method name so neither variant
// can hide the other.
func mergeLockRegions(into, from *methodLocks, key string) {
	for name, info := range from.locks {
		if _, present := into.locks[name]; !present {
			into.locks[name] = info
		}
	}
	into.calls[key] = append(into.calls[key], from.calls[key]...)
}
