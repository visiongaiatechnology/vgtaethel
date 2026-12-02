package security

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func loadAuditAnchorForTest(t *testing.T, logger *AuditLogger) auditAnchor {
	t.Helper()
	anchor, exists, err := logger.readAnchorLocked()
	if err != nil {
		t.Fatalf("read audit anchor: %v", err)
	}
	if !exists || anchor == nil {
		t.Fatal("audit anchor sidecar was not written")
	}
	return *anchor
}

func auditSegmentFilesForTest(t *testing.T, filePath string) []string {
	t.Helper()
	matches, err := filepath.Glob(filePath + ".*.json")
	if err != nil {
		t.Fatalf("glob audit segments: %v", err)
	}
	segments := make([]string, 0, len(matches))
	for _, match := range matches {
		if strings.HasSuffix(match, auditAnchorSuffix) {
			continue
		}
		segments = append(segments, match)
	}
	return segments
}

func logAuditEntriesForTest(t *testing.T, logger *AuditLogger, count int, tag string) {
	t.Helper()
	for i := 0; i < count; i++ {
		if _, err := logger.Log("aethel", "sys_exec_cmd", "system.exec", RiskHigh, "", "requested_approval", "test", tag); err != nil {
			t.Fatalf("audit log %d failed: %v", i, err)
		}
	}
}

func TestAuditRotationBoundsSegmentsAndKeepsChainVerifiable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := newAuditLoggerWithRetention(path, 4, 2)
	logAuditEntriesForTest(t, logger, 10, "rotation")

	segments := auditSegmentFilesForTest(t, path)
	if len(segments) != 2 {
		t.Fatalf("expected 2 retained segments, got %d: %v", len(segments), segments)
	}
	if got := len(logger.GetLogs()); got != 2 {
		t.Fatalf("current segment must be bounded to maxEntries, got %d entries", got)
	}
	anchor := loadAuditAnchorForTest(t, logger)
	if len(anchor.Segments) != 2 || anchor.HeadHash == auditGenesisHash {
		t.Fatalf("unexpected anchor after rotation: %+v", anchor)
	}
	current := logger.GetLogs()
	if current[0].PrevHash != anchor.HeadHash {
		t.Fatal("current segment does not continue at the anchor head")
	}

	reloaded := newAuditLoggerWithRetention(path, 4, 2)
	if err := reloaded.ValidateChain(); err != nil {
		t.Fatalf("chain across rotation did not verify: %v", err)
	}
	if tampered, _ := reloaded.Status(); tampered {
		t.Fatal("valid rotated chain reported as tampered")
	}
	if got := len(reloaded.GetLogs()); got != 2 {
		t.Fatalf("unexpected current segment after reload: %d entries", got)
	}
}

func TestAuditRotationPrunesToRetentionWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := newAuditLoggerWithRetention(path, 3, 2)
	logAuditEntriesForTest(t, logger, 15, "prune")

	segments := auditSegmentFilesForTest(t, path)
	if len(segments) != 2 {
		t.Fatalf("retention did not prune to 2 segments, got %d: %v", len(segments), segments)
	}
	anchor := loadAuditAnchorForTest(t, logger)
	if len(anchor.Segments) != 2 {
		t.Fatalf("anchor retained %d segments, want 2", len(anchor.Segments))
	}
	if anchor.BaseHash == auditGenesisHash {
		t.Fatal("pruned anchor did not move the verified base hash forward")
	}
	if err := newAuditLoggerWithRetention(path, 3, 2).ValidateChain(); err != nil {
		t.Fatalf("pruned retention window did not verify: %v", err)
	}
}

func TestAuditRotationContinuesAfterReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := newAuditLoggerWithRetention(path, 4, 3)
	logAuditEntriesForTest(t, logger, 9, "phase-one")

	reloaded := newAuditLoggerWithRetention(path, 4, 3)
	if err := reloaded.ValidateChain(); err != nil {
		t.Fatalf("reload verification failed: %v", err)
	}
	logAuditEntriesForTest(t, reloaded, 7, "phase-two")
	if err := newAuditLoggerWithRetention(path, 4, 3).ValidateChain(); err != nil {
		t.Fatalf("chain after reload+rotation did not verify: %v", err)
	}
}

