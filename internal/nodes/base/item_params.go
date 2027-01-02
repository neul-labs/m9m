package base

import (
	"strings"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
)

// ItemExpressionContext returns an expression context in which $json is
// items[itemIndex], and $input refers to items.
func ItemExpressionContext(nodeName string, items []model.DataItem, itemIndex int) *expressions.ExpressionContext {
	return &expressions.ExpressionContext{
		ActiveNodeName:      nodeName,
		ItemIndex:           itemIndex,
		Mode:                expressions.ModeManual,
		ConnectionInputData: items,
		Workflow:            &model.Workflow{Name: nodeName},
		AdditionalKeys:      &expressions.AdditionalKeys{},
	}
}

// ResolveValue evaluates an n8n parameter value: strings with {{ }} are
// evaluated (with or without n8n's leading "="), "=text" with no {{ }} is the
// literal "text", and maps and lists are resolved recursively. Other values
// are returned unchanged.
func ResolveValue(evaluator *expressions.GojaExpressionEvaluator, value interface{}, ctx *expressions.ExpressionContext) (interface{}, error) {
	switch v := value.(type) {
	case string:
		resolved, err := evaluator.ResolveParameterValue(v, ctx)
		if err != nil {
			return nil, err
		}
		if s, ok := resolved.(string); ok && s == v && strings.HasPrefix(v, "=") {
			// n8n's expression marker on a value with no {{ }}.
			return strings.TrimPrefix(v, "="), nil
		}
		return resolved, nil
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, item := range v {
			r, err := ResolveValue(evaluator, item, ctx)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			r, err := ResolveValue(evaluator, item, ctx)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	default:
		return value, nil
	}
}

// ResolveItemParameters evaluates every parameter in params for one input
// item. It returns a new map; params is not modified.
func ResolveItemParameters(evaluator *expressions.GojaExpressionEvaluator, nodeName string, params map[string]interface{}, items []model.DataItem, itemIndex int) (map[string]interface{}, error) {
	ctx := ItemExpressionContext(nodeName, items, itemIndex)
	resolved, err := ResolveValue(evaluator, params, ctx)
	if err != nil {
		return nil, err
	}
	out, _ := resolved.(map[string]interface{})
	return out, nil
}

// HasExpression reports whether value, or any string inside it, contains an
// n8n expression.
func HasExpression(value interface{}) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, "{{") && strings.Contains(v, "}}")
	case map[string]interface{}:
		for _, item := range v {
			if HasExpression(item) {
				return true
			}
		}
	case []interface{}:
		for _, item := range v {
			if HasExpression(item) {
				return true
			}
		}
	}
	return false
}
