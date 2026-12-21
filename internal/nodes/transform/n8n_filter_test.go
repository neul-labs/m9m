package transform

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func cond(left interface{}, opType, operation string, right interface{}) map[string]interface{} {
	return map[string]interface{}{
		"leftValue":  left,
		"rightValue": right,
		"operator":   map[string]interface{}{"type": opType, "operation": operation},
	}
}

func filterOf(combinator string, conds ...map[string]interface{}) map[string]interface{} {
	list := make([]interface{}, len(conds))
	for i, c := range conds {
		list[i] = c
	}
	return map[string]interface{}{
		"options":    map[string]interface{}{"caseSensitive": true, "leftValue": "", "typeValidation": "strict", "version": float64(2)},
		"conditions": list,
		"combinator": combinator,
	}
}

func one(json map[string]interface{}) []model.DataItem {
	return []model.DataItem{{JSON: json}}
}

func TestN8nFilter_Operations(t *testing.T) {
	item := one(map[string]interface{}{
		"s": "Hello World", "n": 42.0, "b": true, "arr": []interface{}{"a", "B", 3.0},
		"d": "2026-12-21T09:00:00Z", "empty": "", "obj": map[string]interface{}{},
	})
	cases := []struct {
		c    map[string]interface{}
		want bool
	}{
		{cond("={{ $json.s }}", "string", "equals", "Hello World"), true},
		{cond("={{ $json.s }}", "string", "contains", "World"), true},
		{cond("={{ $json.s }}", "string", "notContains", "world"), true},
		{cond("={{ $json.s }}", "string", "startsWith", "Hello"), true},
		{cond("={{ $json.s }}", "string", "notEndsWith", "x"), true},
		{cond("={{ $json.s }}", "string", "regex", "/^hello/i"), true},
		{cond("={{ $json.s }}", "string", "notRegex", "^World"), true},
		{cond("={{ $json.empty }}", "string", "empty", ""), true},
		{cond("={{ $json.missing }}", "string", "notExists", ""), true},
		{cond("={{ $json.s }}", "string", "exists", ""), true},
		{cond("={{ $json.n }}", "number", "gt", 41.0), true},
		{cond("={{ $json.n }}", "number", "lte", 42.0), true},
		{cond("={{ $json.n }}", "number", "notEquals", 42.0), false},
		{cond("={{ $json.b }}", "boolean", "true", ""), true},
		{cond("={{ $json.b }}", "boolean", "false", ""), false},
		{cond("={{ $json.arr }}", "array", "contains", "B"), true},
		{cond("={{ $json.arr }}", "array", "contains", 3.0), true},
		{cond("={{ $json.arr }}", "array", "lengthGte", 3.0), true},
		{cond("={{ $json.obj }}", "object", "empty", ""), true},
		{cond("={{ $json.d }}", "dateTime", "after", "2026-12-01T00:00:00Z"), true},
		{cond("={{ $json.d }}", "dateTime", "before", "2026-12-01"), false},
		{cond("literal", "string", "equals", "literal"), true},
	}
	f := newN8nFilterEvaluator("test")
	for _, tc := range cases {
		got, err := f.matches(filterOf("and", tc.c), item, 0, n8nFilterSettings{})
		require.NoError(t, err, "%v", tc.c)
		assert.Equal(t, tc.want, got, "%v", tc.c)
	}
}

func TestN8nFilter_CombinatorAndCase(t *testing.T) {
	f := newN8nFilterEvaluator("test")
	item := one(map[string]interface{}{"s": "Paid"})
	yes := cond("={{ $json.s }}", "string", "equals", "Paid")
	no := cond("={{ $json.s }}", "string", "equals", "paid")

	got, _ := f.matches(filterOf("and", yes, no), item, 0, n8nFilterSettings{})
	assert.False(t, got)
	got, _ = f.matches(filterOf("or", yes, no), item, 0, n8nFilterSettings{})
	assert.True(t, got)
	got, _ = f.matches(filterOf("and", no), item, 0, n8nFilterSettings{ignoreCase: true})
	assert.True(t, got, "ignoreCase makes string comparison case-insensitive")

	insensitive := filterOf("and", no)
	insensitive["options"].(map[string]interface{})["caseSensitive"] = false
	got, _ = f.matches(insensitive, item, 0, n8nFilterSettings{})
	assert.True(t, got)
}

func TestN8nFilter_TypeValidation(t *testing.T) {
	f := newN8nFilterEvaluator("test")
	item := one(map[string]interface{}{"n": "not a number"})
	c := filterOf("and", cond("={{ $json.n }}", "number", "gt", 1.0))

	_, err := f.matches(c, item, 0, n8nFilterSettings{})
	assert.Error(t, err, "strict validation fails on a value of the wrong type")

	got, err := f.matches(c, item, 0, n8nFilterSettings{loose: true})
	require.NoError(t, err)
	assert.False(t, got, "loose validation fails the condition instead")
}

