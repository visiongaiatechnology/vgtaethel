// STATUS: DIAMANT VGT SUPREME
package system

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
)

type ReleasePreferences struct {
	CrashReportingOptIn bool      `json:"crash_reporting_opt_in"`
	UpdateManifestURL   string    `json:"update_manifest_url,omitempty"`
	HighestSeenVersion  string    `json:"highest_seen_version,omitempty"`
	HighestSeenSeq      uint64    `json:"highest_seen_seq,omitempty"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type SignedUpdateManifest struct {
	Version   string `json:"version"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	ExpiresAt string `json:"expires_at"`
	MinSeq    uint64 `json:"min_seq,omitempty"`
	Signature string `json:"signature"`
}

type ReleaseService struct {
	mu              sync.RWMutex
	path, crashPath string
}

func NewReleaseService(base string) *ReleaseService {
	return &ReleaseService{path: filepath.Join(base, "release_preferences.json"), crashPath: filepath.Join(base, "crash_reports.jsonl")}
}

func (s *ReleaseService) Preferences() (ReleasePreferences, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, _, err := security.ReadSealedFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return ReleasePreferences{}, nil
	}
	if err != nil {
		return ReleasePreferences{}, err
	}
	var preferences ReleasePreferences
	return preferences, json.Unmarshal(data, &preferences)
}

func (s *ReleaseService) SavePreferences(preferences ReleasePreferences) error {
	u, err := url.Parse(strings.TrimSpace(preferences.UpdateManifestURL))
	if preferences.UpdateManifestURL != "" && (err != nil || u.Scheme != "https" || u.Host == "") {
		return errors.New("update manifest URL must use HTTPS")
	}
	preferences.UpdateManifestURL = strings.TrimSpace(preferences.UpdateManifestURL)
	preferences.UpdatedAt = time.Now().UTC()
	data, err := json.Marshal(preferences)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return security.WriteSealedFile(s.path, data)
}

// ManifestSigningPayload produces the canonical byte string covered by the Ed25519 signature.
func ManifestSigningPayload(m SignedUpdateManifest) string {
	return fmt.Sprintf("%s\n%s\n%s\n%s\n%d",
		strings.TrimSpace(m.Version),
		strings.TrimSpace(m.URL),
		strings.ToLower(strings.TrimSpace(m.SHA256)),
		strings.TrimSpace(m.ExpiresAt),
		m.MinSeq,
	)
}

func (s *ReleaseService) CheckForUpdate() (map[string]interface{}, error) {
	prefs, err := s.Preferences()
	if err != nil {
		return nil, err
	}
	if prefs.UpdateManifestURL == "" {
		return map[string]interface{}{"configured": false, "current_version": ProductVersion}, nil
	}
	publicKeyText := os.Getenv("AETHEL_UPDATE_PUBLIC_KEY")
	if publicKeyText == "" {
		return nil, errors.New("release public key is not configured")
	}
	publicKey, err := base64.StdEncoding.DecodeString(publicKeyText)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return nil, errors.New("release public key is invalid")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Get(prefs.UpdateManifestURL)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("update manifest request failed")
	}
	var manifest SignedUpdateManifest
	if err := json.NewDecoder(http.MaxBytesReader(nil, response.Body, 32<<10)).Decode(&manifest); err != nil {
		return nil, errors.New("update manifest is invalid")
	}
	return s.VerifyAndRecordManifest(manifest, ed25519.PublicKey(publicKey), prefs, time.Now().UTC())
}

