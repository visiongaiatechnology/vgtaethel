package voice

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// "hello" has a well-known SHA-256 digest; using it proves the verifier hashes
// real content instead of merely comparing a value with itself.
const helloArtifactSHA256 = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

func writeArtifactForTest(t *testing.T, directory, name, content string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("write artifact %s: %v", name, err)
	}
	return path
}

func clearArtifactEnv(t *testing.T, path string) {
	t.Helper()
	t.Setenv(artifactEnvKey(path), "")
}

func TestComputeArtifactSHA256UsesKnownVector(t *testing.T) {
	path := writeArtifactForTest(t, t.TempDir(), "model.onnx", "hello")
	digest, err := ComputeArtifactSHA256(path)
	if err != nil {
		t.Fatalf("hash artifact: %v", err)
	}
	if digest != helloArtifactSHA256 {
		t.Fatalf("SHA-256 mismatch: got %s want %s", digest, helloArtifactSHA256)
	}

	if _, err := ComputeArtifactSHA256(t.TempDir()); err == nil {
		t.Fatal("hashing a directory succeeded")
	}
	if _, err := ComputeArtifactSHA256(filepath.Join(t.TempDir(), "missing.onnx")); err == nil {
		t.Fatal("hashing a missing file succeeded")
	}
}

func TestVerifyArtifactSidecarMatch(t *testing.T) {
	directory := t.TempDir()
	modelPath := writeArtifactForTest(t, directory, "model.onnx", "hello")
	clearArtifactEnv(t, modelPath)
	// sha256sum-style sidecar: "<hash>  <filename>".
	writeArtifactForTest(t, directory, "model.onnx.sha256", helloArtifactSHA256+"  model.onnx\n")

	provenance := VerifyArtifact(modelPath)
	if provenance.Status != ProvenanceVerified {
		t.Fatalf("expected VERIFIED, got %s (%s)", provenance.Status, provenance.Detail)
	}
	if provenance.SHA256 != helloArtifactSHA256 || provenance.ExpectedSHA256 != helloArtifactSHA256 {
		t.Fatalf("hash fields wrong: %+v", provenance)
	}
	if provenance.ExpectedSource != "sidecar:model.onnx.sha256" {
		t.Fatalf("expected source not reported: %q", provenance.ExpectedSource)
	}
}

func TestVerifyArtifactBareSidecarDigest(t *testing.T) {
	directory := t.TempDir()
	modelPath := writeArtifactForTest(t, directory, "tokens.txt", "hello")
	clearArtifactEnv(t, modelPath)
	writeArtifactForTest(t, directory, "tokens.txt.sha256", helloArtifactSHA256)

	if provenance := VerifyArtifact(modelPath); provenance.Status != ProvenanceVerified {
		t.Fatalf("bare sidecar digest not accepted: %s (%s)", provenance.Status, provenance.Detail)
	}
}

func TestVerifyArtifactSidecarMismatch(t *testing.T) {
	directory := t.TempDir()
	modelPath := writeArtifactForTest(t, directory, "model.onnx", "hello")
	clearArtifactEnv(t, modelPath)
	wrong := strings.Repeat("a", 64)
	writeArtifactForTest(t, directory, "model.onnx.sha256", wrong)

	provenance := VerifyArtifact(modelPath)
	if provenance.Status != ProvenanceMismatch {
		t.Fatalf("expected MISMATCH, got %s (%s)", provenance.Status, provenance.Detail)
	}
	if provenance.SHA256 != helloArtifactSHA256 || provenance.ExpectedSHA256 != wrong {
		t.Fatalf("mismatch provenance fields wrong: %+v", provenance)
	}
}

func TestVerifyArtifactMissingExpectationIsUnverified(t *testing.T) {
	directory := t.TempDir()
	modelPath := writeArtifactForTest(t, directory, "model.onnx", "hello")
	clearArtifactEnv(t, modelPath)

	provenance := VerifyArtifact(modelPath)
	if provenance.Status != ProvenanceUnverified {
		t.Fatalf("expected UNVERIFIED without sidecar/env, got %s (%s)", provenance.Status, provenance.Detail)
	}
	if provenance.SHA256 != helloArtifactSHA256 {
		t.Fatalf("computed hash was not recorded: %+v", provenance)
	}
	if provenance.ExpectedSHA256 != "" || provenance.ExpectedSource != "" {
		t.Fatalf("UNVERIFIED must not fabricate an expectation: %+v", provenance)
	}
	if !strings.Contains(provenance.Detail, "not attested") {
		t.Fatalf("UNVERIFIED detail is not honest: %q", provenance.Detail)
	}
}

