package compatibility

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/model"
)

func readN8nExport(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "test-workflows", "n8n-exports", name))
	require.NoError(t, err)
	return data
}

func nodeByName(t *testing.T, wf *model.Workflow, name string) model.Node {
	t.Helper()
	for _, n := range wf.Nodes {
		if n.Name == name {
			return n
		}
	}
	t.Fatalf("node %q not found", name)
	return model.Node{}
}

func TestImportN8nExportWithCredentials(t *testing.T) {
	result, err := NewN8nWorkflowImporter().ImportWorkflow(readN8nExport(t, "http-and-openai-with-credentials.json"))
	require.NoError(t, err)
	assert.Equal(t, 3, result.Statistics.ConvertedNodes)
	assert.Equal(t, 2, result.Statistics.CredentialsFound)

	openAI := nodeByName(t, result.Workflow, "OpenAI")
	assert.Equal(t, map[string]model.Credential{
		"openAiApi": {ID: "aB4cD5eF6gH7iJ8k", Name: "OpenAi account", Type: "openAiApi"},
	}, openAI.Credentials)

	httpNode := nodeByName(t, result.Workflow, "HTTP Request")
	assert.Equal(t, map[string]model.Credential{
		"httpHeaderAuth": {ID: "Qx3sKp9LmT2vWb7Z", Name: "Example API header", Type: "httpHeaderAuth"},
	}, httpNode.Credentials)

	trigger := nodeByName(t, result.Workflow, "When clicking ‘Test workflow’")
	assert.Empty(t, trigger.Credentials)

	// The user is told which credentials to create.
	var credIssues []ConversionIssue
	for _, issue := range result.ConversionIssues {
		if issue.Field == "credentials.openAiApi" {
			credIssues = append(credIssues, issue)
		}
	}
	require.Len(t, credIssues, 1)
	assert.Equal(t, "info", credIssues[0].Type)
	assert.Contains(t, credIssues[0].Suggestion, "aB4cD5eF6gH7iJ8k")
}

// An imported node resolves a credential created in m9m with the n8n ID, and
// the node receives its fields as "<credentialType>_<field>" parameters.
func TestImportedCredentialsResolveThroughCredentialManager(t *testing.T) {
	t.Setenv("M9M_DEV_MODE", "true")
	t.Setenv("M9M_DATA_DIR", t.TempDir())

	result, err := NewN8nWorkflowImporter().ImportWorkflow(readN8nExport(t, "http-and-openai-with-credentials.json"))
	require.NoError(t, err)

	manager, err := credentials.NewCredentialManager()
	require.NoError(t, err)
	require.NoError(t, manager.StoreCredentialFromWorkflow(map[string]interface{}{
		"id":   "aB4cD5eF6gH7iJ8k",
		"name": "OpenAi account",
		"type": "openAiApi",
		"data": map[string]interface{}{"apiKey": "sk-test", "url": "http://localhost:11434/v1"},
	}))
	require.NoError(t, manager.ResolveWorkflowCredentials(result.Workflow))

	openAI := nodeByName(t, result.Workflow, "OpenAI")
	params, err := manager.InjectCredentialsIntoNodeParameters(openAI.ID, openAI.Parameters)
	require.NoError(t, err)
	assert.Equal(t, "sk-test", params["openAiApi_apiKey"])
	assert.Equal(t, "http://localhost:11434/v1", params["openAiApi_url"])
	assert.NotNil(t, params["modelId"], "node parameters are kept")
}

func TestN8nCredentialRefForms(t *testing.T) {
	cases := []struct {
		name string
		json string
		want N8nCredentialRef
	}{
		{"object", `{"id": "aB4cD5eF6gH7iJ8k", "name": "OpenAi account"}`, N8nCredentialRef{ID: "aB4cD5eF6gH7iJ8k", Name: "OpenAi account"}},
		{"numeric id", `{"id": 12, "name": "Old account"}`, N8nCredentialRef{ID: "12", Name: "Old account"}},
		{"null id", `{"id": null, "name": "Unsaved"}`, N8nCredentialRef{Name: "Unsaved"}},
		{"legacy name string", `"My SMTP"`, N8nCredentialRef{Name: "My SMTP"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ref N8nCredentialRef
			require.NoError(t, json.Unmarshal([]byte(tc.json), &ref))
			assert.Equal(t, tc.want, ref)
		})
	}

	var ref N8nCredentialRef
	assert.Error(t, json.Unmarshal([]byte(`["not", "a", "ref"]`), &ref))
	assert.Error(t, json.Unmarshal([]byte(`{"id": true, "name": "x"}`), &ref))
}

func TestImportLegacyNameOnlyCredentialWarns(t *testing.T) {
	result, err := NewN8nWorkflowImporter().ImportWorkflow([]byte(`{
		"name": "Legacy",
		"nodes": [{
			"id": "1", "name": "Send Email", "type": "n8n-nodes-base.emailSend",
			"typeVersion": 1, "position": [0, 0], "parameters": {},
			"credentials": {"smtp": "My SMTP"}
		}],
		"connections": {}
	}`))
	require.NoError(t, err)
	node := result.Workflow.Nodes[0]
	assert.Equal(t, model.Credential{Name: "My SMTP", Type: "smtp"}, node.Credentials["smtp"])

	var warned bool
	for _, issue := range result.ConversionIssues {
		if issue.Field == "credentials.smtp" && issue.Type == "warning" {
			warned = true
		}
	}
	assert.True(t, warned, "a name-only reference cannot be resolved and is reported")
}

func TestExportWritesN8nCredentialObjects(t *testing.T) {
	importer := NewN8nWorkflowImporter()
	imported, err := importer.ImportWorkflow(readN8nExport(t, "http-and-openai-with-credentials.json"))
	require.NoError(t, err)

	exported, err := importer.ExportWorkflow(imported.Workflow)
	require.NoError(t, err)

	var raw struct {
		Nodes []struct {
			Name        string                     `json:"name"`
			Credentials map[string]json.RawMessage `json:"credentials"`
		} `json:"nodes"`
	}
	require.NoError(t, json.Unmarshal(exported, &raw))
	for _, n := range raw.Nodes {
		if n.Name == "OpenAI" {
			assert.JSONEq(t, `{"id": "aB4cD5eF6gH7iJ8k", "name": "OpenAi account"}`, string(n.Credentials["openAiApi"]))
		}
		if n.Name == "When clicking ‘Test workflow’" {
			assert.Nil(t, n.Credentials, "nodes without credentials export none")
		}
	}

	// And the export imports again.
	reimported, err := importer.ImportWorkflow(exported)
	require.NoError(t, err)
	assert.Equal(t, "aB4cD5eF6gH7iJ8k", nodeByName(t, reimported.Workflow, "OpenAI").Credentials["openAiApi"].ID)
}
