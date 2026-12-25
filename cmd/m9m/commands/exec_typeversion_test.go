package commands

import (
	"encoding/json"
	"testing"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes"
)

// Mirrors the decode and execute steps of `m9m exec`: a workflow whose nodes
// carry fractional typeVersions must decode and run, and node lookup must
// still resolve by type.
func TestExecDecodesAndRunsFractionalTypeVersion(t *testing.T) {
	t.Setenv("M9M_DEV_MODE", "true")

	data := []byte(`{
		"name": "fractional typeVersion",
		"nodes": [
			{"id": "s", "name": "Start", "type": "n8n-nodes-base.start", "typeVersion": 1, "position": [0, 0], "parameters": {}},
			{"id": "f", "name": "Set", "type": "n8n-nodes-base.set", "typeVersion": 3.4, "position": [200, 0],
			 "parameters": {"assignments": [{"name": "greeting", "value": "hello"}]}},
			{"id": "n", "name": "NoOp", "type": "n8n-nodes-base.noOp", "typeVersion": 1.8, "position": [400, 0], "parameters": {}}
		],
		"connections": {
			"Start": {"main": [[{"node": "Set", "type": "main", "index": 0}]]},
			"Set": {"main": [[{"node": "NoOp", "type": "main", "index": 0}]]}
		}
	}`)

	var wf model.Workflow
	if err := json.Unmarshal(data, &wf); err != nil {
		t.Fatalf("decode: %v", err)
	}

	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)

	result, err := eng.ExecuteWorkflow(&wf, []model.DataItem{{JSON: map[string]interface{}{}}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result.Error != nil {
		t.Fatalf("workflow error: %v", result.Error)
	}
	if len(result.Data) != 1 || result.Data[0].JSON["greeting"] != "hello" {
		t.Fatalf("unexpected output: %+v", result.Data)
	}
}
