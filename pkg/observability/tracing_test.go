package observability

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func clearOTLPEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
		"OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL",
		"OTEL_SERVICE_NAME", "OTEL_RESOURCE_ATTRIBUTES", "NEUL_OFFLINE", "M9M_TRACE_CONTENT",
	} {
		t.Setenv(k, "")
	}
}

func TestTraceDisabledByDefault(t *testing.T) {
	clearOTLPEnv(t)
	if p := resolveExport(TracingOptions{}); p.enabled {
		t.Fatalf("export enabled with no env: %+v", p)
	}
	before := otel.GetTracerProvider()
	shutdown, err := SetupTracing(context.Background(), TracingOptions{ServiceVersion: "1.0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if otel.GetTracerProvider() != before {
		t.Fatal("SetupTracing replaced the global provider while disabled")
	}
	if _, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider); ok {
		t.Fatal("global provider is an SDK provider while disabled")
	}
	_, span := Tracer().Start(context.Background(), "x")
	if span.IsRecording() {
		t.Fatal("span records while tracing is disabled")
	}
	span.End()
}

func TestTraceResolveExport(t *testing.T) {
	cases := []struct {
		name, endpoint, offline string
		trace, enabled, forced  bool
		wantEndpoint            string
	}{
		{name: "trace flag", trace: true, enabled: true, forced: true, wantEndpoint: "localhost:4317"},
		{name: "env endpoint", endpoint: "https://lmstore.example.com:4317", enabled: true, wantEndpoint: "https://lmstore.example.com:4317"},
		{name: "env wins over trace", endpoint: "http://collector:4317", trace: true, enabled: true, wantEndpoint: "http://collector:4317"},
		{name: "offline blocks neullabs.com", endpoint: "https://otlp.neullabs.com", offline: "1"},
		{name: "offline allows in-cluster lmstore", endpoint: "http://lmstore:4317", offline: "1", enabled: true, wantEndpoint: "http://lmstore:4317"},
		{name: "offline allows loopback", endpoint: "http://127.0.0.1:4317", offline: "1", enabled: true, wantEndpoint: "http://127.0.0.1:4317"},
		{name: "offline allows trace flag", trace: true, offline: "1", enabled: true, forced: true, wantEndpoint: "localhost:4317"},
		{name: "offline allows private ip", endpoint: "http://10.1.2.3:4318", offline: "1", enabled: true, wantEndpoint: "http://10.1.2.3:4318"},
		{name: "offline blocks public collector", endpoint: "https://collector.example.com:4317", offline: "1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearOTLPEnv(t)
			t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", c.endpoint)
			t.Setenv("NEUL_OFFLINE", c.offline)
			p := resolveExport(TracingOptions{Trace: c.trace})
			if p.enabled != c.enabled || p.forced != c.forced {
				t.Fatalf("plan = %+v", p)
			}
			if c.enabled && p.endpoint != c.wantEndpoint {
				t.Fatalf("endpoint = %q", p.endpoint)
			}
		})
	}
}

func TestTraceLoopback(t *testing.T) {
	for ep, want := range map[string]bool{
		"localhost:4317":           true,
		"http://localhost:4318":    true,
		"127.0.0.1:4317":           true,
		"[::1]:4317":               true,
		"https://[::1]:4318/v1":    true,
		"lmstore.neullabs.com:443": false,
		"https://10.0.0.1:4317":    false,
	} {
		if got := isLoopbackEndpoint(ep); got != want {
			t.Errorf("isLoopbackEndpoint(%q) = %v", ep, got)
		}
	}
}

func TestTraceResourceAttributes(t *testing.T) {
	clearOTLPEnv(t)
	res, err := NewResource(context.Background(), TracingOptions{ServiceVersion: "2.1.0", Profile: "cloud", Org: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[attribute.Key]string{}
	for _, kv := range res.Attributes() {
		got[kv.Key] = kv.Value.Emit()
	}
	want := map[attribute.Key]string{
		"service.name": "m9m", "service.version": "2.1.0", "neul.profile": "cloud", "neul.org": "acme",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}

	t.Setenv("OTEL_SERVICE_NAME", "m9m-worker")
	res, _ = NewResource(context.Background(), TracingOptions{})
	for _, kv := range res.Attributes() {
		switch kv.Key {
		case "service.name":
			if kv.Value.AsString() != "m9m-worker" {
				t.Errorf("service.name = %q", kv.Value.AsString())
			}
		case "neul.profile":
			if kv.Value.AsString() != "local" {
				t.Errorf("neul.profile = %q", kv.Value.AsString())
			}
		case "neul.org":
			t.Errorf("neul.org must be absent outside cloud")
		}
	}
}

func TestTraceContextWithTraceparent(t *testing.T) {
	ctx := ContextWithTraceparent(context.Background(), "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() || !sc.IsRemote() || sc.TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("span context = %+v", sc)
	}

	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	_, span := tp.Tracer(TracerName).Start(ctx, "child")
	span.End()
	s := rec.Ended()[0]
	if s.SpanContext().TraceID() != sc.TraceID() || s.Parent().SpanID() != sc.SpanID() {
		t.Fatal("span did not join the remote trace")
	}

	if got := ContextWithTraceparent(context.Background(), "garbage"); trace.SpanContextFromContext(got).IsValid() {
		t.Fatal("invalid traceparent produced a span context")
	}
}

func TestTraceChatSpanContentGated(t *testing.T) {
	clearOTLPEnv(t)
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTracerProvider(prev) })

	run := func() map[attribute.Key]attribute.Value {
		_, span := StartChat(context.Background(), "openai", "gpt-4o")
		RecordChatResponse(span, ChatUsage{ResponseModel: "gpt-4o-2024", InputTokens: 3, OutputTokens: 4, CacheReadInputTokens: -1})
		RecordChatContent(span, "hello", "world")
		EndSpan(span, nil)
		ended := rec.Ended()
		m := map[attribute.Key]attribute.Value{}
		for _, kv := range ended[len(ended)-1].Attributes() {
			m[kv.Key] = kv.Value
		}
		return m
	}
	a := run()
	if a["gen_ai.operation.name"].AsString() != "chat" || a["gen_ai.provider.name"].AsString() != "openai" ||
		a["gen_ai.request.model"].AsString() != "gpt-4o" || a["gen_ai.response.model"].AsString() != "gpt-4o-2024" ||
		a["gen_ai.usage.input_tokens"].AsInt64() != 3 || a["gen_ai.usage.output_tokens"].AsInt64() != 4 {
		t.Errorf("chat attrs = %v", a)
	}
	if _, ok := a["gen_ai.usage.cache_read.input_tokens"]; ok {
		t.Error("unreported cache tokens recorded")
	}
	if _, ok := a["gen_ai.input.messages"]; ok {
		t.Error("content recorded without M9M_TRACE_CONTENT")
	}
	t.Setenv("M9M_TRACE_CONTENT", "1")
	if _, ok := run()["gen_ai.input.messages"]; !ok {
		t.Error("content not recorded with M9M_TRACE_CONTENT=1")
	}
}
