package transform

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func switchV3Params(options map[string]interface{}) map[string]interface{} {
	rule := func(cond map[string]interface{}) interface{} {
		return map[string]interface{}{
			"conditions": map[string]interface{}{
				"options":    map[string]interface{}{"caseSensitive": true, "leftValue": "", "typeValidation": "strict"},
				"conditions": []interface{}{cond},
				"combinator": "and",
			},
		}
	}
	return map[string]interface{}{
		"rules": map[string]interface{}{
			"values": []interface{}{
				rule(v2Cond("={{ $json.age }}", 18, "number", "lt")),
				rule(v2Cond("={{ $json.name }}", "li", "string", "contains")),
			},
		},
		"options": options,
	}
}

func TestSwitchV3Rules(t *testing.T) {
	node := NewSwitchNode()
	params := switchV3Params(map[string]interface{}{})
	require.NoError(t, node.ValidateParameters(params))

	outs, err := node.ExecuteOutputs(people(), params)
	require.NoError(t, err)
	require.Len(t, outs, 2)
	assert.Equal(t, []string{"bob"}, names(outs[0]))
	assert.Equal(t, []string{"Alice", "Charlie"}, names(outs[1]))
}

func TestSwitchV3FallbackAndAllMatching(t *testing.T) {
	node := NewSwitchNode()

	// Charlie (25) matches only rule 1; with an extra fallback output and
	// a rule nobody but bob matches, the rest fall through.
	params := switchV3Params(map[string]interface{}{"fallbackOutput": "extra"})
	params["rules"].(map[string]interface{})["values"] = params["rules"].(map[string]interface{})["values"].([]interface{})[:1]
	outs, err := node.ExecuteOutputs(people(), params)
	require.NoError(t, err)
	require.Len(t, outs, 2)
	assert.Equal(t, []string{"bob"}, names(outs[0]))
	assert.Equal(t, []string{"Alice", "Charlie"}, names(outs[1]))

	// allMatchingOutputs: an item can go to several outputs.
	data := people()
	data[1].JSON["name"] = "lily"
	outs, err = node.ExecuteOutputs(data, switchV3Params(map[string]interface{}{"allMatchingOutputs": true}))
	require.NoError(t, err)
	assert.Equal(t, []string{"lily"}, names(outs[0]))
	assert.Equal(t, []string{"Alice", "lily", "Charlie"}, names(outs[1]))
}

func TestSwitchExpressionMode(t *testing.T) {
	node := NewSwitchNode()
	params := map[string]interface{}{
		"mode":          "expression",
		"numberOutputs": 2,
		"output":        "={{ $json.age >= 18 ? 0 : 1 }}",
	}
	require.NoError(t, node.ValidateParameters(params))
	outs, err := node.ExecuteOutputs(people(), params)
	require.NoError(t, err)
	assert.Equal(t, []string{"Alice", "Charlie"}, names(outs[0]))
	assert.Equal(t, []string{"bob"}, names(outs[1]))
}

func TestSwitchFlatRulesOutputs(t *testing.T) {
	node := NewSwitchNode()
	params := map[string]interface{}{
		"rules": []interface{}{
			map[string]interface{}{"field": "$json.age", "operation": "smaller", "value": 18},
		},
		"stopAfterFirstMatch": true,
		"fallbackToLast":      true,
	}
	outs, err := node.ExecuteOutputs(people(), params)
	require.NoError(t, err)
	require.Len(t, outs, 2)
	assert.Equal(t, []string{"bob"}, names(outs[0]))
	assert.Equal(t, []string{"Alice", "Charlie"}, names(outs[1]))
}
