//go:build windows

// STATUS: DIAMANT VGT SUPREME
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPruneWebView2GPUCacheDirClearsStaleShadersOnVersionBump(t *testing.T) {
	dir := t.TempDir()
	shaderFile := filepath.Join(dir, "ShaderCache", "GPUCache", "data_0")
	defaultGPUFile := filepath.Join(dir, "Default", "GPUCache", "index")
	localState := filepath.Join(dir, "Local State")
	for _, p := range []string{shaderFile, defaultGPUFile, localState} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("keep-or-prune"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "Last Version"), []byte("158.0.4370.45\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	pruneWebView2GPUCacheDir(dir, false)

	if _, err := os.Stat(shaderFile); !os.IsNotExist(err) {
		t.Fatalf("expected stale ShaderCache to be removed on version change, err=%v", err)
	}
	if _, err := os.Stat(defaultGPUFile); !os.IsNotExist(err) {
		t.Fatalf("expected stale Default/GPUCache to be removed on version change, err=%v", err)
	}
	if _, err := os.Stat(localState); err != nil {
		t.Fatalf("Local State must not be deleted: %v", err)
	}
	marker, err := os.ReadFile(filepath.Join(dir, ".aethel_gpu_cache_ver"))
	if err != nil || string(marker) != "158.0.4370.45\n" {
		t.Fatalf("unexpected marker=%q err=%v", string(marker), err)
	}

	// Second call with matching version must preserve fresh GPU cache.
	if err := os.MkdirAll(filepath.Dir(shaderFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shaderFile, []byte("fresh"), 0o600); err != nil {
		t.Fatal(err)
	}
	pruneWebView2GPUCacheDir(dir, false)
	if _, err := os.Stat(shaderFile); err != nil {
		t.Fatalf("matching version must keep fresh ShaderCache: %v", err)
	}
}
