package security

// Verification half of the audit trail: anchor format, segment/current
// verification, legacy migration and the fail-closed helpers. See audit_log.go
// for the rotation and write path.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type auditSegmentRef struct {
	File      string `json:"file"`
	Count     int    `json:"count"`
	FirstHash string `json:"first_hash"`
	LastHash  string `json:"last_hash"`
}

type auditAnchor struct {
	Version  int               `json:"version"`
	Segments []auditSegmentRef `json:"segments"`
	// BaseHash is the chain head directly before the oldest retained segment.
	// It is the genesis hash while no history has been pruned and the last hash
	// of a pruned segment afterwards, so pruning cannot forge a chain gap.
	BaseHash string `json:"base_hash"`
	// HeadHash is the chain head after the newest retained segment and therefore
	// the PrevHash required from the first entry of the current segment.
	HeadHash  string    `json:"head_hash"`
	UpdatedAt time.Time `json:"updated_at"`
}

// LoadAndVerify re-reads the anchor, all retained segments and the current
// segment, verifies the complete retained chain and replaces the in-memory
// state. It fails closed on any gap or tamper.
func (al *AuditLogger) LoadAndVerify() error {
	al.mu.Lock()
	defer al.mu.Unlock()

	anchor, anchorExists, err := al.readAnchorLocked()
	if err != nil {
		return al.failClosedLocked(err)
	}
	currentData, currentSealed, currentErr := ReadSealedFile(al.filePath)
	currentExists := currentErr == nil
	if currentErr != nil && !os.IsNotExist(currentErr) {
		return al.failClosedLocked(currentErr)
	}

	if anchorExists {
		return al.verifyAnchoredLocked(anchor, currentData, currentSealed, currentExists)
	}
	if !currentExists {
		// A crash never removes the current segment before the anchor exists, so
		// rotated segments without anchor and current mean the trail's head was
		// deleted. Fail closed instead of silently starting a fresh trail.
		orphaned, globErr := al.hasRotatedSegmentsLocked()
		if globErr != nil {
			return al.failClosedLocked(globErr)
		}
		if orphaned {
			return al.failClosedLocked(errors.New("audit anchor and current segment are missing while rotated segments remain"))
		}
	}
	return al.verifyUnanchoredLocked(currentData, currentSealed, currentExists)
}

func (al *AuditLogger) hasRotatedSegmentsLocked() (bool, error) {
	matches, err := filepath.Glob(al.filePath + ".*" + auditSegmentSuffix)
	if err != nil {
		return false, err
	}
	for _, match := range matches {
		if !strings.HasSuffix(match, auditAnchorSuffix) {
			return true, nil
		}
	}
	return false, nil
}

// verifyUnanchoredLocked handles two states: a fresh/absent trail, and a legacy
// single-file trail written before rotation existed. The legacy file is verified
// from genesis and migrated in place exactly as before.
func (al *AuditLogger) verifyUnanchoredLocked(data []byte, sealed, exists bool) error {
	if !exists {
		al.anchor = nil
		al.entries = nil
		al.lastHash = auditGenesisHash
		// isTampered is deliberately not cleared: once an integrity failure was
		// observed, deleting the trail must not turn the same logger back into a
		// trusted writer. A fresh logger instance starts untampered by design.
		return nil
	}
	var entries []AuditEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return al.failClosedLocked(err)
	}
	lastHash, err := verifyAuditChain(entries, auditGenesisHash)
	if err != nil {
		return al.failClosedLocked(err)
	}

	needsRewrite := !sealed
	for i := range entries {
		if !strings.HasPrefix(entries[i].InputSummary, "sha256:") {
			entries[i].InputSummary = auditInputDigest(entries[i].InputSummary)
			needsRewrite = true
		}
	}
	if needsRewrite {
		lastHash, err = resealAuditChain(entries)
		if err != nil {
			return al.failClosedLocked(err)
		}
		marshaled, marshalErr := marshalAuditEntries(entries)
		if marshalErr != nil {
			return al.failClosedLocked(marshalErr)
		}
		if writeErr := WriteSealedFile(al.filePath, marshaled); writeErr != nil {
			return al.failClosedLocked(writeErr)
		}
	}
	al.anchor = nil
	al.entries = entries
	al.lastHash = lastHash
	al.isTampered = false
	return nil
}

