package monitoring

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel"
)

func TestTracingFromEnv(t *testing.T) {
	prev, propagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	defer otel.SetTracerProvider(prev)
	defer otel.SetTextMapPropagator(propagator)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	if manager, err := TracingFromEnv(); err != nil || manager != nil || prev != otel.GetTracerProvider() {
		t.Fatalf("unexpected tracing without endpoint: %v, %v", manager, err)
	}
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4317")
	t.Setenv("OTEL_SERVICE_NAME", "test-service")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_off")
	manager, err := TracingFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Shutdown(context.Background())
	_, span := CurrentTracing().StartWorkflowSpan(context.Background(), "1", "test")
	defer span.End()
	if span.IsRecording() || manager.config.ServiceName != "test-service" {
		t.Fatal("expected configured service and disabled sampling")
	}
}
