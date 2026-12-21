package nodes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

// loadExportedWorkflow reads a workflow exported from (or copied out of) the
// n8n editor. model.Node.TypeVersion is still an int, so n8n's fractional
// versions (2.2, 3.2) are truncated before decoding; nothing else changes.
func loadExportedWorkflow(t *testing.T, name string) *model.Workflow {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "test-workflows", "n8n-exports", name))
	require.NoError(t, err)
	var raw map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &raw))
	for _, n := range raw["nodes"].([]interface{}) {
		node := n.(map[string]interface{})
		if v, ok := node["typeVersion"].(float64); ok {
			node["typeVersion"] = int(v)
		}
	}
	data, err = json.Marshal(raw)
	require.NoError(t, err)
	wf, err := model.FromJSON(data)
	require.NoError(t, err)
	return wf
}

// recordBranches swaps the workflow's No Operation nodes for the test
// recorder, so the test can see what each branch received.
func recordBranches(wf *model.Workflow) {
	for i := range wf.Nodes {
		if wf.Nodes[i].Type == "n8n-nodes-base.noOp" {
			wf.Nodes[i].Type = "test.recorder"
			wf.Nodes[i].Parameters = map[string]interface{}{"label": wf.Nodes[i].Name}
		}
	}
}

func orders(rows ...[3]interface{}) []model.DataItem {
	out := make([]model.DataItem, len(rows))
	for i, r := range rows {
		out[i] = model.DataItem{JSON: map[string]interface{}{"amount": r[0], "status": r[1], "region": r[2]}}
	}
	return out
}

func TestN8nExport_IfV2AndSwitchV3Route(t *testing.T) {
	eng, rec := newRoutingEngine(t)
	wf := loadExportedWorkflow(t, "if-and-switch-routing.json")
	recordBranches(wf)

	for _, n := range wf.Nodes {
		executor, err := eng.GetNodeExecutor(n.Type)
		require.NoError(t, err, n.Type)
		require.NoError(t, executor.ValidateParameters(n.Parameters), n.Name)
	}

	result, err := eng.ExecuteWorkflow(wf, orders(
		[3]interface{}{250.0, "paid", "EU"},
		[3]interface{}{50.0, "paid", "us"},
		[3]interface{}{500.0, "pending", "eu"},
		[3]interface{}{300.0, "paid", "APAC"},
		[3]interface{}{120.0, "paid", "us"},
	))
	require.NoError(t, err)
	require.NoError(t, result.Error)

	// IF: amount > 100 AND status == "paid" (case-sensitive).
	assert.Equal(t, []interface{}{50.0, 500.0}, rec.values("Small or unpaid", "amount"))
	// Switch: region equals eu / us, ignoreCase on, unmatched to the extra output.
	assert.Equal(t, []interface{}{250.0}, rec.values("EU team", "amount"))
	assert.Equal(t, []interface{}{120.0}, rec.values("US team", "amount"))
	assert.Equal(t, []interface{}{300.0}, rec.values("Rest of world", "amount"))
}

func TestN8nExport_UntakenBranchesDoNotRun(t *testing.T) {
	eng, rec := newRoutingEngine(t)
	wf := loadExportedWorkflow(t, "if-and-switch-routing.json")
	recordBranches(wf)

	result, err := eng.ExecuteWorkflow(wf, orders([3]interface{}{900.0, "paid", "eu"}))
	require.NoError(t, err)
	require.NoError(t, result.Error)

	assert.Equal(t, []interface{}{900.0}, rec.values("EU team", "amount"))
	for _, name := range []string{"Small or unpaid", "US team", "Rest of world"} {
		assert.False(t, rec.ran(name), "%s must not run", name)
	}
}
