/*
Package transform provides data transformation node implementations for m9m.
*/
package transform

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// SetNode implements the Set node functionality for assigning values to fields
type SetNode struct {
	*base.BaseNode
	evaluator *expressions.GojaExpressionEvaluator
}

// NewSetNode creates a new Set node
func NewSetNode() *SetNode {
	description := base.NodeDescription{
		Name:        "Set",
		Description: "Sets values on items",
		Category:    "Data Transformation",
	}

	return &SetNode{
		BaseNode:  base.NewBaseNode(description),
		evaluator: expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig()),
	}
}

// Description returns the node description
func (s *SetNode) Description() base.NodeDescription {
	return s.BaseNode.Description()
}

// ValidateParameters validates Set node parameters
func (s *SetNode) ValidateParameters(params map[string]interface{}) error {
	if params == nil {
		return s.CreateError("parameters cannot be nil", nil)
	}

	// Check if assignments exist
	if _, hasAssignments := params["assignments"]; !hasAssignments {
		_, hasValues := params["values"]
		_, hasFields := params["fields"]
		if !hasValues && !hasFields {
			return s.CreateError("assignments parameter is required", nil)
		}
	}

	// Check if assignments is an array
	assignmentsArr, ok := setAssignments(params)
	if !ok {
		return s.CreateError("assignments must be an array", nil)
	}

	// Validate each assignment
	for i, assignment := range assignmentsArr {
		assignmentMap, ok := assignment.(map[string]interface{})
		if !ok {
			return s.CreateError(fmt.Sprintf("assignment %d must be an object", i), nil)
		}

		// Check required fields
		if _, ok := assignmentMap["name"]; !ok {
			return s.CreateError(fmt.Sprintf("assignment %d missing 'name' field", i), nil)
		}

		if _, ok := assignmentMap["value"]; !ok {
			return s.CreateError(fmt.Sprintf("assignment %d missing 'value' field", i), nil)
		}
	}

	return nil
}

// Execute processes the Set node operation
func (s *SetNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	if len(inputData) == 0 {
		return []model.DataItem{}, nil
	}

	// Get assignments
	assignments, ok := setAssignments(nodeParams)
	if !ok {
		return nil, s.CreateError("assignments parameter is required", nil)
	}
	keep := setKeepPolicy(nodeParams)
	dotNotation := setDotNotation(nodeParams)

	result := make([]model.DataItem, len(inputData))
	for i, item := range inputData {
		newItem := model.DataItem{JSON: keep.apply(item.JSON)}

		for _, assignment := range assignments {
			assignmentMap, ok := assignment.(map[string]interface{})
			if !ok {
				continue
			}
			name, nameOk := assignmentMap["name"].(string)
			if !nameOk {
				continue
			}
			// The name can be an expression too.
			if resolved, err := resolveItemParam(name, "Set", inputData, i); err == nil {
				name = fmt.Sprintf("%v", resolved)
			}

			value, err := resolveItemParam(assignmentMap["value"], "Set", inputData, i)
			if err != nil {
				return nil, s.CreateError(fmt.Sprintf("failed to evaluate value of '%s': %v", name, err), nil)
			}
			if typ, _ := assignmentMap["type"].(string); typ != "" {
				value, err = convertSetValue(value, typ)
				if err != nil {
					return nil, s.CreateError(fmt.Sprintf("field '%s': %v", name, err), nil)
				}
			}

			if dotNotation && strings.Contains(name, ".") {
				setAtPath(newItem.JSON, strings.Split(name, "."), value)
			} else {
				newItem.JSON[name] = value
			}
		}

		if item.Binary != nil {
			newItem.Binary = make(map[string]model.BinaryData, len(item.Binary))
			for k, v := range item.Binary {
				newItem.Binary[k] = v
			}
		}
		if item.PairedItem != nil {
			newItem.PairedItem = item.PairedItem
		} else {
			newItem.PairedItem = map[string]interface{}{"item": i}
		}
		result[i] = newItem
	}

	return result, nil
}

// setKeep says which input fields a Set node passes through.
type setKeep struct {
	mode   string // "all", "none", "selected", "except"
	fields map[string]bool
}

func (k setKeep) apply(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{})
	for key, v := range in {
		switch k.mode {
		case "all":
			out[key] = v
		case "selected":
			if k.fields[key] {
				out[key] = v
			}
		case "except":
			if !k.fields[key] {
				out[key] = v
			}
		}
	}
	return out
}

