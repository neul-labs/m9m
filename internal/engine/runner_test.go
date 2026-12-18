package engine

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/neul-labs/m9m/internal/connections"
	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// paramEcho outputs, per call, one item per input item carrying the
// params it was called with.
type paramEcho struct {
	mockNodeExecutor
	mu    sync.Mutex
	calls []map[string]interface{}
}

func (p *paramEcho) Execute(in []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	p.mu.Lock()
	p.calls = append(p.calls, params)
	p.mu.Unlock()
	out := make([]model.DataItem, len(in))
	for i := range in {
		j := map[string]interface{}{}
		for k, v := range params {
			j[k] = v
		}
		out[i] = model.DataItem{JSON: j}
	}
	return out, nil
}

// emitter outputs fixed items, ignoring input.
type emitter struct {
	mockNodeExecutor
	items []model.DataItem
}

func (e *emitter) Execute([]model.DataItem, map[string]interface{}) ([]model.DataItem, error) {
	return append([]model.DataItem(nil), e.items...), nil
}

// tagger adds "seen": node-name and keeps pairedItem 1:1.
type tagger struct{ mockNodeExecutor }

func (tagger) Execute(in []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	out := make([]model.DataItem, len(in))
	for i, it := range in {
		j := map[string]interface{}{"tagged": true}
		for k, v := range it.JSON {
			j[k] = v
		}
		out[i] = model.DataItem{JSON: j, PairedItem: map[string]interface{}{"item": i}}
	}
	return out, nil
}

// selfResolver resolves its own expressions through a context built
// without run data, as transform nodes do.
type selfResolver struct{ mockNodeExecutor }

func (selfResolver) ResolvesOwnExpressions() bool { return true }

func (selfResolver) Execute(in []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	out := make([]model.DataItem, len(in))
	ev := expressions.ParamEvaluator()
	for i := range in {
		ctx := &expressions.ExpressionContext{ConnectionInputData: in, ItemIndex: i, Workflow: &model.Workflow{}, AdditionalKeys: &expressions.AdditionalKeys{ExecutionId: "local"}}
		v, err := ev.ResolveParameterValue(params["value"], ctx)
		if err != nil {
			return nil, err
		}
		out[i] = model.DataItem{JSON: map[string]interface{}{"value": v, "raw": params["value"]}}
	}
	return out, nil
}

// ctxCapture records the ctx a context-aware node is called with.
type ctxCapture struct {
	mockNodeExecutor
	subNodes []connections.SubNode
	run      *expressions.RunContext
}

func (c *ctxCapture) ExecuteWithContext(ctx context.Context, in []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	c.subNodes = connections.SubNodesFromContext(ctx)
	c.run = expressions.RunContextFrom(ctx)
	return in, nil
}

type subNodeExec struct{ mockNodeExecutor }

func (subNodeExec) IsSubNode() bool { return true }
func (subNodeExec) Execute([]model.DataItem, map[string]interface{}) ([]model.DataItem, error) {
	panic("sub-node must not run in the main flow")
}

func mainConn(targets ...string) model.Connections {
	var list []model.Connection
	for _, t := range targets {
		list = append(list, model.Connection{Node: t, Type: "main"})
	}
	return model.Connections{Main: [][]model.Connection{list}}
}

func boolPtr(b bool) *bool { return &b }

type engineCtor struct {
	name string
	make func() interface {
		RegisterNodeExecutor(string, base.NodeExecutor)
		ExecuteWorkflowWithContext(context.Context, *model.Workflow, []model.DataItem) (*ExecutionResult, error)
	}
}

func allEngines() []engineCtor {
	return []engineCtor{
		{"base", func() interface {
			RegisterNodeExecutor(string, base.NodeExecutor)
			ExecuteWorkflowWithContext(context.Context, *model.Workflow, []model.DataItem) (*ExecutionResult, error)
		} {
			return NewWorkflowEngine().(*workflowEngineImpl)
		}},
		{"enhanced", func() interface {
			RegisterNodeExecutor(string, base.NodeExecutor)
			ExecuteWorkflowWithContext(context.Context, *model.Workflow, []model.DataItem) (*ExecutionResult, error)
		} {
			return NewEnhancedWorkflowEngine()
		}},
		{"reliable", func() interface {
			RegisterNodeExecutor(string, base.NodeExecutor)
			ExecuteWorkflowWithContext(context.Context, *model.Workflow, []model.DataItem) (*ExecutionResult, error)
		} {
			cfg := DefaultReliableEngineConfig()
			cfg.EnableRetries = false
			return NewReliableWorkflowEngine(cfg)
		}},
	}
}

