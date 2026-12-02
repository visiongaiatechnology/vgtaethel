package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type SecretItem struct {
	ID               string   `json:"id"`
	Service          string   `json:"service"`
	Type             string   `json:"type"` // "api_token" | "password" | "key"
	AllowedActions   []string `json:"allowed_actions"`
	AllowedTargets   []string `json:"allowed_targets"`
	RequiresApproval bool     `json:"requires_approval"`
	Token            string   `json:"token,omitempty"` // cleartext token (cleared for frontend logs)
	CreatedAt        string   `json:"created_at"`
	LastUsedAt       string   `json:"last_used_at"`
	// RotatedAt is written by Rotate and is the anchor for the rotation age. It
	// takes precedence over CreatedAt.
	RotatedAt string `json:"rotated_at,omitempty"`
	// RotationIntervalDays overrides DefaultSecretRotationDays for this secret.
	RotationIntervalDays int `json:"rotation_interval_days,omitempty"`
	// RotationHint is the human-readable rotation signal. A note supplied by the
	// caller is preserved and appended to the computed hint.
	RotationHint string `json:"rotation_hint"`
	// The fields below are derived on read (List) from stored metadata. They are
	// the operator-visible rotation signal; nothing here is trusted from disk.
	RotationNeeded  bool   `json:"rotation_needed"`
	RotationDueAt   string `json:"rotation_due_at,omitempty"`
	RotationAgeDays int    `json:"rotation_age_days"`
}

const (
	// DefaultSecretRotationDays is the maximum age of a stored credential before
	// the rotation signal fires. Local-first deployments have no provider-side
	// expiry feed, so the stored timestamp is the only honest anchor available.
	DefaultSecretRotationDays = 90
	minSecretRotationDays     = 1
	maxSecretRotationDays     = 3650
	maxRotationNoteRunes      = 512
)

// rotationStatus derives the rotation state from stored metadata. An unknown or
// unparsable creation/rotation timestamp is reported as "needed" rather than
// fresh: an age that cannot be verified must not look safe.
func rotationStatus(item SecretItem, now time.Time) (needed bool, ageDays int, dueAt string, hint string) {
	interval := item.RotationIntervalDays
	if interval <= 0 {
		interval = DefaultSecretRotationDays
	}
	if interval < minSecretRotationDays {
		interval = minSecretRotationDays
	}
	if interval > maxSecretRotationDays {
		interval = maxSecretRotationDays
	}

	anchor, err := secretRotationAnchor(item)
	if err != nil {
		return true, 0, "", "ROTATION NEEDED: credential age is unknown (" + err.Error() + "); rotate it and re-store the secret."
	}
	ageDays = int(now.Sub(anchor).Hours() / 24)
	if ageDays < 0 {
		ageDays = 0 // clock skew must not produce a negative age
	}
	due := anchor.AddDate(0, 0, interval)
	dueAt = due.UTC().Format(time.RFC3339)
	needed = !now.Before(due)
	if needed {
		return true, ageDays, dueAt, fmt.Sprintf(
			"ROTATION NEEDED: credential is %d days old (rotation interval %d days, was due %s).",
			ageDays, interval, dueAt)
	}
	return false, ageDays, dueAt, fmt.Sprintf(
		"Rotation not due: credential is %d days old (rotation interval %d days, due %s).",
		ageDays, interval, dueAt)
}

// secretRotationAnchor returns the timestamp the rotation age is measured from.
func secretRotationAnchor(item SecretItem) (time.Time, error) {
	for _, raw := range []string{item.RotatedAt, item.CreatedAt} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return time.Time{}, fmt.Errorf("stored timestamp %q is not RFC3339", raw)
		}
		return parsed, nil
	}
	return time.Time{}, fmt.Errorf("no created_at/rotated_at timestamp is stored")
}

// applyRotationStatus fills the derived rotation fields for an operator-facing
// copy of a secret. A caller-supplied note is preserved after the computed hint.
func applyRotationStatus(item *SecretItem, now time.Time) {
	needed, ageDays, dueAt, hint := rotationStatus(*item, now)
	item.RotationNeeded = needed
	item.RotationAgeDays = ageDays
	item.RotationDueAt = dueAt
	if note := strings.TrimSpace(item.RotationHint); note != "" && !strings.Contains(note, "ROTATION NEEDED") && !strings.HasPrefix(note, "Rotation not due") {
		hint = hint + " Note: " + note
	}
	item.RotationHint = boundAuditText(hint, maxRotationNoteRunes)
}

// Rotate replaces the stored token and records the rotation timestamp, which is
// what clears the rotation signal. It is the write half of the rotation hint: a
// signal without a supported rotation path would only ever be an alarm.
func (sv *SecretVault) Rotate(id, newToken string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("secret id is required")
	}
	if strings.TrimSpace(newToken) == "" {
		return fmt.Errorf("new token is required")
	}
	if len(newToken) > 8192 {
		return fmt.Errorf("secret token exceeds size limit")
	}

	sv.mu.Lock()
	defer sv.mu.Unlock()

	previous, ok := sv.secrets[id]
	if !ok {
		return fmt.Errorf("secret not found")
	}
	rotated := previous
	rotated.Token = newToken
	rotated.RotatedAt = time.Now().Format(time.RFC3339)
	sv.secrets[id] = rotated
	if err := sv.save(); err != nil {
		sv.secrets[id] = previous
		return err
	}
	return nil
}

type SecretVault struct {
	mu       sync.RWMutex
	filePath string
	keyPath  string
	key      []byte
	secrets  map[string]SecretItem
}

