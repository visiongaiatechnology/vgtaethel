package security

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

func (sg *SecurityGuard) scanGUIControl(args string, threats []string, riskScore int, riskLevel RiskLevel, cap Capability) ([]string, int, RiskLevel, Capability) {
	// Extract action to refine capability & risk
	var guiArgs struct {
		Action string `json:"action"`
		Keys   string `json:"keys"`
	}
	if err := json.Unmarshal([]byte(args), &guiArgs); err == nil {
		switch guiArgs.Action {
		case "move", "position":
			cap = CapGuiMoveMouse
			riskLevel = RiskLow
			riskScore = 10
		case "click":
			cap = CapGuiClick
			riskLevel = RiskModerate
			riskScore = 30
		case "type":
			cap = CapGuiType
			riskLevel = RiskHigh
			riskScore = 65
		case "press":
			cap = CapGuiPressKey
			riskLevel = RiskHigh
			riskScore = 65

			// Forbidden keystroke checking (Alt+F4, Win+R, etc.)
			lowerKeys := strings.ToLower(guiArgs.Keys)
			if strings.Contains(lowerKeys, "%{f4}") || strings.Contains(lowerKeys, "alt+f4") ||
				strings.Contains(lowerKeys, "win+r") || strings.Contains(lowerKeys, "^esc") ||
				(strings.Contains(lowerKeys, "{f4}") && strings.Contains(lowerKeys, "%")) {
				threats = append(threats, "FORBIDDEN_SHORTCUT: Systemkritischer Shortcut blockiert.")
				riskScore = 100
				riskLevel = RiskForbidden
			}
		}
	}
	return threats, riskScore, riskLevel, cap
}

func (sg *SecurityGuard) scanGUIWindowControl(args string, riskScore int, riskLevel RiskLevel, cap Capability) (int, RiskLevel, Capability) {
	var winArgs struct {
		Action string `json:"action"`
	}
	if err := json.Unmarshal([]byte(args), &winArgs); err == nil {
		switch winArgs.Action {
		case "list":
			cap = CapGuiMoveMouse
			riskLevel = RiskLow
			riskScore = 10
		case "focus":
			cap = CapGuiClick
			riskLevel = RiskModerate
			riskScore = 30
		case "move":
			cap = CapGuiClick
			riskLevel = RiskModerate
			riskScore = 40
		case "close":
			cap = CapFsDelete
			riskLevel = RiskHigh
			riskScore = 75
		}
	}
	return riskScore, riskLevel, cap
}

type PermissionMode string

const (
	PermissionModeInteractive PermissionMode = "interactive"
	PermissionModeFullAccess  PermissionMode = "full_access"
)

// PolicyEngine orchestrates rules, leases and scans
type PolicyEngine struct {
	guard  *SecurityGuard
	leases *LeaseManager
	audit  *AuditLogger
	mode   PermissionMode
	modeMu sync.RWMutex
}

func NewPolicyEngine(guard *SecurityGuard, leases *LeaseManager, audit *AuditLogger) *PolicyEngine {
	return &PolicyEngine{
		guard:  guard,
		leases: leases,
		audit:  audit,
		mode:   PermissionModeInteractive,
	}
}

func (pe *PolicyEngine) SetMode(mode PermissionMode) {
	if pe == nil {
		return
	}
	pe.modeMu.Lock()
	defer pe.modeMu.Unlock()
	pe.mode = mode
}

func (pe *PolicyEngine) GetMode() PermissionMode {
	if pe == nil {
		return PermissionModeInteractive
	}
	pe.modeMu.RLock()
	defer pe.modeMu.RUnlock()
	if pe.mode == "" {
		return PermissionModeInteractive
	}
	return pe.mode
}

func (pe *PolicyEngine) AddLease(lease PermissionLease) error {
	if pe != nil && pe.leases != nil {
		return pe.leases.AddLease(lease)
	}
	return nil
}

