package code

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func TestPythonCodeNode_Execute(t *testing.T) {
	needPython(t)
	tests := []struct {
		name       string
		pythonCode string
		mode       string
		inputData  []model.DataItem
		want       []map[string]interface{}
	}{
		{
			name:       "simple calculation",
			pythonCode: "result = 2 + 2\nreturn {'result': result}",
			mode:       "runOnce",
			inputData:  []model.DataItem{{JSON: map[string]interface{}{"test": "data"}}},
			want:       []map[string]interface{}{{"result": float64(4)}},
		},
		{
			name:       "process input",
			pythonCode: "return $input.all()",
			mode:       "runOnce",
			inputData: []model.DataItem{
				{JSON: map[string]interface{}{"id": float64(1)}},
				{JSON: map[string]interface{}{"id": float64(2)}},
			},
			want: []map[string]interface{}{{"id": float64(1)}, {"id": float64(2)}},
		},
		{
			name:       "run for each item",
			pythonCode: "return {'value': _json.value * 2}",
			mode:       "runForEach",
			inputData: []model.DataItem{
				{JSON: map[string]interface{}{"value": float64(5)}},
				{JSON: map[string]interface{}{"value": float64(10)}},
			},
			want: []map[string]interface{}{{"value": float64(10)}, {"value": float64(20)}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := NewPythonCodeNode()
			result, err := node.Execute(tt.inputData, map[string]interface{}{
				"pythonCode":     tt.pythonCode,
				"mode":           tt.mode,
				"continueOnFail": false,
			})
			require.NoError(t, err)
			got := make([]map[string]interface{}, len(result))
			for i, it := range result {
				got[i] = it.JSON
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestPythonCodeNode_ErrorAndContinueOnFail(t *testing.T) {
	needPython(t)
	node := NewPythonCodeNode()
	in := []model.DataItem{{JSON: map[string]interface{}{"a": float64(1)}}}

	_, err := node.Execute(in, map[string]interface{}{"pythonCode": "raise ValueError('boom')"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ValueError: boom")

	out, err := node.Execute(in, map[string]interface{}{"pythonCode": "raise ValueError('boom')", "continueOnFail": true})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Contains(t, out[0].JSON["error"], "ValueError: boom")
}

func TestPythonCodeNode_ValidateParameters(t *testing.T) {
	node := NewPythonCodeNode()

	tests := []struct {
		name      string
		params    map[string]interface{}
		wantError bool
	}{
		{
			name: "valid parameters",
			params: map[string]interface{}{
				"pythonCode": "return 42",
				"mode":       "runOnce",
			},
			wantError: false,
		},
		{
			name: "missing Python code",
			params: map[string]interface{}{
				"mode": "runOnce",
			},
			wantError: true,
		},
		{
			name: "empty Python code",
			params: map[string]interface{}{
				"pythonCode": "   ",
				"mode":       "runOnce",
			},
			wantError: true,
		},
		{
			name: "invalid mode",
			params: map[string]interface{}{
				"pythonCode": "return 42",
				"mode":       "invalidMode",
			},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := node.ValidateParameters(tt.params)
			if tt.wantError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestPythonCodeNode_Description(t *testing.T) {
	node := NewPythonCodeNode()
	desc := node.Description()

	assert.Equal(t, "PythonCode", desc.Name)
	assert.Contains(t, desc.Description, "Python")
	assert.Equal(t, "code", desc.Category)
}
