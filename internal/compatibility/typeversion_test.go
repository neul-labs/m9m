package compatibility

import (
	"encoding/json"
	"os"
	"testing"
)

// The importer used to truncate n8n's float typeVersion to an int (1.8 -> 1).
func TestImportExportKeepsFractionalTypeVersion(t *testing.T) {
	data, err := os.ReadFile("../../test-workflows/n8n-exports/openai-chat-fractional-typeversion.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	// The importer reads node credentials as plain strings, while n8n exports
	// them as {"id", "name"} objects. That is a separate gap, so drop the
	// credentials here and keep this test about typeVersion.
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	for _, n := range raw["nodes"].([]interface{}) {
		delete(n.(map[string]interface{}), "credentials")
	}
	if data, err = json.Marshal(raw); err != nil {
		t.Fatalf("re-encode fixture: %v", err)
	}

	importer := NewN8nWorkflowImporter()
	result, err := importer.ImportWorkflow(data)
	if err != nil {
		t.Fatalf("ImportWorkflow: %v", err)
	}

	got := map[string]float64{}
	for _, n := range result.Workflow.Nodes {
		got[n.Name] = n.TypeVersion
	}
	if got["OpenAI"] != 1.8 {
		t.Errorf("imported OpenAI typeVersion = %v, want 1.8", got["OpenAI"])
	}
	if got["Edit Fields"] != 3.4 {
		t.Errorf("imported Set typeVersion = %v, want 3.4", got["Edit Fields"])
	}

	exported, err := importer.ExportWorkflow(result.Workflow)
	if err != nil {
		t.Fatalf("ExportWorkflow: %v", err)
	}
	var n8n struct {
		Nodes []struct {
			Name        string  `json:"name"`
			TypeVersion float64 `json:"typeVersion"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(exported, &n8n); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	for _, n := range n8n.Nodes {
		if n.Name == "OpenAI" && n.TypeVersion != 1.8 {
			t.Errorf("exported OpenAI typeVersion = %v, want 1.8", n.TypeVersion)
		}
	}
}
