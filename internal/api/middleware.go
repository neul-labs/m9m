package api

import (
	"encoding/json"
	"log"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// SecurityHeadersMiddleware adds security headers to all responses
func SecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent MIME type sniffing
		w.Header().Set("X-Content-Type-Options", "nosniff")

		// Prevent clickjacking
		w.Header().Set("X-Frame-Options", "DENY")

		// Enable XSS filter
		w.Header().Set("X-XSS-Protection", "1; mode=block")

		// Content Security Policy
		w.Header().Set("Content-Security-Policy", "default-src 'self'")

		// Strict Transport Security (for HTTPS)
		w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")

		// Cache control for API responses
		w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")

		// Referrer Policy
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		// Remove server identification
		w.Header().Del("Server")

		next.ServeHTTP(w, r)
	})
}

// CORSMiddleware handles Cross-Origin Resource Sharing
func CORSMiddleware(allowedOrigin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Set CORS headers
			origin := r.Header.Get("Origin")
			if origin == "" {
				origin = allowedOrigin
			}

			// Allow specific origin or wildcard
			if allowedOrigin == "*" || origin == allowedOrigin {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}

			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Accept, Authorization, Content-Type, X-CSRF-Token, X-Requested-With")
			w.Header().Set("Access-Control-Expose-Headers", "Link, Location")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Max-Age", "3600")

			// Handle preflight requests
			if r.Method == "OPTIONS" {
				w.WriteHeader(http.StatusOK)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// LoggingMiddleware logs HTTP requests
func LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Create a response writer wrapper to capture status code
		wrappedWriter := &responseWriter{
			ResponseWriter: w,
			statusCode:     http.StatusOK,
		}

		// Call the next handler
		next.ServeHTTP(wrappedWriter, r)

		// Log the request
		duration := time.Since(start)
		log.Printf(
			"%s %s %d %s [%s]",
			r.Method,
			r.RequestURI,
			wrappedWriter.statusCode,
			duration,
			r.RemoteAddr,
		)
	})
}

// RecoveryMiddleware recovers from panics and returns a 500 error
func RecoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				// Log the panic
				log.Printf("PANIC: %v\n%s", err, debug.Stack())

				// Return 500 error
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{
					"error": true,
					"message": "Internal server error",
					"code": 500
				}`))
			}
		}()

		next.ServeHTTP(w, r)
	})
}

// responseWriter is a wrapper around http.ResponseWriter that captures the status code
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

// WriteHeader captures the status code and calls the underlying WriteHeader
func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// RateLimitMiddleware implements basic rate limiting (optional - can be enhanced)
func RateLimitMiddleware(requestsPerMinute int) func(http.Handler) http.Handler {
	type client struct {
		requests  int
		resetTime time.Time
	}

	clients := make(map[string]*client)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := r.RemoteAddr
			now := time.Now()

			// Get or create client
			c, exists := clients[ip]
			if !exists {
				clients[ip] = &client{
					requests:  0,
					resetTime: now.Add(time.Minute),
				}
				c = clients[ip]
			}

			// Reset if time window has passed
			if now.After(c.resetTime) {
				c.requests = 0
				c.resetTime = now.Add(time.Minute)
			}

			// Check rate limit
			if c.requests >= requestsPerMinute {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{
					"error": true,
					"message": "Rate limit exceeded",
					"code": 429
				}`))
				return
			}

			c.requests++
			next.ServeHTTP(w, r)
		})
	}
}