func TestN8nFilter_Validate(t *testing.T) {
	assert.NoError(t, validateN8nFilter(filterOf("and", cond("a", "string", "equals", "b"))))
	assert.Error(t, validateN8nFilter(filterOf("xor", cond("a", "string", "equals", "b"))))
	assert.Error(t, validateN8nFilter(filterOf("and", cond("a", "string", "gt", "b"))))
	assert.Error(t, validateN8nFilter(filterOf("and", cond("a", "colour", "equals", "b"))))
	assert.Error(t, validateN8nFilter(map[string]interface{}{"conditions": "nope"}))
}

func TestIfNode_N8nShape(t *testing.T) {
	node := NewIfNode()
	params := map[string]interface{}{
		"conditions": filterOf("and", cond("={{ $json.n }}", "number", "gte", 10.0)),
		"options":    map[string]interface{}{},
	}
	require.NoError(t, node.ValidateParameters(params))

	in := []model.DataItem{{JSON: map[string]interface{}{"n": 5.0}}, {JSON: map[string]interface{}{"n": 15.0}}}
	outputs, err := node.ExecuteMultiOutput(in, params)
	require.NoError(t, err)
	require.Len(t, outputs, 2)
	assert.Equal(t, in[1:], outputs[0])
	assert.Equal(t, in[:1], outputs[1])

	trueOnly, err := node.Execute(in, params)
	require.NoError(t, err)
	assert.Equal(t, in[1:], trueOnly)

	params["conditions"] = filterOf("and", cond("={{ $json.n }}", "number", "between", 1.0))
	assert.Error(t, node.ValidateParameters(params))
}

func TestIfNode_LooseTypeValidationParameter(t *testing.T) {
	node := NewIfNode()
	params := map[string]interface{}{
		"conditions": filterOf("and", cond("={{ $json.n }}", "number", "gt", 1.0)),
	}
	in := []model.DataItem{{JSON: map[string]interface{}{"n": "abc"}}}
	_, err := node.ExecuteMultiOutput(in, params)
	assert.Error(t, err)

	params["looseTypeValidation"] = true
	outputs, err := node.ExecuteMultiOutput(in, params)
	require.NoError(t, err)
	assert.Equal(t, in, outputs[1])
}

func switchParams(fallback interface{}, allMatching bool) map[string]interface{} {
	rule := func(op string, v float64) interface{} {
		return map[string]interface{}{"conditions": filterOf("and", cond("={{ $json.n }}", "number", op, v))}
	}
	options := map[string]interface{}{}
	if fallback != nil {
		options["fallbackOutput"] = fallback
	}
	if allMatching {
		options["allMatchingOutputs"] = true
	}
	return map[string]interface{}{
		"rules":   map[string]interface{}{"values": []interface{}{rule("lt", 10), rule("lt", 100)}},
		"options": options,
	}
}

func nums(values ...float64) []model.DataItem {
	out := make([]model.DataItem, len(values))
	for i, v := range values {
		out[i] = model.DataItem{JSON: map[string]interface{}{"n": v}}
	}
	return out
}

func TestSwitchNode_N8nRules(t *testing.T) {
	node := NewSwitchNode()
	in := nums(5, 50, 500)

	params := switchParams(nil, false)
	require.NoError(t, node.ValidateParameters(params))
	out, err := node.ExecuteMultiOutput(in, params)
	require.NoError(t, err)
	assert.Equal(t, [][]model.DataItem{nums(5), nums(50)}, out, "first match only; unmatched dropped")

	out, err = node.ExecuteMultiOutput(in, switchParams("extra", false))
	require.NoError(t, err)
	assert.Equal(t, [][]model.DataItem{nums(5), nums(50), nums(500)}, out)

	out, err = node.ExecuteMultiOutput(in, switchParams(0.0, false))
	require.NoError(t, err)
	assert.Equal(t, [][]model.DataItem{nums(5, 500), nums(50)}, out, "fallback to output 0")

	out, err = node.ExecuteMultiOutput(in, switchParams(nil, true))
	require.NoError(t, err)
	assert.Equal(t, [][]model.DataItem{nums(5), nums(5, 50)}, out, "all matching outputs")

	_, err = node.ExecuteMultiOutput(in, switchParams(7.0, false))
	assert.Error(t, err)
}

func TestSwitchNode_N8nExpressionMode(t *testing.T) {
	node := NewSwitchNode()
	params := map[string]interface{}{
		"mode":          "expression",
		"numberOutputs": 3.0,
		"output":        "={{ $json.n % 3 }}",
	}
	require.NoError(t, node.ValidateParameters(params))
	out, err := node.ExecuteMultiOutput(nums(3, 4, 5, 6), params)
	require.NoError(t, err)
	assert.Equal(t, [][]model.DataItem{nums(3, 6), nums(4), nums(5)}, out)

	params["output"] = "={{ 9 }}"
	_, err = node.ExecuteMultiOutput(nums(1), params)
	assert.Error(t, err)
}
