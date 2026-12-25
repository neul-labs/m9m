package model

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// n8n exports fractional node versions (for example the OpenAI node at 1.8
// and Set at 3.4). They must decode without error and survive a round trip.
func TestN8nExportFractionalTypeVersion(t *testing.T) {
	data, err := os.ReadFile("../../test-workflows/n8n-exports/openai-chat-fractional-typeversion.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var wf Workflow
	if err := json.Unmarshal(data, &wf); err != nil {
		t.Fatalf("decode n8n export: %v", err)
	}

	want := map[string]float64{
		"When clicking 'Test workflow'": 1,
		"Edit Fields":                   3.4,
		"OpenAI":                        1.8,
		"No Operation, do nothing":      1,
	}
	if len(wf.Nodes) != len(want) {
		t.Fatalf("got %d nodes, want %d", len(wf.Nodes), len(want))
	}
	for _, n := range wf.Nodes {
		if n.TypeVersion != want[n.Name] {
			t.Errorf("node %q: typeVersion = %v, want %v", n.Name, n.TypeVersion, want[n.Name])
		}
	}

	out, err := json.Marshal(wf)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	s := string(out)
	for _, frag := range []string{`"typeVersion":1.8`, `"typeVersion":3.4`, `"typeVersion":1,`} {
		if !strings.Contains(s, frag) {
			t.Errorf("encoded workflow missing %s", frag)
		}
	}
	if strings.Contains(s, `"typeVersion":1.0`) {
		t.Errorf("integer versions should encode as 1, not 1.0")
	}
}
