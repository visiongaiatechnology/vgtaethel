//go:build cgo && (windows || sherpa)

package voice

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVerifyLoadAssetsEnforcesDocumentedHashes exercises the load-time
// integration of the provenance rules without requiring a real Sherpa model:
// absence of a documented hash keeps the historical behaviour, a documented
// mismatch refuses the load before the native runtime is touched.
func TestVerifyLoadAssetsEnforcesDocumentedHashes(t *testing.T) {
	resetArtifactProvenanceForTests()
	t.Cleanup(resetArtifactProvenanceForTests)

	directory := t.TempDir()
	modelPath := filepath.Join(directory, "model.onnx")
	tokensPath := filepath.Join(directory, "tokens.txt")
	for _, path := range []string{modelPath, tokensPath} {
		if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
			t.Fatalf("write test asset: %v", err)
		}
		t.Setenv(artifactEnvKey(path), "")
	}
	engine := NewSherpaVoiceEngine(directory, filepath.Join(directory, "audio"))

	// No sidecar/env expectation: loading is not blocked (no behaviour change on
	// the success path) and the assets are recorded as UNVERIFIED.
	if err := engine.verifyLoadAssets(modelPath, tokensPath, directory, false); err != nil {
		t.Fatalf("missing expected hash changed the load path: %v", err)
	}
	records := ArtifactProvenanceRecords()
	if len(records) != 2 {
		t.Fatalf("expected 2 recorded artifacts, got %d: %+v", len(records), records)
	}
	for _, record := range records {
		if record.Status != ProvenanceUnverified {
			t.Fatalf("artifact without expectation must be UNVERIFIED: %+v", record)
		}
	}

	// A documented mismatch must refuse the load before Sherpa is initialised.
	if err := os.WriteFile(modelPath+hashSidecarSuffix, []byte(strings.Repeat("a", 64)), 0600); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}
	err := engine.verifyLoadAssets(modelPath, tokensPath, directory, false)
	if err == nil {
		t.Fatal("load was allowed despite a documented hash mismatch")
	}
	if !strings.Contains(err.Error(), "SHERPA_MODEL_PROVENANCE_MISMATCH") {
		t.Fatalf("mismatch error is not identifiable: %v", err)
	}
}
