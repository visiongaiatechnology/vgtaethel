// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/attachments/stats.go
// Purpose: Measured storage statistics for the attachment store (SPH-035 follow-up).
//
// The blob prune exists (batch 33) but nothing measured how much disk the store uses: the
// open item said "disk growth is unmeasured". Stats reports live metadata, the blob files on
// disk with their bytes, and the orphan share that a prune would reclaim. It never mutates
// anything.
//
// Foreign files whose name is not a "<sha256>.bin" blob are not counted as attachment blobs;
// stale ".attachment-*" temporaries are counted as orphan bytes because a prune removes them.

package attachments

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"go-aethel/sphere"
)

// AttachmentStats is one measurement of the attachment store.
type AttachmentStats struct {
	// LiveObjects and LiveBytes describe the metadata the store references.
	LiveObjects int   `json:"live_objects"`
	LiveBytes   int64 `json:"live_bytes"`
	// BlobFiles and BlobBytes describe the content-addressed files actually on disk.
	BlobFiles int   `json:"blob_files"`
	BlobBytes int64 `json:"blob_bytes"`
	// QuotaBytes is the enforced store limit; 0 would mean unlimited, which the constructors
	// do not produce.
	QuotaBytes int64 `json:"quota_bytes"`
	// OrphanFiles/OrphanBytes are the share no live record references (plus stale temporaries)
	// that PruneOrphanBlobs would remove.
	OrphanFiles int   `json:"orphan_files"`
	OrphanBytes int64 `json:"orphan_bytes"`
}

// Stats measures the store. It is safe against concurrent Save/Delete/Prune in this process.
func (e *Engine) Stats() (AttachmentStats, error) {
	if err := e.storeReady(); err != nil {
		return AttachmentStats{}, err
	}
	e.ioMu.Lock()
	defer e.ioMu.Unlock()
	return e.statsLocked()
}

// statsLocked is the measurement body; callers already hold e.ioMu.
func (e *Engine) statsLocked() (AttachmentStats, error) {
	referenced, liveObjects, liveBytes, err := e.liveBlobHashes()
	if err != nil {
		return AttachmentStats{}, err
	}
	stats := AttachmentStats{LiveObjects: liveObjects, LiveBytes: liveBytes, QuotaBytes: e.quotaBytes}

	entries, err := os.ReadDir(e.blobDir)
	if err != nil {
		if os.IsNotExist(err) {
			return stats, nil
		}
		return stats, fmt.Errorf("attachments: blob directory could not be listed: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return stats, fmt.Errorf("attachments: blob entry could not be inspected: %w", infoErr)
		}
		name := entry.Name()
		size := info.Size()
		if strings.HasPrefix(name, ".attachment-") {
			// Stale temporary file: a prune removes it, so it is orphan bytes.
			stats.OrphanFiles++
			stats.OrphanBytes += size
			continue
		}
		hash := blobHash(name)
		if hash == "" {
			// Not this engine's file; never counted and never removed.
			continue
		}
		stats.BlobFiles++
		stats.BlobBytes += size
		if _, live := referenced[hash]; !live {
			stats.OrphanFiles++
			stats.OrphanBytes += size
		}
	}
	return stats, nil
}

// liveBlobHashes returns the referenced SHA-256 set plus the live object count and live byte
// total. It aborts on unreadable metadata instead of guessing, matching PruneOrphanBlobs.
func (e *Engine) liveBlobHashes() (map[string]struct{}, int, int64, error) {
	referenced := make(map[string]struct{})
	liveObjects := 0
	var liveBytes int64
	for _, object := range e.store.List(sphere.TypeAttachment, "", "") {
		if object == nil {
			continue
		}
		var attachment sphere.AttachmentObject
		if err := json.Unmarshal(object.Data, &attachment); err != nil {
			return nil, 0, 0, fmt.Errorf("attachments: metadata of %q is unreadable; statistics aborted", object.ID)
		}
		if !isSHA256Hex(attachment.SHA256) {
			return nil, 0, 0, errors.New("attachments: attachment metadata has no valid blob hash; statistics aborted")
		}
		referenced[attachment.SHA256] = struct{}{}
		liveObjects++
		liveBytes += attachment.SizeBytes
	}
	return referenced, liveObjects, liveBytes, nil
}
