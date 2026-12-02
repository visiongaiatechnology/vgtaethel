package security

// Audit trail with bounded, chain-preserving rotation.
//
// STATUS: the previous implementation rewrote the complete entries slice with
// json.MarshalIndent and re-sealed the whole file on every Log call. That is
// O(n²) write work and unbounded memory. The trail is now divided into sealed
// segments:
//
//   - <file>            current (active) segment, a sealed JSON array
//   - <file>.<ts>.json  rotated segments, a sealed JSON array each
//   - <file>.anchor.json sealed sidecar that pins every retained segment and the
//                        hash chain head that the current segment continues from
//
// Only the current segment is kept in memory (bounded by maxEntries), so a Log
// call marshals at most one segment and total write work is linear in the number
// of recorded entries. Rotated segments older than the retention window are
// deleted; the sealed anchor records the chain head in front of the oldest
// retained segment (BaseHash) so verification can continue without the pruned
// history. Deleting retained history is an explicit retention policy, not a
// chain gap: the anchor authenticates where the retained window starts.
//
// Verification lives in audit_validation.go. LoadAndVerify checks the anchor,
// every retained segment and the current segment, and fails closed (isTampered,
// further Log calls refused) when a segment is missing, the chain does not
// connect, the anchor is unauthenticated or an entry hash does not match.
//
// LIMITATION: a purely local trail cannot distinguish a fresh installation from
// a completely erased trail (all files deleted). The detectable deletion case —
// head files gone while rotated segments survive — fails closed. Proving
// non-deletion in general needs an external append-only sink/notary, which this
// implementation does not provide.

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	auditGenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

	defaultAuditSegmentEntries   = 2000
	defaultAuditRetainedSegments = 8
	auditAnchorVersion           = 1
	auditAnchorSuffix            = ".anchor.json"
	auditSegmentSuffix           = ".json"
	hardAuditSegmentCap          = 256
)

// AuditEntry represents a recorded transaction log
type AuditEntry struct {
	Timestamp     time.Time `json:"timestamp"`
	Actor         string    `json:"actor"` // "aethel"
	Operation     string    `json:"operation"`
	Target        string    `json:"target"`
	Risk          RiskLevel `json:"risk"`
	LeaseID       string    `json:"lease_id,omitempty"`
	Decision      string    `json:"decision"` // "allowed", "blocked", "requested_approval", "override"
	Reason        string    `json:"reason"`
	InputSummary  string    `json:"input_summary"`
	ResultSummary string    `json:"result_summary,omitempty"`
	PrevHash      string    `json:"prev_hash"`
	Hash          string    `json:"hash"`
}