func TestAuditRotationDetectsTamperedSegment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := newAuditLoggerWithRetention(path, 4, 2)
	logAuditEntriesForTest(t, logger, 6, "tamper-segment")

	segments := auditSegmentFilesForTest(t, path)
	if len(segments) == 0 {
		t.Fatal("no rotated segment available to tamper with")
	}
	data, sealed, err := ReadSealedFile(segments[0])
	if err != nil || !sealed {
		t.Fatalf("read sealed segment: sealed=%v err=%v", sealed, err)
	}
	var entries []AuditEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("decode segment: %v", err)
	}
	entries[0].Decision = "allowed"
	marshaled, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		t.Fatalf("marshal tampered segment: %v", err)
	}
	if err := WriteSealedFile(segments[0], marshaled); err != nil {
		t.Fatalf("write tampered segment: %v", err)
	}

	tampered := newAuditLoggerWithRetention(path, 4, 2)
	if err := tampered.ValidateChain(); err == nil {
		t.Fatal("tampered rotated segment was accepted")
	}
	if tamperedTampered, _ := tampered.Status(); !tamperedTampered {
		t.Fatal("tampered rotated segment did not lock the logger")
	}
	if _, err := tampered.Log("aethel", "fs_write_file", string(CapFsWrite), RiskHigh, "", "allowed", "test", "x"); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("logger accepted a write after tamper detection: %v", err)
	}
}

func TestAuditRotationDetectsMissingSegmentAndTamperedAnchor(t *testing.T) {
	t.Run("missing segment", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "audit.json")
		logger := newAuditLoggerWithRetention(path, 4, 2)
		logAuditEntriesForTest(t, logger, 6, "missing")
		segments := auditSegmentFilesForTest(t, path)
		if len(segments) == 0 {
			t.Fatal("no segment written")
		}
		if err := os.Remove(segments[0]); err != nil {
			t.Fatalf("remove segment: %v", err)
		}
		if err := newAuditLoggerWithRetention(path, 4, 2).ValidateChain(); err == nil {
			t.Fatal("missing rotated segment was accepted as a valid chain")
		}
	})
	t.Run("tampered anchor", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "audit.json")
		logger := newAuditLoggerWithRetention(path, 4, 2)
		logAuditEntriesForTest(t, logger, 6, "anchor")
		anchorPath := path + auditAnchorSuffix
		anchor := loadAuditAnchorForTest(t, logger)
		anchor.HeadHash = auditGenesisHash
		marshaled, err := json.MarshalIndent(anchor, "", "  ")
		if err != nil {
			t.Fatalf("marshal anchor: %v", err)
		}
		if err := WriteSealedFile(anchorPath, marshaled); err != nil {
			t.Fatalf("write tampered anchor: %v", err)
		}
		if err := newAuditLoggerWithRetention(path, 4, 2).ValidateChain(); err == nil {
			t.Fatal("tampered anchor was accepted")
		}
		if err := os.WriteFile(anchorPath, []byte(`{"version":1}`), 0600); err != nil {
			t.Fatalf("write unsealed anchor: %v", err)
		}
		if err := newAuditLoggerWithRetention(path, 4, 2).ValidateChain(); err == nil {
			t.Fatal("unauthenticated plaintext anchor was accepted")
		}
	})
}

func TestAuditRotationRecoversInterruptedResetWithoutDataLoss(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := newAuditLoggerWithRetention(path, 4, 2)
	logAuditEntriesForTest(t, logger, 5, "interrupted")
	segments := auditSegmentFilesForTest(t, path)
	if len(segments) != 1 {
		t.Fatalf("expected one rotated segment, got %v", segments)
	}
	// Simulate a crash between the anchor write and the empty-current write: the
	// current file still contains the already archived segment.
	rotated, err := os.ReadFile(segments[0])
	if err != nil {
		t.Fatalf("read rotated segment: %v", err)
	}
	if err := os.WriteFile(path, rotated, 0600); err != nil {
		t.Fatalf("simulate interrupted reset: %v", err)
	}

	healed := newAuditLoggerWithRetention(path, 4, 2)
	if err := healed.ValidateChain(); err != nil {
		t.Fatalf("interrupted rotation was not recovered: %v", err)
	}
	if tampered, _ := healed.Status(); tampered {
		t.Fatal("interrupted rotation locked a recoverable chain")
	}
	if got := len(healed.GetLogs()); got != 0 {
		t.Fatalf("duplicated archived segment stayed in memory: %d entries", got)
	}
	logAuditEntriesForTest(t, healed, 3, "after-heal")
	if err := newAuditLoggerWithRetention(path, 4, 2).ValidateChain(); err != nil {
		t.Fatalf("chain after recovery did not verify: %v", err)
	}
}

