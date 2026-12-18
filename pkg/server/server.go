// Package server embeds a complete m9m HTTP server: the REST API under
// /api/v1, the remote MCP endpoint at /mcp (streamable HTTP), and health
// checks, behind Neul OIDC (JWKS) authentication with per-org tenancy.
//
// It is the embedding surface m9m-cloud's worker uses to serve tenants
// (ADR 0002: m9m-cloud imports only pkg/...). Self-hosters get the same
// behaviour from `m9m serve`.
//
// Why this is stable enough to export: the surface is a Config struct, a
// constructor, an http.Handler and Close. Routes follow the documented REST
// API and the MCP contract; internals stay in internal/.
//
// This package commits to semver.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gorilla/mux"

	"github.com/neul-labs/m9m/internal/api"
	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/mcp"
	mcpcli "github.com/neul-labs/m9m/internal/mcp/cli"
	"github.com/neul-labs/m9m/internal/mcp/transport"
	"github.com/neul-labs/m9m/internal/nodes"
	"github.com/neul-labs/m9m/internal/queue"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// OIDCConfig points the server at a Neul (or enterprise) identity provider.
type OIDCConfig struct {
	// Issuer is the token issuer, e.g. https://api.neullabs.com.
	Issuer string
	// Audience the tokens must carry; default "m9m-cloud".
	Audience string
	// TenantClaim names the claim holding the tenant; default "org".
	TenantClaim string
	// JWKSURL overrides discovery.
	JWKSURL string
}

// IntrospectionConfig enables Neul org API keys (nk_…), verified at the
// issuer's POST /v1/keys/introspect with this product's introspection token
// (decision #1). Active answers are cached for at most 60 seconds.
type IntrospectionConfig struct {
	// URL defaults to {OIDC.Issuer}/v1/keys/introspect.
	URL string
	// Token is the product's introspection token (NEUL_INTROSPECT_TOKEN).
	Token string
}

// Config configures a Server.
type Config struct {
	// Storage: PostgresURL, else SQLite at DBPath, else {DataDir}/m9m.db.
	DataDir     string
	DBPath      string
	PostgresURL string

	// OIDC enables bearer-token authentication. Required unless Insecure.
	OIDC *OIDCConfig
	// Introspection, when set, also accepts nk_ org API keys.
	Introspection *IntrospectionConfig
	// APIKeysFile names a file of "name:sha256hex[:role]" lines (the Helm
	// auth.apiKeys.existingSecret, decision #12). Keys authenticate in the
	// default tenant, so a RequireTenant worker rejects them.
	APIKeysFile string
	// RequireTenant binds the server to one org (a per-tenant worker);
	// tokens for other orgs get 403.
	RequireTenant string
	// Insecure serves without authentication (all requests use the default
	// tenant). Only for tests and loopback development.
	Insecure bool

	// PublicURL is the externally visible base URL, e.g.
	// https://m9m-cloud.neullabs.com. It is used for OAuth protected
	// resource metadata and reported by the auth_status MCP tool.
	PublicURL string
	// MCPTools selects the MCP tool set ("default", "all" or a list).
	MCPTools string
	// AllowedOrigins lists browser origins allowed to call /mcp.
	AllowedOrigins []string
	// Workers is the async job worker count (default 2).
	Workers int

	Version string
	Logger  *log.Logger
}

// Server is an embeddable m9m HTTP server.
type Server struct {
	cfg     Config
	store   storage.WorkflowStorage
	eng     engine.WorkflowEngine
	handler http.Handler
	closers []func()

	mu   sync.Mutex
	mcps map[string]*mcp.Server
}

