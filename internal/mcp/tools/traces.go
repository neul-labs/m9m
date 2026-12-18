package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/neul-labs/m9m/internal/lmstore"
	"github.com/neul-labs/m9m/internal/mcp"
)

const (
	tracesDefaultLimit = 100
	tracesMaxLimit     = 1000
)

// tracesNotConfigured explains how to point m9m at LMStore.
const tracesNotConfigured = `Trace querying is not configured: no LMStore query URL is set.

To trace locally:
  1. Start LMStore without auth:   lmstore server --no-auth
  2. Export m9m spans to it:       m9m mcp --trace   (OTLP to localhost:4317)
  3. Point queries at its API:     M9M_LMSTORE_URL=http://localhost:8080

In cloud, M9M_LMSTORE_URL and the API key come from your m9m profile (m9m login).`

// TracesQueryTool runs read-only LMQL queries against LMStore, scoped to
// service.name = "m9m" and the caller's org.
type TracesQueryTool struct {
	*BaseTool
	client *lmstore.Client
}

// NewTracesQueryTool creates the traces_query tool. client may be nil when
// LMStore is not configured; the tool then explains how to configure it.
func NewTracesQueryTool(client *lmstore.Client) *TracesQueryTool {
	return &TracesQueryTool{
		BaseTool: NewBaseTool(
			"traces_query",
			"Query m9m traces in LMStore with LMQL (read-only). Results are limited to m9m spans (service.name = \"m9m\") in your org. "+
				"Spans: workflow.run {name} (m9m.workflow.id, m9m.execution.id), node.execute {type} (m9m.node.name, m9m.node.type), "+
				"chat {model} (gen_ai.request.model, gen_ai.usage.input_tokens, gen_ai.usage.output_tokens). "+
				"Example: from spans() | where span.attributes.gen_ai.operation.name = \"chat\" | summarize calls = count(), "+
				"input_tokens = sum(span.attributes.gen_ai.usage.input_tokens) by span.attributes.gen_ai.request.model. "+
				"Use `from spans()` or `from traces()`; SQL is not supported.",
			ObjectSchema(map[string]interface{}{
				"query": StringProp("LMQL query, e.g. from spans() | where span.status matches \"^error\" | select span.name, span.attributes.m9m.execution.id"),
				"limit": IntPropWithDefault(fmt.Sprintf("Maximum rows to return (max %d)", tracesMaxLimit), tracesDefaultLimit),
			}, []string{"query"}),
		),
		client: client,
	}
}

// Execute runs the query.
func (t *TracesQueryTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	if t.client == nil {
		return mcp.ErrorContent(tracesNotConfigured), nil
	}
	query := strings.TrimSpace(GetString(args, "query"))
	if query == "" {
		return mcp.ErrorContent("query is required (an LMQL pipeline such as `from spans() | limit 10`)"), nil
	}
	limit := GetIntOr(args, "limit", tracesDefaultLimit)
	if limit <= 0 {
		limit = tracesDefaultLimit
	}
	if limit > tracesMaxLimit {
		limit = tracesMaxLimit
	}

	res, err := t.client.QueryLimit(ctx, query, limit)
	if err != nil {
		if errors.Is(err, lmstore.ErrUnscopable) {
			return mcp.ErrorContent(err.Error()), nil
		}
		return mcp.ErrorContent(fmt.Sprintf("traces_query failed: %v", err)), nil
	}
	return mcp.SuccessJSON(res), nil
}

// RegisterTraceTools registers traces_query. Pass a nil client when
// M9M_LMSTORE_URL is not configured.
func RegisterTraceTools(r *Registry, client *lmstore.Client) {
	r.Register(NewTracesQueryTool(client))
}
