package transform

import (
	"testing"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func codeInput() []model.DataItem {
	return []model.DataItem{
		{JSON: map[string]interface{}{"name": "Ada", "score": float64(90)}},
		{JSON: map[string]interface{}{"name": "Bob", "score": float64(40)}},
	}
}

func runCode(t *testing.T, params map[string]interface{}, in []model.DataItem) []model.DataItem {
	t.Helper()
	node := NewCodeNode()
	require.NoError(t, node.ValidateParameters(params))
	out, err := node.Execute(in, params)
	require.NoError(t, err)
	return out
}

func TestCodeN8nDefaultsAndJsCode(t *testing.T) {
	// A Code v2 export usually carries only jsCode.
	out := runCode(t, map[string]interface{}{
		"jsCode": "return $input.all().map(i => ({json: {name: i.json.name, passed: i.json.score >= 50}}));",
	}, codeInput())
	require.Len(t, out, 2)
	assert.Equal(t, map[string]interface{}{"name": "Ada", "passed": true}, out[0].JSON)
	assert.Equal(t, map[string]interface{}{"name": "Bob", "passed": false}, out[1].JSON)
}

func TestCodeItemsHaveJSONWrapper(t *testing.T) {
	out := runCode(t, map[string]interface{}{
		"language": "javaScript",
		"jsCode": `const all = $input.all();
return [{json: {
  hasJson: all.every(i => typeof i.json === 'object'),
  legacy: items.length,
  first: $input.first().json.name,
  last: $input.last().json.name,
}}];`,
	}, codeInput())
	require.Len(t, out, 1)
	assert.Equal(t, true, out[0].JSON["hasJson"])
	assert.EqualValues(t, 2, out[0].JSON["legacy"])
	assert.Equal(t, "Ada", out[0].JSON["first"])
	assert.Equal(t, "Bob", out[0].JSON["last"])
}

func TestCodeReturnShapes(t *testing.T) {
	// [{json}] is not double-wrapped.
	out := runCode(t, map[string]interface{}{"jsCode": "return [{json: {a: 1}}, {json: {a: 2}}];"}, codeInput())
	require.Len(t, out, 2)
	assert.Equal(t, map[string]interface{}{"a": int64(1)}, out[0].JSON)

	// Plain objects are wrapped.
	out = runCode(t, map[string]interface{}{"jsCode": "return [{a: 1}, {b: 2}];"}, codeInput())
	require.Len(t, out, 2)
	assert.Equal(t, map[string]interface{}{"b": int64(2)}, out[1].JSON)

	// A single object becomes one item.
	out = runCode(t, map[string]interface{}{"jsCode": "return {total: items.length};"}, codeInput())
	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{"total": int64(2)}, out[0].JSON)

	// Returning the input items passes them through, mutations included.
	out = runCode(t, map[string]interface{}{"jsCode": "for (const item of $input.all()) { item.json.seen = true; }\nreturn $input.all();"}, codeInput())
	require.Len(t, out, 2)
	assert.Equal(t, true, out[0].JSON["seen"])
}

func TestCodeDoesNotMutateInput(t *testing.T) {
	in := codeInput()
	runCode(t, map[string]interface{}{"jsCode": "const all = $input.all(); all[0].json.name = 'changed'; return all;"}, in)
	assert.Equal(t, "Ada", in[0].JSON["name"])
}

func TestCodeAwait(t *testing.T) {
	out := runCode(t, map[string]interface{}{"jsCode": "const seven = async () => 7;\nconst v = await seven();\nreturn [{json: {v}}];"}, codeInput())
	require.Len(t, out, 1)
	assert.EqualValues(t, 7, out[0].JSON["v"])
}

func TestCodeRunOnceForEachItem(t *testing.T) {
	out := runCode(t, map[string]interface{}{
		"mode":   "runOnceForEachItem",
		"jsCode": "$input.item.json.double = $json.score * 2;\nreturn $input.item;",
	}, codeInput())
	require.Len(t, out, 2)
	assert.EqualValues(t, 180, out[0].JSON["double"])
	assert.EqualValues(t, 80, out[1].JSON["double"])
	assert.Equal(t, "Bob", out[1].JSON["name"])
	assert.Equal(t, map[string]interface{}{"item": 1}, out[1].PairedItem)

	// Plain object return and the legacy item variable.
	out = runCode(t, map[string]interface{}{
		"mode":   "runOnceForEachItem",
		"jsCode": "return {name: item.json.name.toUpperCase()};",
	}, codeInput())
	assert.Equal(t, "BOB", out[1].JSON["name"])
}

func TestCodeNoReturnErrors(t *testing.T) {
	node := NewCodeNode()
	_, err := node.Execute(codeInput(), map[string]interface{}{"jsCode": "if (false) { return []; }"})
	assert.Error(t, err)
}
