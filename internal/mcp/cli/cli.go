// Package cli implements `m9m mcp`: an MCP server over stdio that gives
// Claude Code, Codex and other MCP clients n8n-style workflow automation.
//
// It works fully locally by default (embedded engine, ~/.m9m/data), and
// follows the shared Neul profile resolution so that after `m9m login` /
// `m9m use cloud` the same tools target m9m-cloud through the REST API.
package cli

import (
	"context"
	"fmt"
	"github.com/neul-labs/m9m/internal/nodes/langchain"
	"github.com/neul-labs/m9m/internal/runs"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/neul-labs/m9m/internal/cloudauth"
	"github.com/neul-labs/m9m/internal/config"
	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/mcp"
	"github.com/neul-labs/m9m/internal/mcp/tools"
	"github.com/neul-labs/m9m/internal/mcp/transport"
	"github.com/neul-labs/m9m/internal/nodes"
	"github.com/neul-labs/m9m/internal/plugins"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/service"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/workspace"
)

// ServerName is the MCP serverInfo name.
const ServerName = "m9m"

// Options configures the MCP server.
type Options struct {
	// Profile overrides profile resolution (--profile).
	Profile string
	// Tools is "default", "all" or a comma-separated list (--tools).
	Tools string
	// ReadOnly hides tools that are not read-only (--read-only).
	ReadOnly bool
	// Trace exports OTLP traces to localhost:4317 (--trace).
	Trace bool

	// Local backend overrides.
	DataDir     string // default ~/.m9m/data
	DBPath      string // SQLite file; default {DataDir}/m9m.db
	PostgresURL string
	PluginDir   string // default {DataDir}/plugins
	// NoDaemon skips the running `m9m service` daemon's workspace store.
	NoDaemon bool

	// APIURL forces remote mode against an m9m REST API (--api-url); the
	// credential comes from M9M_API_KEY.
	APIURL string

	Version string
	Logger  *log.Logger
}

// Instance is a fully wired MCP server.
type Instance struct {
	Server  *mcp.Server
	Backend string // "local:<path>", "daemon-workspace:<name>", "remote:<url>"
	Profile string
	closers []func()
}

// Close releases storage and flushes telemetry.
func (i *Instance) Close() {
	for j := len(i.closers) - 1; j >= 0; j-- {
		i.closers[j]()
	}
}

// DefaultDataDir is the data directory shared with `m9m serve`.
func DefaultDataDir() string {
	if v := os.Getenv("M9M_DATA_DIR"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".m9m", "data")
	}
	return filepath.Join(home, ".m9m", "data")
}

// backend is the storage+engine pair the tools operate on.
type backend struct {
	store   storage.WorkflowStorage
	eng     engine.WorkflowEngine
	remote  bool
	label   string
	profile string
	kind    string
	org     string
	apiURL  string
	issuer  string
	// lmstoreURL and lmstoreKey come from the profile's lmstore:{url,
	// query_key} (decision #7).
	lmstoreURL string
	lmstoreKey string
}

func resolveBackend(ctx context.Context, opts Options, logger *log.Logger) (*backend, error) {
	// 1. Explicit --api-url (legacy cloud mode).
	if opts.APIURL != "" {
		key, err := config.SecretFromEnv("M9M_API_KEY")
		if err != nil {
			return nil, fmt.Errorf("failed to read the API key: %w", err)
		}
		client, err := NewRemoteClient(opts.APIURL, StaticToken(key))
		if err != nil {
			return nil, err
		}
		return &backend{store: client, eng: client, remote: true, label: "remote:" + opts.APIURL,
			profile: "api-url", kind: "apikey", apiURL: opts.APIURL}, nil
	}

	// 2. Shared Neul profile (contracts/profiles.md).
	res, err := cloudauth.Resolve(ctx, opts.Profile)
	if err != nil {
		return nil, fmt.Errorf("resolving profile: %w", err)
	}
	if !res.IsLocal() {
		client, err := NewRemoteClient(res.APIURL, TokenFunc(res.Token))
		if err != nil {
			return nil, err
		}
		return &backend{store: client, eng: client, remote: true, label: "remote:" + res.APIURL,
			profile: res.Profile, kind: res.Kind, org: res.Org, apiURL: res.APIURL, issuer: res.Issuer,
			lmstoreURL: res.LMStoreURL, lmstoreKey: res.LMStoreQueryKey}, nil
	}

	// 3. Local embedded engine.
	store, label, err := openLocalStore(opts, logger)
	if err != nil {
		return nil, err
	}
	eng := engine.NewEnhancedWorkflowEngine()
	nodes.RegisterAll(eng)
	langchain.SetWorkflowLoader(runs.WorkflowLoader(store))
	return &backend{store: store, eng: eng, label: label, profile: res.Profile, kind: res.Kind,
		lmstoreURL: res.LMStoreURL, lmstoreKey: res.LMStoreQueryKey}, nil
}

