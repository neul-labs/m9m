package model

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestConnectionsRoundTripAITypes(t *testing.T) {
	in := `{
	  "OpenAI Chat Model": {"ai_languageModel": [[{"node": "AI Agent", "type": "ai_languageModel", "index": 0}]]},
	  "Window Buffer Memory": {"ai_memory": [[{"node": "AI Agent", "type": "ai_memory", "index": 0}]]},
	  "Calculator": {"ai_tool": [[{"node": "AI Agent", "type": "ai_tool", "index": 0}]]},
	  "Trigger": {"main": [[{"node": "AI Agent", "type": "main", "index": 0}]]},
	  "Both": {"main": [[], [{"node": "X", "type": "main", "index": 1}]], "ai_document": [[{"node": "Y", "type": "ai_document", "index": 0}]]}
	}`
	var conns map[string]Connections
	if err := json.Unmarshal([]byte(in), &conns); err != nil {
		t.Fatal(err)
	}
	if got := conns["OpenAI Chat Model"].ByType(ConnectionTypeAILanguageModel); len(got) != 1 || got[0][0].Node != "AI Agent" {
		t.Fatalf("ai_languageModel not decoded: %+v", conns["OpenAI Chat Model"])
	}
	if conns["Trigger"].Main[0][0].Node != "AI Agent" {
		t.Fatalf("main lost")
	}
	if !conns["Calculator"].HasNonMain() || conns["Calculator"].HasMain() {
		t.Fatalf("calculator should be non-main only")
	}
	out, err := json.Marshal(conns)
	if err != nil {
		t.Fatal(err)
	}
	var a, b interface{}
	_ = json.Unmarshal([]byte(in), &a)
	_ = json.Unmarshal(out, &b)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("round trip changed connections:\n%s", out)
	}
	if got := conns["Both"].Types(); !reflect.DeepEqual(got, []string{"main", "ai_document"}) {
		t.Fatalf("types: %v", got)
	}
}

func TestWorkflowIsSubNode(t *testing.T) {
	w := &Workflow{Connections: map[string]Connections{
		"Model": {Other: map[string][][]Connection{"ai_languageModel": {{{Node: "Agent", Type: "ai_languageModel"}}}}},
		"T":     {Main: [][]Connection{{{Node: "Agent", Type: "main"}}}},
	}}
	if !w.IsSubNode("Model") || w.IsSubNode("T") || w.IsSubNode("Agent") {
		t.Fatal("IsSubNode wrong")
	}
}

func TestConnectionsMarshalMainOnlyUnchanged(t *testing.T) {
	c := Connections{Main: [][]Connection{{{Node: "B", Type: "main", Index: 0}}}}
	b, _ := json.Marshal(c)
	if string(b) != `{"main":[[{"node":"B","type":"main","index":0}]]}` {
		t.Fatalf("got %s", b)
	}
	b, _ = json.Marshal(Connections{})
	if string(b) != `{}` {
		t.Fatalf("empty: %s", b)
	}
}