// VerifyAndRecordManifest validates signature, manifest expiration (TTL), HTTPS URL,
// SemVer anti-rollback against both ProductVersion and the persisted high-water mark,
// and records the new high-water mark when valid.
func (s *ReleaseService) VerifyAndRecordManifest(manifest SignedUpdateManifest, publicKey ed25519.PublicKey, prefs ReleasePreferences, now time.Time) (map[string]interface{}, error) {
	if manifest.Version == "" || manifest.URL == "" || manifest.SHA256 == "" || manifest.ExpiresAt == "" || manifest.Signature == "" {
		return nil, errors.New("update manifest is incomplete (version, url, sha256, expires_at, signature required)")
	}
	downloadURL, err := url.Parse(manifest.URL)
	if err != nil || downloadURL.Scheme != "https" || downloadURL.Host == "" {
		return nil, errors.New("update artifact URL must use HTTPS")
	}
	exp, err := time.Parse(time.RFC3339, strings.TrimSpace(manifest.ExpiresAt))
	if err != nil {
		return nil, errors.New("update manifest expires_at must be RFC3339")
	}
	if now.After(exp) {
		return nil, errors.New("update manifest expired (VGT-025 replay protection)")
	}
	signature, err := base64.StdEncoding.DecodeString(manifest.Signature)
	if err != nil {
		return nil, errors.New("update signature is invalid")
	}
	signed := ManifestSigningPayload(manifest)
	if !ed25519.Verify(publicKey, []byte(signed), signature) {
		return nil, errors.New("update signature verification failed")
	}
	cmpCurrent, err := compareSemver(manifest.Version, ProductVersion)
	if err != nil {
		return nil, fmt.Errorf("update version invalid: %w", err)
	}
	if cmpCurrent < 0 {
		return nil, errors.New("update rollback rejected: manifest version is older than installed version")
	}
	if prefs.HighestSeenVersion != "" {
		cmpWatermark, err := compareSemver(manifest.Version, prefs.HighestSeenVersion)
		if err != nil || cmpWatermark < 0 {
			return nil, errors.New("update rollback rejected: manifest version regresses high-water mark")
		}
	}
	if prefs.HighestSeenSeq > 0 && manifest.MinSeq < prefs.HighestSeenSeq {
		return nil, errors.New("update rollback rejected: sequence regresses high-water mark")
	}
	if prefs.HighestSeenVersion == "" || cmpCurrent > 0 || manifest.MinSeq > prefs.HighestSeenSeq {
		prefs.HighestSeenVersion = manifest.Version
		if manifest.MinSeq > prefs.HighestSeenSeq {
			prefs.HighestSeenSeq = manifest.MinSeq
		}
		_ = s.SavePreferences(prefs)
	}
	return map[string]interface{}{
		"configured":        true,
		"current_version":   ProductVersion,
		"available_version": manifest.Version,
		"update_available":  cmpCurrent > 0,
		"download_url":      manifest.URL,
		"sha256":            strings.ToLower(manifest.SHA256),
		"expires_at":        manifest.ExpiresAt,
		"min_seq":           manifest.MinSeq,
		"auto_install":      false,
	}, nil
}

type parsedSemver struct {
	major, minor, patch int
	prerelease          string
}

func parseSemver(v string) (parsedSemver, error) {
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	if v == "" {
		return parsedSemver{}, errors.New("empty version")
	}
	if plus := strings.IndexByte(v, '+'); plus >= 0 {
		v = v[:plus]
	}
	mainPart := v
	pre := ""
	if dash := strings.IndexByte(v, '-'); dash >= 0 {
		mainPart = v[:dash]
		pre = v[dash+1:]
	}
	parts := strings.Split(mainPart, ".")
	if len(parts) != 3 {
		return parsedSemver{}, fmt.Errorf("invalid semver %q", v)
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil {
		return parsedSemver{}, err
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil {
		return parsedSemver{}, err
	}
	pat, err := strconv.Atoi(parts[2])
	if err != nil {
		return parsedSemver{}, err
	}
	return parsedSemver{major: maj, minor: min, patch: pat, prerelease: pre}, nil
}

func compareSemver(a, b string) (int, error) {
	pa, err := parseSemver(a)
	if err != nil {
		return 0, err
	}
	pb, err := parseSemver(b)
	if err != nil {
		return 0, err
	}
	if pa.major != pb.major {
		return cmpInt(pa.major, pb.major), nil
	}
	if pa.minor != pb.minor {
		return cmpInt(pa.minor, pb.minor), nil
	}
	if pa.patch != pb.patch {
		return cmpInt(pa.patch, pb.patch), nil
	}
	if pa.prerelease == pb.prerelease {
		return 0, nil
	}
	// Stable (no prerelease) > prerelease per SemVer 2.0.
	if pa.prerelease == "" {
		return 1, nil
	}
	if pb.prerelease == "" {
		return -1, nil
	}
	return strings.Compare(pa.prerelease, pb.prerelease), nil
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func (s *ReleaseService) CapturePanic(value interface{}) {
	prefs, err := s.Preferences()
	if err != nil || !prefs.CrashReportingOptIn {
		return
	}
	record := map[string]interface{}{"occurred_at": time.Now().UTC(), "panic": "application panic", "stack": string(debug.Stack())}
	data, err := json.Marshal(record)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = appendSealedJSONLine(s.crashPath, data)
}

func appendSealedJSONLine(path string, item []byte) error {
	var lines [][]byte
	data, _, err := security.ReadSealedFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(data) > 0 {
		_ = json.Unmarshal(data, &lines)
	}
	lines = append(lines, item)
	if len(lines) > 10 {
		lines = lines[len(lines)-10:]
	}
	encoded, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	return security.WriteSealedFile(path, encoded)
}