func TestAuditRotationBoundsDiskAndMemoryGrowth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := newAuditLoggerWithRetention(path, 5, 3)
	for i := 0; i < 60; i++ {
		logAuditEntriesForTest(t, logger, 1, "growth")
		if got := len(logger.GetLogs()); got > 5 {
			t.Fatalf("current segment exceeded the bound at entry %d: %d", i, got)
		}
	}
	segments := auditSegmentFilesForTest(t, path)
	if len(segments) > 3 {
		t.Fatalf("segment retention exceeded: %v", segments)
	}
	for _, segment := range segments {
		data, sealed, err := ReadSealedFile(segment)
		if err != nil || !sealed {
			t.Fatalf("read segment %s: sealed=%v err=%v", segment, sealed, err)
		}
		entries, err := decodeAuditEntries(data)
		if err != nil {
			t.Fatalf("decode segment %s: %v", segment, err)
		}
		if len(entries) > 5 {
			t.Fatalf("segment %s exceeds entry bound: %d", segment, len(entries))
		}
	}
	if err := newAuditLoggerWithRetention(path, 5, 3).ValidateChain(); err != nil {
		t.Fatalf("bounded chain did not verify: %v", err)
	}
}

func TestAuditRotationMigratesLegacySealedTrail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	legacy := make([]AuditEntry, 0, 3)
	previous := auditGenesisHash
	for i := 0; i < 3; i++ {
		entry := AuditEntry{
			Timestamp:    time.Unix(int64(1700000000+i), 0).UTC(),
			Actor:        "aethel",
			Operation:    "fs_read_file",
			Target:       string(CapFsRead),
			Risk:         RiskLow,
			Decision:     "allowed",
			Reason:       "legacy",
			InputSummary: "legacy-raw-arguments",
			PrevHash:     previous,
		}
		entry.Hash = entry.computeHash(previous)
		previous = entry.Hash
		legacy = append(legacy, entry)
	}
	marshaled, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatalf("marshal legacy trail: %v", err)
	}
	if err := WriteSealedFile(path, marshaled); err != nil {
		t.Fatalf("write legacy trail: %v", err)
	}

	logger := newAuditLoggerWithRetention(path, 2, 2)
	if err := logger.ValidateChain(); err != nil {
		t.Fatalf("legacy trail did not verify/migrate: %v", err)
	}
	logAuditEntriesForTest(t, logger, 5, "migration")
	if err := newAuditLoggerWithRetention(path, 2, 2).ValidateChain(); err != nil {
		t.Fatalf("migrated trail did not verify after rotation: %v", err)
	}
}

func TestAuditRotationDetectsDeletedTrailHead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := newAuditLoggerWithRetention(path, 4, 2)
	logAuditEntriesForTest(t, logger, 6, "deleted-head")
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove current segment: %v", err)
	}
	if err := os.Remove(path + auditAnchorSuffix); err != nil {
		t.Fatalf("remove anchor: %v", err)
	}
	if err := newAuditLoggerWithRetention(path, 4, 2).ValidateChain(); err == nil {
		t.Fatal("deleted trail head was accepted while rotated segments survived")
	}

	clean := newAuditLoggerWithRetention(filepath.Join(t.TempDir(), "audit.json"), 4, 2)
	if err := clean.ValidateChain(); err != nil {
		t.Fatalf("fresh audit trail was rejected: %v", err)
	}
}

func TestAuditLoggerConcurrentLogAndRotationIsRaceFree(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	logger := newAuditLoggerWithRetention(path, 7, 2)
	const workers, perWorker = 6, 25

	var wait sync.WaitGroup
	errs := make(chan error, workers*perWorker)
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for i := 0; i < perWorker; i++ {
				if _, err := logger.Log("aethel", "sys_exec_cmd", "system.exec", RiskHigh, "", "requested_approval", "concurrent", "payload"); err != nil {
					errs <- err
				}
			}
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent audit write failed: %v", err)
	}
	if got := len(logger.GetLogs()); got > 7 {
		t.Fatalf("current segment exceeded bound under concurrency: %d", got)
	}
	reloaded := newAuditLoggerWithRetention(path, 7, 2)
	if err := reloaded.ValidateChain(); err != nil {
		t.Fatalf("concurrent chain did not verify: %v", err)
	}
	if tampered, _ := reloaded.Status(); tampered {
		t.Fatal("concurrent writes were reported as tampering")
	}
	if segments := auditSegmentFilesForTest(t, path); len(segments) > 2 {
		t.Fatalf("retention exceeded under concurrency: %v", segments)
	}
}
