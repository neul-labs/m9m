package connections

import (
	"context"
	"testing"

	"github.com/neul-labs/m9m/internal/model"
)

func aiWorkflow() *model.Workflow {
	link := func(target, t string) model.Connections {
		return model.Connections{Other: map[string][][]model.Connection{t: {{{Node: target, Type: t}}}}}
	}
	return &model.Workflow{
		Nodes: []model.Node{
			{Name: "Trigger", Type: "n8n-nodes-base.manualTrigger"},
			{Name: "Agent", Type: "@n8n/n8n-nodes-langchain.agent"},
			{Name: "Model", Type: "@n8n/n8n-nodes-langchain.lmChatOpenAi", Parameters: map[string]interface{}{"model": "gpt-4o"}},
			{Name: "Memory", Type: "@n8n/n8n-nodes-langchain.memoryBufferWindow"},
			{Name: "Store", Type: "@n8n/n8n-nodes-langchain.vectorStoreInMemory"},
			{Name: "Embeddings", Type: "@n8n/n8n-nodes-langchain.embeddingsOpenAi"},
			{Name: "After", Type: "n8n-nodes-base.noOp"},
		},
		Connections: map[string]model.Connections{
			"Trigger":    {Main: [][]model.Connection{{{Node: "Agent", Type: "main"}}}},
			"Agent":      {Main: [][]model.Connection{{{Node: "After", Type: "main"}}}},
			"Model":      link("Agent", "ai_languageModel"),
			"Memory":     link("Agent", "ai_memory"),
			"Store":      link("Agent", "ai_tool"),
			"Embeddings": link("Store", "ai_embedding"),
		},
	}
}

func TestSubNodesOf(t *testing.T) {
	wf := aiWorkflow()
	subs := SubNodesOf(wf, "Agent", func(n *model.Node) map[string]interface{} {
		out := map[string]interface{}{"prepared": true}
		for k, v := range n.Parameters {
			out[k] = v
		}
		return out
	})
	if len(subs) != 3 {
		t.Fatalf("want 3 sub-nodes, got %d", len(subs))
	}
	if subs[0].Node.Name != "Model" || subs[0].ConnectionType != "ai_languageModel" || subs[0].Node.Parameters["model"] != "gpt-4o" || subs[0].Node.Parameters["prepared"] != true {
		t.Fatalf("model sub-node wrong: %+v", subs[0])
	}
	tools := OfType(subs, "ai_tool")
	if len(tools) != 1 || len(tools[0].SubNodes) != 1 || tools[0].SubNodes[0].Node.Name != "Embeddings" {
		t.Fatalf("nested sub-nodes wrong: %+v", tools)
	}
	ctx := WithSubNodes(context.Background(), subs)
	if len(SubNodesFromContext(ctx)) != 3 || SubNodesFromContext(context.Background()) != nil {
		t.Fatal("context round trip failed")
	}
}

func TestExecutionOrderSkipsSubNodes(t *testing.T) {
	wf := aiWorkflow()
	r := NewConnectionRouter()
	if err := r.ValidateConnections(wf); err != nil {
		t.Fatal(err)
	}
	order, err := r.GetExecutionOrder(wf)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Trigger", "Agent", "After"}
	if len(order) != len(want) {
		t.Fatalf("order %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order %v, want %v", order, want)
		}
	}
}

func TestValidateRejectsDanglingAIConnection(t *testing.T) {
	wf := aiWorkflow()
	wf.Connections["Model"] = model.Connections{Other: map[string][][]model.Connection{"ai_languageModel": {{{Node: "Nope", Type: "ai_languageModel"}}}}}
	if err := NewConnectionRouter().ValidateConnections(wf); err == nil {
		t.Fatal("expected error for missing ai target")
	}
}
