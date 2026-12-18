package cli

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/neul-labs/m9m/internal/lmstore"
	"github.com/neul-labs/m9m/internal/mcp/tools"
	"github.com/neul-labs/m9m/pkg/observability"
)

// setupTracing starts OTLP export when OTEL_EXPORTER_OTLP_ENDPOINT is set or
// --trace was given (contracts/tracing.md); otherwise it does nothing. It
// returns a flush function or nil.
func setupTracing(ctx context.Context, opts Options, be *backend, version string, logger *log.Logger) func() {
	shutdown, err := observability.SetupTracing(ctx, observability.TracingOptions{
		ServiceVersion: version,
		Profile:        be.profile,
		Org:            be.org,
		Trace:          opts.Trace,
	})
	if err != nil {
		logger.Printf("Warning: tracing disabled: %v", err)
		return nil
	}
	if opts.Trace {
		logger.Printf("Tracing to localhost:4317 (start LMStore with `lmstore server --no-auth`)")
	}
	return func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdown(c)
	}
}

// lmstoreURL is where traces_query sends LMQL: M9M_LMSTORE_URL, or the
// local LMStore's default query API when --trace is on.
func lmstoreURL(opts Options) string {
	if u := os.Getenv("M9M_LMSTORE_URL"); u != "" {
		return u
	}
	if opts.Trace {
		return "http://localhost:8080"
	}
	return ""
}

// registerTraceTools registers traces_query, scoped to service.name=m9m and,
// in cloud, the caller's org.
func registerTraceTools(registry *tools.Registry, opts Options, be *backend) {
	var client *lmstore.Client
	if u := lmstoreURL(opts); u != "" {
		client = lmstore.New(u, os.Getenv("M9M_LMSTORE_API_KEY"), lmstore.WithOrg(be.org))
	}
	tools.RegisterTraceTools(registry, client)
}

// callContext joins the MCP client's trace when it sends _meta.traceparent,
// so Claude Code's own spans and m9m's share one trace in LMStore.
func callContext(ctx context.Context, meta map[string]interface{}) context.Context {
	if tp, ok := meta["traceparent"].(string); ok && tp != "" {
		return observability.ContextWithTraceparent(ctx, tp)
	}
	return ctx
}
