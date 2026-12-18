package transform

import (
	"testing"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func people() []model.DataItem {
	return []model.DataItem{
		{JSON: map[string]interface{}{"name": "Alice", "age": float64(30), "active": true, "tags": []interface{}{"a", "b"}, "joined": "2024-03-01"}},
		{JSON: map[string]interface{}{"name": "bob", "age": int64(17), "active": false, "tags": []interface{}{}, "joined": "2023-01-15"}},
		{JSON: map[string]interface{}{"name": "Charlie", "age": 25, "active": true, "tags": []interface{}{"c"}, "joined": "2025-07-09"}},
	}
}

func names(items []model.DataItem) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.JSON["name"].(string))
	}
	return out
}

func TestCondToFloat64IntegerKinds(t *testing.T) {
	for _, v := range []interface{}{int(7), int8(7), int16(7), int32(7), int64(7), uint(7), uint8(7), uint16(7), uint32(7), uint64(7), float32(7), float64(7), "7"} {
		f, ok := condToFloat64(v)
		assert.True(t, ok, "%T", v)
		assert.Equal(t, float64(7), f, "%T", v)
	}
}

func TestFlatConditionsWholeNumbers(t *testing.T) {
	// int64 is what goja returns for whole-number expression results.
	f := NewFilterNode()
	out, err := f.Execute(people(), map[string]interface{}{
		"conditions": []interface{}{
			map[string]interface{}{"leftValue": "$json.age", "operator": "greaterThanOrEqual", "rightValue": int64(18)},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "Charlie"}, names(out))

	out, err = f.Execute(people(), map[string]interface{}{
		"conditions": []interface{}{
			map[string]interface{}{"leftValue": "={{ $json.age * 1 }}", "operator": "lessThan", "rightValue": 18},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"bob"}, names(out))
}

func TestFlatConditionsExpressionLeftValue(t *testing.T) {
	f := NewFilterNode()
	out, err := f.Execute(people(), map[string]interface{}{
		"conditions": []interface{}{
			map[string]interface{}{"leftValue": "{{ $json.active }}", "operator": "equals", "rightValue": true},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "Charlie"}, names(out))
}

func v2Params(combinator string, caseSensitive bool, conds ...map[string]interface{}) map[string]interface{} {
	list := make([]interface{}, len(conds))
	for i, c := range conds {
		list[i] = c
	}
	return map[string]interface{}{
		"conditions": map[string]interface{}{
			"options":    map[string]interface{}{"caseSensitive": caseSensitive, "leftValue": "", "typeValidation": "strict"},
			"conditions": list,
			"combinator": combinator,
		},
		"options": map[string]interface{}{},
	}
}

func v2Cond(left, right interface{}, typ, op string) map[string]interface{} {
	operator := map[string]interface{}{"type": typ, "operation": op}
	if right == nil {
		operator["singleValue"] = true
	}
	return map[string]interface{}{"id": "x", "leftValue": left, "rightValue": right, "operator": operator}
}

func TestIfV2Operators(t *testing.T) {
	tests := []struct {
		name string
		cond map[string]interface{}
		cs   bool
		want []string
	}{
		{"number gt", v2Cond("={{ $json.age }}", 18, "number", "gt"), true, []string{"Alice", "Charlie"}},
		{"number gte string right", v2Cond("={{ $json.age }}", "25", "number", "gte"), true, []string{"Alice", "Charlie"}},
		{"number lt", v2Cond("={{ $json.age }}", 18, "number", "lt"), true, []string{"bob"}},
		{"number lte", v2Cond("={{ $json.age }}", 25, "number", "lte"), true, []string{"bob", "Charlie"}},
		{"number equals", v2Cond("={{ $json.age }}", 30, "number", "equals"), true, []string{"Alice"}},
		{"number notEquals", v2Cond("={{ $json.age }}", 30, "number", "notEquals"), true, []string{"bob", "Charlie"}},
		{"string equals", v2Cond("={{ $json.name }}", "Alice", "string", "equals"), true, []string{"Alice"}},
		{"string equals ci", v2Cond("={{ $json.name }}", "BOB", "string", "equals"), false, []string{"bob"}},
		{"string notEquals", v2Cond("={{ $json.name }}", "Alice", "string", "notEquals"), true, []string{"bob", "Charlie"}},
		{"string contains", v2Cond("={{ $json.name }}", "li", "string", "contains"), true, []string{"Alice", "Charlie"}},
		{"string notContains", v2Cond("={{ $json.name }}", "li", "string", "notContains"), true, []string{"bob"}},
		{"string startsWith", v2Cond("={{ $json.name }}", "Ch", "string", "startsWith"), true, []string{"Charlie"}},
		{"string endsWith", v2Cond("={{ $json.name }}", "ob", "string", "endsWith"), true, []string{"bob"}},
		{"string regex", v2Cond("={{ $json.name }}", "^[A-C]", "string", "regex"), true, []string{"Alice", "Charlie"}},
		{"string regex js flags", v2Cond("={{ $json.name }}", "/^b/i", "string", "regex"), true, []string{"bob"}},
		{"string exists", v2Cond("={{ $json.name }}", nil, "string", "exists"), true, []string{"Alice", "bob", "Charlie"}},
		{"string notExists", v2Cond("={{ $json.missing }}", nil, "string", "notExists"), true, []string{"Alice", "bob", "Charlie"}},
		{"string empty", v2Cond("={{ $json.missing }}", nil, "string", "empty"), true, []string{"Alice", "bob", "Charlie"}},
		{"string notEmpty", v2Cond("={{ $json.name }}", nil, "string", "notEmpty"), true, []string{"Alice", "bob", "Charlie"}},
		{"boolean true", v2Cond("={{ $json.active }}", nil, "boolean", "true"), true, []string{"Alice", "Charlie"}},
		{"boolean false", v2Cond("={{ $json.active }}", nil, "boolean", "false"), true, []string{"bob"}},
		{"boolean equals", v2Cond("={{ $json.active }}", false, "boolean", "equals"), true, []string{"bob"}},
		{"array contains", v2Cond("={{ $json.tags }}", "c", "array", "contains"), true, []string{"Charlie"}},
		{"array empty", v2Cond("={{ $json.tags }}", nil, "array", "empty"), true, []string{"bob"}},
		{"array lengthGt", v2Cond("={{ $json.tags }}", 1, "array", "lengthGt"), true, []string{"Alice"}},
		{"dateTime after", v2Cond("={{ $json.joined }}", "2024-01-01", "dateTime", "after"), true, []string{"Alice", "Charlie"}},
		{"dateTime before", v2Cond("={{ $json.joined }}", "2024-01-01", "dateTime", "before"), true, []string{"bob"}},
	}
	node := NewIfNode()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := v2Params("and", tt.cs, tt.cond)
			require.NoError(t, node.ValidateParameters(params))
			outs, err := node.ExecuteOutputs(people(), params)
			require.NoError(t, err)
			assert.Equal(t, tt.want, names(outs[0]))
			assert.Len(t, outs[1], 3-len(tt.want))
		})
	}
}

