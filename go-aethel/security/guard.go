// STATUS: DIAMANT VGT SUPREME
package security

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Capability defines the granular permission type
type Capability string

const (
	CapSysExec      Capability = "system.exec"
	CapFsRead       Capability = "fs.read"
	CapFsWrite      Capability = "fs.write"
	CapFsDelete     Capability = "fs.delete"
	CapFsMount      Capability = "fs.mount"
	CapGuiMoveMouse Capability = "gui.move_mouse"
	CapGuiClick     Capability = "gui.click"
	CapGuiType      Capability = "gui.type"
	CapGuiPressKey  Capability = "gui.press_key"
	CapMediaControl Capability = "media.control"
	CapBrowserOpen  Capability = "browser.open_url"
	CapBrowserCtl   Capability = "browser.control"
	CapBrowserRead  Capability = "browser.read_page"
	// CapWebRead is reading a public document over HTTP without a browser. It is a
	// separate capability from CapBrowserRead on purpose: the browser path carries a
	// real session, cookies and a rendered page, so granting one must not grant the
	// other. This is the narrower of the two and the one the fetch skills hold.
	CapWebRead       Capability = "web.read_url"
	CapScreenRead    Capability = "screen.read"
	CapMemoryRead    Capability = "memory.read"
	CapMemoryWrite   Capability = "memory.write"
	CapSecretUse     Capability = "secret.use"
	CapTaskCreate    Capability = "task.create"
	CapTaskSchedule  Capability = "task.schedule"
	CapMessagingSend Capability = "messaging.send"
	CapCodexHandoff  Capability = "codex.delegate_task"
	CapWeatherRead   Capability = "weather.read"
	CapMarketRead    Capability = "market.read"
	CapSphereWrite   Capability = "sphere.writer.write"
	// CapSphereRead is reading the Sphere object graph (relations today). It is separate
	// from CapSphereWrite so a read tool cannot be executed by a write-capability grant
	// alone: the graph names what an object is connected to, which is a disclosure surface.
	CapSphereRead   Capability = "sphere.read"
	CapIntelRead    Capability = "intelligence.read"
	CapIntelWrite   Capability = "intelligence.write"
	CapIntelSources Capability = "intelligence.manage_sources"
	CapUINavigation Capability = "ui.navigate"
	CapMCPExec      Capability = "mcp.exec"
)

// RiskLevel defines the danger category of an action
type RiskLevel string

const (
	RiskSafe      RiskLevel = "Safe"
	RiskLow       RiskLevel = "Low"
	RiskModerate  RiskLevel = "Moderate"
	RiskHigh      RiskLevel = "High"
	RiskCritical  RiskLevel = "Critical"
	RiskForbidden RiskLevel = "Forbidden"
)

// Scope defines the limits of a permission lease
type Scope struct {
	Apps             []string `json:"apps,omitempty"`
	Actions          []string `json:"actions,omitempty"`
	ForbiddenKeys    []string `json:"forbidden_keys,omitempty"`
	ForbiddenTargets []string `json:"forbidden_targets,omitempty"`
}

// PermissionLease represents a temporary permission token
type PermissionLease struct {
	LeaseID             string     `json:"lease_id"`
	Capability          Capability `json:"capability"`
	Scope               Scope      `json:"scope"`
	CreatedAt           time.Time  `json:"created_at"`
	ExpiresAt           time.Time  `json:"expires_at"`
	RequiresVisibleMode bool       `json:"requires_visible_mode"`
	Revocable           bool       `json:"revocable"`
	ApprovedBy          string     `json:"approved_by"`     // e.g. "user"
	ApprovalMethod      string     `json:"approval_method"` // e.g. "ui", "voice"
}

// LeaseManager manages active permission leases
type LeaseManager struct {
	mu        sync.RWMutex
	leases    map[string]PermissionLease
	cachePath string
}

func NewLeaseManager(cachePath string) *LeaseManager {
	lm := &LeaseManager{
		leases:    make(map[string]PermissionLease),
		cachePath: cachePath,
	}
	_ = lm.loadFromDisk()
	return lm
}

func (lm *LeaseManager) loadFromDisk() error {
	lm.mu.Lock()
	defer lm.mu.Unlock()

	data, err := ReadAuthorityFile(lm.cachePath)
	if err != nil {
		return err
	}

	var cached []PermissionLease
	if err := json.Unmarshal(data, &cached); err != nil {
		return err
	}

	now := time.Now()
	for _, l := range cached {
		if now.Before(l.ExpiresAt) {
			lm.leases[l.LeaseID] = l
		}
	}
	return nil
}

