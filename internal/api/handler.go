package api

import (
	"net/http"

	"github.com/gorilla/mux"

	"github.com/neul-labs/m9m/internal/auth"
)

// RouteRegistrar is anything that adds routes to a router (the web UI, an
// embedder's extra endpoints).
type RouteRegistrar interface {
	RegisterRoutes(router *mux.Router)
}

// NewHandler builds the complete HTTP handler for an m9m server: the local
// sign-in routes (when authManager is set), the REST API, any extra
// registrars (the web UI must come last because it catches every other
// path), all wrapped in the API auth middleware.
//
// With a nil authManager and no OIDC verifier the API is open (--no-auth).
// With opts.OIDC set, RS256 bearer tokens are verified against the issuer's
// JWKS and every request is scoped to the token's tenant; local sessions
// and API keys (when authManager is set) use the default tenant.
func NewHandler(apiServer *APIServer, authManager *auth.AuthManager, opts AuthOptions, extra ...RouteRegistrar) http.Handler {
	router := mux.NewRouter()

	if authManager != nil {
		auth.NewAuthHandler(authManager).RegisterRoutes(router)
	} else {
		enabled := "false"
		if opts.OIDC != nil {
			enabled = "true"
		}
		router.HandleFunc(auth.PathStatus, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"authEnabled":` + enabled + `,"setupRequired":false}`))
		}).Methods("GET")
	}

	apiServer.RegisterRoutes(router)

	for _, r := range extra {
		if r != nil {
			r.RegisterRoutes(router)
		}
	}

	if authManager == nil && opts.OIDC == nil {
		return router
	}
	return APIAuthMiddlewareWithOptions(authManager, opts)(router)
}
