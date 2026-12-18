package api

import (
	"log"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/auth"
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

// AuthMiddlewareWithManager creates an authentication middleware with a
// configured AuthManager. Every path except the public endpoints needs a
// valid JWT or API key; see auth.AuthManager.AuthenticateRequest for the
// accepted forms.
func AuthMiddlewareWithManager(authManager *auth.AuthManager) func(http.Handler) http.Handler {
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

			user, authMethod, err := authManager.AuthenticateRequest(r, allowQueryToken)
			if err != nil {
				if err != auth.ErrNoCredentials {
					log.Printf("Authentication failed for %s %s: %v", r.Method, cleaned, err)
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("WWW-Authenticate", `Bearer realm="m9m"`)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{
					"error": true,
					"message": "Unauthorized: valid authentication required",
					"code": 401
				}`))
				return
			}

			// Build permissions from role
			permissions := getPermissionsForRole(auth.UserRole(user.Role))

			authContext := &AuthContext{
				UserID:      user.ID,
				Permissions: permissions,
				AuthMethod:  authMethod,
			}

			// Add auth context and user to request
			ctx := ContextWithAuth(r.Context(), authContext)
			ctx = auth.ContextWithUser(ctx, user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// APIAuthMiddleware protects everything under /api/ with
// AuthMiddlewareWithManager and leaves other paths (web UI assets, health
// checks, webhooks) alone.
func APIAuthMiddleware(authManager *auth.AuthManager) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		protected := AuthMiddlewareWithManager(authManager)(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isAPIPath(r.URL.Path) {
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