func (lm *LeaseManager) saveToDiskLocked() error {
	var list []PermissionLease
	now := time.Now()
	for _, l := range lm.leases {
		if now.Before(l.ExpiresAt) {
			list = append(list, l)
		}
	}

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}

	return WriteSealedFile(lm.cachePath, data)
}

func (lm *LeaseManager) AddLease(l PermissionLease) error {
	lm.mu.Lock()
	defer lm.mu.Unlock()
	previous, replaced := lm.leases[l.LeaseID]
	lm.leases[l.LeaseID] = l
	if err := lm.saveToDiskLocked(); err != nil {
		if replaced {
			lm.leases[l.LeaseID] = previous
		} else {
			delete(lm.leases, l.LeaseID)
		}
		return err
	}
	return nil
}

func (lm *LeaseManager) RevokeLease(leaseID string) bool {
	lm.mu.Lock()
	defer lm.mu.Unlock()
	previous, exists := lm.leases[leaseID]
	if exists {
		delete(lm.leases, leaseID)
	}
	if exists {
		if err := lm.saveToDiskLocked(); err != nil {
			lm.leases[leaseID] = previous
			return false
		}
	}
	return exists
}

func (lm *LeaseManager) GetLeases() []PermissionLease {
	lm.mu.RLock()
	defer lm.mu.RUnlock()

	var list []PermissionLease
	now := time.Now()
	for _, l := range lm.leases {
		if now.Before(l.ExpiresAt) {
			list = append(list, l)
		}
	}
	return list
}

func (lm *LeaseManager) CheckLease(cap Capability, target string, action string) (bool, string) {
	lm.mu.RLock()
	defer lm.mu.RUnlock()

	now := time.Now()
	for _, lease := range lm.leases {
		if lease.Capability == cap && now.Before(lease.ExpiresAt) {
			keyMatchedForbidden := false
			for _, fk := range lease.Scope.ForbiddenKeys {
				if fk != "" && strings.Contains(strings.ToLower(target), strings.ToLower(fk)) {
					keyMatchedForbidden = true
					break
				}
			}
			if keyMatchedForbidden {
				continue
			}
			// Check forbidden targets
			targetMatchedForbidden := false
			for _, ft := range lease.Scope.ForbiddenTargets {
				if ft != "" && strings.Contains(strings.ToLower(target), strings.ToLower(ft)) {
					targetMatchedForbidden = true
					break
				}
			}
			if targetMatchedForbidden {
				continue
			}

			// Check allowed actions if defined
			if len(lease.Scope.Actions) > 0 {
				actionMatched := false
				for _, act := range lease.Scope.Actions {
					if strings.EqualFold(act, action) {
						actionMatched = true
						break
					}
				}
				if !actionMatched {
					continue
				}
			}

			// Matched active lease!
			return true, lease.LeaseID
		}
	}
	return false, ""
}

// ThreatReport represents the safety scan results
type ThreatReport struct {
	IsSafe     bool       `json:"is_safe"`
	Threats    []string   `json:"threats"`
	RiskScore  int        `json:"risk_score"`
	RiskLevel  RiskLevel  `json:"risk_level"`
	Capability Capability `json:"capability"`
}

// SecurityGuard handles standard regex safety scans and maps tools to capabilities
type SecurityGuard struct {
	reShellInjection *regexp.Regexp
	reDestructive    *regexp.Regexp
	rePathTraversal  *regexp.Regexp
	reNetExfil       *regexp.Regexp
}

func NewSecurityGuard() *SecurityGuard {
	return &SecurityGuard{
		reShellInjection: regexp.MustCompile(`([;&|><` + "`" + `$]|\$\(|\)\))`),
		reDestructive:    regexp.MustCompile(`(?i)\b(rm\s+-[rf]+|mkfs|dd|shred|wipe|format|:[\(\)\{\}\|:&;]+)\b`),
		rePathTraversal:  regexp.MustCompile(`(\.\./|\.\.\\|/etc/|C:\\Windows|/var/|/usr/)`),
		reNetExfil:       regexp.MustCompile(`(?i)\b(nc|netcat|ncat|curl|wget|ssh)\b`),
	}
}
