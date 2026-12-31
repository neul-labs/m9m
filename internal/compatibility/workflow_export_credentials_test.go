package compatibility

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExportWorkflowWritesCredentialIDAndName checks that a credential comes
// out in the shape n8n stores on a node: {"id": ..., "name": ...}, not the bare
// name m9m used to write, which n8n drops on import.
func TestExportWorkflowWritesCredentialIDAndName(t *testing.T) {
	importer := NewN8nWorkflowImporter()

	workflow := &model.Workflow{
		ID:   "credential-export",
		Name: "Credential export",
		Nodes: []model.Node{
			{
				ID:         "n1",
				Name:       "Slack",
				Type:       "n8n-nodes-base.slack",
				Position:   []int{100, 200},
				Parameters: map[string]interface{}{},
				Credentials: map[string]model.Credential{
					"slackApi": {ID: "12", Name: "My Slack", Type: "slackApi"},
				},
			},
		},
		Connections: make(map[string]model.Connections),
	}

	exported, err := importer.ExportWorkflow(workflow)
	require.NoError(t, err)

	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal(exported, &parsed))

	nodes := parsed["nodes"].([]interface{})
	require.Len(t, nodes, 1)

	credentials := nodes[0].(map[string]interface{})["credentials"].(map[string]interface{})
	assert.Equal(t, map[string]interface{}{
		"id":   "12",
		"name": "My Slack",
	}, credentials["slackApi"])
}

// TestExportWorkflowHasNoOutputIndex checks that connections are written the
// way n8n writes them: the output slot is the position in "main", and there is
// no outputIndex key for n8n to choke on.
func TestExportWorkflowHasNoOutputIndex(t *testing.T) {
	importer := NewN8nWorkflowImporter()

	workflow := &model.Workflow{
		ID:   "connection-export",
		Name: "Connection export",
		Nodes: []model.Node{
			{ID: "n1", Name: "If", Type: "n8n-nodes-base.if", Position: []int{0, 0}, Parameters: map[string]interface{}{}},
			{ID: "n2", Name: "True", Type: "n8n-nodes-base.noOp", Position: []int{200, 0}, Parameters: map[string]interface{}{}},
			{ID: "n3", Name: "False", Type: "n8n-nodes-base.noOp", Position: []int{200, 200}, Parameters: map[string]interface{}{}},
		},
		Connections: map[string]model.Connections{
			"n1": {
				Main: [][]model.Connection{
					{{Node: "n2", Type: "main", Index: 0}},
					{{Node: "n3", Type: "main", Index: 0}},
				},
			},
		},
	}

	exported, err := importer.ExportWorkflow(workflow)
	require.NoError(t, err)

	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal(exported, &parsed))

	connections := parsed["connections"].(map[string]interface{})
	main := connections["n1"].(map[string]interface{})["main"].([]interface{})
	require.Len(t, main, 2)

	secondOutput := main[1].([]interface{})
	require.Len(t, secondOutput, 1)
	entry := secondOutput[0].(map[string]interface{})

	assert.Equal(t, "n3", entry["node"])
	assert.Equal(t, "main", entry["type"])
	assert.Equal(t, float64(0), entry["index"])
	_, hasOutputIndex := entry["outputIndex"]
	assert.False(t, hasOutputIndex, "connections must not carry an outputIndex field")
}

// TestImportKeepsAcceptingStringCredentials checks that the old bare-name shape
// still imports, since that is what m9m itself exported until now.
func TestImportKeepsAcceptingStringCredentials(t *testing.T) {
	importer := NewN8nWorkflowImporter()

	n8nWorkflow := []byte(`{
		"id": "string-credentials",
		"name": "String credentials",
		"nodes": [{
			"id": "n1",
			"name": "Slack",
			"type": "n8n-nodes-base.slack",
			"typeVersion": 1,
			"position": [0, 0],
			"parameters": {},
			"credentials": {"slackApi": "My Slack"}
		}],
		"connections": {}
	}`)

	result, err := importer.ImportWorkflow(n8nWorkflow)
	require.NoError(t, err)
	require.Len(t, result.Workflow.Nodes, 1)

	credential, ok := result.Workflow.Nodes[0].Credentials["slackApi"]
	require.True(t, ok)
	assert.Equal(t, "My Slack", credential.Name)
	assert.Equal(t, "slackApi", credential.Type)
	assert.Empty(t, credential.ID)

	exported, err := importer.ExportWorkflow(result.Workflow)
	require.NoError(t, err)

	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal(exported, &parsed))
	nodes := parsed["nodes"].([]interface{})
	credentials := nodes[0].(map[string]interface{})["credentials"].(map[string]interface{})
	assert.Equal(t, map[string]interface{}{"name": "My Slack"}, credentials["slackApi"])
}