func NewSecretVault(filePath, keyPath string) (*SecretVault, error) {
	resolvedFile, err := CanonicalTarget(filePath)
	if err != nil {
		return nil, err
	}
	resolvedKey, err := CanonicalTarget(keyPath)
	if err != nil {
		return nil, err
	}
	vault := &SecretVault{
		filePath: resolvedFile,
		keyPath:  resolvedKey,
		secrets:  make(map[string]SecretItem),
	}

	err = vault.initKey()
	if err != nil {
		return nil, err
	}

	err = vault.load()
	if err != nil {
		// If encrypted vault doesn't exist yet, we ignore error
		if !os.IsNotExist(err) {
			return nil, err
		}
	}

	return vault, nil
}

func (sv *SecretVault) initKey() error {
	if err := os.MkdirAll(filepath.Dir(sv.keyPath), 0700); err != nil {
		return err
	}
	protectedPath := sv.keyPath + ".protected"
	if protected, err := os.ReadFile(protectedPath); err == nil {
		key, unwrapErr := unprotectVaultDataKey(protected)
		if unwrapErr != nil || len(key) != 32 {
			return fmt.Errorf("protected vault key cannot be opened")
		}
		sv.key = key
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("failed to read protected vault key: %w", err)
	}

	// One-time migration from the historical plaintext vault.key. It is removed
	// only after the DPAPI/platform-protected envelope was durably written.
	key, err := os.ReadFile(sv.keyPath)
	if err == nil {
		if len(key) != 32 {
			return fmt.Errorf("invalid vault key length")
		}
		protected, protectErr := protectVaultDataKey(key)
		if protectErr != nil {
			return protectErr
		}
		if writeErr := os.WriteFile(protectedPath, protected, 0600); writeErr != nil { // #nosec G703 -- constructor canonicalizes this application-owned private path.
			return writeErr
		}
		if removeErr := os.Remove(sv.keyPath); removeErr != nil {
			return fmt.Errorf("protected vault key created but legacy plaintext key removal failed: %w", removeErr)
		}
		sv.key = append([]byte(nil), key...)
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("failed to read vault key: %w", err)
	}

	// Generate random 256-bit key
	newKey := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, newKey); err != nil {
		return fmt.Errorf("failed to generate random key: %v", err)
	}

	protected, protectErr := protectVaultDataKey(newKey)
	if protectErr != nil {
		return fmt.Errorf("failed to protect new vault key: %w", protectErr)
	}
	err = os.WriteFile(protectedPath, protected, 0600)
	if err != nil {
		return fmt.Errorf("failed to save protected key: %v", err)
	}

	sv.key = newKey
	return nil
}

func (sv *SecretVault) encrypt(plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(sv.key)
	if err != nil {
		return nil, err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}

	ciphertext := gcm.Seal(nonce, nonce, plaintext, nil)
	return ciphertext, nil
}

func (sv *SecretVault) decrypt(ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(sv.key)
	if err != nil {
		return nil, err
	}

	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize {
		return nil, fmt.Errorf("ciphertext too short")
	}

	nonce, actualCiphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, actualCiphertext, nil)
	if err != nil {
		return nil, err
	}

	return plaintext, nil
}

func (sv *SecretVault) load() error {
	sv.mu.Lock()
	defer sv.mu.Unlock()

	ciphertext, err := os.ReadFile(sv.filePath)
	if err != nil {
		return err
	}

	plaintext, err := sv.decrypt(ciphertext)
	if err != nil {
		return fmt.Errorf("failed to decrypt vault: %v (is key corrupt?)", err)
	}

	var list []SecretItem
	if err := json.Unmarshal(plaintext, &list); err != nil {
		return err
	}

	sv.secrets = make(map[string]SecretItem)
	for _, item := range list {
		sv.secrets[item.ID] = item
	}

	return nil
}

func (sv *SecretVault) save() error {
	var list []SecretItem
	for _, item := range sv.secrets {
		list = append(list, item)
	}

	plaintext, err := json.Marshal(list)
	if err != nil {
		return err
	}

	ciphertext, err := sv.encrypt(plaintext)
	if err != nil {
		return err
	}

	_ = os.MkdirAll(filepath.Dir(sv.filePath), 0700)
	return os.WriteFile(sv.filePath, ciphertext, 0600)
}

func (sv *SecretVault) Add(item SecretItem) error {
	sv.mu.Lock()
	defer sv.mu.Unlock()

	item.CreatedAt = time.Now().Format(time.RFC3339)
	item.LastUsedAt = "never"
	sv.secrets[item.ID] = item

	return sv.save()
}

func (sv *SecretVault) Delete(id string) error {
	sv.mu.Lock()
	defer sv.mu.Unlock()

	if _, ok := sv.secrets[id]; !ok {
		return fmt.Errorf("secret not found")
	}

	delete(sv.secrets, id)
	return sv.save()
}

func (sv *SecretVault) List() []SecretItem {
	sv.mu.RLock()
	defer sv.mu.RUnlock()

	now := time.Now()
	var list []SecretItem
	for _, item := range sv.secrets {
		// Clean the token so it isn't returned in listings
		item.Token = ""
		// Rotation state is derived on every read so a stored (possibly stale)
		// value can never hide a due rotation.
		applyRotationStatus(&item, now)
		list = append(list, item)
	}
	return list
}

func (sv *SecretVault) GetToken(id string) (string, error) {
	sv.mu.Lock()
	defer sv.mu.Unlock()

	item, ok := sv.secrets[id]
	if !ok {
		return "", fmt.Errorf("secret not found")
	}

	item.LastUsedAt = time.Now().Format(time.RFC3339)
	sv.secrets[id] = item
	_ = sv.save() // save update last used time asynchronously/silently

	return item.Token, nil
}