// openLocalStore picks the local database: explicit flags first, then the
// current workspace of a running `m9m service` daemon (so the CLI, daemon
// and MCP share state), then ~/.m9m/data/m9m.db, which `m9m serve` uses.
func openLocalStore(opts Options, logger *log.Logger) (storage.WorkflowStorage, string, error) {
	pgURL := opts.PostgresURL
	if pgURL == "" && opts.DBPath == "" {
		var err error
		if pgURL, err = config.SecretFromEnv("M9M_DB_POSTGRES_URL"); err != nil {
			return nil, "", fmt.Errorf("failed to read the PostgreSQL URL: %w", err)
		}
	}
	if pgURL != "" {
		store, err := storage.NewPostgresStorage(pgURL)
		if err != nil {
			return nil, "", fmt.Errorf("failed to connect to PostgreSQL: %w", err)
		}
		return store, "local:postgres", nil
	}

	path := opts.DBPath
	label := "local:"
	if path == "" && !opts.NoDaemon {
		if p, ws := daemonWorkspaceDB(); p != "" {
			path, label = p, "daemon-workspace:"+ws+":"
			logger.Printf("Using the running m9m daemon's workspace %q", ws)
		}
	}
	if path == "" {
		dataDir := opts.DataDir
		if dataDir == "" {
			dataDir = DefaultDataDir()
		}
		if err := os.MkdirAll(dataDir, 0700); err != nil {
			return nil, "", fmt.Errorf("failed to create data directory: %w", err)
		}
		path = filepath.Join(dataDir, "m9m.db")
	}
	store, err := storage.NewSQLiteStorage(sqliteDSN(path))
	if err != nil {
		return nil, "", fmt.Errorf("failed to open SQLite database %s: %w", path, err)
	}
	return store, label + path, nil
}

// sqliteDSN enables WAL and a busy timeout so `m9m serve` and `m9m mcp`
// can share one database file.
func sqliteDSN(path string) string {
	if strings.Contains(path, "?") || strings.HasPrefix(path, "file:") || path == ":memory:" {
		return path
	}
	return "file:" + path + "?_busy_timeout=5000&_journal_mode=WAL"
}

// daemonWorkspaceDB returns the SQLite path of the running daemon's current
// workspace, or "" when no daemon answers on its socket.
func daemonWorkspaceDB() (path, name string) {
	client := service.NewClient(&service.ClientConfig{ConnectTimeout: 300e6, RequestTimeout: 1e9})
	if !client.IsRunning() {
		return "", ""
	}
	status, err := client.Status()
	if err != nil {
		return "", ""
	}
	ws, _ := status["currentWorkspace"].(string)
	if ws == "" {
		return "", ""
	}
	mgr, err := workspace.NewManager()
	if err != nil {
		return "", ""
	}
	p, err := mgr.GetStoragePath(ws)
	if err != nil {
		return "", ""
	}
	return p, ws
}

