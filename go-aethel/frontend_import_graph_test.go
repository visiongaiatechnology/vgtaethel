package main

// Every relative ES-module import must resolve to a shipped file.
//
// A wrong depth (`../../state.js` from `modules/sphere/` instead of `../state.js`) produces a
// 404 at runtime, the importing module never mounts, and because the failure happens before
// any UI code runs the panel simply stays empty. Node --check cannot see it and HTTP 200 on
// index.html does not either. This test walks the shipped module tree and resolves every
// static relative import against the file system.

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var frontendImportPattern = regexp.MustCompile(`(?m)^\s*import\s+(?:[^;]*?\s+from\s+)?["'](\.[^"']+)["']`)

func TestEveryFrontendModuleImportResolves(t *testing.T) {
	root := filepath.Join("frontend", "modules")
	checked := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".js") {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		matches := frontendImportPattern.FindAllStringSubmatch(string(content), -1)
		for _, match := range matches {
			importPath := match[1]
			if strings.Contains(importPath, "?") {
				importPath = strings.SplitN(importPath, "?", 2)[0]
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(path), filepath.FromSlash(importPath)))
			if _, statErr := os.Stat(resolved); statErr != nil {
				t.Errorf("%s imports %q, but %s does not exist", path, importPath, resolved)
				continue
			}
			checked++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend modules: %v", err)
	}
	if checked == 0 {
		t.Fatal("no relative frontend imports were checked; the extraction pattern is stale")
	}
}
