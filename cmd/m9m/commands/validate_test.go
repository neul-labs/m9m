package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func node(name string) map[string]interface{} {
	return map[string]interface{}{
		"name":     name,
		"type":     "n8n-nodes-base.set",
		"position": []interface{}{0, 0},
	}
}

func link(targets ...string) map[string]interface{} {
	conns := make([]interface{}, 0, len(targets))
	for _, target := range targets {
		conns = append(conns, map[string]interface{}{"node": target, "type": "main", "index": 0})
	}
	return map[string]interface{}{"main": []interface{}{conns}}
}

func workflowWith(nodes []string, connections map[string]interface{}) map[string]interface{} {
	nodeList := make([]interface{}, 0, len(nodes))
	for _, name := range nodes {
		nodeList = append(nodeList, node(name))
	}
	wf := map[string]interface{}{"name": "test", "nodes": nodeList}
	if connections != nil {
		wf["connections"] = connections
	}
	return wf
}

func messages(errs []ValidationError) []string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		out = append(out, e.Message)
	}
	return out
}

func containsMessage(errs []ValidationError, want string) bool {
	for _, e := range errs {
		if strings.Contains(e.Message, want) {
			return true
		}
	}
	return false
}

func TestValidateWorkflow(t *testing.T) {
	tests := []struct {
		name         string
		workflow     map[string]interface{}
		wantValid    bool
		wantErrors   []string
		wantWarnings []string
		noWarnings   bool
	}{
		{
			name: "valid linear workflow",
			workflow: workflowWith([]string{"Start", "Set", "End"}, map[string]interface{}{
				"Start": link("Set"),
				"Set":   link("End"),
			}),
			wantValid:  true,
			noWarnings: true,
		},
		{
			name: "diamond without a cycle",
			workflow: workflowWith([]string{"A", "B", "C", "D"}, map[string]interface{}{
				"A": link("B", "C"),
				"B": link("D"),
				"C": link("D"),
			}),
			wantValid:  true,
			noWarnings: true,
		},
		{
			name: "missing name",
			workflow: func() map[string]interface{} {
				wf := workflowWith([]string{"Start"}, map[string]interface{}{})
				delete(wf, "name")
				return wf
			}(),
			wantValid:  false,
			wantErrors: []string{"Missing required field 'name'"},
		},
		{
			name: "missing nodes",
			workflow: map[string]interface{}{
				"name":        "test",
				"connections": map[string]interface{}{},
			},
			wantValid:  false,
			wantErrors: []string{"Missing required field 'nodes'"},
		},
		{
			name:      "missing connections is allowed",
			workflow:  workflowWith([]string{"Start"}, nil),
			wantValid: true,
		},
		{
			name: "connections not an object",
			workflow: func() map[string]interface{} {
				wf := workflowWith([]string{"Start"}, nil)
				wf["connections"] = []interface{}{}
				return wf
			}(),
			wantValid:  false,
			wantErrors: []string{"Field 'connections' must be an object"},
		},
		{
			name: "connection to unknown node",
			workflow: workflowWith([]string{"Start"}, map[string]interface{}{
				"Start": link("Missing"),
			}),
			wantValid:  false,
			wantErrors: []string{"Connection references unknown node: 'Missing'"},
		},
		{
			name: "two-node cycle",
			workflow: workflowWith([]string{"A", "B"}, map[string]interface{}{
				"A": link("B"),
				"B": link("A"),
			}),
			wantValid:    true,
			wantWarnings: []string{"Circular dependency: A -> B -> A"},
		},
		{
			name: "self-loop",
			workflow: workflowWith([]string{"Loop"}, map[string]interface{}{
				"Loop": link("Loop"),
			}),
			wantValid:    true,
			wantWarnings: []string{"Circular dependency: Loop -> Loop"},
		},
		{
			name: "cycle reached from an entry node names only the cycle",
			workflow: workflowWith([]string{"Start", "X", "Y", "Z"}, map[string]interface{}{
				"Start": link("X"),
				"X":     link("Y"),
				"Y":     link("Z"),
				"Z":     link("X"),
			}),
			wantValid:    true,
			wantWarnings: []string{"Circular dependency: X -> Y -> Z -> X"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := validateWorkflow(tt.workflow)

			if result.Valid != tt.wantValid {
				t.Fatalf("Valid = %v, want %v (errors: %v)", result.Valid, tt.wantValid, messages(result.Errors))
			}
			for _, want := range tt.wantErrors {
				if !containsMessage(result.Errors, want) {
					t.Errorf("missing error %q in %v", want, messages(result.Errors))
				}
			}
			for _, want := range tt.wantWarnings {
				if !containsMessage(result.Warnings, want) {
					t.Errorf("missing warning %q in %v", want, messages(result.Warnings))
				}
			}
			if tt.noWarnings && len(result.Warnings) > 0 {
				t.Errorf("unexpected warnings: %v", messages(result.Warnings))
			}
		})
	}
}

func TestValidateWorkflowCycleWarningIsDeterministic(t *testing.T) {
	raw := `{
		"name": "loop",
		"nodes": [
			{"name": "A", "type": "n8n-nodes-base.set", "position": [0, 0]},
			{"name": "B", "type": "n8n-nodes-base.set", "position": [0, 0]},
			{"name": "C", "type": "n8n-nodes-base.set", "position": [0, 0]}
		],
		"connections": {
			"C": {"main": [[{"node": "A", "type": "main", "index": 0}]]},
			"B": {"main": [[{"node": "C", "type": "main", "index": 0}]]},
			"A": {"main": [[{"node": "B", "type": "main", "index": 0}]]}
		}
	}`
	var wf map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &wf); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 20; i++ {
		result := validateWorkflow(wf)
		if len(result.Warnings) != 1 {
			t.Fatalf("got %d warnings, want 1: %v", len(result.Warnings), messages(result.Warnings))
		}
		if got, want := result.Warnings[0].Message, "Circular dependency: A -> B -> C -> A"; got != want {
			t.Fatalf("warning = %q, want %q", got, want)
		}
	}
}

func TestLoadWorkflowFileUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")

	workflow, result := loadWorkflowFile(path)

	if workflow != nil {
		t.Fatalf("expected no workflow, got %v", workflow)
	}
	assertSingleError(t, result, "file")
}

func TestLoadWorkflowFileInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	workflow, result := loadWorkflowFile(path)

	if workflow != nil {
		t.Fatalf("expected no workflow, got %v", workflow)
	}
	assertSingleError(t, result, "json")
}

func TestLoadWorkflowFileValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ok.json")
	if err := os.WriteFile(path, []byte(`{"name": "wf"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	workflow, result := loadWorkflowFile(path)

	if result != nil {
		t.Fatalf("expected no load error, got %+v", result)
	}
	if workflow["name"] != "wf" {
		t.Fatalf("unexpected workflow: %v", workflow)
	}
}

func assertSingleError(t *testing.T, result *ValidationResult, field string) {
	t.Helper()
	if result == nil {
		t.Fatal("expected a validation result")
	}
	if result.Valid {
		t.Error("expected valid to be false")
	}
	if len(result.Errors) != 1 {
		t.Fatalf("expected one error, got %+v", result.Errors)
	}
	if got := result.Errors[0].Field; got != field {
		t.Errorf("expected field %q, got %q", field, got)
	}
}
