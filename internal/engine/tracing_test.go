package engine

import (
	"context"
	"errors"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/core"
	"github.com/neul-labs/m9m/internal/nodes/transform"
	"github.com/neul-labs/m9m/pkg/observability"
)

func installRecorder(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		otel.SetTracerProvider(prev)
		_ = tp.Shutdown(context.Background())
	})
	return rec
}

func spanAttrs(s sdktrace.ReadOnlySpan) map[attribute.Key]attribute.Value {
	m := map[attribute.Key]attribute.Value{}
	for _, kv := range s.Attributes() {
		m[kv.Key] = kv.Value
	}
	return m
}

func traceWorkflow() *model.Workflow {
	return &model.Workflow{
		ID:   "wf-1",
		Name: "Trace Demo",
		Nodes: []model.Node{
			{ID: "n1", Name: "Start", Type: "n8n-nodes-base.start"},
			{ID: "n2", Name: "Set", Type: "n8n-nodes-base.set", Parameters: map[string]interface{}{
				"assignments": []interface{}{map[string]interface{}{"name": "greeting", "value": "hi"}},
			}},
		},
		Connections: map[string]model.Connections{
			"Start": {Main: [][]model.Connection{{{Node: "Set", Type: "main", Index: 0}}}},
		},
	}
}

func assertRunTrace(t *testing.T, rec *tracetest.SpanRecorder, execID string) {
	t.Helper()
	spans := rec.Ended()
	byName := map[string]sdktrace.ReadOnlySpan{}
	for _, s := range spans {
		byName[s.Name()] = s
	}
	run, ok := byName["workflow.run Trace Demo"]
	if !ok {
		t.Fatalf("missing workflow.run span; got %d spans", len(spans))
	}
	ra := spanAttrs(run)
	if ra["m9m.workflow.id"].AsString() != "wf-1" {
		t.Errorf("m9m.workflow.id = %q", ra["m9m.workflow.id"].AsString())
	}
	gotExec := ra["m9m.execution.id"].AsString()
	if gotExec == "" || ra["gen_ai.conversation.id"].AsString() != gotExec {
		t.Errorf("execution id %q / conversation id %q", gotExec, ra["gen_ai.conversation.id"].AsString())
	}
	if execID != "" && gotExec != execID {
		t.Errorf("execution id = %q, want %q", gotExec, execID)
	}
	for _, want := range []struct{ span, name, typ string }{
		{"node.execute n8n-nodes-base.start", "Start", "n8n-nodes-base.start"},
		{"node.execute n8n-nodes-base.set", "Set", "n8n-nodes-base.set"},
	} {
		s, ok := byName[want.span]
		if !ok {
			t.Fatalf("missing span %q", want.span)
		}
		if s.Parent().SpanID() != run.SpanContext().SpanID() || s.SpanContext().TraceID() != run.SpanContext().TraceID() {
			t.Errorf("%s is not a child of the run span", want.span)
		}
		a := spanAttrs(s)
		if a["m9m.node.name"].AsString() != want.name || a["m9m.node.type"].AsString() != want.typ {
			t.Errorf("%s attrs = %v", want.span, a)
		}
		if s.Status().Code != codes.Ok {
			t.Errorf("%s status = %v", want.span, s.Status())
		}
	}
}

func TestTraceWorkflowRunSpans(t *testing.T) {
	setupTestEnv(t)
	rec := installRecorder(t)

	eng := NewWorkflowEngine()
	eng.RegisterNodeExecutor("n8n-nodes-base.start", core.NewStartNode())
	eng.RegisterNodeExecutor("n8n-nodes-base.set", transform.NewSetNode())

	ctx := observability.WithExecutionID(context.Background(), "exec-42")
	res, err := ExecuteWorkflowWithContext(ctx, eng, traceWorkflow(), []model.DataItem{{JSON: map[string]interface{}{}}})
	if err := ResolveExecutionError(res, err); err != nil {
		t.Fatalf("execute: %v", err)
	}
	assertRunTrace(t, rec, "exec-42")
}

func TestTraceReliableEngineSpans(t *testing.T) {
	setupTestEnv(t)
	rec := installRecorder(t)

	eng := NewReliableWorkflowEngine(DefaultReliableEngineConfig())
	eng.RegisterNodeExecutor("n8n-nodes-base.start", core.NewStartNode())
	eng.RegisterNodeExecutor("n8n-nodes-base.set", transform.NewSetNode())

	res, err := eng.ExecuteWorkflow(traceWorkflow(), []model.DataItem{{JSON: map[string]interface{}{}}})
	if err := ResolveExecutionError(res, err); err != nil {
		t.Fatalf("execute: %v", err)
	}
	assertRunTrace(t, rec, "") // generated execution id
}

type failingExecutor struct{ mockNodeExecutor }

func (failingExecutor) Execute([]model.DataItem, map[string]interface{}) ([]model.DataItem, error) {
	return nil, errors.New("boom")
}

func TestTraceNodeErrorRecorded(t *testing.T) {
	setupTestEnv(t)
	rec := installRecorder(t)

	eng := NewWorkflowEngine()
	eng.RegisterNodeExecutor("test.fail", &failingExecutor{mockNodeExecutor{description: base.NodeDescription{Name: "Fail"}}})
	wf := &model.Workflow{ID: "wf-2", Name: "Failing", Nodes: []model.Node{{Name: "F", Type: "test.fail"}}}
	res, err := eng.ExecuteWorkflow(wf, nil)
	if ResolveExecutionError(res, err) == nil {
		t.Fatal("expected failure")
	}
	var nodeSpan, runSpan sdktrace.ReadOnlySpan
	for _, s := range rec.Ended() {
		switch s.Name() {
		case "node.execute test.fail":
			nodeSpan = s
		case "workflow.run Failing":
			runSpan = s
		}
	}
	if nodeSpan == nil || runSpan == nil {
		t.Fatal("missing spans")
	}
	if nodeSpan.Status().Code != codes.Error || len(nodeSpan.Events()) == 0 {
		t.Errorf("node span should record the error: %v", nodeSpan.Status())
	}
	if runSpan.Status().Code != codes.Error {
		t.Errorf("run span status = %v", runSpan.Status())
	}
}
