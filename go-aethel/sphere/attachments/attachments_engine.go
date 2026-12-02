// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/attachments/attachments_engine.go
// Purpose: Content-addressed binary attachment store for Sphere objects (SPH-035).
//
// Design constraints that come from the threat model:
//
//   - The blob file name is the SHA-256 of the bytes, never the uploader's file name, so no
//     user string ever becomes a path. The display name is metadata only.
//   - Every read re-hashes the blob. A truncated or replaced file is refused instead of
//     served; the caller gets ErrIntegrity.
//   - Size and emptiness are enforced before anything is written.
//   - The owner object must exist and be live, so an attachment cannot dangle.
//   - Deleting an attachment is a tombstone (the metadata is withdrawn). The blob is kept
//     until PruneOrphanBlobs runs, because a shared content-addressed file may still be
//     referenced by another record; the prune removes only blobs no live record references.
//
// Serving is the handler's job. It always uses application/octet-stream plus nosniff and an
// attachment disposition, because the declared content type is untrusted.

package attachments

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go-aethel/sphere"
)

const (
	// MaxAttachmentBytes bounds one blob. Large enough for documents and images, small
	// enough that an upload cannot exhaust the workspace disk in one request.
	MaxAttachmentBytes = 16 << 20
	// MaxAttachmentStoreBytes bounds the whole blob directory (2 GiB by default). The
	// measurement exists since batch 40; from batch 46 the store refuses to grow past it.
	MaxAttachmentStoreBytes = 2 << 30

	maxFileNameRunes    = 160
	maxContentTypeRunes = 120
)

// ErrIntegrity is returned when a stored blob no longer matches its recorded SHA-256/size.
var ErrIntegrity = errors.New("attachments: stored blob failed its integrity check")

// Engine persists attachment metadata as Sphere objects and the bytes as blobs.
type Engine struct {
	store      *sphere.ObjectStore
	blobDir    string
	quotaBytes int64
	// ioMu serialises the mutating operations (Save, Delete, PruneOrphanBlobs) so a prune
	// cannot delete a blob between the blob write and its metadata Put. It is deliberately
	// held across disk I/O: it serialises writers, not readers.
	ioMu sync.Mutex
}

// NewEngine returns an engine over the object store and a blob directory with the default
// store quota (MaxAttachmentStoreBytes).
func NewEngine(store *sphere.ObjectStore, blobDir string) *Engine {
	return NewEngineWithQuota(store, blobDir, MaxAttachmentStoreBytes)
}

// NewEngineWithQuota returns an engine with an explicit store quota. A non-positive quota
// falls back to the default; the constructor exists so tests (and the settings surface) can
// exercise the limit without writing 2 GiB. Operator-supplied values are validated through
// ValidateQuotaBytes and applied with SetQuotaBytes; this constructor accepts any positive
// value because a test legitimately uses a quota of a few bytes.
func NewEngineWithQuota(store *sphere.ObjectStore, blobDir string, quotaBytes int64) *Engine {
	if quotaBytes <= 0 {
		quotaBytes = MaxAttachmentStoreBytes
	}
	return &Engine{store: store, blobDir: blobDir, quotaBytes: quotaBytes}
}

func (e *Engine) storeReady() error {
	if e == nil {
		return errors.New("attachments: engine is not initialised")
	}
	if e.store == nil {
		return errors.New("attachments: object store is not initialised")
	}
	if strings.TrimSpace(e.blobDir) == "" {
		return errors.New("attachments: blob directory is not configured")
	}
	return nil
}

