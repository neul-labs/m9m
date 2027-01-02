package transform

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func TestSet_N8nExpressionForms(t *testing.T) {
	node := NewSetNode()
	input := []model.DataItem{
		{JSON: map[string]interface{}{"name": "Ana", "n": float64(2)}},
		{JSON: map[string]interface{}{"name": "Bo", "n": float64(5)}},
	}
	out, err := node.Execute(input, map[string]interface{}{
		"assignments": []interface{}{
			map[string]interface{}{"name": "wrapped", "value": "={{ $json.name }}"},
			map[string]interface{}{"name": "template", "value": "=Hello {{ $json.name }}!"},
			map[string]interface{}{"name": "double", "value": "={{ $json.n * 2 }}"},
			map[string]interface{}{"name": "markerOnly", "value": "=just text"},
			map[string]interface{}{"name": "braces", "value": "{{ $json.name }}"},
			map[string]interface{}{"name": "literal", "value": "plain"},
			map[string]interface{}{"name": "number", "value": float64(7)},
		},
	})
	require.NoError(t, err)
	require.Len(t, out, 2)

	assert.Equal(t, "Ana", out[0].JSON["wrapped"])
	assert.Equal(t, "Hello Ana!", out[0].JSON["template"])
	assert.EqualValues(t, 4, out[0].JSON["double"])
	assert.Equal(t, "just text", out[0].JSON["markerOnly"])
	assert.Equal(t, "Ana", out[0].JSON["braces"])
	assert.Equal(t, "plain", out[0].JSON["literal"])
	assert.Equal(t, float64(7), out[0].JSON["number"])

	assert.Equal(t, "Bo", out[1].JSON["wrapped"])
	assert.Equal(t, "Hello Bo!", out[1].JSON["template"])
	assert.EqualValues(t, 10, out[1].JSON["double"])
}
