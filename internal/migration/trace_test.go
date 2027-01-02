package migration

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestInspectSeparatesSamplesFromDeploymentMetadata(t *testing.T) {
	rows, err := Analyze(fixture(t, "conditional"))
	if err != nil {
		t.Fatal(err)
	}
	p := rows[0].Package
	p.Source = "studio"
	input := object{"score": 42.0, "name": "Jo", "private": "only-local"}
	for _, local := range []bool{false, true} {
		r, err := p.inspect(input, local)
		if err != nil || r.Error != "" || r.Branch != "false" || len(r.Steps) != 3 || r.Output == nil {
			t.Fatalf("unexpected inspection: %+v %v", r, err)
		}
		if r.Steps[0].Kind != "condition" || r.Steps[2].ID != p.Decision.Otherwise.Nodes[1].ID {
			t.Fatalf("incorrect path: %+v", r.Steps)
		}
		b, err := json.Marshal(r)
		if err != nil || bytes.Contains(b, []byte("only-local")) != local || bytes.Contains(b, []byte(`"sample"`)) != local {
			t.Fatalf("incorrect sample visibility: %s %v", b, err)
		}
	}
	delete(input, "name")
	r, err := p.inspect(input, false)
	if err != nil || r.Error != "Execution failed" || r.Output != nil || r.Steps[len(r.Steps)-1].Status != "failed" {
		t.Fatalf("expected sanitized execution failure: %+v %v", r, err)
	}
}

func TestFilteredTrace(t *testing.T) {
	rows, err := Analyze(fixture(t, "filtered"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []Case
	if err := Decode(fixture(t, "filtered-cases"), &cases); err != nil {
		t.Fatal(err)
	}
	r, err := rows[0].Package.inspect(cases[1].Input, false)
	if err != nil || r.Error != "" || r.Branch != "false" || r.Output != nil || len(r.Steps) != 1 {
		t.Fatalf("wrong filtered trace: %+v %v", r, err)
	}
}
