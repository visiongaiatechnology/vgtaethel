package handlers

// Settings-surface contract for the attachment store quota (SPH-035 follow-up). The engine
// bounds and apply/read semantics live in sphere/attachments/quota_test.go; here the HTTP
// contract, the atomic persistence and the restart wiring are pinned.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go-aethel/sphere/attachments"
)

// withinTempWorkspace changes into a fresh directory so security.WorkspaceDir relative paths
// (the settings store) land in the temporary workspace and never in the repository.
func withinTempWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir %s: %v", root, err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	return root
}

func callAttachmentQuota(t *testing.T, method, target, body string) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	var request *http.Request
	if body == "" {
		request = httptest.NewRequest(method, target, nil)
	} else {
		request = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	recorder := httptest.NewRecorder()
	HandleSphereAttachments(recorder, request)
	var payload map[string]interface{}
	if recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode %s %s response %q: %v", method, target, recorder.Body.String(), err)
		}
	}
	return recorder, payload
}

func quotaNumber(t *testing.T, payload map[string]interface{}, name string) float64 {
	t.Helper()
	quota, ok := payload["quota"].(map[string]interface{})
	if !ok {
		t.Fatalf("response has no quota object: %+v", payload)
	}
	value, ok := quota[name].(float64)
	if !ok {
		t.Fatalf("quota has no numeric %q: %+v", name, quota)
	}
	return value
}