func (pe *PolicyEngine) Evaluate(toolName string, args string, hasOverride bool) (bool, string, ThreatReport) {
	report := pe.guard.Scan(toolName, args)
	recordDecision := func(decision, reason, leaseID string) bool {
		if _, err := pe.audit.Log("aethel", toolName, string(report.Capability), report.RiskLevel, leaseID, decision, reason, args); err != nil {
			report.IsSafe = false
			report.RiskLevel = RiskForbidden
			report.RiskScore = 100
			report.Threats = append(report.Threats, "AUDIT_WRITE_FAILED: execution locked because the decision could not be recorded.")
			return false
		}
		return true
	}
	if pe.audit.IsTampered() {
		report.IsSafe = false
		report.RiskLevel = RiskForbidden
		report.RiskScore = 100
		report.Threats = append(report.Threats, "AUDIT_CHAIN_TAMPERED: execution locked pending operator review.")
		return false, "blocked", report
	}

	// 1. HARD BLOCK ON FORBIDDEN ACTION (Never overrideable)
	if report.RiskLevel == RiskForbidden {
		recordDecision("blocked", "Aktion ist permanent verboten.", "")
		return false, "blocked", report
	}

	// 2. CHECK ACTIVE LEASES FOR CAPABILITY
	hasLease, leaseID := pe.leases.CheckLease(report.Capability, args, toolName)
	if hasLease {
		if !recordDecision("allowed", "Berechtigung durch aktiven Lease erteilt.", leaseID) {
			return false, "blocked", report
		}
		return true, leaseID, report
	}

	// 3. SAFE & LOW RISK ACTIONS (EXECUTE AUTOMATICALLY)
	if report.RiskLevel == RiskSafe || report.RiskLevel == RiskLow {
		if !recordDecision("allowed", "Safe/Low-Risk Aktion automatisch freigegeben.", "") {
			return false, "blocked", report
		}
		return true, "", report
	}

	// 4. USER OVERRIDE IN EFFECT (ONE-TIME APPROVAL)
	if hasOverride {
		// Critical scanner findings are never executable.  An approval is a grant of
		// authority, not permission to bypass the command-injection boundary.
		if report.RiskLevel == RiskCritical && len(report.Threats) > 0 {
			recordDecision("blocked", "Kritischer Sicherheitsbefund ist nicht überschreibbar.", "")
			return false, "blocked", report
		}
		// Low/Moderate/High risks overridden
		if !recordDecision("override", "Einmalige Freigabe durch Operator.", "") {
			return false, "blocked", report
		}
		return true, "", report
	}

	// 5. FULL ACCESS MODE (AUTO-APPROVE SAFE/MODERATE/HIGH RISK ACTIONS)
	if pe.GetMode() == PermissionModeFullAccess {
		if report.RiskLevel == RiskCritical && len(report.Threats) > 0 {
			recordDecision("blocked", "Kritischer Sicherheitsbefund im Vollzugriff blockiert.", "")
			return false, "blocked", report
		}
		if !recordDecision("allowed", "Vollzugriff aktiv: Automatische Freigabe durch Operator-Konfiguration.", "") {
			return false, "blocked", report
		}
		return true, "", report
	}

	// 6. REQUIRE APPROVAL (INTERACTIVE MODE)
	if !recordDecision("requested_approval", "Zustimmung vom Operator ausstehend.", "") {
		return false, "blocked", report
	}
	return false, "needs_approval", report
}

// Relocated from config.go
type MountAccess string

const (
	MountRead  MountAccess = "read"
	MountWrite MountAccess = "write"
)

type MountGrant struct {
	Path      string      `json:"path"`
	Access    MountAccess `json:"access"`
	CreatedAt time.Time   `json:"created_at"`
	ExpiresAt time.Time   `json:"expires_at"`
}

// Relocated path validation functions
func ValidateWritePath(pathStr string) (string, error) {
	return ValidatePathForAccess(pathStr, MountWrite)
}

