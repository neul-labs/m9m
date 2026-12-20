package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/nodes"
)

func newNodeToolsEngine() engine.WorkflowEngine {
	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)
	return eng
}

func callNodeTool(t *testing.T, tool Tool, args map[string]interface{}, out interface{}) {
	t.Helper()
	result, err := tool.Execute(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("%s returned an error: %s", tool.Name(), result.Content[0].Text)
	}
	if err := json.Unmarshal([]byte(result.Content[0].Text), out); err != nil {
		t.Fatal(err)
	}
}

func TestNodeTypesListOnlyListsExecutableNodes(t *testing.T) {
	eng := newNodeToolsEngine()

	var body struct {
		NodeTypes []engine.NodeTypeInfo `json:"nodeTypes"`
		Count     int                   `json:"count"`
	}
	callNodeTool(t, NewNodeTypesListTool(eng), nil, &body)

	if want := len(eng.GetRegisteredNodeTypes()); body.Count != want || len(body.NodeTypes) != want {
		t.Fatalf("listed %d node types (count %d), engine registers %d", len(body.NodeTypes), body.Count, want)
	}
	for _, node := range body.NodeTypes {
		if _, err := eng.GetNodeExecutor(node.TypeID); err != nil {
			t.Errorf("listed node type %s cannot be executed: %v", node.TypeID, err)
		}
	}
}

func TestNodeTypeGetFindsRegisteredNode(t *testing.T) {
	var node engine.NodeTypeInfo
	callNodeTool(t, NewNodeTypeGetTool(newNodeToolsEngine()), map[string]interface{}{"nodeType": "n8n-nodes-base.redis"}, &node)

	if node.TypeID != "n8n-nodes-base.redis" {
		t.Fatalf("got node type %q, want n8n-nodes-base.redis", node.TypeID)
	}
}