func TestSphereAttachmentQuotaSurfaceReadsAndValidates(t *testing.T) {
	withinTempWorkspace(t)
	initTestSphereEnv(t)

	recorder, payload := callAttachmentQuota(t, http.MethodGet, "/v1/sphere/attachments?quota=1", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("quota GET returned %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := quotaNumber(t, payload, "quota_bytes"); got != float64(attachments.MaxAttachmentStoreBytes) {
		t.Fatalf("initial quota = %v, want the default %d", got, attachments.MaxAttachmentStoreBytes)
	}
	if got := quotaNumber(t, payload, "default_quota_bytes"); got != float64(attachments.MaxAttachmentStoreBytes) {
		t.Fatalf("default_quota_bytes = %v", got)
	}
	if got := quotaNumber(t, payload, "min_quota_bytes"); got != float64(attachments.MinAttachmentQuotaBytes) {
		t.Fatalf("min_quota_bytes = %v", got)
	}
	if got := quotaNumber(t, payload, "max_quota_bytes"); got != float64(attachments.MaxAttachmentQuotaBytes) {
		t.Fatalf("max_quota_bytes = %v", got)
	}
	if _, ok := payload["stats"].(map[string]interface{}); !ok {
		t.Fatalf("quota response does not carry the measured stats: %+v", payload)
	}

	invalid := []struct {
		name string
		body string
	}{
		{"malformed", `{"quota_bytes":`},
		{"missing field", `{}`},
		{"below minimum", fmt.Sprintf(`{"quota_bytes":%d}`, attachments.MinAttachmentQuotaBytes-1)},
		{"above maximum", fmt.Sprintf(`{"quota_bytes":%d}`, attachments.MaxAttachmentQuotaBytes+1)},
		{"unknown field", fmt.Sprintf(`{"quota_bytes":%d,"extra":1}`, attachments.MinAttachmentQuotaBytes)},
		{"wrong type", `{"quota_bytes":"1048576"}`},
	}
	for _, testCase := range invalid {
		t.Run(testCase.name, func(t *testing.T) {
			recorder, _ := callAttachmentQuota(t, http.MethodPut, "/v1/sphere/attachments?quota=1", testCase.body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("invalid quota returned %d, want 400: %s", recorder.Code, recorder.Body.String())
			}
		})
	}
	if quota := globalAttachmentsEng.QuotaBytes(); quota != attachments.MaxAttachmentStoreBytes {
		t.Fatalf("a rejected settings write changed the enforced quota to %d", quota)
	}
	if _, err := os.Stat(sphereAttachmentSettingsPath()); err == nil {
		t.Fatal("a rejected settings write created a settings file")
	}
}

func TestSphereAttachmentQuotaPersistsAndSurvivesEngineRecreation(t *testing.T) {
	withinTempWorkspace(t)
	initTestSphereEnv(t)

	const newQuota = int64(4 << 20)
	recorder, payload := callAttachmentQuota(t, http.MethodPut, "/v1/sphere/attachments?quota=1", fmt.Sprintf(`{"quota_bytes":%d}`, newQuota))
	if recorder.Code != http.StatusOK {
		t.Fatalf("quota PUT returned %d: %s", recorder.Code, recorder.Body.String())
	}
	if status, _ := payload["status"].(string); status != "updated" {
		t.Fatalf("quota PUT did not report the update: %s", recorder.Body.String())
	}
	if got := quotaNumber(t, payload, "quota_bytes"); got != float64(newQuota) {
		t.Fatalf("response quota = %v, want %d", got, newQuota)
	}
	if quota := globalAttachmentsEng.QuotaBytes(); quota != newQuota {
		t.Fatalf("the live engine still enforces %d", quota)
	}

	// The file is the documented, atomic settings record: 0600 and the accepted value.
	path := sphereAttachmentSettingsPath()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("settings file missing: %v", err)
	}
	// The writer requests 0600; on Windows the mode bits are not the effective ACL, so the
	// assertion is only meaningful on the other platforms (same rule as the code-workspace
	// file test).
	if runtime.GOOS != "windows" {
		if mode := info.Mode().Perm(); mode&0o077 != 0 {
			t.Fatalf("settings file permissions = %03o, want no group/world access", mode)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read settings file: %v", err)
	}
	var stored struct {
		QuotaBytes *int64 `json:"quota_bytes"`
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("settings file is not valid JSON: %v", err)
	}
	if stored.QuotaBytes == nil || *stored.QuotaBytes != newQuota {
		t.Fatalf("settings file does not carry the quota: %s", raw)
	}

	// A settings read still reports the accepted value.
	recorder, payload = callAttachmentQuota(t, http.MethodGet, "/v1/sphere/attachments?quota=1", "")
	if recorder.Code != http.StatusOK || quotaNumber(t, payload, "quota_bytes") != float64(newQuota) {
		t.Fatalf("quota GET did not return the persisted value: %d %s", recorder.Code, recorder.Body.String())
	}

	// Simulated restart: a new engine starts at the default and must receive the persisted
	// quota from the settings file, not from a constant.
	original := globalAttachmentsEng
	t.Cleanup(func() { globalAttachmentsEng = original })
	globalAttachmentsEng = attachments.NewEngine(globalSphereSvc.GetStore(), filepath.Join(t.TempDir(), "attachments"))
	if quota := globalAttachmentsEng.QuotaBytes(); quota != attachments.MaxAttachmentStoreBytes {
		t.Fatalf("a fresh engine did not start at the default: %d", quota)
	}
	if err := applyPersistedSphereAttachmentQuota(); err != nil {
		t.Fatalf("applyPersistedSphereAttachmentQuota: %v", err)
	}
	if quota := globalAttachmentsEng.QuotaBytes(); quota != newQuota {
		t.Fatalf("a restarted engine enforces %d, want the persisted %d", quota, newQuota)
	}
}

func TestSphereAttachmentQuotaIsEnforcedOnUpload(t *testing.T) {
	withinTempWorkspace(t)
	initTestSphereEnv(t)
	ownerID := createAttachmentOwner(t)

	recorder, _ := callAttachmentQuota(t, http.MethodPut, "/v1/sphere/attachments?quota=1",
		fmt.Sprintf(`{"quota_bytes":%d}`, attachments.MinAttachmentQuotaBytes))
	if recorder.Code != http.StatusOK {
		t.Fatalf("quota PUT returned %d: %s", recorder.Code, recorder.Body.String())
	}

	oversized := make([]byte, int(attachments.MinAttachmentQuotaBytes)+4096)
	upload := uploadAttachment(t, ownerID, "zu-gross.bin", "application/octet-stream", oversized)
	if upload.Code != http.StatusBadRequest {
		t.Fatalf("upload past the configured quota returned %d, want 400: %s", upload.Code, upload.Body.String())
	}
	if !strings.Contains(upload.Body.String(), "quota exceeded") {
		t.Fatalf("upload refusal does not name the quota: %s", upload.Body.String())
	}

	// The same quota still accepts a small blob.
	small := uploadAttachment(t, ownerID, "klein.txt", "text/plain", []byte("ok"))
	if small.Code != http.StatusOK {
		t.Fatalf("upload under the configured quota returned %d: %s", small.Code, small.Body.String())
	}
}

func TestSphereAttachmentQuotaReportsBrokenSettings(t *testing.T) {
	withinTempWorkspace(t)
	initTestSphereEnv(t)

	path := sphereAttachmentSettingsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatalf("create settings dir: %v", err)
	}
	// A hand-edited file below the documented minimum must be reported, not silently replaced
	// by the default.
	if err := os.WriteFile(path, []byte(`{"quota_bytes": 1}`), 0600); err != nil {
		t.Fatalf("write broken settings: %v", err)
	}
	recorder, _ := callAttachmentQuota(t, http.MethodGet, "/v1/sphere/attachments?quota=1", "")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("broken settings returned %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "invalid") {
		t.Fatalf("broken settings error is not descriptive: %s", recorder.Body.String())
	}
	if quota := globalAttachmentsEng.QuotaBytes(); quota != attachments.MaxAttachmentStoreBytes {
		t.Fatalf("broken settings changed the enforced quota to %d", quota)
	}
}
