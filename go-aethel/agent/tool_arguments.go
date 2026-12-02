// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/agent/tool_arguments.go
// Purpose: Validate model-supplied tool arguments against the skill's declared JSON schema
// before the skill runs.
//
// Both reference harnesses validate tool input before execution and return a structured error
// the model can repair against (Claude Code tool-input validation; DSH tool schemas). Aethel
// passed `step.ToolArgs` straight to `skill.Execute`, so a malformed call first reached the
// tool's own decoder and came back as a generic "tool_failed" — the model learned that
// something failed, not which field was wrong.
//
// This is a deliberate JSON-Schema subset: type, required, properties, additionalProperties,
// items, enum, minLength/maxLength, minimum/maximum, minItems/maxItems, pattern, oneOf and
// local $ref. Unknown keywords are ignored (the catalog contains documentation-only fields),
// and validation never executes a tool. A violation becomes `invalid_arguments`, a recoverable
// model fault. pattern, oneOf and local $ref are implemented in the sibling
// tool_arguments_*.go files; each one is bounded (pattern length and cache, oneOf branch count
// and trial work, $ref hops, repair-message size).
package agent

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"unicode/utf8"
)

const (
	maxToolArgumentDepth = 8
	// maxToolArgumentErrorBytes bounds the repair message the model reads. Object keys, enum
	// values and patterns inside an error are model- or registry-controlled, so the final text
	// is clamped instead of being assumed short.
	maxToolArgumentErrorBytes  = 2048
	maxToolArgumentErrorSuffix = "..."
	// maxToolArgumentPreviewBytes caps how much of one model-supplied value an error echoes.
	// A short preview keeps the reason visible ("is not one of the allowed values") instead of
	// letting one huge value push the reason out of the repaired prompt.
	maxToolArgumentPreviewBytes = 256
)

// toolArgumentValidator is the value carried through one validation call. `root` is the schema
// passed to ValidateToolArguments and the only map a local `$ref` may resolve into. The struct
// is a value: every recursive step and every oneOf trial gets a copy, so per-branch state (the
// $ref hop counter, the trial flag) never leaks into a sibling or back into the caller. The
// only deliberately shared mutable state is the budget, which bounds total trial work.
type toolArgumentValidator struct {
	root     map[string]interface{}
	refDepth int
	trial    bool
	budget   *toolValidationBudget
}

// toolSchemaError marks a defect in the declared schema (a pattern that does not compile, an
// unsupported $ref, a malformed oneOf) as opposed to a value that does not satisfy a valid
// schema. oneOf trials discard value errors but must surface schema defects.
type toolSchemaError struct {
	path   string
	reason string
}

func (err *toolSchemaError) Error() string { return err.path + ": " + err.reason }

func schemaErrorf(path, format string, args ...interface{}) error {
	return &toolSchemaError{path: path, reason: fmt.Sprintf(format, args...)}
}

// ValidateToolArguments checks args against a tool's Parameters() schema. An empty schema or a
// missing type accepts anything, matching how the registry declares simple tools.
func ValidateToolArguments(parameters map[string]interface{}, args json.RawMessage) error {
	return boundToolArgumentError(validateToolArguments(parameters, args))
}

func validateToolArguments(parameters map[string]interface{}, args json.RawMessage) error {
	if len(parameters) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(args))
	var parsed interface{}
	if trimmed == "" {
		parsed = map[string]interface{}{}
	} else if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return fmt.Errorf("arguments are not valid JSON: %v", err)
	}
	validator := toolArgumentValidator{root: parameters, budget: &toolValidationBudget{steps: maxToolOneOfSteps}}
	return validator.validate(parameters, parsed, "arguments", 0)
}

func (validator toolArgumentValidator) validate(schema map[string]interface{}, value interface{}, path string, depth int) error {
	if depth > maxToolArgumentDepth {
		return fmt.Errorf("%s: schema nesting is too deep to validate", path)
	}
	if schema == nil {
		return nil
	}
	if validator.trial {
		if err := validator.budget.spendTrialStep(path); err != nil {
			return err
		}
	}
	if rawRef, exists := schema["$ref"]; exists {
		target, next, err := validator.resolveToolRef(rawRef, path)
		if err != nil {
			return err
		}
		return next.validate(target, value, path, depth)
	}
	if declared, ok := schemaString(schema["type"]); ok && declared != "" {
		switch declared {
		case "object":
			object, ok := value.(map[string]interface{})
			if !ok {
				return fmt.Errorf("%s: expected an object", path)
			}
			if err := validator.validateObject(schema, object, path, depth); err != nil {
				return err
			}
		case "array":
			array, ok := value.([]interface{})
			if !ok {
				return fmt.Errorf("%s: expected an array", path)
			}
			if err := validator.validateArray(schema, array, path, depth); err != nil {
				return err
			}
		case "string":
			text, ok := value.(string)
			if !ok {
				return fmt.Errorf("%s: expected a string", path)
			}
			if err := validator.validateString(schema, text, path); err != nil {
				return err
			}
		case "boolean":
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s: expected a boolean", path)
			}
		case "number":
			number, ok := value.(float64)
			if !ok {
				return fmt.Errorf("%s: expected a number", path)
			}
			if err := validator.validateNumber(schema, number, path); err != nil {
				return err
			}
		case "integer":
			number, ok := value.(float64)
			if !ok {
				return fmt.Errorf("%s: expected an integer", path)
			}
			if number != math.Trunc(number) {
				return fmt.Errorf("%s: expected an integer, got %v", path, number)
			}
			if err := validator.validateNumber(schema, number, path); err != nil {
				return err
			}
		default:
			// An unknown declared type is treated as unconstrained rather than blocking a
			// tool that the registry itself advertises.
		}
	}
	if err := validator.validatePatternKeyword(schema, value, path); err != nil {
		return err
	}
	if err := validateToolEnum(schema, value, path); err != nil {
		return err
	}
	if err := validator.validateOneOf(schema, value, path, depth); err != nil {
		return err
	}
	return nil
}

