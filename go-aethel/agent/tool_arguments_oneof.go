// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/agent/tool_arguments_oneof.go
// Purpose: Enforce the JSON-Schema `oneOf` keyword for tool arguments: a value must satisfy
// exactly one sub-schema, and both zero matches and ambiguous matches are reported with the
// field path and the offending sub-schema positions.
//
// Sub-schema validation runs on a cloned validator and its ordinary value errors are discarded
// (a non-matching branch is expected, not a user-visible error). Schema defects inside a
// branch, however, are propagated: a broken pattern or $ref must not be silently converted
// into "matched nothing". The shared budget bounds the total trial work so nested oneOf trees
// cannot explode combinatorially.
package agent

import (
	"errors"
	"fmt"
)

const (
	// maxToolOneOfSchemas caps the number of alternatives in one oneOf keyword.
	maxToolOneOfSchemas = 16
	// maxToolOneOfSteps caps schema evaluations spent inside oneOf trials per top-level
	// validation. With at most 16 branches the naive worst case is exponential; this budget
	// makes the worst case linear.
	maxToolOneOfSteps = 8192
)

// toolValidationBudget bounds work inside oneOf trials. It is shared by every clone of the
// validator for one ValidateToolArguments call; the counter itself is only touched by that
// single call, so no locking is needed.
type toolValidationBudget struct {
	steps int
}

func (budget *toolValidationBudget) spendTrialStep(path string) error {
	if budget == nil {
		return schemaErrorf(path, "oneOf trial validation has no work budget")
	}
	if budget.steps <= 0 {
		return schemaErrorf(path, "schema is too complex to validate: the oneOf evaluation budget of %d steps is exhausted", maxToolOneOfSteps)
	}
	budget.steps--
	return nil
}

func (validator toolArgumentValidator) validateOneOf(schema map[string]interface{}, value interface{}, path string, depth int) error {
	raw, exists := schema["oneOf"]
	if !exists {
		return nil
	}
	branches, err := schemaObjectSlice(path, raw)
	if err != nil {
		return err
	}
	if len(branches) == 0 {
		return schemaErrorf(path, "schema oneOf has no sub-schemas")
	}
	if len(branches) > maxToolOneOfSchemas {
		return schemaErrorf(path, "schema oneOf has %d sub-schemas, over the limit of %d", len(branches), maxToolOneOfSchemas)
	}
	matchedIndex := -1
	for index, branch := range branches {
		matched, err := validator.trialMatch(branch, value, path, depth)
		if err != nil {
			return err
		}
		if !matched {
			continue
		}
		if matchedIndex >= 0 {
			return fmt.Errorf("%s: value matches more than one of the %d oneOf sub-schemas (ambiguous: sub-schemas %d and %d)", path, len(branches), matchedIndex+1, index+1)
		}
		matchedIndex = index
	}
	if matchedIndex < 0 {
		return fmt.Errorf("%s: value does not match exactly one of the %d oneOf sub-schemas", path, len(branches))
	}
	return nil
}

// trialMatch reports whether value satisfies one alternative. Ordinary value errors mean "no
// match" and are dropped; schema errors bubble up so a broken schema is never read as a value
// problem. The validator is copied by value, so a trial cannot mutate the caller's $ref depth
// or trial state.
func (validator toolArgumentValidator) trialMatch(branch map[string]interface{}, value interface{}, path string, depth int) (bool, error) {
	trial := validator
	trial.trial = true
	err := trial.validate(branch, value, path, depth)
	if err == nil {
		return true, nil
	}
	var schemaErr *toolSchemaError
	if errors.As(err, &schemaErr) {
		return false, err
	}
	return false, nil
}

// schemaObjectSlice accepts the sub-schema list in both shapes a schema can plausibly have:
// the JSON-decoded []interface{} and a hand-written []map[string]interface{} in the registry.
// A non-object entry is a schema defect and is named, not skipped.
func schemaObjectSlice(path string, value interface{}) ([]map[string]interface{}, error) {
	switch typed := value.(type) {
	case []interface{}:
		result := make([]map[string]interface{}, 0, len(typed))
		for index, entry := range typed {
			branch, ok := entry.(map[string]interface{})
			if !ok || branch == nil {
				return nil, schemaErrorf(path, "schema oneOf sub-schema %d is not a schema object", index+1)
			}
			result = append(result, branch)
		}
		return result, nil
	case []map[string]interface{}:
		return typed, nil
	}
	return nil, schemaErrorf(path, "schema oneOf must be an array of sub-schemas")
}