func TestVerifyArtifactEnvOverride(t *testing.T) {
	directory := t.TempDir()
	modelPath := writeArtifactForTest(t, directory, "model.onnx", "hello")
	envKey := artifactEnvKey(modelPath)
	t.Setenv(envKey, strings.ToUpper(helloArtifactSHA256)) // uppercase hex must still match

	provenance := VerifyArtifact(modelPath)
	if provenance.Status != ProvenanceVerified {
		t.Fatalf("env override not honoured: %s (%s)", provenance.Status, provenance.Detail)
	}
	if provenance.ExpectedSource != "env:"+envKey {
		t.Fatalf("env source not reported: %q", provenance.ExpectedSource)
	}
}

func TestVerifyArtifactInvalidExpectationFailsClosed(t *testing.T) {
	directory := t.TempDir()
	modelPath := writeArtifactForTest(t, directory, "model.onnx", "hello")
	clearArtifactEnv(t, modelPath)
	writeArtifactForTest(t, directory, "model.onnx.sha256", "not-a-hash\n")

	if provenance := VerifyArtifact(modelPath); provenance.Status != ProvenanceInvalid {
		t.Fatalf("malformed sidecar was not reported as INVALID: %s", provenance.Status)
	}

	// An invalid env override must not silently fall through to the sidecar or to
	// UNVERIFIED: the operator asked for a specific digest.
	t.Setenv(artifactEnvKey(modelPath), "also-not-a-hash")
	if provenance := VerifyArtifact(modelPath); provenance.Status != ProvenanceInvalid {
		t.Fatalf("malformed env override was not reported as INVALID: %s", provenance.Status)
	}
}

func TestVerifyArtifactUnreadableAsset(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.onnx")
	clearArtifactEnv(t, missing)
	provenance := VerifyArtifact(missing)
	if provenance.Status != ProvenanceUnreadable {
		t.Fatalf("missing asset was not reported as UNREADABLE: %s", provenance.Status)
	}
}

func TestArtifactProvenanceLedgerIsVisibleAndBounded(t *testing.T) {
	resetArtifactProvenanceForTests()
	t.Cleanup(resetArtifactProvenanceForTests)

	directory := t.TempDir()
	verified := writeArtifactForTest(t, directory, "verified.onnx", "hello")
	clearArtifactEnv(t, verified)
	writeArtifactForTest(t, directory, "verified.onnx.sha256", helloArtifactSHA256)
	RecordArtifactProvenance(VerifyArtifact(verified))

	unverified := writeArtifactForTest(t, directory, "unverified.onnx", "hello")
	clearArtifactEnv(t, unverified)
	RecordArtifactProvenance(VerifyArtifact(unverified))

	mismatched := writeArtifactForTest(t, directory, "mismatch.onnx", "hello")
	clearArtifactEnv(t, mismatched)
	writeArtifactForTest(t, directory, "mismatch.onnx.sha256", strings.Repeat("b", 64))
	RecordArtifactProvenance(VerifyArtifact(mismatched))

	records := ArtifactProvenanceRecords()
	if len(records) != 3 {
		t.Fatalf("expected 3 provenance records, got %d", len(records))
	}
	for index := 1; index < len(records); index++ {
		if records[index-1].Path > records[index].Path {
			t.Fatal("provenance records are not sorted deterministically")
		}
	}

	warnings := strings.Join(ArtifactProvenanceWarnings(), "\n")
	if !strings.Contains(warnings, "UNVERIFIED") || !strings.Contains(warnings, "MISMATCH") {
		t.Fatalf("operator warnings miss provenance gaps: %q", warnings)
	}
	if strings.Contains(warnings, verified) {
		t.Fatalf("verified artifact wrongly warned about: %q", warnings)
	}

	// Re-recording the same path replaces instead of duplicating.
	RecordArtifactProvenance(ArtifactProvenance{Path: verified, Status: ProvenanceVerified})
	if got := len(ArtifactProvenanceRecords()); got != 3 {
		t.Fatalf("ledger duplicated an artifact path: %d records", got)
	}

	// The ledger is bounded even under repeated distinct paths.
	for index := 0; index < maxProvenanceRecords+25; index++ {
		RecordArtifactProvenance(ArtifactProvenance{
			Path:   filepath.Join(directory, "generated", strings.Repeat("x", index%7)+string(rune('a'+index%26))+string(rune('a'+index/26))+".onnx"),
			Status: ProvenanceUnverified,
		})
	}
	if got := len(ArtifactProvenanceRecords()); got > maxProvenanceRecords {
		t.Fatalf("provenance ledger exceeded its bound: %d", got)
	}
}