// Save stores data as an attachment of objectID and returns its metadata.
func (e *Engine) Save(objectID string, fileName string, contentType string, data []byte) (*sphere.AttachmentObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	e.ioMu.Lock()
	defer e.ioMu.Unlock()
	objectID = strings.TrimSpace(objectID)
	if objectID == "" {
		return nil, errors.New("attachments: object_id is required")
	}
	owner, exists := e.store.Get(objectID)
	if !exists {
		return nil, fmt.Errorf("attachments: owner object %q not found", objectID)
	}
	if len(data) == 0 {
		return nil, errors.New("attachments: file is empty")
	}
	if len(data) > MaxAttachmentBytes {
		return nil, fmt.Errorf("attachments: file exceeds %d bytes", MaxAttachmentBytes)
	}

	name := sanitizeFileName(fileName)
	declaredType := sanitizeContentType(contentType)
	if declaredType == "" {
		// DetectContentType returns parameters ("text/html; charset=utf-8"); normalize it
		// through the same bounded, parameter-free path as a declared value.
		declaredType = sanitizeContentType(http.DetectContentType(data))
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	// Quota check after the hash and before the write: an existing identical blob costs no
	// additional disk, so re-saving known content is allowed at the limit.
	if e.quotaBytes > 0 {
		if _, statErr := os.Stat(e.blobPath(hash)); statErr != nil {
			usage, usageErr := e.statsLocked()
			if usageErr != nil {
				return nil, fmt.Errorf("attachments: storage usage could not be measured: %w", usageErr)
			}
			if usage.BlobBytes+int64(len(data)) > e.quotaBytes {
				return nil, fmt.Errorf("attachments: storage quota exceeded (%d of %d bytes used)", usage.BlobBytes, e.quotaBytes)
			}
		}
	}
	if err := e.writeBlob(hash, data); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	attachment := &sphere.AttachmentObject{
		ID:          sphere.GenerateID("ATT"),
		ObjectID:    objectID,
		FileName:    name,
		ContentType: declaredType,
		SizeBytes:   int64(len(data)),
		SHA256:      hash,
		CreatedAt:   now,
	}
	payload, err := json.Marshal(attachment)
	if err != nil {
		return nil, fmt.Errorf("attachments: metadata could not be serialised: %w", err)
	}
	desktop := owner.Desktop
	if desktop == "" {
		desktop = sphere.DesktopWork
	}
	object := &sphere.SphereObject{
		ID:        attachment.ID,
		Type:      sphere.TypeAttachment,
		Title:     name,
		Summary:   summarize(declaredType, int64(len(data))),
		Desktop:   desktop,
		Tags:      []string{"attachment", strings.ToLower(strings.Split(declaredType, "/")[0])},
		Data:      payload,
		CreatedAt: now,
		UpdatedAt: now,
		SourceApp: "attachments",
	}
	if err := e.store.Put(object); err != nil {
		return nil, fmt.Errorf("attachments: metadata could not be stored: %w", err)
	}
	return attachment, nil
}

// Get returns attachment metadata. Ids of other object types are refused.
func (e *Engine) Get(id string) (*sphere.AttachmentObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("attachments: id is required")
	}
	object, exists := e.store.Get(id)
	if !exists || object.Type != sphere.TypeAttachment {
		return nil, fmt.Errorf("attachments: attachment %q not found", id)
	}
	var attachment sphere.AttachmentObject
	if err := json.Unmarshal(object.Data, &attachment); err != nil {
		return nil, fmt.Errorf("attachments: stored metadata is not readable: %w", err)
	}
	return &attachment, nil
}

// ListByObject returns the live attachments of one object, newest first.
func (e *Engine) ListByObject(objectID string) ([]*sphere.AttachmentObject, error) {
	if err := e.storeReady(); err != nil {
		return nil, err
	}
	objectID = strings.TrimSpace(objectID)
	if objectID == "" {
		return nil, errors.New("attachments: object_id is required")
	}
	objects := e.store.List(sphere.TypeAttachment, "", "")
	result := make([]*sphere.AttachmentObject, 0, len(objects))
	for _, object := range objects {
		var attachment sphere.AttachmentObject
		if err := json.Unmarshal(object.Data, &attachment); err != nil {
			continue
		}
		if attachment.ObjectID == objectID {
			result = append(result, &attachment)
		}
	}
	sort.SliceStable(result, func(left, right int) bool {
		return result[left].CreatedAt.After(result[right].CreatedAt)
	})
	return result, nil
}

