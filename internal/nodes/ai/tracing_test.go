package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/neul-labs/m9m/internal/model"
)

func traceRecorder(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
	return rec
}

func redirectClient(server *httptest.Server) *http.Client {
	return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		req.URL.Scheme = "http"
		req.URL.Host = server.Listener.Addr().String()
		return http.DefaultTransport.RoundTrip(req)
	})}
}

func jsonServer(body map[string]interface{}) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}))
}

func chatAttrs(t *testing.T, rec *tracetest.SpanRecorder, name string, parent sdktrace.ReadOnlySpan) map[attribute.Key]attribute.Value {
	t.Helper()
	for _, s := range rec.Ended() {
		if s.Name() != name {
			continue
		}
		if s.Parent().SpanID() != parent.SpanContext().SpanID() {
			t.Errorf("%s is not a child of the node span", name)
		}
		m := map[attribute.Key]attribute.Value{}
		for _, kv := range s.Attributes() {
			m[kv.Key] = kv.Value
		}
		return m
	}
	t.Fatalf("no %q span", name)
	return nil
}

func runUnderParent(t *testing.T, rec *tracetest.SpanRecorder, fn func(ctx context.Context)) sdktrace.ReadOnlySpan {
	ctx, parent := otel.Tracer("test").Start(context.Background(), "node.execute test")
	fn(ctx)
	parent.End()
	for _, s := range rec.Ended() {
		if s.Name() == "node.execute test" {
			return s
		}
	}
	t.Fatal("no parent span")
	return nil
}

func TestTraceOpenAIChatSpan(t *testing.T) {
	t.Setenv("M9M_TRACE_CONTENT", "")
	rec := traceRecorder(t)
	server := jsonServer(map[string]interface{}{
		"model":   "gpt-4o-2024-08-06",
		"choices": []interface{}{map[string]interface{}{"message": map[string]interface{}{"content": "hi"}, "finish_reason": "stop"}},
		"usage":   map[string]interface{}{"prompt_tokens": 11, "completion_tokens": 7, "prompt_tokens_details": map[string]interface{}{"cached_tokens": 2}},
	})
	defer server.Close()
	node := NewOpenAINode()
	node.httpClient = redirectClient(server)

	parent := runUnderParent(t, rec, func(ctx context.Context) {
		_, err := node.ExecuteWithContext(ctx, []model.DataItem{{JSON: map[string]interface{}{}}},
			map[string]interface{}{"apiKey": "k", "model": "gpt-4o", "prompt": "secret prompt"})
		if err != nil {
			t.Fatal(err)
		}
	})
	a := chatAttrs(t, rec, "chat gpt-4o", parent)
	checks := map[attribute.Key]interface{}{
		"gen_ai.operation.name": "chat", "gen_ai.provider.name": "openai",
		"gen_ai.request.model": "gpt-4o", "gen_ai.response.model": "gpt-4o-2024-08-06",
		"gen_ai.usage.input_tokens": int64(11), "gen_ai.usage.output_tokens": int64(7),
		"gen_ai.usage.cache_read.input_tokens": int64(2),
	}
	for k, v := range checks {
		if a[k].AsInterface() != v {
			t.Errorf("%s = %v, want %v", k, a[k].AsInterface(), v)
		}
	}
	if _, ok := a["gen_ai.input.messages"]; ok {
		t.Error("prompt content recorded without M9M_TRACE_CONTENT=1")
	}
}

func TestTraceAnthropicChatSpan(t *testing.T) {
	t.Setenv("M9M_TRACE_CONTENT", "1")
	rec := traceRecorder(t)
	server := jsonServer(map[string]interface{}{
		"model":   "claude-sonnet-4-5-20250929",
		"content": []interface{}{map[string]interface{}{"type": "text", "text": "hello"}},
		"usage":   map[string]interface{}{"input_tokens": 5, "output_tokens": 9, "cache_read_input_tokens": 0},
	})
	defer server.Close()
	node := NewAnthropicNode()
	node.httpClient = redirectClient(server)

	parent := runUnderParent(t, rec, func(ctx context.Context) {
		_, err := node.ExecuteWithContext(ctx, []model.DataItem{{JSON: map[string]interface{}{}}},
			map[string]interface{}{"apiKey": "k", "model": "claude-sonnet-4-5", "prompt": "p"})
		if err != nil {
			t.Fatal(err)
		}
	})
	a := chatAttrs(t, rec, "chat claude-sonnet-4-5", parent)
	if a["gen_ai.provider.name"].AsString() != "anthropic" ||
		a["gen_ai.response.model"].AsString() != "claude-sonnet-4-5-20250929" ||
		a["gen_ai.usage.input_tokens"].AsInt64() != 5 || a["gen_ai.usage.output_tokens"].AsInt64() != 9 {
		t.Errorf("attrs = %v", a)
	}
	if _, ok := a["gen_ai.output.messages"]; !ok {
		t.Error("content not recorded with M9M_TRACE_CONTENT=1")
	}
}