func (e *AuditEntry) computeHash(prevHash string) string {
	type HashPayload struct {
		Timestamp     string `json:"timestamp"`
		Actor         string `json:"actor"`
		Operation     string `json:"operation"`
		Target        string `json:"target"`
		Risk          string `json:"risk"`
		LeaseID       string `json:"lease_id,omitempty"`
		Decision      string `json:"decision"`
		Reason        string `json:"reason"`
		InputSummary  string `json:"input_summary"`
		ResultSummary string `json:"result_summary,omitempty"`
		PrevHash      string `json:"prev_hash"`
	}
	p := HashPayload{
		Timestamp:     e.Timestamp.Format(time.RFC3339),
		Actor:         e.Actor,
		Operation:     e.Operation,
		Target:        e.Target,
		Risk:          string(e.Risk),
		LeaseID:       e.LeaseID,
		Decision:      e.Decision,
		Reason:        e.Reason,
		InputSummary:  e.InputSummary,
		ResultSummary: e.ResultSummary,
		PrevHash:      prevHash,
	}
	data, _ := json.Marshal(p)
	h := sha256.New()
	h.Write(data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func auditInputDigest(input string) string {
	digest := sha256.Sum256([]byte(input))
	return fmt.Sprintf("sha256:%x bytes:%d", digest, len(input))
}

// AuditLogger maintains the append-only cryptographic log trail.
type AuditLogger struct {
	mu          sync.Mutex
	filePath    string
	anchorPath  string
	lastHash    string
	isTampered  bool
	entries     []AuditEntry // current segment only, bounded by maxEntries
	anchor      *auditAnchor
	maxEntries  int
	maxSegments int
}

func NewAuditLogger(filePath string) *AuditLogger {
	return newAuditLoggerWithRetention(filePath, defaultAuditSegmentEntries, defaultAuditRetainedSegments)
}

// newAuditLoggerWithRetention exists so rotation can be exercised with small
// segments in tests. Production callers use NewAuditLogger and its defaults.
func newAuditLoggerWithRetention(filePath string, maxEntries, retainedSegments int) *AuditLogger {
	if maxEntries <= 0 {
		maxEntries = defaultAuditSegmentEntries
	}
	if retainedSegments <= 0 {
		retainedSegments = 1
	}
	if retainedSegments > hardAuditSegmentCap {
		retainedSegments = hardAuditSegmentCap
	}
	al := &AuditLogger{
		filePath:    filePath,
		anchorPath:  filePath + auditAnchorSuffix,
		lastHash:    auditGenesisHash,
		maxEntries:  maxEntries,
		maxSegments: retainedSegments,
	}
	// NewAuditLogger cannot return an error without changing every caller. A load
	// or integrity failure is fail-closed instead: LoadAndVerify sets isTampered
	// and every later Log call is refused. GetLogs returns the (empty or verified)
	// in-memory view only.
	_ = al.LoadAndVerify()
	return al
}

// Log appends one entry durably. The current segment is bounded, and rotation
// happens before the append so a segment never exceeds maxEntries.
func (al *AuditLogger) Log(actor, operation, target string, risk RiskLevel, leaseID, decision, reason, input string) (string, error) {
	return al.logEntry(AuditEntry{
		Actor:        actor,
		Operation:    operation,
		Target:       target,
		Risk:         risk,
		LeaseID:      leaseID,
		Decision:     decision,
		Reason:       reason,
		InputSummary: auditInputDigest(input),
	})
}

// logEntry is the single append path: it timestamps, chains, persists and only
// then advances the in-memory head. Security-lifecycle events
// (security/audit_events.go) use it through the same hash chain as tool
// decisions, so lease and mode changes cannot be recorded in a parallel,
// unauthenticated store.
func (al *AuditLogger) logEntry(entry AuditEntry) (string, error) {
	al.mu.Lock()
	defer al.mu.Unlock()

	if al.isTampered {
		return "", errors.New("audit chain is locked after an integrity failure")
	}
	if al.filePath == "" {
		return "", errors.New("audit log has no storage path")
	}
	if len(al.entries) >= al.maxEntries {
		if err := al.rotateLocked(); err != nil {
			return "", err
		}
	}

	entry.Timestamp = time.Now()
	entry.PrevHash = al.lastHash
	entry.Hash = entry.computeHash(al.lastHash)
	appended := make([]AuditEntry, len(al.entries), len(al.entries)+1)
	copy(appended, al.entries)
	appended = append(appended, entry)
	marshaled, err := marshalAuditEntries(appended)
	if err != nil {
		return "", err
	}
	// Persist before mutating in-memory state: a failed write must not advance the
	// chain head (the previous code rolled back after mutating, which is easy to get
	// wrong and re-uses the same backing array).
	if err := WriteSealedFile(al.filePath, marshaled); err != nil {
		return "", err
	}
	al.entries = appended
	al.lastHash = entry.Hash
	return entry.Hash, nil
}

// rotateLocked moves the current segment into a timestamped sealed file, writes
// the anchor that pins it (and prunes retention), then resets the current
// segment. Ordering, so that every crash point leaves a verifiable trail:
//  1. segment copy written (unreferenced on crash -> harmless orphan),
//  2. anchor written atomically (now references the segment; the untouched
//     current segment is the authenticated duplicate handled by LoadAndVerify),
//  3. empty current segment written,
//  4. pruned segment files deleted (already unreferenced by the anchor).
func (al *AuditLogger) rotateLocked() error {
	if len(al.entries) == 0 {
		return nil
	}
	segmentEntries := al.entries
	segmentName := filepath.Base(al.filePath) + "." + time.Now().UTC().Format("20060102T150405.000000000Z") + auditSegmentSuffix
	segmentPath := al.segmentPath(segmentName)
	marshaled, err := marshalAuditEntries(segmentEntries)
	if err != nil {
		return err
	}
	if err := WriteSealedFile(segmentPath, marshaled); err != nil {
		return err
	}

	next := auditAnchor{Version: auditAnchorVersion, BaseHash: auditGenesisHash, HeadHash: al.lastHash}
	if al.anchor != nil {
		next.BaseHash = al.anchor.BaseHash
		next.Segments = append([]auditSegmentRef(nil), al.anchor.Segments...)
	}
	next.Segments = append(next.Segments, auditSegmentRef{
		File:      segmentName,
		Count:     len(segmentEntries),
		FirstHash: segmentEntries[0].Hash,
		LastHash:  al.lastHash,
	})
	next.HeadHash = al.lastHash
	next.UpdatedAt = time.Now().UTC()

	pruned := make([]string, 0)
	for len(next.Segments) > al.maxSegments {
		pruned = append(pruned, next.Segments[0].File)
		next.BaseHash = next.Segments[0].LastHash
		next.Segments = next.Segments[1:]
	}
	if err := al.writeAnchorLocked(next); err != nil {
		// The new segment is not referenced by any anchor yet, so removing it keeps
		// the directory free of unanchored audit data.
		_ = os.Remove(segmentPath)
		return err
	}
	al.anchor = &next
	// The anchor now covers the rotated entries, so the in-memory current segment
	// is logically empty even if persisting the empty file fails below: the next
	// Log overwrites the leftover duplicate with a segment that starts at the
	// anchor head, and a reload normalises it via the interrupted-rotation path.
	resetErr := WriteSealedFile(al.filePath, []byte("[]"))
	al.entries = nil
	for _, name := range pruned {
		_ = os.Remove(al.segmentPath(name))
	}
	return resetErr
}

func (al *AuditLogger) writeAnchorLocked(anchor auditAnchor) error {
	marshaled, err := json.MarshalIndent(anchor, "", "  ")
	if err != nil {
		return err
	}
	return WriteSealedFile(al.anchorPath, marshaled)
}

func (al *AuditLogger) segmentPath(name string) string {
	return filepath.Join(filepath.Dir(al.filePath), filepath.Base(name))
}

func (al *AuditLogger) validSegmentName(name string) bool {
	if name == "" || name != filepath.Base(name) || !strings.HasSuffix(name, auditSegmentSuffix) {
		return false
	}
	return strings.HasPrefix(name, filepath.Base(al.filePath)+".")
}

func (al *AuditLogger) ValidateChain() error {
	return al.LoadAndVerify()
}

func (al *AuditLogger) IsTampered() bool {
	al.mu.Lock()
	defer al.mu.Unlock()
	return al.isTampered
}

func (al *AuditLogger) Status() (bool, string) {
	al.mu.Lock()
	defer al.mu.Unlock()
	return al.isTampered, al.lastHash
}

// GetLogs returns a defensive copy of the current segment only. Rotated and
// pruned history lives in the sealed segment files and is bounded by the
// retention policy; returning it here would reintroduce unbounded memory.
func (al *AuditLogger) GetLogs() []AuditEntry {
	al.mu.Lock()
	defer al.mu.Unlock()
	return append([]AuditEntry(nil), al.entries...)
}