// Open returns metadata and bytes after verifying the stored blob against its hash.
func (e *Engine) Open(id string) (*sphere.AttachmentObject, []byte, error) {
	attachment, err := e.Get(id)
	if err != nil {
		return nil, nil, err
	}
	if len(attachment.SHA256) != 64 {
		return nil, nil, fmt.Errorf("%w: recorded hash is malformed", ErrIntegrity)
	}
	path := e.blobPath(attachment.SHA256)
	handle, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("%w: blob is missing", ErrIntegrity)
		}
		return nil, nil, fmt.Errorf("attachments: blob could not be opened: %w", err)
	}
	defer handle.Close()

	// Read one byte past the recorded size so a grown blob is detected without buffering
	// an arbitrary file into memory.
	limited := io.LimitReader(handle, attachment.SizeBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, nil, fmt.Errorf("attachments: blob could not be read: %w", err)
	}
	if int64(len(data)) != attachment.SizeBytes {
		return nil, nil, fmt.Errorf("%w: expected %d bytes, found %d", ErrIntegrity, attachment.SizeBytes, len(data))
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != attachment.SHA256 {
		return nil, nil, fmt.Errorf("%w: sha256 mismatch", ErrIntegrity)
	}
	return attachment, data, nil
}

// Delete withdraws the metadata record. The blob is reclaimed by the next PruneOrphanBlobs.
func (e *Engine) Delete(id string) error {
	if err := e.storeReady(); err != nil {
		return err
	}
	e.ioMu.Lock()
	defer e.ioMu.Unlock()
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("attachments: id is required")
	}
	object, exists := e.store.Get(id)
	if !exists || object.Type != sphere.TypeAttachment {
		return fmt.Errorf("attachments: attachment %q not found", id)
	}
	deleted, err := e.store.Delete(id)
	if err != nil {
		return fmt.Errorf("attachments: attachment could not be deleted: %w", err)
	}
	if !deleted {
		return fmt.Errorf("attachments: attachment %q not found", id)
	}
	return nil
}

// PruneOrphanBlobs removes blob files that no live attachment record references, plus stale
// temporary files from interrupted writes. Unknown files whose name is not a SHA-256 blob name
// are left alone. If any attachment metadata cannot be decoded the prune aborts before
// deleting anything: an unknown reference must never be treated as unreferenced.
//
// It is safe against concurrent Save/Delete in this process because all three share e.mu.
func (e *Engine) PruneOrphanBlobs() (int, error) {
	if err := e.storeReady(); err != nil {
		return 0, err
	}
	e.ioMu.Lock()
	defer e.ioMu.Unlock()

	referenced, _, _, err := e.liveBlobHashes()
	if err != nil {
		return 0, err
	}

	entries, err := os.ReadDir(e.blobDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("attachments: blob directory could not be listed: %w", err)
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		path := filepath.Join(e.blobDir, name)
		if strings.HasPrefix(name, ".attachment-") {
			// Leftover of an interrupted write; no metadata can reference it.
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return removed, fmt.Errorf("attachments: stale temporary file could not be removed: %w", err)
			}
			removed++
			continue
		}
		hash := blobHash(name)
		if hash == "" {
			continue
		}
		if _, live := referenced[hash]; live {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return removed, fmt.Errorf("attachments: orphan blob could not be removed: %w", err)
		}
		removed++
	}
	return removed, nil
}

// blobHash returns the SHA-256 part of a "<sha256>.bin" blob file name, or "" when the name
// is not one of this engine's blobs.
func blobHash(name string) string {
	if !strings.HasSuffix(name, ".bin") {
		return ""
	}
	hash := strings.TrimSuffix(name, ".bin")
	if !isSHA256Hex(hash) {
		return ""
	}
	return hash
}

