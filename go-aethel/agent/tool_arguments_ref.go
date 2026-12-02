// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/agent/tool_arguments_ref.go
// Purpose: Resolve local JSON-Schema references ("#/$defs/<name>" and "#/definitions/<name>")
// against the root schema passed to ValidateToolArguments.
//
// Only local definition references are supported. External references (http(s), file, other
// documents) are rejected explicitly: a tool-argument validator must never fetch anything, and
// silently ignoring an unsupported $ref would drop the constraints the tool author declared.
// Resolution hops are capped so a reference cycle terminates with a clear error instead of
// recursing until the process stack gives out.
package agent

import (
	"strings"
)

const (
	// maxToolRefHops caps how many $ref resolutions one value may chain through. A legal
	// document needs a handful at most; a cycle exceeds the cap and is reported.
	maxToolRefHops = 8
	// maxToolRefBytes caps the reference text itself.
	maxToolRefBytes = 512
)

type toolRefPrefix struct {
	prefix    string
	container string
}

var toolRefPrefixes = []toolRefPrefix{
	{prefix: "#/$defs/", container: "$defs"},
	{prefix: "#/definitions/", container: "definitions"},
}

// resolveToolRef turns a local reference into its target schema and returns the validator that
// must be used for the target (with the hop counter advanced). root is never mutated.
func (validator toolArgumentValidator) resolveToolRef(raw interface{}, path string) (map[string]interface{}, toolArgumentValidator, error) {
	ref, ok := raw.(string)
	if !ok {
		return nil, validator, schemaErrorf(path, "schema $ref must be a string")
	}
	if len(ref) > maxToolRefBytes {
		return nil, validator, schemaErrorf(path, "schema $ref is %d bytes, over the %d-byte limit", len(ref), maxToolRefBytes)
	}
	if !strings.HasPrefix(ref, "#") {
		return nil, validator, schemaErrorf(path, "external $ref %q is not supported: tool argument schemas may only reference their own $defs/definitions", ref)
	}
	container, name, ok := splitLocalToolRef(ref)
	if !ok {
		return nil, validator, schemaErrorf(path, "unsupported $ref %q: only local \"#/$defs/<name>\" and \"#/definitions/<name>\" references are supported", ref)
	}
	if validator.refDepth >= maxToolRefHops {
		return nil, validator, schemaErrorf(path, "$ref %q exceeds the resolution limit of %d hops (possible reference cycle)", ref, maxToolRefHops)
	}
	if validator.root == nil {
		return nil, validator, schemaErrorf(path, "$ref %q cannot be resolved without a root schema", ref)
	}
	target, exists := toolRefTarget(validator.root, container, name)
	if !exists {
		return nil, validator, schemaErrorf(path, "$ref %q does not resolve to a definition named %q in %q", ref, name, container)
	}
	next := validator
	next.refDepth = validator.refDepth + 1
	return target, next, nil
}

// splitLocalToolRef parses a reference of exactly the supported forms. Nested JSON pointers
// (anything past the definition name) are not supported and are rejected rather than
// half-resolved.
func splitLocalToolRef(ref string) (container, name string, ok bool) {
	for _, candidate := range toolRefPrefixes {
		if !strings.HasPrefix(ref, candidate.prefix) {
			continue
		}
		rest := strings.TrimPrefix(ref, candidate.prefix)
		if rest == "" || strings.Contains(rest, "/") {
			return "", "", false
		}
		rest = strings.ReplaceAll(rest, "~1", "/")
		rest = strings.ReplaceAll(rest, "~0", "~")
		if rest == "" {
			return "", "", false
		}
		return candidate.container, rest, true
	}
	return "", "", false
}

// toolRefTarget reads the referenced definition. It accepts both the JSON-decoded shape and
// the hand-written map form used by some registry literals, and requires the target to be a
// schema object so a reference to a scalar or list fails loudly.
func toolRefTarget(root map[string]interface{}, container, name string) (map[string]interface{}, bool) {
	switch typed := root[container].(type) {
	case map[string]interface{}:
		raw, exists := typed[name]
		if !exists {
			return nil, false
		}
		schema, ok := raw.(map[string]interface{})
		if !ok || schema == nil {
			return nil, false
		}
		return schema, true
	case map[string]map[string]interface{}:
		schema, exists := typed[name]
		if !exists || schema == nil {
			return nil, false
		}
		return schema, true
	}
	return nil, false
}