func TestIfV2Combinators(t *testing.T) {
	node := NewIfNode()
	and := v2Params("and", true,
		v2Cond("={{ $json.active }}", nil, "boolean", "true"),
		v2Cond("={{ $json.age }}", 26, "number", "gt"))
	outs, err := node.ExecuteOutputs(people(), and)
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice"}, names(outs[0]))
	assert.Equal(t, []string{"bob", "Charlie"}, names(outs[1]))

	or := v2Params("or", true,
		v2Cond("={{ $json.name }}", "bob", "string", "equals"),
		v2Cond("={{ $json.age }}", 26, "number", "gt"))
	outs, err = node.ExecuteOutputs(people(), or)
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "bob"}, names(outs[0]))

	// Execute keeps returning only the true branch.
	res, err := node.Execute(people(), or)
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "bob"}, names(res))
}

func TestIfV2UnknownOperatorErrors(t *testing.T) {
	node := NewIfNode()
	_, err := node.ExecuteOutputs(people(), v2Params("and", true, v2Cond("={{ $json.age }}", 1, "number", "bogus")))
	assert.Error(t, err)
}

func TestIfV1Shape(t *testing.T) {
	node := NewIfNode()
	params := map[string]interface{}{
		"conditions": map[string]interface{}{
			"number": []interface{}{
				map[string]interface{}{"value1": "={{ $json.age }}", "operation": "largerEqual", "value2": 18},
			},
			"string": []interface{}{
				map[string]interface{}{"value1": "={{ $json.name }}", "operation": "notEqual", "value2": "Charlie"},
			},
		},
	}
	require.NoError(t, node.ValidateParameters(params))
	outs, err := node.ExecuteOutputs(people(), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice"}, names(outs[0]))

	params["combineOperation"] = "any"
	outs, err = node.ExecuteOutputs(people(), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "bob", "Charlie"}, names(outs[0]))
}

func TestFilterV2Shape(t *testing.T) {
	f := NewFilterNode()
	params := v2Params("and", true, v2Cond("={{ $json.age }}", 18, "number", "gte"))
	require.NoError(t, f.ValidateParameters(params))
	out, err := f.Execute(people(), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "Charlie"}, names(out))
}

func TestIfV2IgnoreCaseOption(t *testing.T) {
	node := NewIfNode()
	params := v2Params("and", true, v2Cond("={{ $json.name }}", "ALICE", "string", "equals"))
	params["options"] = map[string]interface{}{"ignoreCase": true}
	outs, err := node.ExecuteOutputs(people(), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice"}, names(outs[0]))
}
