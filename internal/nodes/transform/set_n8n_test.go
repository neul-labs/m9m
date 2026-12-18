package transform

import (
	"testing"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setV34(includeOther bool, assignments ...map[string]interface{}) map[string]interface{} {
	list := make([]interface{}, len(assignments))
	for i, a := range assignments {
		list[i] = a
	}
	p := map[string]interface{}{
		"assignments": map[string]interface{}{"assignments": list},
		"options":     map[string]interface{}{},
	}
	if includeOther {
		p["includeOtherFields"] = true
	}
	return p
}

func TestSetV34Expressions(t *testing.T) {
	node := NewSetNode()
	in := []model.DataItem{{JSON: map[string]interface{}{"first": "Ada", "last": "Lovelace", "age": float64(36)}}}
	params := setV34(false,
		map[string]interface{}{"id": "1", "name": "fullName", "value": "={{ $json.first }} {{ $json.last }}", "type": "string"},
		map[string]interface{}{"id": "2", "name": "nextAge", "value": "={{ $json.age + 1 }}", "type": "number"},
		map[string]interface{}{"id": "3", "name": "adult", "value": "={{ $json.age >= 18 }}", "type": "boolean"},
		map[string]interface{}{"id": "4", "name": "literal", "value": "=plain", "type": "string"},
		map[string]interface{}{"id": "5", "name": "count", "value": "5", "type": "number"},
		map[string]interface{}{"id": "6", "name": "address.city", "value": "London", "type": "string"},
	)
	require.NoError(t, node.ValidateParameters(params))
	out, err := node.Execute(in, params)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, map[string]interface{}{
		"fullName": "Ada Lovelace",
		"nextAge":  float64(37),
		"adult":    true,
		"literal":  "plain",
		"count":    float64(5),
		"address":  map[string]interface{}{"city": "London"},
	}, out[0].JSON, "Set v3.4 keeps only the assigned fields by default")
	assert.Equal(t, "Ada", in[0].JSON["first"], "input not mutated")
}

func TestSetV34IncludeOtherFields(t *testing.T) {
	node := NewSetNode()
	in := []model.DataItem{{JSON: map[string]interface{}{"a": 1, "b": 2, "c": 3}}}
	assign := map[string]interface{}{"name": "d", "value": "={{ $json.a + $json.b }}", "type": "number"}

	out, err := node.Execute(in, setV34(true, assign))
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"a": 1, "b": 2, "c": 3, "d": float64(3)}, out[0].JSON)

	p := setV34(true, assign)
	p["include"] = "selected"
	p["includeFields"] = "a, c"
	out, err = node.Execute(in, p)
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"a": 1, "c": 3, "d": float64(3)}, out[0].JSON)

	p["include"] = "except"
	p["excludeFields"] = "a"
	out, err = node.Execute(in, p)
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"b": 2, "c": 3, "d": float64(3)}, out[0].JSON)
}

func TestSetV2KeepOnlySet(t *testing.T) {
	node := NewSetNode()
	in := []model.DataItem{{JSON: map[string]interface{}{"a": 1}}}
	params := map[string]interface{}{
		"keepOnlySet": true,
		"values": map[string]interface{}{
			"string": []interface{}{map[string]interface{}{"name": "greeting", "value": "=hi {{ $json.a }}"}},
		},
	}
	out, err := node.Execute(in, params)
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"greeting": "hi 1"}, out[0].JSON)
}

func TestSetV30FieldsShape(t *testing.T) {
	node := NewSetNode()
	in := []model.DataItem{{JSON: map[string]interface{}{"a": 1}}}
	params := map[string]interface{}{
		"fields": map[string]interface{}{"values": []interface{}{
			map[string]interface{}{"name": "n", "type": "number", "numberValue": "={{ $json.a * 10 }}"},
			map[string]interface{}{"name": "s", "stringValue": "x"},
		}},
	}
	require.NoError(t, node.ValidateParameters(params))
	out, err := node.Execute(in, params)
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"n": float64(10), "s": "x"}, out[0].JSON)
}