func TestDisabledNodePassesItemsThrough(t *testing.T) {
	for _, ec := range allEngines() {
		t.Run(ec.name, func(t *testing.T) {
			eng := ec.make()
			eng.RegisterNodeExecutor("emit", &emitter{items: []model.DataItem{{JSON: map[string]interface{}{"a": 1}}, {JSON: map[string]interface{}{"a": 2}}}})
			eng.RegisterNodeExecutor("echo", &paramEcho{})
			eng.RegisterNodeExecutor("tag", &tagger{})
			wf := &model.Workflow{
				Nodes: []model.Node{
					{Name: "Emit", Type: "emit"},
					// Disabled, and of a type nobody registered: still passes through.
					{Name: "Off", Type: "n8n-nodes-base.unknownThing", Disabled: boolPtr(true)},
					{Name: "Off2", Type: "echo", Disabled: boolPtr(true), Parameters: map[string]interface{}{"x": "={{ $json.a }}"}},
					{Name: "Tag", Type: "tag"},
				},
				Connections: map[string]model.Connections{
					"Emit": mainConn("Off"), "Off": mainConn("Off2"), "Off2": mainConn("Tag"),
				},
			}
			res, err := eng.ExecuteWorkflowWithContext(context.Background(), wf, nil)
			if err != nil || res.Error != nil {
				t.Fatalf("execute: %v %v", err, res.Error)
			}
			if len(res.Data) != 2 || res.Data[0].JSON["a"] != 1 || res.Data[1].JSON["a"] != 2 || res.Data[0].JSON["tagged"] != true {
				t.Fatalf("disabled nodes should pass items through unchanged: %+v", res.Data)
			}
		})
	}
}

func TestDisabledMultiOutputNodeUsesOutputZero(t *testing.T) {
	eng := NewWorkflowEngine()
	var evenCalls, oddCalls [][]model.DataItem
	eng.RegisterNodeExecutor("split", &evenOddExecutor{})
	eng.RegisterNodeExecutor("even", &recordingExecutor{calls: &evenCalls, tag: "even"})
	eng.RegisterNodeExecutor("odd", &recordingExecutor{calls: &oddCalls, tag: "odd"})
	wf := &model.Workflow{
		Nodes: []model.Node{{Name: "Split", Type: "split", Disabled: boolPtr(true)}, {Name: "Even", Type: "even"}, {Name: "Odd", Type: "odd"}},
		Connections: map[string]model.Connections{"Split": {Main: [][]model.Connection{
			{{Node: "Even", Type: "main"}}, {{Node: "Odd", Type: "main"}},
		}}},
	}
	in := []model.DataItem{{JSON: map[string]interface{}{"n": float64(1)}}, {JSON: map[string]interface{}{"n": float64(3)}}}
	if _, err := eng.ExecuteWorkflow(wf, in); err != nil {
		t.Fatal(err)
	}
	if len(evenCalls) != 1 || len(evenCalls[0]) != 2 || len(oddCalls) != 0 {
		t.Fatalf("all items should leave on output 0: even=%v odd=%v", evenCalls, oddCalls)
	}
}

// expressionWorkflow: Start -> Fetch (emits orders) -> Tag -> Echo, where
// Echo's params reference nodes one and two steps back.
func expressionWorkflow(params map[string]interface{}) *model.Workflow {
	return &model.Workflow{
		ID:   "wf-9",
		Name: "Expr",
		Nodes: []model.Node{
			{Name: "Start", Type: "emit-start"},
			{Name: "Fetch", Type: "emit-orders"},
			{Name: "Tag", Type: "tag"},
			{Name: "Echo", Type: "echo", Parameters: params},
		},
		Connections: map[string]model.Connections{
			"Start": mainConn("Fetch"), "Fetch": mainConn("Tag"), "Tag": mainConn("Echo"),
		},
	}
}

