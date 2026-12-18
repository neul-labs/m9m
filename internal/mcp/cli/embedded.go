package cli

import (
	"context"
	"io"
	"log"
	"os"

	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/lmstore"
	"github.com/neul-labs/m9m/internal/mcp"
	"github.com/neul-labs/m9m/internal/mcp/tools"
	"github.com/neul-labs/m9m/internal/storage"
)

// EmbeddedOptions configures an MCP server hosted inside an HTTP server
// (the remote /mcp endpoint), one per tenant.
type EmbeddedOptions struct {
	Tools    string
	ReadOnly bool
	Version  string
	Logger   *log.Logger
	// Org is the tenant; it scopes traces_query and shows in auth_status.
	Org     string
	Subject string
	// APIURL is the public base URL reported by auth_status.
	APIURL string
}

// NewEmbedded builds an MCP server over an existing (already tenant-scoped)
// store and a shared engine. Plugin tools are omitted: writing plugins to
// a shared server's disk is not a per-tenant operation.
func NewEmbedded(store storage.WorkflowStorage, eng engine.WorkflowEngine, o EmbeddedOptions) *mcp.Server {
	logger := o.Logger
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	server := mcp.NewServer(
		mcp.WithName(ServerName),
		mcp.WithVersion(o.Version),
		mcp.WithLogger(logger),
		mcp.WithInstructions(instructions(&backend{remote: true, apiURL: o.APIURL})),
		mcp.WithCallContext(callContext),
	)
	_ = server.Initialize(eng, store, nil, nil)

	registry := tools.NewRegistry()
	registerCoreTools(registry, store, eng)
	tools.RegisterAuthTools(registry, func(ctx context.Context) tools.AuthStatus {
		return tools.AuthStatus{Profile: "remote", Kind: "oidc", Backend: "server", APIURL: o.APIURL,
			Org: o.Org, Subject: o.Subject, LoggedIn: true}
	})
	var client *lmstore.Client
	if u := os.Getenv("M9M_LMSTORE_URL"); u != "" {
		client = lmstore.New(u, os.Getenv("M9M_LMSTORE_API_KEY"), lmstore.WithOrg(o.Org))
	}
	tools.RegisterTraceTools(registry, client)
	registry.RegisterSelected(server, tools.Selection{Spec: o.Tools, ReadOnly: o.ReadOnly})
	tools.RegisterWorkflowResources(server, store)
	registerPrompts(server)
	return server
}

// registerCoreTools registers the tools every backend offers: nodes,
// actions, workflows (incl. n8n import), executions and debugging.
func registerCoreTools(registry *tools.Registry, store storage.WorkflowStorage, eng engine.WorkflowEngine) {
	tools.RegisterNodeTools(registry, tools.EngineNodeSource(eng))
	tools.RegisterActionTools(registry)
	tools.RegisterWorkflowTools(registry, store)
	registry.Register(tools.NewWorkflowImportTool(store, tools.EngineNodeSource(eng)))
	execManager := tools.RegisterExecutionTools(registry, eng, store)
	tools.RegisterDebugTools(registry, store, execManager)
}
