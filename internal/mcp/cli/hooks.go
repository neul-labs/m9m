package cli

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/neul-labs/m9m/internal/lmstore"
	"github.com/neul-labs/m9m/internal/mcp/tools"
	"github.com/neul-labs/m9m/internal/offline"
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

// lmstoreQuery is where traces_query sends LMQL, and with which key:
// M9M_LMSTORE_URL / M9M_LMSTORE_API_KEY, else the profile's
// lmstore:{url, query_key} (decision #7), else the local LMStore's default
// query API when --trace is on. Under NEUL_OFFLINE a *.neullabs.com URL is
// dropped (decision #11).
func lmstoreQuery(opts Options, be *backend) (url, key string) {
	switch {
	case os.Getenv("M9M_LMSTORE_URL") != "":
		url, key = os.Getenv("M9M_LMSTORE_URL"), os.Getenv("M9M_LMSTORE_API_KEY")
	case be != nil && be.lmstoreURL != "":
		url, key = be.lmstoreURL, be.lmstoreKey
		if k := os.Getenv("M9M_LMSTORE_API_KEY"); k != "" {
			key = k
		}
	case opts.Trace:
		url, key = "http://localhost:8080", os.Getenv("M9M_LMSTORE_API_KEY")
	}
	if offline.BlocksCall(url) {
		return "", ""
	}
	return url, key
}

// registerTraceTools registers traces_query, scoped to service.name=m9m and,
// in cloud, the caller's org.
func registerTraceTools(registry *tools.Registry, opts Options, be *backend) {
	var client *lmstore.Client
	if u, key := lmstoreQuery(opts, be); u != "" {
		client = lmstore.New(u, key, lmstore.WithOrg(be.org))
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