// setKeepPolicy works out which input fields survive, following n8n's
// defaults for each parameter shape:
//   - Set v3.3+ (assignments.assignments): only the assigned fields, unless
//     includeOtherFields is true; then include ("all", "selected", "except")
//     with includeFields/excludeFields.
//   - Set v3.0-3.2 (fields.values): same switches.
//   - Set v1/v2 (values.*): everything, unless keepOnlySet is true.
//   - m9m flat assignments: everything.
func setKeepPolicy(params map[string]interface{}) setKeep {
	_, nested := params["assignments"].(map[string]interface{})
	_, v3fields := params["fields"].(map[string]interface{})
	if nested || v3fields {
		include, _ := params["includeOtherFields"].(bool)
		if !include {
			return setKeep{mode: "none"}
		}
		mode, _ := params["include"].(string)
		switch mode {
		case "selected":
			return setKeep{mode: "selected", fields: setFieldList(params["includeFields"])}
		case "except":
			return setKeep{mode: "except", fields: setFieldList(params["excludeFields"])}
		case "none":
			return setKeep{mode: "none"}
		}
		return setKeep{mode: "all"}
	}
	if only, _ := params["keepOnlySet"].(bool); only {
		return setKeep{mode: "none"}
	}
	return setKeep{mode: "all"}
}

func setFieldList(v interface{}) map[string]bool {
	out := map[string]bool{}
	s, _ := v.(string)
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out[f] = true
		}
	}
	return out
}

// setDotNotation reports whether "a.b" names a nested field. n8n defaults
// options.dotNotation to true.
func setDotNotation(params map[string]interface{}) bool {
	if opts, ok := params["options"].(map[string]interface{}); ok {
		if v, ok := opts["dotNotation"].(bool); ok {
			return v
		}
	}
	return true
}

func setAtPath(m map[string]interface{}, path []string, value interface{}) {
	for _, p := range path[:len(path)-1] {
		next, ok := m[p].(map[string]interface{})
		if !ok {
			next = make(map[string]interface{})
			m[p] = next
		} else {
			// Copy so the input item is not mutated.
			copied := make(map[string]interface{}, len(next))
			for k, v := range next {
				copied[k] = v
			}
			next = copied
			m[p] = next
		}
		m = next
	}
	m[path[len(path)-1]] = value
}

// convertSetValue converts an assignment value to the type n8n's Set v3
// declares for it.
func convertSetValue(value interface{}, typ string) (interface{}, error) {
	switch typ {
	case "number":
		if value == nil {
			return nil, nil
		}
		if s, ok := value.(string); ok && strings.TrimSpace(s) == "" {
			return nil, nil
		}
		f, ok := condToFloat64(value)
		if !ok {
			return nil, fmt.Errorf("value %v is not a number", value)
		}
		return f, nil
	case "boolean":
		if value == nil {
			return false, nil
		}
		b, ok := condToBool(value)
		if !ok {
			return nil, fmt.Errorf("value %v is not a boolean", value)
		}
		return b, nil
	case "string":
		if value == nil {
			return "", nil
		}
		return condString(value), nil
	case "array", "object":
		if s, ok := value.(string); ok {
			var out interface{}
			if err := json.Unmarshal([]byte(s), &out); err != nil {
				return nil, fmt.Errorf("value is not valid JSON for type %s: %v", typ, err)
			}
			return out, nil
		}
	}
	return value, nil
}

// setAssignments returns the Set node's assignments in any of the shapes
// n8n exports:
//   - m9m / flat:      "assignments": [{name, value}]
//   - n8n Set v3.3+:   "assignments": {"assignments": [{id, name, value, type}]}
//   - n8n Set v1/v2:   "values": {"string": [{name, value}], "number": [...], "boolean": [...]}
func setAssignments(params map[string]interface{}) ([]interface{}, bool) {
	switch a := params["assignments"].(type) {
	case []interface{}:
		return a, true
	case map[string]interface{}:
		inner, ok := a["assignments"].([]interface{})
		return inner, ok
	}
	if fields, ok := params["fields"].(map[string]interface{}); ok {
		// Set v3.0-3.2: fields.values[{name, type, stringValue|numberValue|...}]
		list, _ := fields["values"].([]interface{})
		var out []interface{}
		for _, f := range list {
			m, ok := f.(map[string]interface{})
			if !ok {
				continue
			}
			typ, _ := m["type"].(string)
			if typ == "" {
				typ = "string"
			}
			out = append(out, map[string]interface{}{"name": m["name"], "type": typ, "value": m[typ+"Value"]})
		}
		return out, true
	}
	if values, ok := params["values"].(map[string]interface{}); ok {
		var out []interface{}
		for _, kind := range []string{"string", "number", "boolean"} {
			if list, ok := values[kind].([]interface{}); ok {
				out = append(out, list...)
			}
		}
		return out, true
	}
	return nil, false
}
