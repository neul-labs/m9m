package commands

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gorilla/mux"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/neul-labs/m9m/internal/api"
	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/config"
	"github.com/neul-labs/m9m/internal/credentials"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/nodes"
	"github.com/neul-labs/m9m/internal/queue"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/web"
	"github.com/neul-labs/m9m/internal/workspace"
)

var (
	servePort        int
	serveHost        string
	serveMetricsPort int
	serveDevMode     bool
	serveDB          string
	servePostgres    string
	serveQueueType   string
	serveQueueDB     string
	serveWorkers     int
	serveNoAuth      bool
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the m9m server",
	Long: `Start the m9m server with REST API and optional web UI.

This runs m9m as a full server, similar to n8n, with:
- REST API for workflow management
- Web UI (if built)
- Webhook handling
- Scheduled workflow execution

The server listens on 127.0.0.1 unless --host says otherwise, and the API
requires sign-in. The first account created (in the web UI, or from
M9M_ADMIN_EMAIL and M9M_ADMIN_PASSWORD) becomes the admin and closes sign-up.

Session tokens are signed with M9M_JWT_SECRET (or the file named by
M9M_JWT_SECRET_FILE). Without either, a secret is generated on first start
and kept in the data directory with mode 0600.

To accept access tokens from an OIDC issuer (api.neullabs.com or your own
IdP), set --oidc-issuer or M9M_OIDC_ISSUER (auth mode oidc). Tokens must be
RS256 with a kid, carry aud m9m-cloud (M9M_OIDC_AUDIENCE) and a tenant claim
"org" (M9M_OIDC_TENANT_CLAIM); all data is scoped to that tenant. Keys come
from the issuer's discovery document unless M9M_OIDC_JWKS_URL is set. Local
sign-in and API keys keep working and use the default tenant.

Neul org API keys (nk_...) sent as "Authorization: Bearer" or X-API-Key are
verified at the issuer's /v1/keys/introspect when NEUL_INTROSPECT_TOKEN (or
NEUL_INTROSPECT_TOKEN_FILE) is set; active answers are cached for 60s.
Tokens are checked against both their role and their scp (m9m:read,
m9m:write): the role decides, the scope can only narrow it.
M9M_API_KEYS_FILE names a file of "name:sha256hex[:role]" lines (the Helm
auth.apiKeys.existingSecret); M9M_LICENSE_FILE names a license JWT that is
read and reported but not enforced.

Examples:
  m9m serve                      Start on 127.0.0.1:8080
  m9m serve --port 3000          Start on custom port
  m9m serve --host 0.0.0.0       Listen on all interfaces (sign-in required)
  m9m serve --no-auth            Local only: no sign-in (loopback hosts only)
  m9m serve --dev                Start in development mode
  m9m serve --db ./data/m9m.db   Use specific database`,
	Run: runServe,
}

func init() {
	addServeFlags(serveCmd.Flags())
}

// addServeFlags defines the server flags. Both `m9m serve` and plain `m9m`
// start the server, so both commands carry them.
func addServeFlags(flags *pflag.FlagSet) {
	flags.IntVar(&servePort, "port", 8080, "Server port")
	flags.StringVar(&serveHost, "host", defaultServeHost, "Address to listen on (use 0.0.0.0 to accept connections from other machines)")
	flags.IntVar(&serveMetricsPort, "metrics-port", 0, "Metrics port (0 = disabled)")
	flags.BoolVar(&serveDevMode, "dev", false, "Enable development mode (permissive CORS)")
	flags.StringVar(&serveDB, "db", "", "SQLite database path")
	flags.StringVar(&servePostgres, "postgres", "", "PostgreSQL connection URL")
	flags.StringVar(&serveQueueType, "queue", "sqlite", "Queue type: memory, sqlite")
	flags.StringVar(&serveQueueDB, "queue-db", "", "Queue SQLite database path (for sqlite queue)")
	flags.IntVar(&serveWorkers, "workers", 4, "Number of worker threads for job processing")
	flags.BoolVar(&serveNoAuth, "no-auth", false, "Disable sign-in (only allowed when --host is a loopback address)")
	addServeAuthFlags(flags)
}

// defaultDataDir is where the server keeps its data unless told otherwise.
func defaultDataDir() string {
	homeDir, _ := os.UserHomeDir()
	return filepath.Join(homeDir, ".m9m", "data")
}

// servePostgresURL returns the --postgres flag, or the URL from the environment
// when no other flag chooses the database.
func servePostgresURL() (string, error) {
	if servePostgres != "" || serveDB != "" || workspaceFlag != "" {
		return servePostgres, nil
	}
	return config.SecretFromEnv("M9M_DB_POSTGRES_URL")
}

