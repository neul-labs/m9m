package observability

// OTLP tracing for m9m, following the Neul tracing contract
// (api-neullabs-com/contracts/tracing.md):
//
//   - Off unless configured: no exporter is created and the global tracer
//     provider stays the otel no-op one unless OTEL_EXPORTER_OTLP_ENDPOINT
//     (or OTEL_EXPORTER_OTLP_TRACES_ENDPOINT) is set or TracingOptions.Trace
//     is true.
//   - Trace=true is shorthand for localhost:4317, gRPC, insecure, no auth
//     (i.e. `lmstore server --no-auth`).
//   - NEUL_OFFLINE=1 (decision #11) allows export only to loopback or private
//     endpoints (internal/offline), so air-gapped installs still trace to an
//     in-cluster LMStore but nothing leaves the network.
//   - OTEL_EXPORTER_OTLP_PROTOCOL picks gRPC (4317, the default) or
//     http/protobuf (4318) (decision #10).
//   - Spans follow the OTel GenAI semantic conventions.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/neul-labs/m9m/internal/offline"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// TracerName is the instrumentation scope used for all m9m spans.
const TracerName = "m9m"

// DefaultServiceName is the service.name used when OTEL_SERVICE_NAME is unset.
const DefaultServiceName = "m9m"

// DefaultTraceEndpoint is the endpoint used by --trace (lmstore server --no-auth).
const DefaultTraceEndpoint = "localhost:4317"

// DefaultTraceHTTPEndpoint is the --trace endpoint when
// OTEL_EXPORTER_OTLP_PROTOCOL selects http/protobuf.
const DefaultTraceHTTPEndpoint = "localhost:4318"

// TracingOptions configures SetupTracing.
type TracingOptions struct {
	// ServiceVersion is reported as service.version.
	ServiceVersion string
	// Profile is reported as neul.profile ("local", "cloud" or a self-hosted
	// profile name). Defaults to "local".
	Profile string
	// Org is reported as neul.org. Set only in cloud.
	Org string
	// Trace forces export to localhost:4317 (gRPC, insecure, no auth) when
	// no OTLP endpoint is configured in the environment.
	Trace bool
}

// exportPlan is the resolved export decision. Kept separate so tests can check
// the decision without opening connections.
type exportPlan struct {
	enabled  bool
	endpoint string // as configured; empty means "let the exporter read env"
	forced   bool   // Trace=true with no env endpoint: localhost, insecure, no auth
	protocol string // "grpc" or "http/protobuf"
	reason   string
}

func envEndpoint() string {
	if v := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"))
}

