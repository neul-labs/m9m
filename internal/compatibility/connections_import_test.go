package compatibility

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/neul-labs/m9m/internal/connections"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const trigger = "When clicking ‘Test workflow’"

// n8n exports key connections by node name. A real-shaped export must keep
// every edge on import, and execution order must follow those edges.
func TestImportKeepsNameKeyedConnections(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "test-workflows", "n8n-exports", "manual-set-if-branches.json"))
	require.NoError(t, err)

	importer := NewN8nWorkflowImporter()
	require.NoError(t, importer.ValidateN8nWorkflow(data))

	result, err := importer.ImportWorkflow(data)
	require.NoError(t, err)
	for _, issue := range result.ConversionIssues {
		assert.NotEqual(t, "error", issue.Type, "unexpected import error: %s", issue.Message)
	}

	assert.Equal(t, 4, result.Statistics.TotalConnections)
	assert.Equal(t, 4, result.Statistics.ConvertedConnections)

	wf := result.Workflow
	require.Len(t, wf.Nodes, 5)
	require.Len(t, wf.Connections, 3)

	edge := func(source string, output int) []string {
		group, ok := wf.Connections[source]
		require.True(t, ok, "no connections from %q", source)
		require.Greater(t, len(group.Main), output)
		var targets []string
		for _, c := range group.Main[output] {
			targets = append(targets, c.Node)
		}
		return targets
	}
	assert.Equal(t, []string{"Prepare Order"}, edge(trigger, 0))
	assert.Equal(t, []string{"Is Shipped?"}, edge("Prepare Order", 0))
	assert.Equal(t, []string{"Notify Customer"}, edge("Is Shipped?", 0))
	assert.Equal(t, []string{"Log Pending"}, edge("Is Shipped?", 1))

	order, err := connections.NewConnectionRouter().GetExecutionOrder(wf)
	require.NoError(t, err)
	require.Len(t, order, 5)
	pos := make(map[string]int, len(order))
	for i, name := range order {
		pos[name] = i
	}
	assert.Less(t, pos[trigger], pos["Prepare Order"])
	assert.Less(t, pos["Prepare Order"], pos["Is Shipped?"])
	assert.Less(t, pos["Is Shipped?"], pos["Notify Customer"])
	assert.Less(t, pos["Is Shipped?"], pos["Log Pending"])
}

// Connections keyed by node id are still accepted and resolved to names.
func TestImportAcceptsIdKeyedConnections(t *testing.T) {
	data := []byte(`{
		"name": "Id keyed",
		"nodes": [
			{"id": "n1", "name": "Start", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": [0, 0], "parameters": {}},
			{"id": "n2", "name": "Middle", "type": "n8n-nodes-base.noOp", "typeVersion": 1, "position": [200, 0], "parameters": {}},
			{"id": "n3", "name": "End", "type": "n8n-nodes-base.noOp", "typeVersion": 1, "position": [400, 0], "parameters": {}}
		],
		"connections": {
			"n1": {"main": [[{"node": "n2", "type": "main", "index": 0}]]},
			"Middle": {"main": [[{"node": "n3", "type": "main", "index": 0}]]}
		}
	}`)

	importer := NewN8nWorkflowImporter()
	require.NoError(t, importer.ValidateN8nWorkflow(data))

	result, err := importer.ImportWorkflow(data)
	require.NoError(t, err)
	assert.Equal(t, 2, result.Statistics.ConvertedConnections)
	assert.Equal(t, "Middle", result.Workflow.Connections["Start"].Main[0][0].Node)
	assert.Equal(t, "End", result.Workflow.Connections["Middle"].Main[0][0].Node)
}

func TestValidateRejectsUnknownConnectionNodes(t *testing.T) {
	importer := NewN8nWorkflowImporter()

	badSource := []byte(`{"name": "x", "nodes": [{"id": "n1", "name": "Start", "type": "n8n-nodes-base.manualTrigger"}],
		"connections": {"Missing": {"main": [[{"node": "Start", "type": "main", "index": 0}]]}}}`)
	assert.ErrorContains(t, importer.ValidateN8nWorkflow(badSource), "non-existent source node: Missing")

	badTarget := []byte(`{"name": "x", "nodes": [{"id": "n1", "name": "Start", "type": "n8n-nodes-base.manualTrigger"}],
		"connections": {"Start": {"main": [[{"node": "Missing", "type": "main", "index": 0}]]}}}`)
	assert.ErrorContains(t, importer.ValidateN8nWorkflow(badTarget), "non-existent target node: Missing")
}