// Build wires storage, engine and tools into an MCP server.
func Build(ctx context.Context, opts Options) (*Instance, error) {
	logger := opts.Logger
	if logger == nil {
		logger = log.New(os.Stderr, "[m9m-mcp] ", log.LstdFlags)
	}
	version := opts.Version
	if version == "" {
		version = "dev"
	}

	be, err := resolveBackend(ctx, opts, logger)
	if err != nil {
		return nil, err
	}
	inst := &Instance{Backend: be.label, Profile: be.profile}
	inst.closers = append(inst.closers, func() { _ = be.store.Close() })

	if shutdown := setupTracing(ctx, opts, be, version, logger); shutdown != nil {
		inst.closers = append(inst.closers, shutdown)
	}

	var credMgr *credentials.CredentialManager
	if !be.remote {
		// Like `m9m serve`: without N8N_ENCRYPTION_KEY, workflows that need
		// no stored credentials still run.
		credMgr, err = credentials.NewCredentialManagerWithStorage(be.store)
		if err != nil {
			logger.Printf("Note: the encrypted credential store is disabled: %v", err)
		}
		be.eng.SetCredentialManager(credMgr)
	}
	sched := scheduler.NewWorkflowScheduler(be.eng)

	server := mcp.NewServer(
		mcp.WithName(ServerName),
		mcp.WithVersion(version),
		mcp.WithLogger(logger),
		mcp.WithInstructions(instructions(be)),
		mcp.WithCallContext(callContext),
	)
	if err := server.Initialize(be.eng, be.store, sched, credMgr); err != nil {
		inst.Close()
		return nil, err
	}

	registry := tools.NewRegistry()
	registerCoreTools(registry, be.store, be.eng)
	if !be.remote {
		pluginPath := opts.PluginDir
		if pluginPath == "" {
			dataDir := opts.DataDir
			if dataDir == "" {
				dataDir = DefaultDataDir()
			}
			pluginPath = filepath.Join(dataDir, "plugins")
		}
		pluginRegistry := plugins.NewPluginRegistry()
		if err := os.MkdirAll(pluginPath, 0755); err == nil {
			if err := pluginRegistry.LoadPluginsFromDirectory(pluginPath); err != nil {
				logger.Printf("Warning: failed to load plugins: %v", err)
			}
			_ = pluginRegistry.RegisterWithEngine(be.eng)
		}
		tools.RegisterPluginTools(registry, pluginRegistry, pluginPath, be.eng)
	}
	tools.RegisterAuthTools(registry, authStatusFunc(opts, be))
	registerTraceTools(registry, opts, be)

	n := registry.RegisterSelected(server, tools.Selection{Spec: opts.Tools, ReadOnly: opts.ReadOnly})
	tools.RegisterWorkflowResources(server, be.store)
	registerPrompts(server)
	inst.Server = server

	logger.Printf("m9m mcp %s: backend=%s profile=%s tools=%d", version, be.label, be.profile, n)
	return inst, nil
}

func authStatusFunc(opts Options, be *backend) tools.AuthStatusFunc {
	return func(ctx context.Context) tools.AuthStatus {
		st := tools.AuthStatus{Profile: be.profile, Kind: be.kind, Backend: be.label, APIURL: be.apiURL, Issuer: be.issuer, Org: be.org}
		if be.kind == "apikey" {
			st.LoggedIn = true
			return st
		}
		if s, err := cloudauth.Status(opts.Profile); err == nil {
			st.LoggedIn = s.LoggedIn
			st.Subject = s.Sub
			if s.Org != "" {
				st.Org = s.Org
			}
			if s.ExpiresAt != nil {
				st.ExpiresAt = s.ExpiresAt.UTC().Format("2006-01-02T15:04:05Z")
			}
		}
		if !be.remote {
			st.Hint = "Local profile: no account needed. Run `m9m login` then `m9m use cloud` to target m9m-cloud."
		} else if !st.LoggedIn {
			st.Hint = "Not logged in: run `m9m login`, or set M9M_API_KEY."
		}
		return st
	}
}

func instructions(be *backend) string {
	where := "a local m9m engine (no account, no network)"
	if be.remote {
		where = "the m9m API at " + be.apiURL
	}
	return "m9m runs n8n-compatible workflow JSON. This server targets " + where + ". " +
		"Typical loop: node_search/node_get to find node types, workflow_validate then workflow_create, " +
		"execution_run (or execution_run_async + execution_wait), and execution_logs_get to debug failures. " +
		"Expressions use n8n syntax, e.g. {{ $json.field }}."
}

// Run serves MCP over stdin/stdout until EOF or a signal.
func Run(ctx context.Context, opts Options, in io.Reader, out io.Writer) error {
	inst, err := Build(ctx, opts)
	if err != nil {
		return err
	}
	defer inst.Close()

	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	err = inst.Server.Serve(ctx, transport.NewStdioTransport(in, out))
	if err == context.Canceled {
		return nil
	}
	return err
}