// AuthMiddleware validates authentication (basic implementation)
// NOTE: This middleware requires authentication by default. Use AuthMiddlewareWithManager
// for full authentication support with JWT and API keys.
func AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip auth for health checks and public endpoints
		if isPublicEndpoint(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		// Check if authentication context exists (set by AuthMiddlewareWithManager)
		authCtx := AuthFromContext(r.Context())
		if authCtx == nil {
			// No auth context - return 401 Unauthorized
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{
				"error": true,
				"message": "Authentication required",
				"code": 401
			}`))
			return
		}

		next.ServeHTTP(w, r)
	})
}

// AuthOptions configures the API authentication middleware.
type AuthOptions struct {
	// OIDC, when set, verifies RS256 bearer tokens that carry a kid against
	// the issuer's JWKS. The token's tenant claim becomes the request's
	// tenancy ID. HS256 session tokens and API keys keep using the
	// AuthManager and the default tenant.
	OIDC *auth.OIDCVerifier
	// RequireTenant, when set, rejects (403) every principal whose tenant
	// differs. A per-tenant worker (m9m-cloud) binds itself to one org.
	RequireTenant string
	// ResourceMetadataURL, when set, is advertised in 401 responses as
	// WWW-Authenticate resource_metadata (OAuth protected resource
	// metadata, as MCP clients expect).
	ResourceMetadataURL string
	// Introspector, when set, verifies Neul org API keys (nk_…) sent as
	// Authorization: Bearer or X-API-Key through the issuer's
	// /v1/keys/introspect (decision #1). Their org and roles are used like
	// JWT claims.
	Introspector *auth.KeyIntrospector
	// StaticKeys are operator-provisioned keys from M9M_API_KEYS_FILE
	// (decision #12). They authenticate in the default tenant.
	StaticKeys *auth.StaticKeySet
}

// presentedKey returns the API credential from Authorization: Bearer or
// X-API-Key (decision #1: Bearer is canonical, X-API-Key is accepted).
func presentedKey(r *http.Request) string {
	if b, ok := bearerFromRequest(r); ok {
		return b
	}
	return strings.TrimSpace(r.Header.Get("X-API-Key"))
}

// MCPPath is where the remote MCP endpoint (streamable HTTP) is mounted.
// It is authenticated like the API; read-only roles get a read-only tool
// set instead of a blanket 403 on POST.
const MCPPath = "/mcp"

// AuthMiddlewareWithManager creates an authentication middleware with a
// configured AuthManager. Every path except the public endpoints needs a
// valid JWT or API key; see auth.AuthManager.AuthenticateRequest for the
// accepted forms.
func AuthMiddlewareWithManager(authManager *auth.AuthManager) func(http.Handler) http.Handler {
	return AuthMiddlewareWithOptions(authManager, AuthOptions{})
}

// AuthMiddlewareWithOptions is AuthMiddlewareWithManager plus OIDC. Token
// selection: a Bearer JWT signed with an RSA algorithm and carrying a kid goes
// to opts.OIDC; anything else (HS256 session tokens, nk_ and other API keys,
// X-API-Key) goes to authManager. authManager may be nil when only OIDC is
// accepted.
//
// It puts an AuthContext, an auth.User and a tenancy ID into the request
// context, then enforces the role: viewers may only use safe methods (GET,
// HEAD, OPTIONS), except for their own session endpoints.
func AuthMiddlewareWithOptions(authManager *auth.AuthManager, opts AuthOptions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cleaned := cleanPath(r.URL.Path)

			// Skip auth for public endpoints
			if isPublicEndpoint(cleaned) {
				next.ServeHTTP(w, r)
				return
			}

			// Browsers cannot set headers on WebSocket connections, so the
			// push endpoint alone also accepts ?token=<JWT>.
			allowQueryToken := cleaned == pushEndpoint

			var (
				user       *auth.User
				authMethod string
				tenantID   = tenancy.DefaultID
				err        error
			)
			var scope string
			key := presentedKey(r)
			var staticKey *auth.StaticKey
			if opts.StaticKeys != nil {
				staticKey, _ = opts.StaticKeys.Match(key)
			}
			if bearer, ok := bearerFromRequest(r); ok && opts.OIDC != nil && auth.IsOIDCToken(bearer) {
				var p *auth.OIDCPrincipal
				p, err = opts.OIDC.Verify(r.Context(), bearer)
				if err == nil {
					user, authMethod, tenantID, scope = p.User(), auth.MethodOIDC, p.Tenant, p.Scope
				}
			} else if opts.Introspector != nil && auth.IsOrgKey(key) {
				var p *auth.OIDCPrincipal
				p, err = opts.Introspector.Introspect(r.Context(), key)
				if err == nil {
					user, authMethod, tenantID, scope = p.User(), auth.MethodOrgKey, p.Tenant, p.Scope
				}
			} else if staticKey != nil {
				user, authMethod = staticKey.User(), auth.MethodStaticKey
			} else if authManager != nil {
				user, authMethod, err = authManager.AuthenticateRequest(r, allowQueryToken)
			} else {
				err = auth.ErrNoCredentials
			}
			if err != nil {
				if err != auth.ErrNoCredentials {
					log.Printf("Authentication failed for %s %s: %v", r.Method, cleaned, err)
				}
				w.Header().Set("Content-Type", "application/json")
				challenge := `Bearer realm="m9m"`
				if opts.ResourceMetadataURL != "" {
					challenge += `, resource_metadata="` + opts.ResourceMetadataURL + `"`
				}
				w.Header().Set("WWW-Authenticate", challenge)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{
					"error": true,
					"message": "Unauthorized: valid authentication required",
					"code": 401
				}`))
				return
			}

			// Decision #2: the role decides, scp can only narrow it.
			role, scopeOK := auth.EffectiveRole(auth.UserRole(user.Role), scope)
			if string(role) != user.Role {
				narrowed := *user
				narrowed.Role = string(role)
				user = &narrowed
			}
			msg := denyReason(role, authMethod, tenantID, r.Method, cleaned)
			if !scopeOK {
				msg = "Forbidden: the token's scope does not include " + auth.ScopeRead
			}
			if msg == "" && opts.RequireTenant != "" && tenantID != opts.RequireTenant {
				msg = "Forbidden: this server serves a different organization"
			}
			if msg != "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				body, _ := json.Marshal(map[string]interface{}{"error": true, "message": msg, "code": 403})
				_, _ = w.Write(body)
				return
			}

			authContext := &AuthContext{
				UserID:      user.ID,
				Permissions: getPermissionsForRole(role),
				AuthMethod:  authMethod,
				TenantID:    tenantID,
			}

			// Add auth context, user and tenant to the request
			ctx := ContextWithAuth(r.Context(), authContext)
			ctx = auth.ContextWithUser(ctx, user)
			ctx = tenancy.WithID(ctx, tenantID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// bearerFromRequest returns the Authorization: Bearer value, if any.
func bearerFromRequest(r *http.Request) (string, bool) {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return "", false
	}
	value = strings.TrimSpace(value)
	return value, value != ""
}