// isSHA256Hex reports whether value is a lowercase hex SHA-256 digest.
func isSHA256Hex(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func (e *Engine) blobPath(hash string) string {
	return filepath.Join(e.blobDir, hash+".bin")
}

// writeBlob writes content-addressed bytes atomically. An existing file is verified before
// it is reused; a corrupted file is replaced rather than trusted.
func (e *Engine) writeBlob(hash string, data []byte) error {
	if err := os.MkdirAll(e.blobDir, 0700); err != nil {
		return fmt.Errorf("attachments: blob directory unavailable: %w", err)
	}
	path := e.blobPath(hash)
	if existing, err := os.ReadFile(path); err == nil {
		if sha256.Sum256(existing) == sha256.Sum256(data) && len(existing) == len(data) {
			return nil
		}
		// Fall through and replace the corrupted blob atomically.
	}

	temp, err := os.CreateTemp(e.blobDir, ".attachment-*.tmp")
	if err != nil {
		return fmt.Errorf("attachments: temporary blob could not be created: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return fmt.Errorf("attachments: blob permissions could not be set: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("attachments: blob could not be written: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("attachments: blob could not be synchronised: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("attachments: blob could not be closed: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("attachments: blob could not be committed: %w", err)
	}
	return nil
}

// sanitizeFileName produces a display name that is safe in a header and in logs. It never
// becomes a path; blob files are named by hash.
func sanitizeFileName(value string) string {
	value = strings.ReplaceAll(strings.TrimSpace(value), "\\", "/")
	if index := strings.LastIndex(value, "/"); index >= 0 {
		value = value[index+1:]
	}
	var builder strings.Builder
	lastUnderscore := false
	for _, runeValue := range value {
		safe := (runeValue >= 'a' && runeValue <= 'z') ||
			(runeValue >= 'A' && runeValue <= 'Z') ||
			(runeValue >= '0' && runeValue <= '9') ||
			runeValue == '.' || runeValue == '-' || runeValue == '_' || runeValue == ' ' ||
			runeValue == '(' || runeValue == ')' || runeValue == 'ä' || runeValue == 'ö' ||
			runeValue == 'ü' || runeValue == 'Ä' || runeValue == 'Ö' || runeValue == 'Ü' ||
			runeValue == 'ß'
		if safe {
			builder.WriteRune(runeValue)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore {
			builder.WriteByte('_')
			lastUnderscore = true
		}
	}
	name := strings.Trim(builder.String(), " ._-")
	if name == "" {
		return "anhang.bin"
	}
	if utf8.RuneCountInString(name) > maxFileNameRunes {
		// Trim once more after truncation: cutting at the limit can leave a trailing
		// separator that the first trim could not see. The fuzz test caught this.
		runes := []rune(name)
		name = strings.Trim(string(runes[:maxFileNameRunes]), " ._-")
		if name == "" {
			return "anhang.bin"
		}
	}
	return name
}

// sanitizeContentType keeps a bounded, parameter-free media type for metadata. It is never
// trusted for serving; the download handler uses application/octet-stream regardless.
func sanitizeContentType(value string) string {
	value = strings.TrimSpace(value)
	if index := strings.IndexByte(value, ';'); index >= 0 {
		value = strings.TrimSpace(value[:index])
	}
	if value == "" || utf8.RuneCountInString(value) > maxContentTypeRunes {
		return ""
	}
	for _, runeValue := range value {
		if runeValue <= ' ' || runeValue >= 0x7f || runeValue == '"' || runeValue == '\\' {
			return ""
		}
	}
	if !strings.Contains(value, "/") {
		return ""
	}
	return strings.ToLower(value)
}

func summarize(contentType string, size int64) string {
	return fmt.Sprintf("%s · %s", contentType, humanBytes(size))
}

func humanBytes(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	divisor, exponent := int64(unit), 0
	for value := size / unit; value >= unit; value /= unit {
		divisor *= unit
		exponent++
	}
	return fmt.Sprintf("%.1f %cB", float64(size)/float64(divisor), "KMGTPE"[exponent])
}
