// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/attachments/quota.go
// Purpose: Operator-facing store quota — bounds, validation and the live limit.
//
// The 2 GiB default and the enforcement inside Save existed; the limit itself was a constant
// with no way to read it or change it. This file is the engine half of the settings surface:
// the bounds the API accepts, one validation function and the only mutation of the enforced
// value. Persistence lives in the HTTP handler (vgt_workspace/sphere_attachments.json), because
// the engine must not depend on the settings store's file layout.

package attachments

import "fmt"

const (
	// MinAttachmentQuotaBytes and MaxAttachmentQuotaBytes bound a quota set through the
	// settings surface. Below one MiB the store would hold nothing (one upload is larger),
	// above 64 GiB the bound stops being a bound. The constructor does not enforce these
	// limits: it also serves tests that need a tiny quota, while every operator-supplied
	// value goes through ValidateQuotaBytes.
	MinAttachmentQuotaBytes = 1 << 20
	MaxAttachmentQuotaBytes = 64 << 30
)

// ValidateQuotaBytes reports whether quotaBytes is an acceptable operator-supplied store
// quota. It is the single validation used by the settings surface and by SetQuotaBytes, so a
// value the API accepts is exactly a value the engine accepts.
func ValidateQuotaBytes(quotaBytes int64) error {
	if quotaBytes < MinAttachmentQuotaBytes || quotaBytes > MaxAttachmentQuotaBytes {
		return fmt.Errorf("attachments: quota must be between %d and %d bytes, got %d",
			int64(MinAttachmentQuotaBytes), int64(MaxAttachmentQuotaBytes), quotaBytes)
	}
	return nil
}

// QuotaBytes reports the quota currently enforced by Save.
func (e *Engine) QuotaBytes() int64 {
	if e == nil {
		return 0
	}
	e.ioMu.Lock()
	defer e.ioMu.Unlock()
	return e.quotaBytes
}

// SetQuotaBytes changes the quota the next Save is checked against.
//
// Lowering the quota below the bytes already stored is allowed: the store keeps everything it
// has (nothing is deleted by a settings change), Open keeps working, and Save refuses new
// content until usage is back under the limit. Stats reports both numbers, so the operator
// sees "used > quota" instead of a store that silently keeps growing.
func (e *Engine) SetQuotaBytes(quotaBytes int64) error {
	if err := e.storeReady(); err != nil {
		return err
	}
	if err := ValidateQuotaBytes(quotaBytes); err != nil {
		return err
	}
	e.ioMu.Lock()
	defer e.ioMu.Unlock()
	e.quotaBytes = quotaBytes
	return nil
}
