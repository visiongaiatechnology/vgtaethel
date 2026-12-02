// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/agent/tool_arguments_pattern.go
// Purpose: Enforce the JSON-Schema `pattern` keyword for string arguments with bounded,
// cached Go RE2 regular expressions.
//
// Go's regexp package compiles to RE2, so a hostile pattern cannot cause catastrophic
// backtracking. What it can still do is cost compile time and memory, so the pattern text is
// length-capped and compiled expressions are cached in a bounded LRU-ish map. A pattern that
// fails to compile is a schema defect, not a value violation: it is reported clearly and never
// ignored, because silently dropping the check would let the tool contract drift.
package agent

import (
	"fmt"
	"regexp"
	"sync"
)

const (
	// maxToolPatternBytes caps the pattern text accepted from a schema.
	maxToolPatternBytes = 512
	// maxToolPatternCacheSize caps the number of compiled expressions kept alive.
	maxToolPatternCacheSize = 256
)

// compiledToolPatterns is the process-wide cache. Schema patterns are static strings drawn
// from the tool catalog, so a cache pays for itself after the first call of a tool.
var compiledToolPatterns = newToolPatternCache()

type toolPatternCache struct {
	mu      sync.Mutex
	entries map[string]*regexp.Regexp
	// order is a most-recently-used-last list; it never grows past maxToolPatternCacheSize.
	order []string
}

func newToolPatternCache() *toolPatternCache {
	return &toolPatternCache{entries: make(map[string]*regexp.Regexp, maxToolPatternCacheSize)}
}

func compileToolPattern(pattern string) (*regexp.Regexp, error) {
	return compiledToolPatterns.compile(pattern)
}

func (cache *toolPatternCache) compile(pattern string) (*regexp.Regexp, error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if compiled, exists := cache.entries[pattern]; exists {
		cache.markUsed(pattern)
		return compiled, nil
	}
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	if len(cache.entries) >= maxToolPatternCacheSize {
		cache.evictLeastRecentlyUsed()
	}
	cache.entries[pattern] = compiled
	cache.order = append(cache.order, pattern)
	return compiled, nil
}

// markUsed moves a hit to the back of the order list. The list is bounded by the cache size,
// so the linear scan is bounded too.
func (cache *toolPatternCache) markUsed(pattern string) {
	for index, entry := range cache.order {
		if entry != pattern {
			continue
		}
		if index == len(cache.order)-1 {
			return
		}
		copy(cache.order[index:], cache.order[index+1:])
		cache.order[len(cache.order)-1] = pattern
		return
	}
}

func (cache *toolPatternCache) evictLeastRecentlyUsed() {
	if len(cache.order) == 0 {
		return
	}
	oldest := cache.order[0]
	copy(cache.order, cache.order[1:])
	cache.order = cache.order[:len(cache.order)-1]
	delete(cache.entries, oldest)
}

// size reports the current number of cached expressions. It exists for tests and diagnostics.
func (cache *toolPatternCache) size() int {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return len(cache.entries)
}

// validatePatternKeyword applies `pattern` to string values. A non-string value is untouched,
// matching JSON-Schema semantics; a non-string pattern keyword is a schema defect.
func (validator toolArgumentValidator) validatePatternKeyword(schema map[string]interface{}, value interface{}, path string) error {
	raw, exists := schema["pattern"]
	if !exists {
		return nil
	}
	pattern, ok := raw.(string)
	if !ok {
		return schemaErrorf(path, "schema pattern must be a string")
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	if len(pattern) > maxToolPatternBytes {
		return schemaErrorf(path, "schema pattern is %d bytes, over the %d-byte limit", len(pattern), maxToolPatternBytes)
	}
	if pattern == "" {
		// An empty pattern matches every string; skipping the compile keeps the cache clean.
		return nil
	}
	compiled, err := compileToolPattern(pattern)
	if err != nil {
		return schemaErrorf(path, "schema pattern %q does not compile: %v", pattern, err)
	}
	if !compiled.MatchString(text) {
		return fmt.Errorf("%s: value does not match pattern %q", path, pattern)
	}
	return nil
}