// verifyAnchoredLocked validates the retained segments against the sealed
// anchor and then the current segment against the anchor head.
func (al *AuditLogger) verifyAnchoredLocked(anchor *auditAnchor, currentData []byte, currentSealed, currentExists bool) error {
	if !currentExists {
		return al.failClosedLocked(errors.New("audit log current segment is missing"))
	}
	if !currentSealed {
		return al.failClosedLocked(errors.New("audit log current segment is not authenticated"))
	}
	currentEntries, err := decodeAuditEntries(currentData)
	if err != nil {
		return al.failClosedLocked(err)
	}

	cursor := anchor.BaseHash
	predecessorOfLast := ""
	lastSegment := auditSegmentRef{}
	for i, segment := range anchor.Segments {
		data, sealed, readErr := ReadSealedFile(al.segmentPath(segment.File))
		if readErr != nil {
			return al.failClosedLocked(fmt.Errorf("audit log segment %d (%s) is missing: %w", i, segment.File, readErr))
		}
		if !sealed {
			return al.failClosedLocked(fmt.Errorf("audit log segment %d (%s) is not authenticated", i, segment.File))
		}
		entries, decodeErr := decodeAuditEntries(data)
		if decodeErr != nil {
			return al.failClosedLocked(decodeErr)
		}
		if len(entries) != segment.Count || len(entries) == 0 {
			return al.failClosedLocked(fmt.Errorf("audit log segment %d (%s) entry count does not match the anchor", i, segment.File))
		}
		next, chainErr := verifyAuditChain(entries, cursor)
		if chainErr != nil {
			return al.failClosedLocked(chainErr)
		}
		if entries[0].Hash != segment.FirstHash || next != segment.LastHash {
			return al.failClosedLocked(fmt.Errorf("audit log segment %d (%s) does not match the anchor", i, segment.File))
		}
		predecessorOfLast = cursor
		lastSegment = segment
		cursor = next
	}
	if cursor != anchor.HeadHash {
		return al.failClosedLocked(errors.New("audit log chain does not connect the anchor head"))
	}

	al.anchor = anchor
	if len(currentEntries) == 0 {
		al.entries = nil
		al.lastHash = anchor.HeadHash
		al.isTampered = false
		return nil
	}
	if currentEntries[0].PrevHash == anchor.HeadHash {
		lastHash, chainErr := verifyAuditChain(currentEntries, anchor.HeadHash)
		if chainErr != nil {
			return al.failClosedLocked(chainErr)
		}
		al.entries = currentEntries
		al.lastHash = lastHash
		al.isTampered = false
		return nil
	}

	// A crash between writing the anchor and resetting the current segment leaves
	// the archived segment duplicated in the current file. Accept it only if it is
	// exactly the authenticated last retained segment, then normalise.
	if len(anchor.Segments) > 0 && auditEntriesEqualSegment(currentEntries, predecessorOfLast, lastSegment) {
		if writeErr := WriteSealedFile(al.filePath, []byte("[]")); writeErr != nil {
			return al.failClosedLocked(writeErr)
		}
		al.entries = nil
		al.lastHash = anchor.HeadHash
		al.isTampered = false
		return nil
	}
	return al.failClosedLocked(errors.New("audit log chain gap at the start of the current segment"))
}

func auditEntriesEqualSegment(entries []AuditEntry, startHash string, segment auditSegmentRef) bool {
	if len(entries) != segment.Count || len(entries) == 0 {
		return false
	}
	lastHash, err := verifyAuditChain(entries, startHash)
	if err != nil {
		return false
	}
	return entries[0].Hash == segment.FirstHash && lastHash == segment.LastHash
}

func (al *AuditLogger) readAnchorLocked() (*auditAnchor, bool, error) {
	data, sealed, err := ReadSealedFile(al.anchorPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if !sealed {
		return nil, false, errors.New("audit anchor is not authenticated")
	}
	var anchor auditAnchor
	if err := json.Unmarshal(data, &anchor); err != nil {
		return nil, false, errors.New("audit anchor is not readable")
	}
	if anchor.Version != auditAnchorVersion || !validAuditHash(anchor.BaseHash) || !validAuditHash(anchor.HeadHash) {
		return nil, false, errors.New("audit anchor is invalid")
	}
	if len(anchor.Segments) > hardAuditSegmentCap {
		return nil, false, errors.New("audit anchor contains too many segments")
	}
	for _, segment := range anchor.Segments {
		if !al.validSegmentName(segment.File) || segment.Count <= 0 ||
			!validAuditHash(segment.FirstHash) || !validAuditHash(segment.LastHash) {
			return nil, false, errors.New("audit anchor references an invalid segment")
		}
	}
	return &anchor, true, nil
}

func (al *AuditLogger) failClosedLocked(err error) error {
	al.isTampered = true
	return err
}

func decodeAuditEntries(data []byte) ([]AuditEntry, error) {
	var entries []AuditEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func marshalAuditEntries(entries []AuditEntry) ([]byte, error) {
	if entries == nil {
		entries = []AuditEntry{}
	}
	return json.MarshalIndent(entries, "", "  ")
}

func verifyAuditChain(entries []AuditEntry, startHash string) (string, error) {
	current := startHash
	for i := range entries {
		if entries[i].PrevHash != current {
			return "", fmt.Errorf("audit log chain gap at block %d", i)
		}
		if entries[i].Hash != entries[i].computeHash(current) {
			return "", fmt.Errorf("audit log tampered at block %d", i)
		}
		current = entries[i].Hash
	}
	return current, nil
}

func resealAuditChain(entries []AuditEntry) (string, error) {
	current := auditGenesisHash
	for i := range entries {
		entries[i].PrevHash = current
		entries[i].Hash = entries[i].computeHash(current)
		current = entries[i].Hash
	}
	return current, nil
}

func validAuditHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for _, r := range hash {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