func registerExpr(eng WorkflowEngine) *paramEcho {
	echo := &paramEcho{}
	eng.RegisterNodeExecutor("emit-start", &emitter{items: []model.DataItem{{JSON: map[string]interface{}{"who": "start"}}}})
	eng.RegisterNodeExecutor("emit-orders", &emitter{items: []model.DataItem{
		{JSON: map[string]interface{}{"id": 1, "sku": "A"}},
		{JSON: map[string]interface{}{"id": 2, "sku": "B"}},
	}})
	eng.RegisterNodeExecutor("tag", &tagger{})
	eng.RegisterNodeExecutor("echo", echo)
	return echo
}

func TestEngineResolvesNodeReferencesTwoStepsBack(t *testing.T) {
	eng := NewWorkflowEngine()
	echo := registerExpr(eng)
	wf := expressionWorkflow(map[string]interface{}{
		"legacy":   `={{ $node["Fetch"].json.sku }}`,
		"selector": `={{ $("Fetch").item.json.id }}`,
		"first":    `={{ $("Start").first().json.who }}`,
		"current":  `=sku-{{ $json.sku }}`,
		"wf":       `={{ $workflow.name }}`,
		"literal":  "{{ not an expression }}",
		"nested":   map[string]interface{}{"list": []interface{}{"={{ $json.id * 10 }}"}},
	})
	res, err := eng.ExecuteWorkflow(wf, nil)
	if err != nil || res.Error != nil {
		t.Fatalf("execute: %v %v", err, res.Error)
	}
	if len(echo.calls) != 2 {
		t.Fatalf("item-dependent params should run the node once per item, got %d calls", len(echo.calls))
	}
	want := []map[string]interface{}{
		{"legacy": "A", "selector": int64(1), "first": "start", "current": "sku-A", "wf": "Expr", "literal": "{{ not an expression }}", "nested": map[string]interface{}{"list": []interface{}{int64(10)}}},
		{"legacy": "B", "selector": int64(2), "first": "start", "current": "sku-B", "wf": "Expr", "literal": "{{ not an expression }}", "nested": map[string]interface{}{"list": []interface{}{int64(20)}}},
	}
	for i, w := range want {
		if !reflect.DeepEqual(echo.calls[i], w) {
			t.Fatalf("call %d params:\n got %#v\nwant %#v", i, echo.calls[i], w)
		}
		if !reflect.DeepEqual(res.Data[i].PairedItem, map[string]interface{}{"item": i}) {
			t.Fatalf("output %d pairedItem = %#v", i, res.Data[i].PairedItem)
		}
	}
}

func TestEngineResolvesItemIndependentParamsOnce(t *testing.T) {
	eng := NewWorkflowEngine()
	echo := registerExpr(eng)
	wf := expressionWorkflow(map[string]interface{}{
		"count": `={{ $("Fetch").all().length }}`,
		"exec":  `={{ $execution.id }}`,
	})
	ctx := context.Background()
	res, err := ExecuteWorkflowWithContext(ctx, eng, wf, nil)
	if err != nil || res.Error != nil {
		t.Fatalf("execute: %v %v", err, res.Error)
	}
	if len(echo.calls) != 1 || echo.calls[0]["count"] != int64(2) || echo.calls[0]["exec"] == "" {
		t.Fatalf("expected one call with resolved params, got %#v", echo.calls)
	}
	if len(res.Data) != 2 {
		t.Fatalf("node should still see both items: %d", len(res.Data))
	}
}