// selfServicePaths are writes every signed-in user may make on their own
// session or profile, whatever their role.
var selfServicePaths = map[string]bool{
	"/api/v1/auth/logout":          true,
	"/api/v1/auth/me":              true,
	"/api/v1/auth/change-password": true,
}

// localIdentityPrefixes manage this instance's own users, invites, API keys
// and sessions. OIDC principals are managed by their identity provider and
// are not local users, so they may not use them.
var localIdentityPrefixes = []string{
	"/api/v1/auth/", "/api/v1/users", "/api/v1/invites", "/api/v1/api-keys",
}

// globalPrefixes serve data that is not yet tenant-scoped (the scheduler,
// job queue, dead-letter queue, live push and process-wide metrics). They
// are only available to the default tenant so that other tenants cannot see
// each other's activity.
var globalPrefixes = []string{
	"/api/v1/schedules", "/api/v1/jobs", "/api/v1/dlq", "/api/v1/push",
	"/api/v1/metrics", "/api/v1/performance", "/api/v1/health/detailed",
}

func hasPathPrefix(p, prefix string) bool {
	if strings.HasSuffix(prefix, "/") {
		return strings.HasPrefix(p, prefix)
	}
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// denyReason returns why the request is forbidden, or "" to allow it.
func denyReason(role auth.UserRole, method, tenantID, httpMethod, p string) string {
	if method == auth.MethodOIDC || method == auth.MethodOrgKey || method == auth.MethodStaticKey {
		for _, prefix := range localIdentityPrefixes {
			if hasPathPrefix(p, prefix) {
				return "Forbidden: users, API keys and sessions are managed by your identity provider or operator"
			}
		}
	}
	if !tenancy.IsDefault(tenantID) {
		// Async runs go through the shared job queue, whose results are not
		// tenant-scoped yet.
		if strings.HasPrefix(p, "/api/v1/workflows/") && strings.HasSuffix(p, "/execute-async") {
			return "Forbidden: asynchronous execution is not available to this tenant yet"
		}
		for _, prefix := range globalPrefixes {
			if hasPathPrefix(p, prefix) {
				return "Forbidden: this endpoint is not available to this tenant"
			}
		}
	}
	switch httpMethod {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return ""
	}
	if p == MCPPath {
		// JSON-RPC is always POST; the MCP handler hides write tools from
		// read-only roles.
		return ""
	}
	if selfServicePaths[p] {
		return ""
	}
	if role == auth.RoleAdmin || role == auth.RoleMember {
		return ""
	}
	return "Forbidden: your role (" + string(role) + ") is read only"
}

// APIAuthMiddleware protects everything under /api/ with
// AuthMiddlewareWithManager and leaves other paths (web UI assets, health
// checks, webhooks) alone.
func APIAuthMiddleware(authManager *auth.AuthManager) func(http.Handler) http.Handler {
	return APIAuthMiddlewareWithOptions(authManager, AuthOptions{})
}

// APIAuthMiddlewareWithOptions is APIAuthMiddleware with OIDC support; see
// AuthMiddlewareWithOptions.
func APIAuthMiddlewareWithOptions(authManager *auth.AuthManager, opts AuthOptions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		protected := AuthMiddlewareWithOptions(authManager, opts)(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isAPIPath(r.URL.Path) || cleanPath(r.URL.Path) == MCPPath {
				protected.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// pushEndpoint is the WebSocket endpoint for live updates.
const pushEndpoint = "/api/v1/push"

// cleanPath normalizes a request path the way the router does, so that
// "/api//v1/../v1/x" cannot slip past the prefix and allow-list checks.
func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	if p[0] != '/' {
		p = "/" + p
	}
	return path.Clean(p)
}

// isAPIPath reports whether a request path is part of the API.
func isAPIPath(p string) bool {
	cleaned := cleanPath(p)
	return cleaned == "/api" || strings.HasPrefix(cleaned, "/api/")
}

// getPermissionsForRole returns the permissions for a given role
func getPermissionsForRole(role auth.UserRole) []string {
	switch role {
	case auth.RoleAdmin:
		return []string{"admin"}
	case auth.RoleMember:
		return []string{
			"workflow:read", "workflow:write", "workflow:execute",
			"execution:read", "credential:read", "credential:write",
		}
	case auth.RoleViewer:
		return []string{"workflow:read", "execution:read"}
	default:
		return []string{}
	}
}

// isPublicEndpoint checks if a path is a public endpoint that doesn't require authentication
func isPublicEndpoint(p string) bool {
	p = cleanPath(p)

	switch p {
	case "/health", "/healthz", "/ready":
		return true
	}
	for _, public := range auth.PublicPaths {
		if p == public {
			return true
		}
	}

	// Webhook endpoints are called by third parties; they have their own
	// authentication. Only the trigger paths are public, not the webhook
	// management API under /api/v1/webhooks.
	for _, prefix := range []string{"/webhook/", "/webhook-test/", "/api/v1/webhooks/test/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}

	return false
}

// RequireAuthMiddleware creates a middleware that requires authentication
func RequireAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authCtx := AuthFromContext(r.Context())
		if authCtx == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{
				"error": true,
				"message": "Authentication required",
				"code": 401
			}`))
			return
		}

		next.ServeHTTP(w, r)
	})
}

// RequirePermissionMiddleware creates a middleware that requires a specific permission
func RequirePermissionMiddleware(permission string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authCtx := AuthFromContext(r.Context())
			if authCtx == nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{
					"error": true,
					"message": "Authentication required",
					"code": 401
				}`))
				return
			}

			// Check if user has the required permission
			if !authCtx.HasPermission(permission) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{
					"error": true,
					"message": "Permission denied: ` + permission + ` required",
					"code": 403
				}`))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireAdminMiddleware creates a middleware that requires admin role
func RequireAdminMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authCtx := AuthFromContext(r.Context())
		if authCtx == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{
				"error": true,
				"message": "Authentication required",
				"code": 401
			}`))
			return
		}

		// Check if user has admin permission
		if !authCtx.HasPermission("admin") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{
				"error": true,
				"message": "Admin access required",
				"code": 403
			}`))
			return
		}

		next.ServeHTTP(w, r)
	})
}
