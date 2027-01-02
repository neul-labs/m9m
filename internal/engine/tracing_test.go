package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestWorkflowSpans(t *testing.T) {
	prev := otel.GetTracerProvider()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	defer otel.SetTracerProvider(prev)
	defer provider.Shutdown(context.Background())

	for _, eng := range []interface {
		RegisterNodeExecutor(string, base.NodeExecutor)
		ExecuteWorkflow(*model.Workflow, []model.DataItem) (*ExecutionResult, error)
	}{NewWorkflowEngine(), NewReliableWorkflowEngine(nil)} {
		recorder.Reset()
		eng.RegisterNodeExecutor("source", &mockNodeExecutor{})
		eng.RegisterNodeExecutor("n8n-nodes-base.openAi", &mockNodeExecutor{})
		wf := &model.Workflow{ID: "test", Name: "example",
			Nodes:       []model.Node{{ID: "1", Name: "input", Type: "source"}, {ID: "2", Name: "chat", Type: "n8n-nodes-base.openAi"}},
			Connections: map[string]model.Connections{"input": {Main: [][]model.Connection{{{Node: "chat", Type: "main"}}}}}}
		result, err := eng.ExecuteWorkflow(wf, []model.DataItem{{JSON: map[string]interface{}{
			"prompt": "private-input", "response": "private-output", "model": "test-model",
			"usage": map[string]interface{}{"prompt_tokens": float64(7), "completion_tokens": float64(3)},
		}}})
		if err != nil || result.Error != nil {
			t.Fatalf("execution: %v, %v", result, err)
		}
		spans := recorder.Ended()
		if len(spans) != 3 {
			t.Fatalf("got %d spans, want workflow and two nodes", len(spans))
		}
		root := spans[2]
		if root.Name() != "workflow.example" {
			t.Fatal(root.Name())
		}
		for _, span := range spans[:2] {
			if span.Parent().SpanID() != root.SpanContext().SpanID() {
				t.Fatalf("wrong parent for %s", span.Name())
			}
			if strings.Contains(fmt.Sprint(span.Attributes()), "private-") {
				t.Fatal("data leaked to span")
			}
		}
		attrs := map[string]interface{}{}
		for _, a := range spans[1].Attributes() {
			attrs[string(a.Key)] = a.Value.AsInterface()
		}
		for k, want := range map[string]interface{}{"gen_ai.provider.name": "openai", "gen_ai.operation.name": "chat", "gen_ai.request.model": "test-model", "gen_ai.usage.input_tokens": int64(7), "gen_ai.usage.output_tokens": int64(3)} {
			if attrs[k] != want {
				t.Errorf("%s = %v, want %v", k, attrs[k], want)
			}
		}
	}
}

func TestAnthropicSpanUsageAndError(t *testing.T) {
	prev := otel.GetTracerProvider()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	defer otel.SetTracerProvider(prev)
	defer provider.Shutdown(context.Background())
	node := &model.Node{Type: "@n8n/n8n-nodes-langchain.anthropic", Name: "chat"}
	item := model.DataItem{JSON: map[string]interface{}{"usage": map[string]interface{}{"input_tokens": float64(4), "output_tokens": float64(1)}}}
	_, _ = traceNode(context.Background(), node, func(context.Context) ([]model.DataItem, error) {
		return []model.DataItem{item, item}, fmt.Errorf("sensitive payload")
	})
	span := recorder.Ended()[0]
	if span.Status().Code != codes.Error || strings.Contains(span.Status().Description, "sensitive") {
		t.Fatal(span.Status())
	}
	attrs := map[string]interface{}{}
	for _, a := range span.Attributes() {
		attrs[string(a.Key)] = a.Value.AsInterface()
	}
	if attrs["gen_ai.provider.name"] != "anthropic" || attrs["gen_ai.usage.input_tokens"] != int64(8) || attrs["gen_ai.usage.output_tokens"] != int64(2) || attrs["node.item_count"] != int64(2) {
		t.Fatal(attrs)
	}
}
