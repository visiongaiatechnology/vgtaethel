// STATUS: DIAMANT VGT SUPREME
package coder

// FILESYSTEM SCANNING AND FINGERPRINTING
//
// The git tracker in tracker.go answers "what changed" from `git status`; this
// file is the filesystem fallback used when the project is not a git repository
// (or git is unavailable). It is split out so the fallback's hard bounds — a
// 20000-file scan ceiling, a 4 MiB per-file read ceiling and the generated-directory
// ignore list — stay in one reviewable place.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"go-aethel/security"
)

func scanFingerprints(root string) (map[string]FileFingerprint, error) {
	canonicalRoot, canonicalErr := security.CanonicalDir(root)
	if canonicalErr != nil {
		return nil, canonicalErr
	}
	root = canonicalRoot
	result := map[string]FileFingerprint{}
	count := 0
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error { // #nosec G122 -- read-only fingerprint scan; candidates are canonicalised and jailed before reading.
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() && path != root && skipDirectory(entry.Name()) {
			return filepath.SkipDir
		}
		if entry.IsDir() || count >= maximumScanFiles {
			return nil
		}
		canonical, err := security.CanonicalTarget(path)
		if err != nil || !security.IsPathInside(root, canonical) {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.Size() > 4<<20 {
			return nil
		}
		data, err := os.ReadFile(canonical) // #nosec G304 G122 -- canonical project-root-jailed path inside a read-only fingerprint scan.
		if err != nil {
			return nil
		}
		digest := sha256.Sum256(data)
		relative, _ := filepath.Rel(root, canonical)
		result[filepath.ToSlash(relative)] = FileFingerprint{Hash: hex.EncodeToString(digest[:]), Size: info.Size(), Binary: bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data), Lines: countLines(data)}
		count++
		return nil
	})
	return result, err
}

func fingerprintChanges(before, after map[string]FileFingerprint) []CoderChangedFile {
	result := []CoderChangedFile{}
	for path, current := range after {
		prior, existed := before[path]
		if existed && prior.Hash == current.Hash {
			continue
		}
		status := "ADDED"
		added, deleted := current.Lines, 0
		if existed {
			status = "MODIFIED"
			added = maxInt(0, current.Lines-prior.Lines)
			deleted = maxInt(0, prior.Lines-current.Lines)
		}
		change := CoderChangedFile{Path: path, Status: status, Additions: added, Deletions: deleted, Binary: current.Binary, Language: languageForPath(path)}
		change.Signature = changeSignature(change)
		result = append(result, change)
	}
	for path, prior := range before {
		if _, exists := after[path]; !exists {
			change := CoderChangedFile{Path: path, Status: "DELETED", Deletions: prior.Lines, Binary: prior.Binary, Language: languageForPath(path)}
			change.Signature = changeSignature(change)
			result = append(result, change)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result
}

func countLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	return bytes.Count(data, []byte{'\n'}) + 1
}

func skipDirectory(name string) bool {
	switch strings.ToLower(name) {
	case ".git", "node_modules", "vendor", "build", "dist", ".idea", ".vscode":
		return true
	default:
		return false
	}
}

func languageForPath(path string) string {
	extension := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	aliases := map[string]string{"js": "javascript", "jsx": "javascript", "ts": "typescript", "tsx": "typescript", "py": "python", "go": "go", "rs": "rust", "java": "java", "cs": "csharp", "cpp": "cpp", "c": "c", "html": "html", "css": "css", "json": "json", "md": "markdown", "yaml": "yaml", "yml": "yaml"}
	if language := aliases[extension]; language != "" {
		return language
	}
	return "text"
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}