func TestEngineExpressionErrorIsResultError(t *testing.T) {
	eng := NewWorkflowEngine()
	registerExpr(eng)
	wf := expressionWorkflow(map[string]interface{}{"x": `={{ $("Missing").first().json }}`})
	res, err := eng.ExecuteWorkflow(wf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Error == nil {
		t.Fatal("expected an expression error")
	}
}

func TestSelfResolvingNodeSeesRunData(t *testing.T) {
	eng := NewWorkflowEngine()
	registerExpr(eng)
	eng.RegisterNodeExecutor("self", &selfResolver{})
	wf := expressionWorkflow(nil)
	wf.Nodes[3] = model.Node{Name: "Echo", Type: "self", Parameters: map[string]interface{}{"value": `={{ $("Fetch").item.json.sku }}-{{ $json.id }}`}}
	res, err := eng.ExecuteWorkflow(wf, nil)
	if err != nil || res.Error != nil {
		t.Fatalf("execute: %v %v", err, res.Error)
	}
	if len(res.Data) != 2 || res.Data[1].JSON["value"] != "B-2" {
		t.Fatalf("self-resolving node should get raw params and see run data: %+v", res.Data)
	}
	if res.Data[0].JSON["raw"] != `={{ $("Fetch").item.json.sku }}-{{ $json.id }}` {
		t.Fatalf("engine must not pre-resolve for opted-out nodes: %+v", res.Data[0].JSON)
	}
}

func TestStickyNoteLastDoesNotShadowResult(t *testing.T) {
	eng := NewWorkflowEngine()
	registerExpr(eng)
	eng.RegisterNodeExecutor("n8n-nodes-base.stickyNote", &emitter{})
	wf := expressionWorkflow(map[string]interface{}{})
	wf.Nodes = append(wf.Nodes, model.Node{Name: "Note", Type: "n8n-nodes-base.stickyNote"})
	res, err := eng.ExecuteWorkflow(wf, nil)
	if err != nil || res.Error != nil {
		t.Fatalf("execute: %v %v", err, res.Error)
	}
	if len(res.Data) != 2 {
		t.Fatalf("result should come from the connected chain, got %+v", res.Data)
	}
}

func TestSubNodesSkippedAndHandedToRoot(t *testing.T) {
	for _, ec := range allEngines() {
		t.Run(ec.name, func(t *testing.T) {
			eng := ec.make()
			root := &ctxCapture{}
			eng.RegisterNodeExecutor("trigger", &emitter{items: []model.DataItem{{JSON: map[string]interface{}{"chatInput": "hi"}}}})
			eng.RegisterNodeExecutor("agent", root)
			eng.RegisterNodeExecutor("model", &subNodeExec{})
			eng.RegisterNodeExecutor("tool", &subNodeExec{})
			wf := &model.Workflow{
				Nodes: []model.Node{
					{Name: "Trigger", Type: "trigger"},
					{Name: "Agent", Type: "agent"},
					{Name: "Model", Type: "model", Parameters: map[string]interface{}{"model": "gpt-x"},
						Credentials: map[string]model.Credential{"openAiApi": {Name: "k", Data: map[string]interface{}{"apiKey": "sk-test"}}}},
					{Name: "Orphan Tool", Type: "tool"},
					{Name: "Tool", Type: "tool"},
				},
				Connections: map[string]model.Connections{
					"Trigger": mainConn("Agent"),
					"Model":   {Other: map[string][][]model.Connection{"ai_languageModel": {{{Node: "Agent", Type: "ai_languageModel"}}}}},
					"Tool":    {Other: map[string][][]model.Connection{"ai_tool": {{{Node: "Agent", Type: "ai_tool"}}}}},
				},
			}
			res, err := eng.ExecuteWorkflowWithContext(context.Background(), wf, nil)
			if err != nil || res.Error != nil {
				t.Fatalf("execute: %v %v", err, res.Error)
			}
			if len(root.subNodes) != 2 || root.subNodes[0].Node.Name != "Model" || root.subNodes[1].ConnectionType != "ai_tool" {
				t.Fatalf("root should receive its sub-nodes: %+v", root.subNodes)
			}
			if root.subNodes[0].Node.Parameters["openAiApi_apiKey"] != "sk-test" || root.subNodes[0].Node.Parameters["model"] != "gpt-x" {
				t.Fatalf("sub-node params/credentials: %+v", root.subNodes[0].Node.Parameters)
			}
			if root.run == nil || root.run.ActiveNode != "Agent" || !root.run.HasRun("Trigger") {
				t.Fatalf("root should get the run context: %+v", root.run)
			}
			if len(res.Data) != 1 || res.Data[0].JSON["chatInput"] != "hi" {
				t.Fatalf("result: %+v", res.Data)
			}
		})
	}
}
