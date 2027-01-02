package m9m

import (
	"testing"
)

func TestLoadWorkflowFractionalTypeVersion(t *testing.T) {
	wf, err := LoadWorkflow("../../test-workflows/n8n-exports/openai-chat-fractional-typeversion.json")
	if err != nil {
		t.Fatalf("LoadWorkflow: %v", err)
	}

	internal := wf.toInternal()
	for i, n := range wf.Nodes {
		if internal.Nodes[i].TypeVersion != n.TypeVersion {
			t.Errorf("node %q: internal typeVersion = %v, want %v", n.Name, internal.Nodes[i].TypeVersion, n.TypeVersion)
		}
		if n.Name == "OpenAI" && n.TypeVersion != 1.8 {
			t.Errorf("OpenAI typeVersion = %v, want 1.8", n.TypeVersion)
		}
	}
}
