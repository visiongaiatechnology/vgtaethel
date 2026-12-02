// STATUS: DIAMANT VGT SUPREME
package system

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReleasePreferencesAreSealedAndRequireHTTPS(t *testing.T) {
	root := t.TempDir()
	service := NewReleaseService(root)
	if err := service.SavePreferences(ReleasePreferences{UpdateManifestURL: "http://example.invalid/manifest.json"}); err == nil {
		t.Fatal("non-HTTPS update manifest was accepted")
	}
	if err := service.SavePreferences(ReleasePreferences{CrashReportingOptIn: true, UpdateManifestURL: "https://updates.example.invalid/manifest.json"}); err != nil {
		t.Fatal(err)
	}
	prefs, err := service.Preferences()
	if err != nil || !prefs.CrashReportingOptIn || prefs.UpdateManifestURL == "" {
		t.Fatalf("preferences were not persisted: %+v err=%v", prefs, err)
	}
	data, err := os.ReadFile(filepath.Join(root, "release_preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 || strings.Contains(string(data), "https://updates.example.invalid/manifest.json") {
		t.Fatal("release preferences were persisted in plaintext")
	}
}

func TestUpdateCheckIsDisabledWithoutConfiguration(t *testing.T) {
	service := NewReleaseService(t.TempDir())
	result, err := service.CheckForUpdate()
	if err != nil || result["configured"] != false || result["current_version"] != ProductVersion {
		t.Fatalf("unexpected disabled update state: result=%+v err=%v", result, err)
	}
}

func signTestManifest(priv ed25519.PrivateKey, m SignedUpdateManifest) SignedUpdateManifest {
	sig := ed25519.Sign(priv, []byte(ManifestSigningPayload(m)))
	m.Signature = base64.StdEncoding.EncodeToString(sig)
	return m
}

func TestVerifyManifestEnforcesTTLSignatureAndAntiRollback(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	service := NewReleaseService(root)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// 1. Valid newer update succeeds and updates high-water mark.
	valid := signTestManifest(priv, SignedUpdateManifest{
		Version:   "5.1.0",
		URL:       "https://updates.example.invalid/aethel-5.1.0.zip",
		SHA256:    strings.Repeat("a", 64),
		ExpiresAt: now.Add(24 * time.Hour).Format(time.RFC3339),
		MinSeq:    10,
	})
	res, err := service.VerifyAndRecordManifest(valid, pub, ReleasePreferences{UpdateManifestURL: "https://updates.example.invalid/m.json"}, now)
	if err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	if res["update_available"] != true || res["available_version"] != "5.1.0" {
		t.Fatalf("unexpected result: %+v", res)
	}

	// 2. Expired manifest is rejected cleanly.
	expired := signTestManifest(priv, SignedUpdateManifest{
		Version:   "5.2.0",
		URL:       "https://updates.example.invalid/aethel-5.2.0.zip",
		SHA256:    strings.Repeat("b", 64),
		ExpiresAt: now.Add(-1 * time.Minute).Format(time.RFC3339),
		MinSeq:    11,
	})
	if _, err := service.VerifyAndRecordManifest(expired, pub, ReleasePreferences{}, now); err == nil {
		t.Fatal("expired manifest must be rejected")
	}

	// 3. Downgrade below ProductVersion or high-water mark is rejected.
	downgrade := signTestManifest(priv, SignedUpdateManifest{
		Version:   "4.2.0",
		URL:       "https://updates.example.invalid/aethel-4.2.0.zip",
		SHA256:    strings.Repeat("c", 64),
		ExpiresAt: now.Add(24 * time.Hour).Format(time.RFC3339),
		MinSeq:    12,
	})
	if _, err := service.VerifyAndRecordManifest(downgrade, pub, ReleasePreferences{}, now); err == nil {
		t.Fatal("downgrade below installed ProductVersion must be rejected")
	}

	prefs, err := service.Preferences()
	if err != nil {
		t.Fatal(err)
	}
	seqRollback := signTestManifest(priv, SignedUpdateManifest{
		Version:   "5.1.0",
		URL:       "https://updates.example.invalid/aethel-5.1.0.zip",
		SHA256:    strings.Repeat("a", 64),
		ExpiresAt: now.Add(24 * time.Hour).Format(time.RFC3339),
		MinSeq:    5,
	})
	if _, err := service.VerifyAndRecordManifest(seqRollback, pub, prefs, now); err == nil {
		t.Fatal("sequence rollback below high-water mark must be rejected")
	}
}
