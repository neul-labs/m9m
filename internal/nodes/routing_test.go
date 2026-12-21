package nodes

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/connections"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// recorder is a pass-through node that remembers the items each node
// instance (keyed by its "label" parameter) received.
type recorder struct {
	*base.BaseNode
	mu  sync.Mutex
	got map[string][]model.DataItem
}

func newRecorder() *recorder {
	return &recorder{
		BaseNode: base.NewBaseNode(base.NodeDescription{Name: "Recorder"}),
		got:      map[string][]model.DataItem{},
	}
}

func (r *recorder) Execute(in []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	label, _ := params["label"].(string)
	r.got[label] = append(r.got[label], in...)
	return in, nil
}

func (r *recorder) ValidateParameters(map[string]interface{}) error { return nil }

func (r *recorder) values(label, key string) []interface{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []interface{}
	for _, item := range r.got[label] {
		out = append(out, item.JSON[key])
	}
	return out
}

func newRoutingEngine(t *testing.T) (engine.WorkflowEngine, *recorder) {
	t.Helper()
	return newRoutingEngineFrom(t, engine.NewWorkflowEngine())
}

func newRoutingEngineFrom(t *testing.T, eng engine.WorkflowEngine) (engine.WorkflowEngine, *recorder) {
	t.Helper()
	RegisterAll(eng)
	rec := newRecorder()
	eng.RegisterNodeExecutor("test.recorder", rec)
	return eng, rec
}

func recNode(name string) model.Node {
	return model.Node{Name: name, Type: "test.recorder", Parameters: map[string]interface{}{"label": name}}
}

func link(nodes ...string) []model.Connection {
	var out []model.Connection
	for _, n := range nodes {
		out = append(out, model.Connection{Node: n, Type: "main", Index: 0})
	}
	return out
}

func items(values ...float64) []model.DataItem {
	out := make([]model.DataItem, len(values))
	for i, v := range values {
		out[i] = model.DataItem{JSON: map[string]interface{}{"n": v}}
	}
	return out
}

func TestRouting_IfSendsEachOutputOnlyToItsBranch(t *testing.T) {
	t.Run("engine", func(t *testing.T) {
		eng, rec := newRoutingEngine(t)
		testIfRouting(t, eng.ExecuteWorkflow, rec)
	})
	t.Run("enhanced engine with expressions", func(t *testing.T) {
		enhanced := engine.NewEnhancedWorkflowEngine()
		_, rec := newRoutingEngineFrom(t, enhanced)
		testIfRouting(t, enhanced.ExecuteWorkflowWithExpressions, rec)
	})
}

func testIfRouting(t *testing.T, run func(*model.Workflow, []model.DataItem) (*engine.ExecutionResult, error), rec *recorder) {
	wf := &model.Workflow{
		Name: "if-routing",
		Nodes: []model.Node{
			recNode("Input"),
			{Name: "IF", Type: "n8n-nodes-base.if", Parameters: map[string]interface{}{
				"conditions": []interface{}{map[string]interface{}{"leftValue": "$json.n", "operator": "greaterThan", "rightValue": 10}},
			}},
			recNode("Big"),
			recNode("Small"),
		},
		Connections: map[string]model.Connections{
			"Input": {Main: [][]model.Connection{link("IF")}},
			"IF":    {Main: [][]model.Connection{link("Big"), link("Small")}},
		},
	}

	_, err := run(wf, items(5, 20, 30))
	require.NoError(t, err)
	assert.Equal(t, []interface{}{20.0, 30.0}, rec.values("Big", "n"))
	assert.Equal(t, []interface{}{5.0}, rec.values("Small", "n"))
}

func TestRouting_SwitchSendsEachItemOnlyToItsRule(t *testing.T) {
	eng, rec := newRoutingEngine(t)
	wf := &model.Workflow{
		Name: "switch-routing",
		Nodes: []model.Node{
			recNode("Input"),
			{Name: "Switch", Type: "n8n-nodes-base.switch", Parameters: map[string]interface{}{
				"rules": []interface{}{
					map[string]interface{}{"field": "$json.n", "operation": "smaller", "value": 10},
					map[string]interface{}{"field": "$json.n", "operation": "smaller", "value": 100},
				},
				"stopAfterFirstMatch": true,
				"fallbackToLast":      true,
			}},
			recNode("Small"),
			recNode("Medium"),
			recNode("Large"),
		},
		Connections: map[string]model.Connections{
			"Input":  {Main: [][]model.Connection{link("Switch")}},
			"Switch": {Main: [][]model.Connection{link("Small"), link("Medium"), link("Large")}},
		},
	}

	_, err := eng.ExecuteWorkflow(wf, items(5, 50, 500, 7))
	require.NoError(t, err)
	assert.Equal(t, []interface{}{5.0, 7.0}, rec.values("Small", "n"))
	assert.Equal(t, []interface{}{50.0}, rec.values("Medium", "n"))
	assert.Equal(t, []interface{}{500.0}, rec.values("Large", "n"))
}