func (validator toolArgumentValidator) validateObject(schema map[string]interface{}, object map[string]interface{}, path string, depth int) error {
	properties, _ := schema["properties"].(map[string]interface{})
	if required := schemaStringSlice(schema["required"]); len(required) > 0 {
		for _, field := range required {
			if _, exists := object[field]; !exists {
				return fmt.Errorf("%s: %s is required", path, field)
			}
		}
	}
	for key, rawValue := range object {
		childSchema, known := properties[key]
		if known {
			child, _ := childSchema.(map[string]interface{})
			if child == nil {
				continue
			}
			if err := validator.validate(child, rawValue, path+"."+key, depth+1); err != nil {
				return err
			}
			continue
		}
		if additional, exists := schema["additionalProperties"]; exists {
			switch typed := additional.(type) {
			case bool:
				if !typed {
					return fmt.Errorf("%s: unexpected field %q", path, toolArgumentPreview(key))
				}
			case map[string]interface{}:
				if err := validator.validate(typed, rawValue, path+"."+key, depth+1); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (validator toolArgumentValidator) validateArray(schema map[string]interface{}, array []interface{}, path string, depth int) error {
	if minimum, ok := schemaNumber(schema["minItems"]); ok && float64(len(array)) < minimum {
		return fmt.Errorf("%s: expected at least %v items", path, minimum)
	}
	if maximum, ok := schemaNumber(schema["maxItems"]); ok && float64(len(array)) > maximum {
		return fmt.Errorf("%s: expected at most %v items", path, maximum)
	}
	items, _ := schema["items"].(map[string]interface{})
	if items == nil {
		return nil
	}
	for index, item := range array {
		if err := validator.validate(items, item, fmt.Sprintf("%s[%d]", path, index), depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (validator toolArgumentValidator) validateString(schema map[string]interface{}, value, path string) error {
	length := float64(utf8.RuneCountInString(value))
	if minimum, ok := schemaNumber(schema["minLength"]); ok && length < minimum {
		return fmt.Errorf("%s: expected at least %v characters", path, minimum)
	}
	if maximum, ok := schemaNumber(schema["maxLength"]); ok && length > maximum {
		return fmt.Errorf("%s: expected at most %v characters", path, maximum)
	}
	return nil
}

func (validator toolArgumentValidator) validateNumber(schema map[string]interface{}, value float64, path string) error {
	if minimum, ok := schemaNumber(schema["minimum"]); ok && value < minimum {
		return fmt.Errorf("%s: expected at least %v", path, minimum)
	}
	if maximum, ok := schemaNumber(schema["maximum"]); ok && value > maximum {
		return fmt.Errorf("%s: expected at most %v", path, maximum)
	}
	return nil
}

func validateToolEnum(schema map[string]interface{}, value interface{}, path string) error {
	rawEnum, exists := schema["enum"]
	if !exists {
		return nil
	}
	var allowed []interface{}
	switch typed := rawEnum.(type) {
	case []interface{}:
		allowed = typed
	case []string:
		allowed = make([]interface{}, 0, len(typed))
		for _, entry := range typed {
			allowed = append(allowed, entry)
		}
	default:
		return nil
	}
	if len(allowed) == 0 {
		return nil
	}
	for _, candidate := range allowed {
		if reflect.DeepEqual(candidate, value) {
			return nil
		}
	}
	return fmt.Errorf("%s: value %s is not one of the allowed values", path, toolArgumentPreview(value))
}

// toolArgumentPreview renders a model-supplied value for an error message without echoing an
// unbounded amount of it. The byte limit is applied on a rune boundary so the preview is valid
// UTF-8.
func toolArgumentPreview(value interface{}) string {
	text := fmt.Sprintf("%v", value)
	if len(text) <= maxToolArgumentPreviewBytes {
		return text
	}
	limit := maxToolArgumentPreviewBytes
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + "..."
}

// boundToolArgumentError keeps the repair message within a fixed budget. Without this clamp a
// hostile or merely sloppy model can push a multi-kilobyte key or string value into the error
// text, which is then echoed into the next prompt and into ClampRunDetail.
func boundToolArgumentError(err error) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	if len(message) <= maxToolArgumentErrorBytes {
		return err
	}
	limit := maxToolArgumentErrorBytes - len(maxToolArgumentErrorSuffix)
	for limit > 0 && !utf8.RuneStart(message[limit]) {
		limit--
	}
	return fmt.Errorf("%s%s", message[:limit], maxToolArgumentErrorSuffix)
}

func schemaString(value interface{}) (string, bool) {
	text, ok := value.(string)
	return text, ok
}

func schemaNumber(value interface{}) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	}
	return 0, false
}

func schemaStringSlice(value interface{}) []string {
	switch typed := value.(type) {
	case []string:
		return typed
	case []interface{}:
		result := make([]string, 0, len(typed))
		for _, entry := range typed {
			if text, ok := entry.(string); ok {
				result = append(result, text)
			}
		}
		return result
	}
	return nil
}