func envProtocol() string {
	p := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"))
	if p == "" {
		p = strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL"))
	}
	if strings.HasPrefix(p, "http") {
		return "http/protobuf"
	}
	return "grpc"
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func resolveExport(opts TracingOptions) exportPlan {
	ep := envEndpoint()
	plan := exportPlan{endpoint: ep, protocol: envProtocol()}
	switch {
	case ep != "":
	case opts.Trace:
		plan.endpoint = DefaultTraceEndpoint
		if plan.protocol == "http/protobuf" {
			plan.endpoint = DefaultTraceHTTPEndpoint
		}
		plan.forced = true
	default:
		plan.reason = "no OTLP endpoint configured"
		return plan
	}
	if offline.BlocksTelemetry(plan.endpoint) {
		plan.reason = "NEUL_OFFLINE=1 and the endpoint is not loopback or private"
		return plan
	}
	plan.enabled = true
	return plan
}

// isLoopbackEndpoint reports whether an OTLP endpoint (URL or host:port)
// points at the local machine.
func isLoopbackEndpoint(ep string) bool {
	host := ep
	if strings.Contains(ep, "://") {
		u, err := url.Parse(ep)
		if err != nil {
			return false
		}
		host = u.Hostname()
	} else if h, _, err := net.SplitHostPort(ep); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func serviceName() string {
	if v := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME")); v != "" {
		return v
	}
	return DefaultServiceName
}

// NewResource builds the resource m9m reports: service.name, service.version,
// neul.profile and (cloud only) neul.org, on top of OTEL_RESOURCE_ATTRIBUTES.
func NewResource(ctx context.Context, opts TracingOptions) (*resource.Resource, error) {
	profile := opts.Profile
	if profile == "" {
		profile = "local"
	}
	attrs := []attribute.KeyValue{
		attribute.String("service.name", serviceName()),
		attribute.String("neul.profile", profile),
	}
	if opts.ServiceVersion != "" {
		attrs = append(attrs, attribute.String("service.version", opts.ServiceVersion))
	}
	if opts.Org != "" {
		attrs = append(attrs, attribute.String("neul.org", opts.Org))
	}
	return resource.New(ctx,
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
		resource.WithAttributes(attrs...),
	)
}

// SetupTracing installs a global OTLP tracer provider when tracing is
// configured, and returns a shutdown func that flushes it. When tracing is not
// configured it changes nothing (the global provider stays a no-op), opens no
// connection and returns a no-op shutdown.
//
// Standard env vars are honoured: OTEL_EXPORTER_OTLP_ENDPOINT,
// OTEL_EXPORTER_OTLP_HEADERS (e.g. authorization=Bearer <ingest key>),
// OTEL_EXPORTER_OTLP_PROTOCOL (grpc default, http/protobuf), OTEL_SERVICE_NAME.
func SetupTracing(ctx context.Context, opts TracingOptions) (shutdown func(context.Context) error, err error) {
	noop := func(context.Context) error { return nil }
	plan := resolveExport(opts)
	if !plan.enabled {
		return noop, nil
	}

	var exporter sdktrace.SpanExporter
	if plan.protocol == "http/protobuf" {
		// The exporter reads the endpoint, headers and TLS settings from env.
		var hopts []otlptracehttp.Option
		if plan.forced {
			hopts = append(hopts,
				otlptracehttp.WithEndpoint(plan.endpoint),
				otlptracehttp.WithInsecure(),
				otlptracehttp.WithHeaders(map[string]string{}),
			)
		}
		exporter, err = otlptracehttp.New(ctx, hopts...)
	} else {
		var gopts []otlptracegrpc.Option
		if plan.forced {
			gopts = append(gopts,
				otlptracegrpc.WithEndpoint(plan.endpoint),
				otlptracegrpc.WithInsecure(),
				otlptracegrpc.WithHeaders(map[string]string{}),
			)
		}
		exporter, err = otlptracegrpc.New(ctx, gopts...)
	}
	if err != nil {
		return noop, fmt.Errorf("observability: create OTLP exporter: %w", err)
	}

	res, err := NewResource(ctx, opts)
	if err != nil {
		_ = exporter.Shutdown(ctx)
		return noop, fmt.Errorf("observability: build resource: %w", err)
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	return tp.Shutdown, nil
}

// Tracer returns the global m9m tracer. It is a no-op unless SetupTracing (or
// an embedder) installed a real provider.
func Tracer() trace.Tracer { return otel.Tracer(TracerName) }

// ContextWithTraceparent returns ctx carrying the remote span context from a
// W3C traceparent header value (e.g. an MCP request's _meta.traceparent), so
// spans started from it join the caller's trace. Invalid or empty values
// return ctx unchanged.
func ContextWithTraceparent(ctx context.Context, traceparent string) context.Context {
	traceparent = strings.TrimSpace(traceparent)
	if traceparent == "" {
		return ctx
	}
	carrier := propagation.MapCarrier{"traceparent": traceparent}
	return propagation.TraceContext{}.Extract(ctx, carrier)
}

// ---------------------------------------------------------------------------
// Execution id

type executionIDKey struct{}

// WithExecutionID records the execution id for the workflow run started from
// ctx. The engine uses it for m9m.execution.id and gen_ai.conversation.id;
// when absent, the engine generates one.
func WithExecutionID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, executionIDKey{}, id)
}

// ExecutionIDFromContext returns the execution id set by WithExecutionID.
func ExecutionIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(executionIDKey{}).(string)
	return id
}

// ---------------------------------------------------------------------------
// Workflow and node spans

