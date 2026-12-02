package attachments

// Quota settings contract (SPH-035 follow-up): the operator-facing surface validates a range,
// applies a new limit to the live engine and keeps stored data readable when the limit is
// lowered below current usage.

import (
	"bytes"
	"strings"
	"testing"
)

func TestValidateQuotaBytesBounds(t *testing.T) {
	cases := []struct {
		name    string
		quota   int64
		wantErr bool
	}{
		{"below minimum", MinAttachmentQuotaBytes - 1, true},
		{"minimum", MinAttachmentQuotaBytes, false},
		{"default", MaxAttachmentStoreBytes, false},
		{"maximum", MaxAttachmentQuotaBytes, false},
		{"above maximum", MaxAttachmentQuotaBytes + 1, true},
		{"zero", 0, true},
		{"negative", -1, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateQuotaBytes(testCase.quota)
			if testCase.wantErr && err == nil {
				t.Fatalf("ValidateQuotaBytes(%d) accepted an out-of-range quota", testCase.quota)
			}
			if !testCase.wantErr && err != nil {
				t.Fatalf("ValidateQuotaBytes(%d) refused an in-range quota: %v", testCase.quota, err)
			}
			if err != nil && !strings.Contains(err.Error(), "quota must be between") {
				t.Fatalf("validation error is not actionable: %v", err)
			}
		})
	}
}

func TestAttachmentQuotaCanBeChangedAtRuntime(t *testing.T) {
	engine, _, _ := newTestAttachmentEngine(t, t.TempDir())

	if quota := engine.QuotaBytes(); quota != MaxAttachmentStoreBytes {
		t.Fatalf("initial quota = %d, want the documented default %d", quota, MaxAttachmentStoreBytes)
	}

	if err := engine.SetQuotaBytes(MinAttachmentQuotaBytes); err != nil {
		t.Fatalf("SetQuotaBytes(minimum): %v", err)
	}
	if quota := engine.QuotaBytes(); quota != MinAttachmentQuotaBytes {
		t.Fatalf("QuotaBytes = %d after setting the minimum", quota)
	}
	stats, err := engine.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.QuotaBytes != MinAttachmentQuotaBytes {
		t.Fatalf("Stats reports quota %d, want %d", stats.QuotaBytes, MinAttachmentQuotaBytes)
	}

	// A refused value must not change the enforced limit.
	if err := engine.SetQuotaBytes(MinAttachmentQuotaBytes - 1); err == nil {
		t.Fatal("SetQuotaBytes accepted a quota below the minimum")
	}
	if err := engine.SetQuotaBytes(MaxAttachmentQuotaBytes + 1); err == nil {
		t.Fatal("SetQuotaBytes accepted a quota above the maximum")
	}
	if quota := engine.QuotaBytes(); quota != MinAttachmentQuotaBytes {
		t.Fatalf("a refused quota changed the limit to %d", quota)
	}

	if err := engine.SetQuotaBytes(MaxAttachmentQuotaBytes); err != nil {
		t.Fatalf("SetQuotaBytes(maximum): %v", err)
	}
	if quota := engine.QuotaBytes(); quota != MaxAttachmentQuotaBytes {
		t.Fatalf("QuotaBytes = %d after setting the maximum", quota)
	}
}

func TestLoweredQuotaBlocksNewBlobsAndKeepsStoredOnes(t *testing.T) {
	engine, store, _ := newTestAttachmentEngine(t, t.TempDir())
	putOwner(t, store, "DOC-A", "document", "A")

	large := bytes.Repeat([]byte("x"), int(MinAttachmentQuotaBytes)+1024)
	saved, err := engine.Save("DOC-A", "gross.bin", "application/octet-stream", large)
	if err != nil {
		t.Fatalf("Save under the default quota: %v", err)
	}

	// Lowering the limit below the stored bytes is a settings change, not a deletion: the data
	// stays readable and only new disk growth is refused.
	if err := engine.SetQuotaBytes(MinAttachmentQuotaBytes); err != nil {
		t.Fatalf("SetQuotaBytes below current usage: %v", err)
	}
	_, data, err := engine.Open(saved.ID)
	if err != nil {
		t.Fatalf("Open after lowering the quota: %v", err)
	}
	if !bytes.Equal(data, large) {
		t.Fatal("stored blob changed when the quota was lowered")
	}

	if _, err := engine.Save("DOC-A", "neu.bin", "application/octet-stream", []byte("neu")); err == nil {
		t.Fatal("a new blob was accepted while usage was above the lowered quota")
	} else if !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatalf("quota refusal is not descriptive: %v", err)
	}
	// Content that already exists costs no additional disk and must stay re-saveable.
	if _, err := engine.Save("DOC-A", "gross-kopie.bin", "application/octet-stream", large); err != nil {
		t.Fatalf("re-saving existing content above the quota was refused: %v", err)
	}

	stats, err := engine.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.BlobBytes <= stats.QuotaBytes {
		t.Fatalf("stats do not expose the over-quota state: %+v", stats)
	}
}

func TestSetQuotaBytesRefusesUnconfiguredEngine(t *testing.T) {
	engine := &Engine{}
	if err := engine.SetQuotaBytes(MinAttachmentQuotaBytes); err == nil {
		t.Fatal("SetQuotaBytes on an unconfigured engine returned no error")
	}
}
