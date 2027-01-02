package projection

import (
	"testing"

	"github.com/neul-labs/m9m/internal/model"
)

func TestProject(t *testing.T) {
	n := New()
	item := model.DataItem{JSON: map[string]any{"body": map[string]any{"name": "Sam"}, "private": 2}}
	params := map[string]any{"keep": false, "fields": map[string]any{
		"who":     map[string]any{"path": "body.name"},
		"message": map[string]any{"literal": "={{ $env.SECRET }}"},
	}}
	out, err := n.Execute([]model.DataItem{item}, params)
	if err != nil || len(out) != 1 || len(out[0].JSON) != 2 || out[0].JSON["who"] != "Sam" || out[0].JSON["message"] != "={{ $env.SECRET }}" {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := n.Execute([]model.DataItem{{JSON: map[string]any{}}}, params); err == nil {
		t.Fatal("missing input accepted")
	}
	for _, path := range []string{"body.name()", "body[0]", "$env.SECRET", "missing..field"} {
		params["fields"] = map[string]any{"who": map[string]any{"path": path}}
		if n.ValidateParameters(params) == nil {
			t.Fatal(path)
		}
	}
}