// StartWorkflowRun starts a `workflow.run {name}` span.
func StartWorkflowRun(ctx context.Context, workflowID, workflowName, executionID string) (context.Context, trace.Span) {
	name := workflowName
	if name == "" {
		name = workflowID
	}
	return Tracer().Start(ctx, "workflow.run "+name,
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("m9m.workflow.id", workflowID),
			attribute.String("m9m.workflow.name", workflowName),
			attribute.String("m9m.execution.id", executionID),
			attribute.String("gen_ai.conversation.id", executionID),
		))
}

// StartNodeExecute starts a `node.execute {type}` span.
func StartNodeExecute(ctx context.Context, nodeName, nodeType string) (context.Context, trace.Span) {
	return Tracer().Start(ctx, "node.execute "+nodeType,
		trace.WithAttributes(
			attribute.String("m9m.node.name", nodeName),
			attribute.String("m9m.node.type", nodeType),
		))
}

// EndSpan records err (if any) and ends span.
func EndSpan(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetStatus(codes.Ok, "")
	}
	span.End()
}

// ---------------------------------------------------------------------------
// GenAI spans

// TraceContentEnabled reports whether prompt/completion content may be
// recorded on spans (M9M_TRACE_CONTENT=1). Off by default.
func TraceContentEnabled() bool { return truthy(os.Getenv("M9M_TRACE_CONTENT")) }

// StartChat starts a `chat {model}` span for one LLM call.
func StartChat(ctx context.Context, provider, requestModel string) (context.Context, trace.Span) {
	return Tracer().Start(ctx, "chat "+requestModel,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("gen_ai.operation.name", "chat"),
			attribute.String("gen_ai.provider.name", provider),
			attribute.String("gen_ai.request.model", requestModel),
		))
}

// StartInvokeAgent starts an `invoke_agent {name}` span.
func StartInvokeAgent(ctx context.Context, agentName, conversationID string) (context.Context, trace.Span) {
	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "invoke_agent"),
		attribute.String("gen_ai.agent.name", agentName),
	}
	if conversationID == "" {
		conversationID = ExecutionIDFromContext(ctx)
	}
	if conversationID != "" {
		attrs = append(attrs, attribute.String("gen_ai.conversation.id", conversationID))
	}
	return Tracer().Start(ctx, "invoke_agent "+agentName, trace.WithAttributes(attrs...))
}

// ChatUsage is what a chat response reports. Negative token counts mean
// "not reported" and are not recorded.
type ChatUsage struct {
	ResponseModel        string
	InputTokens          int64
	OutputTokens         int64
	CacheReadInputTokens int64
}

// RecordChatResponse sets the response attributes of a chat span.
func RecordChatResponse(span trace.Span, u ChatUsage) {
	if u.ResponseModel != "" {
		span.SetAttributes(attribute.String("gen_ai.response.model", u.ResponseModel))
	}
	if u.InputTokens >= 0 {
		span.SetAttributes(attribute.Int64("gen_ai.usage.input_tokens", u.InputTokens))
	}
	if u.OutputTokens >= 0 {
		span.SetAttributes(attribute.Int64("gen_ai.usage.output_tokens", u.OutputTokens))
	}
	if u.CacheReadInputTokens >= 0 {
		span.SetAttributes(attribute.Int64("gen_ai.usage.cache_read.input_tokens", u.CacheReadInputTokens))
	}
}

// RecordChatContent records the prompt and completion as
// gen_ai.input.messages / gen_ai.output.messages, only when
// M9M_TRACE_CONTENT=1.
func RecordChatContent(span trace.Span, prompt, completion string) {
	if !TraceContentEnabled() {
		return
	}
	in, _ := json.Marshal([]map[string]any{{"role": "user", "parts": []map[string]any{{"type": "text", "content": prompt}}}})
	out, _ := json.Marshal([]map[string]any{{"role": "assistant", "parts": []map[string]any{{"type": "text", "content": completion}}}})
	span.SetAttributes(
		attribute.String("gen_ai.input.messages", string(in)),
		attribute.String("gen_ai.output.messages", string(out)),
	)
}
