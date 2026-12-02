package attachments

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go-aethel/sphere"
)

func newTestAttachmentEngine(t *testing.T, dir string) (*Engine, *sphere.ObjectStore, string) {
	t.Helper()
	service, err := sphere.NewService(dir)
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	blobDir := filepath.Join(dir, "attachments")
	return NewEngine(store, blobDir), store, blobDir
}

func putOwner(t *testing.T, store *sphere.ObjectStore, id string, objectType sphere.ObjectType, title string) {
	t.Helper()
	object := &sphere.SphereObject{ID: id, Type: objectType, Title: title, Data: json.RawMessage(`{}`)}
	if err := store.Put(object); err != nil {
		t.Fatalf("put owner %s: %v", id, err)
	}
}

func TestAttachmentSaveOpenRoundTrip(t *testing.T) {
	engine, store, blobDir := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "Dokument A")

	payload := []byte("<h1>Beweis</h1>")
	saved, err := engine.Save("DOC-A", "beweis.html", "text/html; charset=utf-8", payload)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !strings.HasPrefix(saved.ID, "ATT-") {
		t.Fatalf("attachment id %q does not use the generated attachment prefix", saved.ID)
	}
	if saved.ObjectID != "DOC-A" || saved.SizeBytes != int64(len(payload)) || len(saved.SHA256) != 64 {
		t.Fatalf("metadata is incomplete: %+v", saved)
	}
	if saved.ContentType != "text/html" {
		t.Fatalf("declared content type was not normalized: %q", saved.ContentType)
	}
	blobPath := filepath.Join(blobDir, saved.SHA256+".bin")
	if _, err := os.Stat(blobPath); err != nil {
		t.Fatalf("blob is not content-addressed on disk: %v", err)
	}

	meta, data, err := engine.Open(saved.ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if meta.ID != saved.ID || !bytes.Equal(data, payload) {
		t.Fatalf("round-trip mismatch: %+v %q", meta, data)
	}
}

func TestAttachmentFileNameSanitizationAndDedupe(t *testing.T) {
	engine, store, blobDir := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")
	putOwner(t, store, "DOC-B", sphere.TypeDocument, "B")

	payload := []byte("same bytes")
	first, err := engine.Save("DOC-A", `..\..\passwd.txt`, "text/plain", payload)
	if err != nil {
		t.Fatalf("first save: %v", err)
	}
	if strings.ContainsAny(first.FileName, "\\/") || strings.Contains(first.FileName, "..") {
		t.Fatalf("file name was not sanitized: %q", first.FileName)
	}
	second, err := engine.Save("DOC-B", "other.txt", "text/plain", payload)
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if second.SHA256 != first.SHA256 || second.ID == first.ID {
		t.Fatalf("dedupe contract broken: %+v vs %+v", first, second)
	}
	entries, err := os.ReadDir(blobDir)
	if err != nil {
		t.Fatalf("read blob dir: %v", err)
	}
	blobCount := 0
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".bin") {
			blobCount++
		}
	}
	if blobCount != 1 {
		t.Fatalf("identical bytes produced %d blobs, want 1", blobCount)
	}

	unsafeName, err := engine.Save("DOC-A", `report<>:"|?*.pdf`, "application/pdf", []byte("pdf"))
	if err != nil {
		t.Fatalf("unsafe-name save: %v", err)
	}
	for _, forbidden := range []string{"<", ">", ":", `"`, "|", "?", "*"} {
		if strings.Contains(unsafeName.FileName, forbidden) {
			t.Fatalf("file name kept %q: %q", forbidden, unsafeName.FileName)
		}
	}
}

func TestAttachmentValidationRefusesBadUploads(t *testing.T) {
	engine, store, _ := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")

	cases := []struct {
		name     string
		objectID string
		data     []byte
	}{
		{"missing owner", "DOC-MISSING", []byte("x")},
		{"empty object id", "  ", []byte("x")},
		{"empty file", "DOC-A", nil},
		{"oversized", "DOC-A", make([]byte, MaxAttachmentBytes+1)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := engine.Save(testCase.objectID, "file.bin", "application/octet-stream", testCase.data); err == nil {
				t.Fatalf("%s was accepted", testCase.name)
			}
		})
	}
	list, err := engine.ListByObject("DOC-A")
	if err != nil {
		t.Fatalf("ListByObject: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("a refused upload stored %d attachments", len(list))
	}
}

