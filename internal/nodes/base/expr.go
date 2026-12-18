package base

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

// ItemEvaluator returns the evaluator nodes use for n8n parameter
// expressions. Result caching is off: the cache keys on the address of the
// first input item, which is reused across executions and would hand back
// stale values.
func ItemEvaluator() *expressions.GojaExpressionEvaluator {
	paramEvaluatorOnce.Do(func() {
		cfg := expressions.DefaultEvaluatorConfig()
		cfg.EnableCaching = false
		paramEvaluator = expressions.NewGojaExpressionEvaluator(cfg)
	})
	return paramEvaluator
}

// ItemExpressionContext builds the context for evaluating an expression
// against items[index], so $json, $input.item, $input.all() and friends see
// what they would in n8n.
func ItemExpressionContext(nodeName string, items []model.DataItem, index int) *expressions.ExpressionContext {
	return &expressions.ExpressionContext{
		ActiveNodeName:      nodeName,
		ItemIndex:           index,
		Mode:                expressions.ModeManual,
		ConnectionInputData: items,
		Workflow:            &model.Workflow{Name: nodeName},
		AdditionalKeys:      &expressions.AdditionalKeys{ExecutionId: "local"},
	}
}

// ResolveItemParam resolves one n8n parameter value for items[index].
//
// n8n marks an expression with a leading "=": "={{ $json.age }}" and
// "=Hello {{ $json.name }}" are evaluated, and "=plain" is the literal
// "plain". A bare "{{ ... }}" is evaluated too. Maps and slices are resolved
// recursively; anything else is returned unchanged.
func ResolveItemParam(value interface{}, nodeName string, items []model.DataItem, index int) (interface{}, error) {
	switch v := value.(type) {
	case string:
		if !strings.HasPrefix(v, "=") && !strings.Contains(v, "{{") {
			return v, nil
		}
		if strings.HasPrefix(v, "=") && !strings.Contains(v, "{{") {
			return v[1:], nil
		}
		return ItemEvaluator().ResolveParameterValue(v, ItemExpressionContext(nodeName, items, index))
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, inner := range v {
			r, err := ResolveItemParam(inner, nodeName, items, index)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, inner := range v {
			r, err := ResolveItemParam(inner, nodeName, items, index)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return value, nil
}

// ResolveItemParams resolves every parameter in params for items[index].
// When items is empty the parameters are resolved against a single empty
// item, so expressions that do not read $json still work.
func ResolveItemParams(params map[string]interface{}, nodeName string, items []model.DataItem, index int) (map[string]interface{}, error) {
	if len(items) == 0 {
		items = []model.DataItem{{JSON: map[string]interface{}{}}}
		index = 0
	}
	r, err := ResolveItemParam(params, nodeName, items, index)
	if err != nil {
		return nil, err
	}
	out, _ := r.(map[string]interface{})
	if out == nil {
		out = map[string]interface{}{}
	}
	return out, nil
}
