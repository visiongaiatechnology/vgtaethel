package voice

// Local model-artifact provenance (FIND-010 / VGT-089).
//
// WHY THIS FILE EXISTS: the Sherpa-ONNX engine loads .onnx models, tokens.txt and
// (for Kokoro) voices.bin from a local model directory. Before this file, a
// replaced or tampered asset was loaded without any integrity or provenance check.
//
// This is an honest, bounded measure, not a signature scheme:
//
//  1. The SHA-256 of every asset that is about to be loaded is computed.
//  2. An expected hash is taken from, in precedence order:
//     a. environment override AETHEL_MODEL_SHA256_<UPPER_BASENAME>, where every
//     non-alphanumeric rune of the basename becomes '_' (tokens.txt ->
//     AETHEL_MODEL_SHA256_TOKENS_TXT),
//     b. a sidecar file next to the asset: <file>.sha256. The first 64-hex token
//     in the sidecar is used, so both a bare digest and `sha256sum` output
//     ("<hash>  <file>") work.
//  3. No expected hash available: the computed hash is logged and recorded with
//     status UNVERIFIED. This is deliberately not an error - fabricating a match
//     would be worse than naming the gap - and loading behaviour is unchanged.
//  4. A documented expectation that does not match, or an expectation that cannot
//     be parsed, or an asset that cannot be hashed: the load is refused. A local
//     operator can still override with a corrected sidecar/env value.
//
// LIMITS: this detects accidental corruption and naive asset replacement. It does
// not authenticate who produced the expected hash (no signature/notary), and an
// attacker who can write the model root can also write the sidecar. The hash is a
// detection anchor, not a trust root.
//
// The recorded results are operator-visible through the voice Health payload
// (artifact_provenance / artifact_provenance_warnings).

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ProvenanceStatus is the verification state of one model artifact.
type ProvenanceStatus string

const (
	// ProvenanceVerified: a documented expected SHA-256 was available and matched.
	ProvenanceVerified ProvenanceStatus = "VERIFIED"
	// ProvenanceUnverified: no expected SHA-256 was available; the computed hash is
	// recorded but the artifact's provenance is NOT attested.
	ProvenanceUnverified ProvenanceStatus = "UNVERIFIED"
	// ProvenanceMismatch: an expected SHA-256 was available and did not match.
	ProvenanceMismatch ProvenanceStatus = "MISMATCH"
	// ProvenanceInvalid: an expected SHA-256 exists but cannot be parsed.
	ProvenanceInvalid ProvenanceStatus = "INVALID"
	// ProvenanceUnreadable: the artifact itself could not be read/hashed.
	ProvenanceUnreadable ProvenanceStatus = "UNREADABLE"
)

const (
	modelHashEnvPrefix = "AETHEL_MODEL_SHA256_"
	hashSidecarSuffix  = ".sha256"
	maxSidecarBytes    = 4096
	// maxProvenanceRecords bounds the in-process ledger so repeated scans cannot
	// grow memory without limit.
	maxProvenanceRecords = 256
)

// ArtifactProvenance is the verification result for one loaded artifact. It is
// JSON-shaped because the voice Health payload exposes it to the operator.
type ArtifactProvenance struct {
	Path           string           `json:"path"`
	SHA256         string           `json:"sha256,omitempty"`
	ExpectedSHA256 string           `json:"expected_sha256,omitempty"`
	ExpectedSource string           `json:"expected_source,omitempty"`
	Status         ProvenanceStatus `json:"status"`
	Detail         string           `json:"detail,omitempty"`
}

// ComputeArtifactSHA256 streams one file through SHA-256. Models can be large, so
// the file is not held in memory.
func ComputeArtifactSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("path is a directory")
	}

	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// artifactEnvKey derives the per-file env override name.
func artifactEnvKey(path string) string {
	base := strings.ToUpper(filepath.Base(path))
	var builder strings.Builder
	builder.WriteString(modelHashEnvPrefix)
	for _, r := range base {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			builder.WriteRune(r)
		default:
			builder.WriteRune('_')
		}
	}
	return builder.String()
}

// parseSHA256Expectation extracts the first 64-hex digest from an expectation
// value. Both bare digests and `sha256sum` lines are accepted.
func parseSHA256Expectation(raw string) (string, error) {
	raw = strings.TrimPrefix(raw, "\ufeff")
	for _, line := range strings.Split(raw, "\n") {
		for _, field := range strings.Fields(line) {
			candidate := strings.TrimPrefix(field, "sha256:")
			if len(candidate) != 64 {
				continue
			}
			if _, err := hex.DecodeString(candidate); err != nil {
				continue
			}
			return strings.ToLower(candidate), nil
		}
	}
	return "", fmt.Errorf("no 64-hex SHA-256 digest found")
}

