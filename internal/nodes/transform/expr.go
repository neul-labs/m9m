package transform

import (
	"strings"
	"sync"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
)

var (
	paramEvaluatorOnce sync.Once
	paramEvaluator     *expressions.GojaExpressionEvaluator
)

// itemEvaluator returns the evaluator transform nodes use for n8n parameter
// expressions. Result caching is off: the cache keys on the address of the
// first input item, which is reused across executions and would hand back
// stale values.
func itemEvaluator() *expressions.GojaExpressionEvaluator {
	paramEvaluatorOnce.Do(func() {
		cfg := expressions.DefaultEvaluatorConfig()
		cfg.EnableCaching = false
		paramEvaluator = expressions.NewGojaExpressionEvaluator(cfg)
	})
	return paramEvaluator
}

// itemExpressionContext builds the context for evaluating an expression
// against items[index], so $json, $input.item, $input.all() and friends see
// what they would in n8n.
func itemExpressionContext(nodeName string, items []model.DataItem, index int) *expressions.ExpressionContext {
	return &expressions.ExpressionContext{
		ActiveNodeName:      nodeName,
		ItemIndex:           index,
		Mode:                expressions.ModeManual,
		ConnectionInputData: items,
		Workflow:            &model.Workflow{Name: nodeName},
		AdditionalKeys:      &expressions.AdditionalKeys{ExecutionId: "local"},
	}
}

// resolveItemParam resolves one n8n parameter value for items[index].
//
// n8n marks an expression with a leading "=": "={{ $json.age }}" and
// "=Hello {{ $json.name }}" are evaluated, and "=plain" is the literal
// "plain". A bare "{{ ... }}" is evaluated too. Maps and slices are resolved
// recursively; anything else is returned unchanged.
func resolveItemParam(value interface{}, nodeName string, items []model.DataItem, index int) (interface{}, error) {
	switch v := value.(type) {
	case string:
		if !strings.HasPrefix(v, "=") && !strings.Contains(v, "{{") {
			return v, nil
		}
		if strings.HasPrefix(v, "=") && !strings.Contains(v, "{{") {
			return v[1:], nil
		}
		return itemEvaluator().ResolveParameterValue(v, itemExpressionContext(nodeName, items, index))
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, inner := range v {
			r, err := resolveItemParam(inner, nodeName, items, index)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, inner := range v {
			r, err := resolveItemParam(inner, nodeName, items, index)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return value, nil
}
