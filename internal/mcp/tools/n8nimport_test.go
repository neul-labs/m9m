package tools

import (
	"encoding/json"
	"testing"

	"github.com/neul-labs/m9m/internal/model"
)

func TestParseN8nWorkflowKeepsN8nShapes(t *testing.T) {
	raw := []byte(`{"name":"x","tags":[{"id":"1","name":"prod"}],"nodes":[
	 {"name":"Note","type":"n8n-nodes-base.stickyNote","typeVersion":1,"position":[0,0],"parameters":{"content":"hi"}},
	 {"name":"Manual","type":"n8n-nodes-base.manualTrigger","typeVersion":1,"position":[10.5,20],"parameters":{}},
	 {"name":"Agent","type":"@n8n/n8n-nodes-langchain.agent","typeVersion":1.7,"position":[0,0],"parameters":{}},
	 {"name":"Model","type":"@n8n/n8n-nodes-langchain.lmChatOpenAi","typeVersion":1,"position":[0,0],"parameters":{}}],
	 "connections":{"Manual":{"main":[[{"node":"Agent","type":"main","index":0}]]},"Model":{"ai_languageModel":[[{"node":"Agent","type":"ai_languageModel","index":0}]]}}}`)
	known := map[string]bool{"n8n-nodes-base.manualTrigger": true, "n8n-nodes-base.stickyNote": true}
	wf, rep, err := ParseN8nWorkflow(raw, known)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Supported || rep.NodeCount != 4 || len(rep.UnsupportedNodes) != 2 {
		t.Fatalf("report: %+v", rep)
	}
	if wf.Nodes[2].TypeVersion != 1.7 || wf.Tags[0] != "prod" || wf.Nodes[0].Type != "n8n-nodes-base.stickyNote" {
		t.Fatalf("lost n8n fields: %+v %v", wf.Nodes, wf.Tags)
	}
	// ai_* connections are imported, not reported.
	for _, is := range rep.Issues {
		if is.Node == "Model" {
			t.Fatalf("ai_languageModel connection reported: %+v", is)
		}
	}
	ai := wf.Connections["Model"].Other["ai_languageModel"]
	if len(ai) != 1 || ai[0][0].Node != "Agent" || ai[0][0].Type != "ai_languageModel" {
		t.Fatalf("ai connection: %+v", wf.Connections["Model"])
	}

	// With LangChain registered, the same workflow imports cleanly.
	known["@n8n/n8n-nodes-langchain.agent"], known["@n8n/n8n-nodes-langchain.lmChatOpenAi"] = true, true
	if _, rep, _ = ParseN8nWorkflow(raw, known); !rep.Supported {
		t.Fatalf("supported LangChain workflow: %+v", rep)
	}

	// The model decodes n8n exports directly too.
	var direct model.Workflow
	if err := json.Unmarshal(raw, &direct); err != nil {
		t.Fatalf("model.Workflow cannot decode an n8n export: %v", err)
	}
	if direct.Tags[0] != "prod" || direct.Nodes[2].TypeVersion != 1.7 {
		t.Fatalf("direct decode: %v %v", direct.Tags, direct.Nodes[2].TypeVersion)
	}
}