func runServe(cmd *cobra.Command, args []string) {
	logger := log.New(os.Stderr, "[m9m] ", log.LstdFlags)

	logger.Printf("Starting m9m server v%s", version)

	authSettings, err := resolveServeAuth(serveNoAuth)
	if err != nil {
		logger.Fatal(err)
	}
	if err := checkServeAuth(serveHost, authSettings.Mode == authModeNone); err != nil {
		logger.Fatal(err)
	}

	// Initialize storage
	var store storage.WorkflowStorage
	dataDir := defaultDataDir()
	postgresURL, err := servePostgresURL()
	if err != nil {
		logger.Fatalf("Failed to read the PostgreSQL URL: %v", err)
	}

	if postgresURL != "" {
		logger.Printf("Using PostgreSQL storage")
		store, err = storage.NewPostgresStorage(postgresURL)
	} else {
		// Use SQLite
		dbPath := serveDB
		if dbPath == "" {
			// Check workspace first
			if workspaceFlag != "" {
				mgr, _ := workspace.NewManager()
				if mgr != nil {
					dbPath, _ = mgr.GetStoragePath(workspaceFlag)
				}
			}
			// Default to data directory
			if dbPath == "" {
				_ = os.MkdirAll(dataDir, 0700)
				dbPath = filepath.Join(dataDir, "m9m.db")
			}
		}
		dataDir = filepath.Dir(dbPath)
		logger.Printf("Using SQLite storage: %s", dbPath)
		store, err = storage.NewSQLiteStorage(dbPath)
	}

	if err != nil {
		logger.Fatalf("Failed to initialize storage: %v", err)
	}
	defer store.Close()

	// Initialize authentication
	var authManager *auth.AuthManager
	var authOptions api.AuthOptions
	if authSettings.Mode == authModeOIDC {
		verifier, err := auth.NewOIDCVerifier(authSettings.OIDC)
		if err != nil {
			logger.Fatalf("Failed to set up OIDC: %v", err)
		}
		authOptions.OIDC = verifier
		logger.Printf("OIDC enabled (issuer %s, audience %s, tenant claim %s)",
			authSettings.OIDC.Issuer, authSettings.OIDC.Audience, authSettings.OIDC.TenantClaim)
	}
	if authSettings.Mode != authModeNone {
		issuer := ""
		if authSettings.Mode == authModeOIDC {
			issuer = authSettings.OIDC.Issuer
		}
		extras, err := auth.ServerExtrasFromEnv(issuer, authSettings.OIDC.Audience, logger.Printf)
		if err != nil {
			logger.Fatalf("Failed to set up authentication: %v", err)
		}
		authOptions.Introspector, authOptions.StaticKeys = extras.Introspector, extras.StaticKeys
	}
	if authSettings.Mode == authModeNone {
		logger.Printf("WARNING: authentication is disabled (--no-auth). Anyone who can reach %s can use the API.", serveHost)
	} else {
		secret, source, err := resolveJWTSecret(dataDir)
		if err != nil {
			logger.Fatalf("Failed to set up authentication: %v", err)
		}
		logger.Printf("Authentication enabled (JWT secret: %s)", source)
		if postgresURL != "" && os.Getenv("M9M_JWT_SECRET") == "" && os.Getenv("M9M_JWT_SECRET_FILE") == "" {
			logger.Println("Note: with several replicas, set the same M9M_JWT_SECRET on each so their tokens agree")
		}

		authManager = auth.NewAuthManager(auth.NewPersistentUserStorage(store), secret, 24*time.Hour)

		created, err := bootstrapAdmin(authManager)
		if err != nil {
			logger.Fatalf("Failed to set up authentication: %v", err)
		}
		if created {
			logger.Println("Created the first admin from M9M_ADMIN_EMAIL; sign-up is now closed")
		}
	}

	// Initialize engine
	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)

	// Initialize credential manager
	// Credentials saved through the API resolve per tenant; the encrypted
	// process-wide store is optional (N8N_ENCRYPTION_KEY).
	credMgr, err := credentials.NewCredentialManagerWithStorage(store)
	if err != nil {
		logger.Printf("Note: the encrypted credential store is disabled: %v", err)
	}
	eng.SetCredentialManager(credMgr)

	// Initialize job queue
	var jobQueue queue.JobQueue
	switch serveQueueType {
	case "memory":
		logger.Println("Using in-memory job queue (jobs will be lost on restart)")
		jobQueue = queue.NewMemoryJobQueue(1000)
	case "sqlite":
		queueDBPath := serveQueueDB
		if queueDBPath == "" {
			// Default to data directory
			homeDir, _ := os.UserHomeDir()
			dataDir := filepath.Join(homeDir, ".m9m", "data")
			_ = os.MkdirAll(dataDir, 0700)
			queueDBPath = filepath.Join(dataDir, "queue.db")
		}
		logger.Printf("Using SQLite job queue: %s", queueDBPath)
		var queueErr error
		jobQueue, queueErr = queue.NewSQLiteJobQueue(queueDBPath, 1000)
		if queueErr != nil {
			logger.Fatalf("Failed to initialize job queue: %v", queueErr)
		}
	default:
		logger.Fatalf("Unknown queue type: %s (supported: memory, sqlite)", serveQueueType)
	}
	defer jobQueue.Close()

	// Initialize worker pool
	workerPool := queue.NewWorkerPool(jobQueue, eng, serveWorkers)
	workerPool.Start()
	defer workerPool.Stop()
	logger.Printf("Started %d workers for job processing", serveWorkers)

	// Initialize scheduler
	sched := scheduler.NewWorkflowScheduler(eng)
	_ = sched.Start()
	defer func() {
		_ = sched.Stop()
	}()

	// Create API server
	apiConfig := &api.APIServerConfig{
		DevMode:            serveDevMode,
		MaxPaginationLimit: 100,
	}

	if serveDevMode {
		apiConfig.AllowedOrigins = []string{"*"}
		logger.Println("Development mode enabled (permissive CORS)")
	}

	apiServer := api.NewAPIServerWithConfig(eng, sched, store, apiConfig)
	apiServer.SetJobQueue(jobQueue)
	// Tenant-scoped triggers (webhooks, schedules), async execution
	// records, the dead-letter queue and push updates.
	stopBackground := apiServer.EnableBackground(context.Background(), api.BackgroundOptions{
		Pool: workerPool, Credentials: credMgr, Logger: logger,
	})
	defer stopBackground()

	// Serve embedded web UI
	// In dev mode, you can pass a path to serve from filesystem for hot-reload
	var webDevPath string
	if serveDevMode {
		// Check if there's a local web/dist folder for development
		if _, err := os.Stat("web/dist"); err == nil {
			webDevPath = "web/dist"
		}
	}
	webHandler := web.NewHandler(webDevPath)

	logger.Printf("Web UI enabled (embedded: %v)", webDevPath == "")

	// Register auth, API and web UI routes behind the auth middleware
	handler := buildServeHandlerWithOptions(apiServer, authManager, authOptions, webHandler)

	// Create HTTP server
	addr := net.JoinHostPort(serveHost, strconv.Itoa(servePort))
	server := &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	// Start metrics server if enabled
	if serveMetricsPort > 0 {
		go startMetricsServer(serveHost, serveMetricsPort, logger)
	}

	// Handle graceful shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigCh
		logger.Println("Shutting down server...")

		shutdownCtx, shutdownCancel := context.WithTimeout(ctx, 30*time.Second)
		defer shutdownCancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Printf("Error during shutdown: %v", err)
		}

		cancel()
	}()

	// Start server
	nodeTypes := eng.GetRegisteredNodeTypes()
	logger.Printf("Server listening on http://%s", addr)
	logger.Printf("Registered nodes: %d", len(nodeTypes))
	logger.Printf("Queue: %s | Workers: %d", serveQueueType, serveWorkers)
	logger.Printf("Web UI: http://%s", addr)
	logger.Printf("API: http://%s/api/v1", addr)
	logger.Printf("Health: http://%s/health", addr)
	if authManager != nil {
		if setup, err := authManager.SetupRequired(); err == nil && setup {
			logger.Printf("No accounts yet: open http://%s and create one. The first account becomes the admin, and sign-up closes after it.", addr)
		}
	}

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Fatalf("Server error: %v", err)
	}

	logger.Println("Server stopped")
}

func startMetricsServer(host string, port int, logger *log.Logger) {
	router := mux.NewRouter()
	router.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		// Prometheus-compatible metrics
		fmt.Fprintln(w, "# HELP m9m_up Whether the m9m server is up")
		fmt.Fprintln(w, "# TYPE m9m_up gauge")
		fmt.Fprintln(w, "m9m_up 1")
	})

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	logger.Printf("Metrics server listening on %s", addr)

	if err := http.ListenAndServe(addr, router); err != nil {
		logger.Printf("Metrics server error: %v", err)
	}
}
