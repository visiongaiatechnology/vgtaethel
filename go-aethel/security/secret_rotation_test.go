package security

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rotationItemByID(t *testing.T, items []SecretItem, id string) SecretItem {
	t.Helper()
	for _, item := range items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("secret %q not found in listing", id)
	return SecretItem{}
}

// TestRotationStatusDerivesFromStoredAge is the regression test for the declared
// RotationHint field (FIND-010): the signal must come from stored metadata, and an
// unknown age must not look fresh.
func TestRotationStatusDerivesFromStoredAge(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	fresh := SecretItem{CreatedAt: now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)}
	needed, ageDays, dueAt, hint := rotationStatus(fresh, now)
	if needed {
		t.Fatalf("10-day-old secret with the 90-day default was reported as due: %q", hint)
	}
	if ageDays != 10 || dueAt == "" {
		t.Fatalf("fresh status wrong: age=%d due=%q", ageDays, dueAt)
	}
	if !strings.Contains(hint, "Rotation not due") {
		t.Fatalf("fresh hint is not informative: %q", hint)
	}

	aged := SecretItem{CreatedAt: now.Add(-100 * 24 * time.Hour).Format(time.RFC3339)}
	needed, ageDays, _, hint = rotationStatus(aged, now)
	if !needed || ageDays != 100 {
		t.Fatalf("100-day-old secret must be due: needed=%v age=%d", needed, ageDays)
	}
	if !strings.Contains(hint, "ROTATION NEEDED") {
		t.Fatalf("aged hint does not name the signal: %q", hint)
	}

	// RotatedAt takes precedence over CreatedAt.
	rotated := SecretItem{
		CreatedAt: now.Add(-400 * 24 * time.Hour).Format(time.RFC3339),
		RotatedAt: now.Add(-3 * 24 * time.Hour).Format(time.RFC3339),
	}
	needed, ageDays, _, _ = rotationStatus(rotated, now)
	if needed || ageDays != 3 {
		t.Fatalf("rotation timestamp was not used as anchor: needed=%v age=%d", needed, ageDays)
	}

	// No usable timestamp must fail toward "needs rotation", not toward "fresh".
	unknown := SecretItem{}
	needed, _, dueAt, hint = rotationStatus(unknown, now)
	if !needed || dueAt != "" || !strings.Contains(hint, "ROTATION NEEDED") {
		t.Fatalf("unknown age must be reported as needing rotation: needed=%v due=%q hint=%q", needed, dueAt, hint)
	}

	invalid := SecretItem{CreatedAt: "yesterday-ish"}
	if needed, _, _, _ = rotationStatus(invalid, now); !needed {
		t.Fatal("unparsable creation timestamp was treated as fresh")
	}

	customInterval := SecretItem{
		CreatedAt:            now.Add(-15 * 24 * time.Hour).Format(time.RFC3339),
		RotationIntervalDays: 10,
	}
	if needed, _, _, _ = rotationStatus(customInterval, now); !needed {
		t.Fatal("per-secret rotation interval override was ignored")
	}
}

func TestSecretVaultListExposesRotationSignal(t *testing.T) {
	directory := t.TempDir()
	vault, err := NewSecretVault(filepath.Join(directory, "secrets.json"), filepath.Join(directory, "vault.key"))
	if err != nil {
		t.Fatalf("create vault: %v", err)
	}
	if err := vault.Add(SecretItem{ID: "api", Service: "provider", Type: "api_token", Token: "tok"}); err != nil {
		t.Fatalf("add secret: %v", err)
	}

	listed := rotationItemByID(t, vault.List(), "api")
	if listed.Token != "" {
		t.Fatal("listing leaked the secret token")
	}
	if listed.RotationNeeded || listed.RotationAgeDays != 0 || listed.RotationDueAt == "" {
		t.Fatalf("fresh secret rotation state wrong: %+v", listed)
	}
	if !strings.Contains(listed.RotationHint, "Rotation not due") {
		t.Fatalf("fresh secret has no computed rotation hint: %q", listed.RotationHint)
	}

	// Age the stored secret and persist it, then reload from disk: the derived
	// signal must be computed from durable metadata, not from in-memory state.
	vault.mu.Lock()
	aged := vault.secrets["api"]
	aged.CreatedAt = time.Now().Add(-120 * 24 * time.Hour).Format(time.RFC3339)
	vault.secrets["api"] = aged
	saveErr := vault.save()
	vault.mu.Unlock()
	if saveErr != nil {
		t.Fatalf("persist aged secret: %v", saveErr)
	}

	reloaded, err := NewSecretVault(filepath.Join(directory, "secrets.json"), filepath.Join(directory, "vault.key"))
	if err != nil {
		t.Fatalf("reload vault: %v", err)
	}
	loaded := rotationItemByID(t, reloaded.List(), "api")
	if !loaded.RotationNeeded || loaded.RotationAgeDays < 119 {
		t.Fatalf("persisted secret did not raise the rotation signal: %+v", loaded)
	}
	if !strings.Contains(loaded.RotationHint, "ROTATION NEEDED") {
		t.Fatalf("aged secret hint does not name the signal: %q", loaded.RotationHint)
	}
}

func TestSecretVaultRotateClearsSignalAndReplacesToken(t *testing.T) {
	directory := t.TempDir()
	vault, err := NewSecretVault(filepath.Join(directory, "secrets.json"), filepath.Join(directory, "vault.key"))
	if err != nil {
		t.Fatalf("create vault: %v", err)
	}
	if err := vault.Add(SecretItem{ID: "api", Token: "old-token"}); err != nil {
		t.Fatalf("add secret: %v", err)
	}

	if err := vault.Rotate("api", "new-token"); err != nil {
		t.Fatalf("rotate secret: %v", err)
	}
	token, err := vault.GetToken("api")
	if err != nil {
		t.Fatalf("read rotated token: %v", err)
	}
	if token != "new-token" {
		t.Fatalf("rotation did not replace the token: %q", token)
	}

	listed := rotationItemByID(t, vault.List(), "api")
	if listed.RotatedAt == "" {
		t.Fatal("rotation did not record rotated_at")
	}
	if listed.RotationNeeded || listed.RotationAgeDays != 0 {
		t.Fatalf("rotation did not clear the signal: %+v", listed)
	}

	if err := vault.Rotate("api", "   "); err == nil {
		t.Fatal("empty replacement token was accepted")
	}
	if err := vault.Rotate("missing", "x"); err == nil {
		t.Fatal("rotation of an unknown secret was accepted")
	}
}

func TestSecretVaultPreservesCallerRotationNote(t *testing.T) {
	directory := t.TempDir()
	vault, err := NewSecretVault(filepath.Join(directory, "secrets.json"), filepath.Join(directory, "vault.key"))
	if err != nil {
		t.Fatalf("create vault: %v", err)
	}
	if err := vault.Add(SecretItem{
		ID:           "mail",
		Token:        "tok",
		RotationHint: "Rotate when the provider reports a credential event.",
	}); err != nil {
		t.Fatalf("add secret: %v", err)
	}

	listed := rotationItemByID(t, vault.List(), "mail")
	if !strings.Contains(listed.RotationHint, "Rotation not due") {
		t.Fatalf("derived hint missing for note-bearing secret: %q", listed.RotationHint)
	}
	if !strings.Contains(listed.RotationHint, "Rotate when the provider reports a credential event.") {
		t.Fatalf("caller rotation note was discarded: %q", listed.RotationHint)
	}
}