// expectedArtifactHash looks up the documented digest for an artifact. A non-nil
// error means an expectation exists but is unusable (the caller must fail closed).
func expectedArtifactHash(path string) (expected string, source string, err error) {
	if envKey := artifactEnvKey(path); envKey != "" {
		if raw, ok := os.LookupEnv(envKey); ok && strings.TrimSpace(raw) != "" {
			digest, parseErr := parseSHA256Expectation(raw)
			if parseErr != nil {
				return "", "env:" + envKey, fmt.Errorf("env override %s is invalid: %w", envKey, parseErr)
			}
			return digest, "env:" + envKey, nil
		}
	}

	sidecar := path + hashSidecarSuffix
	info, statErr := os.Stat(sidecar)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			return "", "", nil
		}
		return "", "sidecar:" + filepath.Base(sidecar), statErr
	}
	if info.IsDir() {
		return "", "sidecar:" + filepath.Base(sidecar), fmt.Errorf("hash sidecar path is a directory")
	}
	if info.Size() > maxSidecarBytes {
		return "", "sidecar:" + filepath.Base(sidecar), fmt.Errorf("hash sidecar exceeds %d bytes", maxSidecarBytes)
	}
	data, readErr := os.ReadFile(sidecar)
	if readErr != nil {
		return "", "sidecar:" + filepath.Base(sidecar), readErr
	}
	digest, parseErr := parseSHA256Expectation(string(data))
	if parseErr != nil {
		return "", "sidecar:" + filepath.Base(sidecar), parseErr
	}
	return digest, "sidecar:" + filepath.Base(sidecar), nil
}

// VerifyArtifact computes an artifact hash and compares it with the documented
// expectation (env override, then sidecar). It never returns a "verified" status
// without an expected hash.
func VerifyArtifact(path string) ArtifactProvenance {
	provenance := ArtifactProvenance{Path: path}

	computed, err := ComputeArtifactSHA256(path)
	if err != nil {
		provenance.Status = ProvenanceUnreadable
		provenance.Detail = err.Error()
		return provenance
	}
	provenance.SHA256 = computed

	expected, source, err := expectedArtifactHash(path)
	if err != nil {
		provenance.Status = ProvenanceInvalid
		provenance.ExpectedSource = source
		provenance.Detail = err.Error()
		return provenance
	}
	if expected == "" {
		provenance.Status = ProvenanceUnverified
		provenance.Detail = "no .sha256 sidecar or env override; provenance is not attested"
		return provenance
	}

	provenance.ExpectedSHA256 = expected
	provenance.ExpectedSource = source
	if !strings.EqualFold(expected, computed) {
		provenance.Status = ProvenanceMismatch
		return provenance
	}
	provenance.Status = ProvenanceVerified
	return provenance
}

// logArtifactProvenance emits the operator-visible provenance line. The honest
// distinction is the point: UNVERIFIED is logged as such, never as a match.
func logArtifactProvenance(provenance ArtifactProvenance) {
	switch provenance.Status {
	case ProvenanceVerified:
		log.Printf("MODEL_PROVENANCE status=VERIFIED file=%q sha256=%s expected_sha256=%s source=%s",
			provenance.Path, provenance.SHA256, provenance.ExpectedSHA256, provenance.ExpectedSource)
	case ProvenanceUnverified:
		log.Printf("MODEL_PROVENANCE status=UNVERIFIED file=%q sha256=%s source=<none> detail=%q",
			provenance.Path, provenance.SHA256, provenance.Detail)
	case ProvenanceMismatch:
		log.Printf("MODEL_PROVENANCE status=MISMATCH file=%q sha256=%s expected_sha256=%s source=%s",
			provenance.Path, provenance.SHA256, provenance.ExpectedSHA256, provenance.ExpectedSource)
	default:
		log.Printf("MODEL_PROVENANCE status=%s file=%q detail=%q", provenance.Status, provenance.Path, provenance.Detail)
	}
}

var (
	artifactRecordsMu sync.Mutex
	artifactRecords   = make(map[string]ArtifactProvenance)
)

// RecordArtifactProvenance stores the latest verification result per asset so the
// operator can inspect it through Health. The ledger is bounded.
func RecordArtifactProvenance(provenance ArtifactProvenance) {
	key := provenance.Path
	if absolute, err := filepath.Abs(provenance.Path); err == nil {
		key = absolute
	}
	artifactRecordsMu.Lock()
	defer artifactRecordsMu.Unlock()
	if _, exists := artifactRecords[key]; !exists && len(artifactRecords) >= maxProvenanceRecords {
		return
	}
	artifactRecords[key] = provenance
}

// ArtifactProvenanceRecords returns a deterministic copy of the ledger.
func ArtifactProvenanceRecords() []ArtifactProvenance {
	artifactRecordsMu.Lock()
	defer artifactRecordsMu.Unlock()
	records := make([]ArtifactProvenance, 0, len(artifactRecords))
	for _, record := range artifactRecords {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Path < records[j].Path })
	return records
}

// ArtifactProvenanceWarnings returns operator-facing warnings for every artifact
// whose provenance is not VERIFIED.
func ArtifactProvenanceWarnings() []string {
	warnings := []string{}
	for _, record := range ArtifactProvenanceRecords() {
		switch record.Status {
		case ProvenanceVerified:
			continue
		case ProvenanceUnverified:
			warnings = append(warnings, fmt.Sprintf(
				"MODEL_PROVENANCE UNVERIFIED: %s sha256=%s (no documented hash)", record.Path, record.SHA256))
		case ProvenanceMismatch:
			warnings = append(warnings, fmt.Sprintf(
				"MODEL_PROVENANCE MISMATCH: %s sha256=%s does not match documented %s",
				record.Path, record.SHA256, record.ExpectedSHA256))
		default:
			warnings = append(warnings, fmt.Sprintf(
				"MODEL_PROVENANCE %s: %s (%s)", record.Status, record.Path, record.Detail))
		}
	}
	return warnings
}

// resetArtifactProvenanceForTests clears the in-process ledger.
func resetArtifactProvenanceForTests() {
	artifactRecordsMu.Lock()
	defer artifactRecordsMu.Unlock()
	artifactRecords = make(map[string]ArtifactProvenance)
}