// OpenAuthorizedFile resolves an operator-authorized file path once and then
// performs subsequent operations through an os.Root handle. This prevents a
// final-component symlink swap from escaping the validated parent directory.
// The caller owns the returned root handle.
func OpenAuthorizedFile(pathStr string, access MountAccess) (*os.Root, string, string, error) {
	resolved, err := ValidatePathForAccess(pathStr, access)
	if err != nil {
		return nil, "", "", err
	}
	name := filepath.Base(resolved)
	if name == "." || name == string(filepath.Separator) || name == "" {
		return nil, "", "", errors.New("authorized file path does not name a file")
	}
	// Base() alone does not establish that the path names a file: the empty path and
	// every directory path resolve to a directory whose base looks like an ordinary
	// name. Without this check they were accepted here and failed later inside the
	// filesystem, so the caller saw an OS error instead of an authority rejection.
	if info, statErr := os.Stat(resolved); statErr == nil && info.IsDir() {
		return nil, "", "", errors.New("authorized file path names a directory, not a file")
	}
	if access == MountWrite {
		if err := os.MkdirAll(filepath.Dir(resolved), 0700); err != nil {
			return nil, "", "", err
		}
	}
	root, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return nil, "", "", err
	}
	return root, name, resolved, nil
}

func ValidatePathForAccess(pathStr string, access MountAccess) (string, error) {
	err := os.MkdirAll(WorkspaceDir, 0700)
	if err != nil {
		return "", err
	}

	absWorkspace, err := CanonicalDir(WorkspaceDir)
	if err != nil {
		return "", err
	}

	var absTarget string
	if filepath.IsAbs(pathStr) || strings.HasPrefix(pathStr, "/") || strings.HasPrefix(pathStr, "\\") {
		absTarget, err = filepath.Abs(pathStr)
	} else {
		activeRoot := ""
		if state != nil && state.ActiveWorkspace != nil {
			activeRoot = state.ActiveWorkspace()
		}
		if activeRoot != "" {
			candidate := filepath.Join(activeRoot, pathStr)
			wsCandidate := filepath.Join(WorkspaceDir, pathStr)
			if _, errStat := os.Stat(candidate); errStat == nil {
				absTarget, err = filepath.Abs(candidate)
			} else if _, errStat := os.Stat(wsCandidate); errStat == nil {
				absTarget, err = filepath.Abs(wsCandidate)
			} else {
				absTarget, err = filepath.Abs(candidate)
			}
		} else {
			absTarget, err = filepath.Abs(filepath.Join(WorkspaceDir, pathStr))
		}
	}
	if err != nil {
		return "", err
	}

	resolvedTarget := absTarget
	if existing, err := CanonicalTarget(absTarget); err == nil {
		resolvedTarget = existing
	} else {
		return "", err
	}

	if IsPathInside(absWorkspace, resolvedTarget) {
		return resolvedTarget, nil
	}

	if state != nil && state.ActiveWorkspace != nil {
		if activeRoot := state.ActiveWorkspace(); activeRoot != "" {
			if base, err := CanonicalDir(activeRoot); err == nil && IsPathInside(base, resolvedTarget) {
				return resolvedTarget, nil
			}
		}
	}

	if state != nil && state.MountAllows != nil && state.MountAllows(resolvedTarget, access) {
		return resolvedTarget, nil
	}

	if runtime.GOOS == "windows" {
		return "", errors.New("SECURITY VIOLATION: path escaped the configured Windows workspace jail")
	}

	return "", errors.New("SECURITY VIOLATION: Path is not inside the workspace or any mounted directory")
}

const WorkspaceDir = "./vgt_workspace"

func CanonicalDir(pathStr string) (string, error) {
	abs, err := filepath.Abs(pathStr)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return abs, nil
		}
		return "", err
	}
	return resolved, nil
}

func IsPathInside(baseDir, targetPath string) bool {
	if runtime.GOOS == "windows" {
		baseDir = strings.ToLower(baseDir)
		targetPath = strings.ToLower(targetPath)
	}
	rel, err := filepath.Rel(baseDir, targetPath)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func CanonicalTarget(pathStr string) (string, error) {
	abs, err := filepath.Abs(pathStr)
	if err != nil {
		return "", err
	}
	current := abs
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Join(parts...), nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return abs, nil
		}
		tail = append([]string{filepath.Base(current)}, tail...)
		current = parent
	}
}

// SafeResourceIDPattern validates run/session/resource IDs for path segments.
var SafeResourceIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)
var safeResourceIDPattern = SafeResourceIDPattern

func ValidateResourceID(id string) error {
	if !safeResourceIDPattern.MatchString(id) {
		return fmt.Errorf("invalid resource id")
	}
	return nil
}

func GetPowerShellPath() string {
	if runtime.GOOS == "windows" {
		return `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	}
	return ""
}
