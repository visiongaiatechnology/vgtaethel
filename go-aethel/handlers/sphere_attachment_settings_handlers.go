// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_attachment_settings_handlers.go
// Purpose: Read and change the attachment store quota through a real settings surface.
//
// The 2 GiB default and the enforced check in sphere/attachments existed, but the value was a
// constant: nothing could read it back and nobody could set it. This module is the settings
// half of that feature.
//
// Persistence uses the existing settings store of this package (settingsStatePath +
// readSettingsJSON/writeSettingsJSON): an atomic temp-file write with 0600 permissions under
// vgt_workspace, so a crash can never leave a half-written quota. The file is documented
// machine state:
//
//	vgt_workspace/sphere_attachments.json
//	{"quota_bytes": 2147483648, "updated_at": "2026-11-30T12:00:00Z"}
//
// The engine stays the single enforcement point: the handler validates with
// attachments.ValidateQuotaBytes, applies with Engine.SetQuotaBytes and only then persists, so
// the file can never claim a limit the running engine does not enforce.

package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go-aethel/sphere/attachments"
)

// sphereAttachmentSettingsFile is the documented settings file below vgt_workspace.
const sphereAttachmentSettingsFile = "sphere_attachments.json"

// maxSphereAttachmentQuotaBody bounds the settings request; the payload is two fields.
const maxSphereAttachmentQuotaBody = 4 << 10

// sphereAttachmentSettings is the persisted form. The pointer distinguishes "no quota was ever
// stored" from a stored zero, which is invalid rather than absent.
type sphereAttachmentSettings struct {
	QuotaBytes *int64    `json:"quota_bytes"`
	UpdatedAt  time.Time `json:"updated_at,omitempty"`
}

func sphereAttachmentSettingsPath() string {
	return settingsStatePath(sphereAttachmentSettingsFile)
}

// readSphereAttachmentQuotaSetting returns the persisted quota and whether one is present. A
// missing file is "not configured", not an error; an unreadable or out-of-range file is an
// error, because silently falling back to the default would hide an operator's broken setting.
func readSphereAttachmentQuotaSetting() (int64, bool, error) {
	var settings sphereAttachmentSettings
	if err := readSettingsJSON(sphereAttachmentSettingsPath(), &settings); err != nil {
		return 0, false, fmt.Errorf("attachment quota settings unreadable: %w", err)
	}
	if settings.QuotaBytes == nil {
		return 0, false, nil
	}
	if err := attachments.ValidateQuotaBytes(*settings.QuotaBytes); err != nil {
		return 0, true, fmt.Errorf("persisted attachment quota is invalid: %w", err)
	}
	return *settings.QuotaBytes, true, nil
}

func writeSphereAttachmentQuotaSetting(quotaBytes int64) error {
	quota := quotaBytes
	settings := sphereAttachmentSettings{QuotaBytes: &quota, UpdatedAt: time.Now().UTC()}
	if err := writeSettingsJSON(sphereAttachmentSettingsPath(), settings); err != nil {
		return fmt.Errorf("attachment quota settings could not be written: %w", err)
	}
	return nil
}

// applyPersistedSphereAttachmentQuota makes the live engine match the persisted setting.
//
// It is called when the schedule starts, before every maintenance pass and on each settings
// read, so a lazily initialised Sphere workspace still receives the operator's quota. A
// missing setting leaves the engine at its current (default) value.
func applyPersistedSphereAttachmentQuota() error {
	quota, present, err := readSphereAttachmentQuotaSetting()
	if err != nil {
		return err
	}
	if !present {
		return nil
	}
	engine := globalAttachmentsEng
	if engine == nil {
		return errors.New("attachments engine is not initialised")
	}
	if engine.QuotaBytes() == quota {
		return nil
	}
	return engine.SetQuotaBytes(quota)
}

// attachmentQuotaPayload is the JSON body of every quota response. It carries the bounds so the
// client can validate against the server's numbers instead of hardcoding a second range, and
// the measured stats so "used vs quota" is one round trip.
func attachmentQuotaPayload(engine *attachments.Engine, stats attachments.AttachmentStats) map[string]interface{} {
	quota := engine.QuotaBytes()
	return map[string]interface{}{
		"quota": map[string]interface{}{
			"quota_bytes":         quota,
			"default_quota_bytes": int64(attachments.MaxAttachmentStoreBytes),
			"min_quota_bytes":     int64(attachments.MinAttachmentQuotaBytes),
			"max_quota_bytes":     int64(attachments.MaxAttachmentQuotaBytes),
			"over_quota":          stats.BlobBytes > quota,
		},
		"stats": stats,
	}
}

// serveSphereAttachmentQuota answers GET /v1/sphere/attachments?quota=1.
func serveSphereAttachmentQuota(w http.ResponseWriter, engine *attachments.Engine) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := applyPersistedSphereAttachmentQuota(); err != nil {
		writeJSONStatus(w, "attachment quota settings unavailable: "+err.Error(), http.StatusInternalServerError)
		return
	}
	stats, err := engine.Stats()
	if err != nil {
		writeJSONStatus(w, "attachment statistics failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	_ = json.NewEncoder(w).Encode(attachmentQuotaPayload(engine, stats))
}

// updateSphereAttachmentQuota answers PUT /v1/sphere/attachments?quota=1.
func updateSphereAttachmentQuota(w http.ResponseWriter, r *http.Request, engine *attachments.Engine) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSphereAttachmentQuotaBody)
	var incoming struct {
		QuotaBytes *int64 `json:"quota_bytes"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&incoming); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeJSONStatus(w, "quota payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		writeJSONStatus(w, "invalid quota payload", http.StatusBadRequest)
		return
	}
	if incoming.QuotaBytes == nil {
		writeJSONStatus(w, "quota_bytes is required", http.StatusBadRequest)
		return
	}
	if err := attachments.ValidateQuotaBytes(*incoming.QuotaBytes); err != nil {
		writeJSONStatus(w, err.Error(), http.StatusBadRequest)
		return
	}

	previous := engine.QuotaBytes()
	if err := engine.SetQuotaBytes(*incoming.QuotaBytes); err != nil {
		writeJSONStatus(w, "attachment quota could not be applied: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// Persist only after the engine accepted the value. If the write fails, the engine is put
	// back so memory and disk never disagree about the enforced limit.
	if err := writeSphereAttachmentQuotaSetting(*incoming.QuotaBytes); err != nil {
		if revertErr := engine.SetQuotaBytes(previous); revertErr != nil {
			writeJSONStatus(w, "attachment quota was not persisted and the previous value could not be restored: "+revertErr.Error(), http.StatusInternalServerError)
			return
		}
		writeJSONStatus(w, "attachment quota was not persisted: "+err.Error(), http.StatusInternalServerError)
		return
	}

	stats, err := engine.Stats()
	if err != nil {
		writeJSONStatus(w, "attachment statistics failed: "+err.Error(), http.StatusInternalServerError)
		return
	}
	payload := attachmentQuotaPayload(engine, stats)
	payload["status"] = "updated"
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(payload)
}