func TestRouteOutputs(t *testing.T) {
	wf := &model.Workflow{Connections: map[string]model.Connections{
		"src": {Main: [][]model.Connection{link("a", "b"), link("c"), link("b")}},
	}}
	outputs := [][]model.DataItem{items(1), items(2), items(3)}
	routed, err := connections.RouteOutputs("src", wf, outputs)
	require.NoError(t, err)
	assert.Equal(t, items(1), routed["a"])
	assert.Equal(t, items(1, 3), routed["b"], "a node connected to two outputs receives both")
	assert.Equal(t, items(2), routed["c"])

	// Fewer outputs than connections: the extra connections carry nothing.
	routed, err = connections.RouteOutputs("src", wf, outputs[:1])
	require.NoError(t, err)
	assert.NotContains(t, routed, "c")

	routed, err = connections.RouteOutputs("nobody", wf, outputs)
	require.NoError(t, err)
	assert.Empty(t, routed)

	_, err = connections.RouteOutputs("src", nil, outputs)
	assert.Error(t, err)
}

func (r *recorder) ran(label string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.got[label]
	return ok
}

func TestRouting_BranchWithNoItemsDoesNotRun(t *testing.T) {
	eng, rec := newRoutingEngine(t)
	wf := &model.Workflow{
		Name: "if-stops-branch",
		Nodes: []model.Node{
			recNode("Input"),
			{Name: "IF", Type: "n8n-nodes-base.if", Parameters: map[string]interface{}{
				"conditions": []interface{}{map[string]interface{}{"leftValue": "$json.n", "operator": "greaterThan", "rightValue": 10}},
			}},
			recNode("Big"),
			recNode("Small"),
			recNode("After Small"),
		},
		Connections: map[string]model.Connections{
			"Input": {Main: [][]model.Connection{link("IF")}},
			"IF":    {Main: [][]model.Connection{link("Big"), link("Small")}},
			"Small": {Main: [][]model.Connection{link("After Small")}},
		},
	}

	result, err := eng.ExecuteWorkflow(wf, items(20, 30))
	require.NoError(t, err)
	require.NoError(t, result.Error)
	assert.Equal(t, []interface{}{20.0, 30.0}, rec.values("Big", "n"))
	assert.False(t, rec.ran("Small"), "the false branch received no items and must not run")
	assert.False(t, rec.ran("After Small"), "nodes after a branch that did not run must not run")
	assert.Equal(t, items(20, 30), result.Data, "the result comes from the last node that ran")
}

func TestRouting_DisabledNodePassesInputThrough(t *testing.T) {
	eng, rec := newRoutingEngine(t)
	disabled := true
	wf := &model.Workflow{
		Name: "disabled-node",
		Nodes: []model.Node{
			recNode("Input"),
			{Name: "Turned off", Type: "test.recorder", Disabled: &disabled, Parameters: map[string]interface{}{"label": "Turned off"}},
			// A disabled node of a type m9m does not know is not looked up.
			{Name: "Unknown and off", Type: "n8n-nodes-base.notInM9m", Disabled: &disabled},
			recNode("After"),
		},
		Connections: map[string]model.Connections{
			"Input":           {Main: [][]model.Connection{link("Turned off")}},
			"Turned off":      {Main: [][]model.Connection{link("Unknown and off")}},
			"Unknown and off": {Main: [][]model.Connection{link("After")}},
		},
	}

	result, err := eng.ExecuteWorkflow(wf, items(1, 2))
	require.NoError(t, err)
	require.NoError(t, result.Error)
	assert.False(t, rec.ran("Turned off"), "a disabled node must not run")
	assert.Equal(t, []interface{}{1.0, 2.0}, rec.values("After", "n"))
}
