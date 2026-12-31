package compatibility

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestImportCredentialReferenceWithoutID checks the object form n8n writes when
// a node references a credential that has no stored id: {"name": "My Slack"}.
// Import keeps the name, leaves the id empty, and export does not invent an id.
func TestImportCredentialReferenceWithoutID(t *testing.T) {
	importer := NewN8nWorkflowImporter()

	n8nWorkflow := []byte(`{
		"id": "credential-without-id",
		"name": "Credential without id",
		"nodes": [{
			"id": "n1",
			"name": "Slack",
			"type": "n8n-nodes-base.slack",
			"typeVersion": 1,
			"position": [0, 0],
			"parameters": {},
			"credentials": {"slackApi": {"name": "My Slack"}}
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

// TestImportRejectsCredentialReferenceThatIsNotANameOrObject checks that a
// credential reference that is neither a bare name nor an object fails the
// import instead of being dropped: the workflow would otherwise come back
// without a credential the node needs.
func TestImportRejectsCredentialReferenceThatIsNotANameOrObject(t *testing.T) {
	importer := NewN8nWorkflowImporter()

	for _, reference := range []string{`12`, `[1, 2]`, `true`} {
		n8nWorkflow := []byte(`{
			"id": "bad-credential-reference",
			"name": "Bad credential reference",
			"nodes": [{
				"id": "n1",
				"name": "Slack",
				"type": "n8n-nodes-base.slack",
				"typeVersion": 1,
				"position": [0, 0],
				"parameters": {},
				"credentials": {"slackApi": ` + reference + `}
			}],
			"connections": {}
		}`)

		result, err := importer.ImportWorkflow(n8nWorkflow)

		require.Error(t, err, "credential reference %s was accepted", reference)
		assert.Nil(t, result)
		assert.Contains(t, err.Error(), "credentials")
	}
}

// TestCredentialIDStringRendersEveryInputShape checks the text rendering the
// credential id goes through on import. A string and a json.Number are the
// shapes that arrive from a workflow file; a float64 only appears when a ref is
// built in Go, since the decoder reads numbers with UseNumber, and anything
// else is rendered rather than dropped so an odd id does not lose the name.
func TestCredentialIDStringRendersEveryInputShape(t *testing.T) {
	cases := []struct {
		name string
		id   interface{}
		want string
	}{
		{name: "missing id", id: nil, want: ""},
		{name: "string id", id: "12", want: "12"},
		{name: "number id keeps its digits", id: json.Number("9007199254740993"), want: "9007199254740993"},
		{name: "float id", id: float64(12), want: "12"},
		{name: "unexpected shape", id: true, want: "true"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, credentialIDString(tc.id))
		})
	}
}