// New opens storage, builds the engine with every built-in node, and wires
// the REST API and MCP endpoint behind authentication.
func New(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.OIDC == nil && !cfg.Insecure {
		return nil, errors.New("server: OIDC configuration is required (or set Insecure for development)")
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(io.Discard, "", 0)
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 2
	}
	s := &Server{cfg: cfg, mcps: map[string]*mcp.Server{}}

	store, err := openStore(cfg)
	if err != nil {
		return nil, err
	}
	s.store = store
	s.closers = append(s.closers, func() { _ = store.Close() })

	eng := engine.NewEnhancedWorkflowEngine()
	nodes.RegisterAll(eng)
	// Node credentials resolve against the running tenant's stored
	// credentials; the encrypted process-wide store is optional.
	credMgr, err := credentials.NewCredentialManagerWithStorage(store)
	if err != nil {
		cfg.Logger.Printf("encrypted credential store disabled: %v", err)
	}
	eng.SetCredentialManager(credMgr)
	s.eng = eng

	sched := scheduler.NewWorkflowScheduler(eng)
	jobQueue := queue.NewMemoryJobQueue(1000)
	pool := queue.NewWorkerPool(jobQueue, eng, cfg.Workers)
	pool.Start()
	s.closers = append(s.closers, func() { pool.Stop(); _ = jobQueue.Close() })

	apiServer := api.NewAPIServerWithConfig(eng, sched, store, &api.APIServerConfig{MaxPaginationLimit: 100})
	apiServer.SetJobQueue(jobQueue)
	_ = sched.Start()
	s.closers = append(s.closers, func() { _ = sched.Stop() })
	stopBackground := apiServer.EnableBackground(ctx, api.BackgroundOptions{Pool: pool, Credentials: credMgr, Logger: cfg.Logger})
	s.closers = append(s.closers, stopBackground)

	opts := api.AuthOptions{RequireTenant: cfg.RequireTenant}
	if cfg.PublicURL != "" {
		opts.ResourceMetadataURL = strings.TrimRight(cfg.PublicURL, "/") + "/.well-known/oauth-protected-resource"
	}
	if cfg.OIDC != nil {
		v, err := auth.NewOIDCVerifier(auth.OIDCConfig{
			Issuer:      cfg.OIDC.Issuer,
			Audience:    cfg.OIDC.Audience,
			TenantClaim: cfg.OIDC.TenantClaim,
			JWKSURL:     cfg.OIDC.JWKSURL,
		})
		if err != nil {
			s.Close()
			return nil, fmt.Errorf("server: %w", err)
		}
		opts.OIDC = v
	}
	if cfg.Introspection != nil {
		ic := auth.IntrospectionConfig{URL: cfg.Introspection.URL, Token: cfg.Introspection.Token}
		if cfg.OIDC != nil {
			ic.Issuer, ic.Audience = cfg.OIDC.Issuer, cfg.OIDC.Audience
		}
		ki, err := auth.NewKeyIntrospector(ic)
		if err != nil {
			s.Close()
			return nil, fmt.Errorf("server: %w", err)
		}
		opts.Introspector = ki
	}
	if cfg.APIKeysFile != "" {
		keys, err := auth.LoadStaticKeys(cfg.APIKeysFile)
		if err != nil {
			s.Close()
			return nil, fmt.Errorf("server: %w", err)
		}
		opts.StaticKeys = keys
	}

	s.handler = api.NewHandler(apiServer, nil, opts, routes{s})
	return s, nil
}

func openStore(cfg Config) (storage.WorkflowStorage, error) {
	if cfg.PostgresURL != "" {
		return storage.NewPostgresStorage(cfg.PostgresURL)
	}
	path := cfg.DBPath
	if path == "" {
		dir := cfg.DataDir
		if dir == "" {
			return nil, errors.New("server: set DataDir, DBPath or PostgresURL")
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		path = filepath.Join(dir, "m9m.db")
	}
	return storage.NewSQLiteStorage("file:" + path + "?_busy_timeout=5000&_journal_mode=WAL")
}

// Handler returns the HTTP handler: /api/v1/..., /mcp, /health, /ready and
// /.well-known/oauth-protected-resource.
func (s *Server) Handler() http.Handler { return s.handler }

// Close stops workers and closes storage.
func (s *Server) Close() error {
	for i := len(s.closers) - 1; i >= 0; i-- {
		s.closers[i]()
	}
	s.closers = nil
	return nil
}

// routes registers the extra (non-REST) routes on the API router.
type routes struct{ s *Server }

func (r routes) RegisterRoutes(router *mux.Router) {
	router.Handle(api.MCPPath, transport.NewHTTPHandler(r.s.mcpFor, transport.HTTPOptions{AllowedOrigins: r.s.cfg.AllowedOrigins}))
	router.HandleFunc("/.well-known/oauth-protected-resource", r.s.protectedResourceMetadata)
}

// mcpFor returns the MCP server for the request's tenant and role. Each
// tenant gets its own server over a tenant-scoped store; read-only roles
// get read-only tools.
func (s *Server) mcpFor(r *http.Request) (*mcp.Server, error) {
	tenant, ok := tenancy.FromContext(r.Context())
	if !ok {
		tenant = tenancy.DefaultID
	}
	readOnly := false
	subject := ""
	if u := auth.UserFromContext(r.Context()); u != nil {
		readOnly = auth.UserRole(u.Role) == auth.RoleViewer
		subject = u.ID
	}
	key := tenant + "|" + fmt.Sprint(readOnly)
	s.mu.Lock()
	defer s.mu.Unlock()
	if srv, ok := s.mcps[key]; ok {
		return srv, nil
	}
	org := ""
	if !tenancy.IsDefault(tenant) {
		org = tenant
	}
	srv := mcpcli.NewEmbedded(storage.ForTenant(s.store, tenant), s.eng, mcpcli.EmbeddedOptions{
		Tools:    s.cfg.MCPTools,
		ReadOnly: readOnly,
		Version:  s.cfg.Version,
		Logger:   s.cfg.Logger,
		Org:      org,
		Subject:  subject,
		APIURL:   s.cfg.PublicURL,
	})
	s.mcps[key] = srv
	return srv, nil
}

// protectedResourceMetadata serves RFC 9728 metadata so MCP clients can
// discover which authorization server issues tokens for /mcp.
func (s *Server) protectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	resource := strings.TrimRight(s.cfg.PublicURL, "/")
	var servers []string
	if s.cfg.OIDC != nil && s.cfg.OIDC.Issuer != "" {
		servers = []string{s.cfg.OIDC.Issuer}
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"resource":%q,"authorization_servers":%s,"bearer_methods_supported":["header"],"scopes_supported":["m9m:read","m9m:write"]}`,
		resource+api.MCPPath, jsonStrings(servers))
}

func jsonStrings(v []string) string {
	if len(v) == 0 {
		return "[]"
	}
	q := make([]string, len(v))
	for i, s := range v {
		q[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(q, ",") + "]"
}
