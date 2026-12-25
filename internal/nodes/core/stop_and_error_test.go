package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
)

func TestStopAndErrorNode_Execute(t *testing.T) {
	tests := []struct {
		name   string
		params map[string]interface{}
		want   string
	}{
		{
			name:   "message",
			params: map[string]interface{}{"errorMessage": "No email"},
			want:   "No email",
		},
		{
			name:   "message with expression",
			params: map[string]interface{}{"errorType": "errorMessage", "errorMessage": "Order {{ $json.id }} has no email"},
			want:   "Order 42 has no email",
		},
		{
			name:   "message with n8n's expression mark",
			params: map[string]interface{}{"errorMessage": "=Order {{ $json.id }} has no email"},
			want:   "Order 42 has no email",
		},
		{
			name:   "message is one expression",
			params: map[string]interface{}{"errorMessage": "={{ $json.id }}"},
			want:   "42",
		},
		{
			name:   "object is one expression",
			params: map[string]interface{}{"errorType": "errorObject", "errorObject": "={{ $json.error }}"},
			want:   "bad input",
		},
		{
			name:   "no message",
			params: map[string]interface{}{},
			want:   "the workflow was stopped without a message",
		},
		{
			name:   "object as JSON text",
			params: map[string]interface{}{"errorType": "errorObject", "errorObject": `{"code": 422, "message": "bad input"}`},
			want:   "bad input",
		},
		{
			name:   "object with expression",
			params: map[string]interface{}{"errorType": "errorObject", "errorObject": `={"message": "bad order {{ $json.id }}"}`},
			want:   "bad order 42",
		},
		{
			name: "decoded object with description",
			params: map[string]interface{}{"errorType": "errorObject", "errorObject": map[string]interface{}{
				"code": float64(422), "description": "bad input",
			}},
			want: "bad input",
		},
		{
			name:   "object without text",
			params: map[string]interface{}{"errorType": "errorObject", "errorObject": `{"code": 422}`},
			want:   `{"code":422}`,
		},
	}

	node := NewStopAndErrorNode()
	input := []model.DataItem{{JSON: map[string]interface{}{
		"id": 42, "error": map[string]interface{}{"message": "bad input"},
	}}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, node.ValidateParameters(tt.params))
			output, err := node.Execute(input, tt.params)
			assert.EqualError(t, err, tt.want)
			assert.Empty(t, output)
		})
	}
}

func TestStopAndErrorNode_InvalidErrorObject(t *testing.T) {
	input := []model.DataItem{{JSON: map[string]interface{}{}}}
	for _, object := range []interface{}{`{"message": `, `"text"`, "", nil} {
		_, err := NewStopAndErrorNode().Execute(input, map[string]interface{}{
			"errorType": "errorObject", "errorObject": object,
		})
		assert.ErrorContains(t, err, "errorObject is not a valid JSON object", "%v", object)
	}
}

func TestStopAndErrorNode_InvalidErrorType(t *testing.T) {
	err := NewStopAndErrorNode().ValidateParameters(map[string]interface{}{"errorType": "other"})
	assert.ErrorContains(t, err, "invalid errorType: other")
}

func TestStopAndErrorNode_NoItems(t *testing.T) {
	output, err := NewStopAndErrorNode().Execute(nil, map[string]interface{}{"errorMessage": "No email"})
	assert.NoError(t, err)
	assert.Empty(t, output)
}

func TestStopAndErrorNode_FailsWorkflow(t *testing.T) {
	eng := engine.NewWorkflowEngine()
	eng.RegisterNodeExecutor("n8n-nodes-base.start", NewStartNode())
	eng.RegisterNodeExecutor("n8n-nodes-base.stopAndError", NewStopAndErrorNode())

	workflow := &model.Workflow{
		Nodes: []model.Node{
			{Name: "Start", Type: "n8n-nodes-base.start"},
			{Name: "Stop", Type: "n8n-nodes-base.stopAndError", Parameters: map[string]interface{}{
				"errorMessage": "Order {{ $json.id }} has no email",
			}},
		},
		Connections: map[string]model.Connections{
			"Start": {Main: [][]model.Connection{{{Node: "Stop", Type: "main"}}}},
		},
	}
	result, err := eng.ExecuteWorkflow(workflow, []model.DataItem{{JSON: map[string]interface{}{"id": 42}}})
	require.NoError(t, err)
	assert.ErrorContains(t, result.Error, "Order 42 has no email")
}
