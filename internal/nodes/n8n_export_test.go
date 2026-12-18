package nodes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
)

func loadWorkflow(t *testing.T, path string) *model.Workflow {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	// model.Node.TypeVersion is an int, but n8n writes fractional versions
	// (Set 3.4, IF 2.2). The import path (internal/mcp/tools n8nimport)
	// truncates them; do the same here.
	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	if nodes, ok := raw["nodes"].([]interface{}); ok {
		for _, n := range nodes {
			if m, ok := n.(map[string]interface{}); ok {
				if v, ok := m["typeVersion"].(float64); ok {
					m["typeVersion"] = int(v)
				}
			}
		}
	}
	data, err = json.Marshal(raw)
	require.NoError(t, err)
	var wf model.Workflow
	require.NoError(t, json.Unmarshal(data, &wf))
	return &wf
}

func runWorkflow(t *testing.T, wf *model.Workflow, input []model.DataItem) []model.DataItem {
	t.Helper()
	eng := engine.NewWorkflowEngine()
	RegisterAll(eng)
	res, err := eng.ExecuteWorkflow(wf, input)
	require.NoError(t, err)
	require.NoError(t, res.Error)
	return res.Data
}

// TestN8nExportSetIfCode runs an unmodified n8n export
// (manualTrigger -> Set v3.4 -> IF v2.2 -> Code v2 -> NoOp) end to end.
func TestN8nExportSetIfCode(t *testing.T) {
	wf := loadWorkflow(t, filepath.Join("testdata", "n8n-export-set-if-code.json"))

	input := []model.DataItem{
		{JSON: map[string]interface{}{"orderId": "A1", "customer": " Ada ", "price": float64(40), "qty": float64(3), "note": "dropped"}},
		{JSON: map[string]interface{}{"orderId": "B2", "customer": "Bob", "price": float64(10), "qty": float64(2)}},
		{JSON: map[string]interface{}{"orderId": "C3", "customer": "Cy", "price": float64(25), "qty": int64(4)}},
		{JSON: map[string]interface{}{"orderId": "D4", "customer": "  ", "price": float64(500), "qty": float64(1)}},
	}
	out := runWorkflow(t, wf, input)

	require.Len(t, out, 1)
	assert.EqualValues(t, 2, out[0].JSON["count"])
	assert.EqualValues(t, 220, out[0].JSON["sum"])
	assert.Equal(t, []interface{}{"Ada", "Cy"}, out[0].JSON["customers"])
	assert.Equal(t, []interface{}{"A1", "C3"}, out[0].JSON["orderIds"])

	// With no matching items the IF's true branch is empty, so Summarise
	// and Done do not run, as in n8n.
	out = runWorkflow(t, wf, input[1:2])
	assert.Empty(t, out)
}

// TestExampleWorkflowsWithExpressionLeftValues runs the repo examples whose
// filter conditions use expressions.
func TestExampleWorkflowsWithExpressionLeftValues(t *testing.T) {
	out := runWorkflow(t, loadWorkflow(t, filepath.Join("..", "..", "examples", "agent", "filter-data.json")), nil)
	require.Len(t, out, 1)
	assert.Equal(t, "Alice", out[0].JSON["name"])

	out = runWorkflow(t, loadWorkflow(t, filepath.Join("..", "..", "test-workflows", "smoke", "multi-step-pipeline.json")), nil)
	require.Len(t, out, 1)
	assert.EqualValues(t, 102, out[0].JSON["total"])
	assert.Equal(t, "Widget", out[0].JSON["product"])
}
