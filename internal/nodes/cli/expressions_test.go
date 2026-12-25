package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func TestExecute_EvaluatesArgsPerItem(t *testing.T) {
	node := NewExecuteNode()
	input := []model.DataItem{
		{JSON: map[string]interface{}{"name": "ana", "n": float64(1)}},
		{JSON: map[string]interface{}{"name": "bo", "n": float64(2)}},
	}
	out, err := node.Execute(input, map[string]interface{}{
		"command":        "echo",
		"args":           []interface{}{"=hi {{ $json.name }}", "={{ $json.n }}"},
		"sandboxEnabled": false,
	})
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "hi ana 1", strings.TrimSpace(out[0].JSON["stdout"].(string)))
	assert.Equal(t, "hi bo 2", strings.TrimSpace(out[1].JSON["stdout"].(string)))
}

func TestExecute_ShellArgsFromItemsAreEscaped(t *testing.T) {
	node := NewExecuteNode()
	input := []model.DataItem{{JSON: map[string]interface{}{"v": "a; echo injected"}}}
	out, err := node.Execute(input, map[string]interface{}{
		"command":        "echo",
		"args":           []interface{}{"={{ $json.v }}"},
		"shell":          true,
		"sandboxEnabled": false,
	})
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "a; echo injected", strings.TrimSpace(out[0].JSON["stdout"].(string)))
}

func TestExecute_ShellCommandExpressionRejected(t *testing.T) {
	node := NewExecuteNode()
	input := []model.DataItem{{JSON: map[string]interface{}{"cmd": "id"}}}
	_, err := node.Execute(input, map[string]interface{}{
		"command":        "={{ $json.cmd }}",
		"shell":          true,
		"sandboxEnabled": false,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not allowed when shell is true")
}

func TestExecute_NoExpressionsRunsOnce(t *testing.T) {
	node := NewExecuteNode()
	input := []model.DataItem{{JSON: map[string]interface{}{}}, {JSON: map[string]interface{}{}}}
	out, err := node.Execute(input, map[string]interface{}{
		"command":        "echo",
		"args":           []interface{}{"once"},
		"sandboxEnabled": false,
	})
	require.NoError(t, err)
	assert.Len(t, out, 1)
}