func TestAttachmentIntegrityFailsClosed(t *testing.T) {
	engine, store, blobDir := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")
	saved, err := engine.Save("DOC-A", "beweis.bin", "application/octet-stream", []byte("original bytes"))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	blobPath := filepath.Join(blobDir, saved.SHA256+".bin")
	if err := os.WriteFile(blobPath, []byte("tampered bytes"), 0600); err != nil {
		t.Fatalf("tamper blob: %v", err)
	}
	if _, _, err := engine.Open(saved.ID); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("tampered blob was not refused with ErrIntegrity: %v", err)
	}

	// A corrected file is served again: the check is about integrity, not a one-way lock.
	if err := os.WriteFile(blobPath, []byte("original bytes"), 0600); err != nil {
		t.Fatalf("restore blob: %v", err)
	}
	if _, data, err := engine.Open(saved.ID); err != nil || string(data) != "original bytes" {
		t.Fatalf("restored blob could not be opened: %v", err)
	}
}

func TestAttachmentListDeleteAndTypeGuard(t *testing.T) {
	engine, store, blobDir := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")
	putOwner(t, store, "DOC-B", sphere.TypeDocument, "B")

	older, err := engine.Save("DOC-A", "a1.bin", "application/octet-stream", []byte("eins"))
	if err != nil {
		t.Fatalf("first save: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	newer, err := engine.Save("DOC-A", "a2.bin", "application/octet-stream", []byte("zwei"))
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if _, err := engine.Save("DOC-B", "b1.bin", "application/octet-stream", []byte("drei")); err != nil {
		t.Fatalf("third save: %v", err)
	}

	list, err := engine.ListByObject("DOC-A")
	if err != nil {
		t.Fatalf("ListByObject: %v", err)
	}
	if len(list) != 2 || list[0].ID != newer.ID || list[1].ID != older.ID {
		t.Fatalf("attachment list is not newest-first for the owner: %+v", list)
	}

	if err := engine.Delete(newer.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := engine.Get(newer.ID); err == nil {
		t.Fatal("deleted attachment metadata is still readable")
	}
	list, _ = engine.ListByObject("DOC-A")
	if len(list) != 1 {
		t.Fatalf("deleted attachment still listed: %d", len(list))
	}
	blobPath := filepath.Join(blobDir, newer.SHA256+".bin")
	if _, err := os.Stat(blobPath); err != nil {
		t.Fatalf("tombstone deleted the shared blob: %v", err)
	}

	// The delete path must not withdraw the owner object.
	if err := engine.Delete("DOC-A"); err == nil {
		t.Fatal("Delete accepted a document id")
	}
	if _, exists := store.Get("DOC-A"); !exists {
		t.Fatal("attachment delete removed the owner")
	}
	if _, err := engine.Get("DOC-A"); err == nil {
		t.Fatal("Get returned a document through the attachments engine")
	}
}

func TestAttachmentSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	engine, store, _ := newTestAttachmentEngine(t, dir)
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")
	saved, err := engine.Save("DOC-A", "notiz.txt", "text/plain", []byte("persistiert"))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	restarted, _, _ := newTestAttachmentEngine(t, dir)
	meta, data, err := restarted.Open(saved.ID)
	if err != nil {
		t.Fatalf("Open after restart: %v", err)
	}
	if meta.ObjectID != "DOC-A" || string(data) != "persistiert" {
		t.Fatalf("attachment did not survive restart: %+v %q", meta, data)
	}
}

func TestAttachmentStoreQuotaIsEnforced(t *testing.T) {
	dir := t.TempDir()
	service, err := sphere.NewService(dir)
	if err != nil {
		t.Fatalf("sphere.NewService: %v", err)
	}
	store := service.GetStore()
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")
	// Tiny quota so the limit is provable without writing gigabytes.
	engine := NewEngineWithQuota(store, filepath.Join(dir, "attachments"), 8)

	first := []byte("12345")
	if _, err := engine.Save("DOC-A", "eins.txt", "text/plain", first); err != nil {
		t.Fatalf("first save under quota: %v", err)
	}
	if _, err := engine.Save("DOC-A", "zwei.txt", "text/plain", []byte("67890")); err == nil {
		t.Fatal("a save past the store quota was accepted")
	} else if !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("quota error is not descriptive: %v", err)
	}
	// Identical content already exists as a blob, so re-saving it costs no additional disk
	// and must stay possible at the limit.
	if _, err := engine.Save("DOC-A", "eins-kopie.txt", "text/plain", first); err != nil {
		t.Fatalf("re-saving existing content at the quota limit was refused: %v", err)
	}

	stats, err := engine.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.QuotaBytes != 8 {
		t.Fatalf("stats do not report the enforced quota: %+v", stats)
	}
	if stats.BlobBytes != int64(len(first)) {
		t.Fatalf("blob usage = %d, want %d (re-save must not grow disk)", stats.BlobBytes, len(first))
	}
}

func TestAttachmentStatsMeasureStorageAndOrphans(t *testing.T) {
	engine, store, blobDir := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")

	first, err := engine.Save("DOC-A", "eins.txt", "text/plain", []byte("eins"))
	if err != nil {
		t.Fatalf("Save first: %v", err)
	}
	second, err := engine.Save("DOC-A", "zwei.txt", "text/plain", []byte("zwei!"))
	if err != nil {
		t.Fatalf("Save second: %v", err)
	}
	if err := engine.Delete(first.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	// Foreign files are never counted as attachment blobs; stale temporaries are orphan bytes.
	if err := os.WriteFile(filepath.Join(blobDir, "notes.txt"), []byte("fremd"), 0600); err != nil {
		t.Fatalf("write foreign: %v", err)
	}
	if err := os.WriteFile(filepath.Join(blobDir, ".attachment-9.tmp"), []byte("tmp"), 0600); err != nil {
		t.Fatalf("write stale temp: %v", err)
	}

	stats, err := engine.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.LiveObjects != 1 || stats.LiveBytes != int64(len("zwei!")) {
		t.Fatalf("live metadata statistics are wrong: %+v", stats)
	}
	if stats.QuotaBytes != MaxAttachmentStoreBytes {
		t.Fatalf("default quota = %d, want %d", stats.QuotaBytes, MaxAttachmentStoreBytes)
	}
	if stats.BlobFiles != 2 {
		t.Fatalf("blob file count = %d, want 2 (foreign file excluded)", stats.BlobFiles)
	}
	if stats.BlobBytes != int64(len("eins")+len("zwei!")) {
		t.Fatalf("blob byte count = %d", stats.BlobBytes)
	}
	if stats.OrphanFiles != 2 || stats.OrphanBytes != int64(len("eins")+len("tmp")) {
		t.Fatalf("orphan statistics do not match the deleted blob and stale temp: %+v", stats)
	}
	if second.ID == "" {
		t.Fatal("second attachment lost its id")
	}

	if _, err := engine.PruneOrphanBlobs(); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	after, err := engine.Stats()
	if err != nil {
		t.Fatalf("Stats after prune: %v", err)
	}
	if after.OrphanFiles != 0 || after.OrphanBytes != 0 {
		t.Fatalf("orphans survived the prune according to stats: %+v", after)
	}
	if after.LiveObjects != 1 || after.BlobFiles != 1 {
		t.Fatalf("prune damaged the live store: %+v", after)
	}
}

func TestAttachmentStatsAbortOnUnreadableMetadata(t *testing.T) {
	engine, store, _ := newTestAttachmentEngine(t, t.TempDir())
	if err := store.Put(&sphere.SphereObject{ID: "ATT-BROKEN", Type: sphere.TypeAttachment, Title: "broken", Data: []byte(`{"sha256":123}`)}); err != nil {
		t.Fatalf("Put broken metadata: %v", err)
	}
	if _, err := engine.Stats(); err == nil {
		t.Fatal("statistics reported success despite unreadable attachment metadata")
	}
}

func TestSanitizeFileNameTrimsAfterTruncation(t *testing.T) {
	// Regression from the fuzz campaign: a name at the rune limit ending in a space was cut
	// after the first trim and kept the trailing separator.
	name := sanitizeFileName(strings.Repeat("0", maxFileNameRunes-1) + " rest")
	if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, "_") || strings.HasSuffix(name, "-") {
		t.Fatalf("truncated name keeps a trailing separator: %q", name)
	}
	if runes := utf8.RuneCountInString(name); runes > maxFileNameRunes {
		t.Fatalf("truncated name has %d runes", runes)
	}
	if name == "" {
		t.Fatal("truncation produced an empty name instead of the fallback")
	}
}

func TestAttachmentEngineRefusesWithoutConfiguration(t *testing.T) {
	engine := NewEngine(nil, "")
	if _, err := engine.Save("DOC-A", "x.bin", "application/octet-stream", []byte("x")); err == nil {
		t.Fatal("Save without store reported success")
	}
	var absent *Engine
	if _, err := absent.Get("ATT-1"); err == nil {
		t.Fatal("nil engine reported success")
	}
}

func TestPruneOrphanBlobsRemovesOnlyUnreferencedBlobs(t *testing.T) {
	engine, store, blobDir := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")

	first, err := engine.Save("DOC-A", "eins.txt", "text/plain", []byte("eins"))
	if err != nil {
		t.Fatalf("Save first: %v", err)
	}
	second, err := engine.Save("DOC-A", "zwei.txt", "text/plain", []byte("zwei"))
	if err != nil {
		t.Fatalf("Save second: %v", err)
	}
	foreign := filepath.Join(blobDir, "notes.txt")
	if err := os.WriteFile(foreign, []byte("fremd"), 0600); err != nil {
		t.Fatalf("write foreign file: %v", err)
	}
	staleTemp := filepath.Join(blobDir, ".attachment-123.tmp")
	if err := os.WriteFile(staleTemp, []byte("temp"), 0600); err != nil {
		t.Fatalf("write stale temp: %v", err)
	}
	if err := engine.Delete(first.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	removed, err := engine.PruneOrphanBlobs()
	if err != nil {
		t.Fatalf("PruneOrphanBlobs: %v", err)
	}
	if removed != 2 {
		t.Fatalf("prune removed %d files, want the orphaned blob and the stale temp", removed)
	}
	if _, err := os.Stat(filepath.Join(blobDir, first.SHA256+".bin")); !os.IsNotExist(err) {
		t.Fatalf("orphaned blob still exists after prune")
	}
	if _, err := os.Stat(filepath.Join(blobDir, second.SHA256+".bin")); err != nil {
		t.Fatalf("live blob was removed by prune: %v", err)
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("foreign file was removed by prune: %v", err)
	}
	if _, err := os.Stat(staleTemp); !os.IsNotExist(err) {
		t.Fatalf("stale temporary file still exists after prune")
	}
	if _, data, err := engine.Open(second.ID); err != nil || string(data) != "zwei" {
		t.Fatalf("live attachment is unreadable after prune: %v %q", err, data)
	}

	again, err := engine.PruneOrphanBlobs()
	if err != nil {
		t.Fatalf("second prune: %v", err)
	}
	if again != 0 {
		t.Fatalf("second prune removed %d files, want 0", again)
	}
}

func TestPruneOrphanBlobsAbortsOnUnreadableMetadata(t *testing.T) {
	engine, store, blobDir := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", sphere.TypeDocument, "A")
	saved, err := engine.Save("DOC-A", "eins.txt", "text/plain", []byte("eins"))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := engine.Delete(saved.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	orphan := filepath.Join(blobDir, saved.SHA256+".bin")
	if _, err := os.Stat(orphan); err != nil {
		t.Fatalf("expected orphan blob before prune: %v", err)
	}
	// An attachment object with unreadable metadata means the reference set is unknown; the
	// prune must refuse instead of treating the unknown hash as unreferenced. Put() validates
	// that Data is JSON, so the unreadable case is valid JSON of the wrong shape.
	if err := store.Put(&sphere.SphereObject{ID: "ATT-BROKEN", Type: sphere.TypeAttachment, Title: "broken", Data: []byte(`{"sha256":123}`)}); err != nil {
		t.Fatalf("Put broken metadata: %v", err)
	}
	if _, err := engine.PruneOrphanBlobs(); err == nil {
		t.Fatal("prune deleted blobs despite unreadable attachment metadata")
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Fatalf("prune removed a blob although it aborted: %v", err)
	}
}