// TestImportExportRoundTripKeepsNumericCredentialID checks that a credential
// id n8n wrote as an unquoted number keeps its exact digits through an import
// and export. Decoding the id into interface{} makes it a float64, which cannot
// hold 9007199254740993, so it used to come back out as 9007199254740992.
func TestImportExportRoundTripKeepsNumericCredentialID(t *testing.T) {
	importer := NewN8nWorkflowImporter()

	n8nWorkflow := []byte(`{
		"id": "numeric-credential-id",
		"name": "Numeric credential id",
		"nodes": [{
			"id": "n1",
			"name": "Slack",
			"type": "n8n-nodes-base.slack",
			"typeVersion": 1,
			"position": [0, 0],
			"parameters": {},
			"credentials": {"slackApi": {"id": 9007199254740993, "name": "My Slack"}}
		}],
		"connections": {}
	}`)

	result, err := importer.ImportWorkflow(n8nWorkflow)
	require.NoError(t, err)
	require.Len(t, result.Workflow.Nodes, 1)

	credential, ok := result.Workflow.Nodes[0].Credentials["slackApi"]
	require.True(t, ok)
	assert.Equal(t, "9007199254740993", credential.ID)
	assert.Equal(t, "My Slack", credential.Name)

	exported, err := importer.ExportWorkflow(result.Workflow)
	require.NoError(t, err)

	var parsed map[string]interface{}
	require.NoError(t, json.Unmarshal(exported, &parsed))

	nodes := parsed["nodes"].([]interface{})
	credentials := nodes[0].(map[string]interface{})["credentials"].(map[string]interface{})
	assert.Equal(t, map[string]interface{}{
		"id":   "9007199254740993",
		"name": "My Slack",
	}, credentials["slackApi"])
}

// TestImportExportRoundTripKeepsCredentialsAndConnections imports a small n8n
// workflow, exports it again and checks the credentials and connections come
// back unchanged.
func TestImportExportRoundTripKeepsCredentialsAndConnections(t *testing.T) {
	importer := NewN8nWorkflowImporter()

	fixturePath := filepath.Join("test_data", "workflows", "credentials_round_trip.json")
	fixture, err := os.ReadFile(fixturePath)
	require.NoError(t, err)

	var original map[string]interface{}
	require.NoError(t, json.Unmarshal(fixture, &original))

	result, err := importer.ImportWorkflow(fixture)
	require.NoError(t, err)

	exported, err := importer.ExportWorkflow(result.Workflow)
	require.NoError(t, err)

	var roundTripped map[string]interface{}
	require.NoError(t, json.Unmarshal(exported, &roundTripped))

	originalNodes := original["nodes"].([]interface{})
	exportedNodes := roundTripped["nodes"].([]interface{})
	require.Len(t, exportedNodes, len(originalNodes))

	for i, originalNode := range originalNodes {
		originalCredentials, hasCredentials := originalNode.(map[string]interface{})["credentials"]
		exportedCredentials := exportedNodes[i].(map[string]interface{})["credentials"]
		if !hasCredentials {
			assert.Empty(t, exportedCredentials, "node %d exported credentials it never had", i)
			continue
		}
		assert.Equal(t, originalCredentials, exportedCredentials, "node %d credentials changed", i)
	}

	assert.Equal(t, original["connections"], roundTripped["connections"])
}
