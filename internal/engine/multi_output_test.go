package engine

import (
	"testing"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// evenOddExecutor sends items with an even "n" to output 0 and odd to output 1.
type evenOddExecutor struct{ mockNodeExecutor }

func (e *evenOddExecutor) ExecuteOutputs(in []model.DataItem, _ map[string]interface{}) ([][]model.DataItem, error) {
	outs := [][]model.DataItem{{}, {}}
	for _, it := range in {
		n, _ := it.JSON["n"].(float64)
		outs[int(n)%2] = append(outs[int(n)%2], it)
	}
	return outs, nil
}

// recordingExecutor records what it ran with.
type recordingExecutor struct {
	mockNodeExecutor
	calls *[][]model.DataItem
	tag   string
}

func (r *recordingExecutor) Execute(in []model.DataItem, _ map[string]interface{}) ([]model.DataItem, error) {
	*r.calls = append(*r.calls, in)
	out := make([]model.DataItem, len(in))
	for i, it := range in {
		j := map[string]interface{}{"branch": r.tag}
		for k, v := range it.JSON {
			j[k] = v
		}
		out[i] = model.DataItem{JSON: j}
	}
	return out, nil
}

var _ base.MultiOutputNodeExecutor = (*evenOddExecutor)(nil)

func TestMultiOutputRouting(t *testing.T) {
	eng := NewWorkflowEngine()
	var evenCalls, oddCalls, deadCalls [][]model.DataItem
	eng.RegisterNodeExecutor("split", &evenOddExecutor{})
	eng.RegisterNodeExecutor("even", &recordingExecutor{calls: &evenCalls, tag: "even"})
	eng.RegisterNodeExecutor("odd", &recordingExecutor{calls: &oddCalls, tag: "odd"})
	eng.RegisterNodeExecutor("dead", &recordingExecutor{calls: &deadCalls, tag: "dead"})

	wf := &model.Workflow{
		Nodes: []model.Node{
			{Name: "Split", Type: "split"},
			{Name: "Even", Type: "even"},
			{Name: "Odd", Type: "odd"},
			{Name: "AfterOdd", Type: "dead"},
		},
		Connections: map[string]model.Connections{
			"Split": {Main: [][]model.Connection{
				{{Node: "Even", Type: "main", Index: 0}},
				{{Node: "Odd", Type: "main", Index: 0}},
			}},
			"Odd": {Main: [][]model.Connection{{{Node: "AfterOdd", Type: "main", Index: 0}}}},
		},
	}
	input := []model.DataItem{
		{JSON: map[string]interface{}{"n": float64(2)}},
		{JSON: map[string]interface{}{"n": float64(4)}},
	}

	res, err := eng.ExecuteWorkflow(wf, input)
	if err != nil || res.Error != nil {
		t.Fatalf("execute: %v %v", err, res.Error)
	}
	if len(evenCalls) != 1 || len(evenCalls[0]) != 2 {
		t.Fatalf("even branch should run once with 2 items, got %v", evenCalls)
	}
	if len(oddCalls) != 0 || len(deadCalls) != 0 {
		t.Fatalf("odd branch and its successor should be skipped, got odd=%v dead=%v", oddCalls, deadCalls)
	}

	input = append(input, model.DataItem{JSON: map[string]interface{}{"n": float64(3)}})
	evenCalls, oddCalls = nil, nil
	if _, err := eng.ExecuteWorkflow(wf, input); err != nil {
		t.Fatal(err)
	}
	if len(oddCalls) != 1 || len(oddCalls[0]) != 1 || oddCalls[0][0].JSON["n"] != float64(3) {
		t.Fatalf("odd branch should get the one odd item, got %v", oddCalls)
	}
	if len(deadCalls) != 1 || deadCalls[0][0].JSON["branch"] != "odd" {
		t.Fatalf("AfterOdd should run on the odd branch output, got %v", deadCalls)
	}
}
