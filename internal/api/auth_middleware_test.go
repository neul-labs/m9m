package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/storage"
)

func TestIsPublicEndpoint(t *testing.T) {
	public := []string{
		"/health", "/healthz", "/ready",
		"/api/v1/auth/status", "/api/v1/auth/login", "/api/v1/auth/register", "/api/v1/auth/invites/accept",
		"/webhook/abc", "/webhook-test/abc", "/api/v1/webhooks/test/abc",
	}
	for _, p := range public {
		assert.True(t, isPublicEndpoint(p), p)
	}

	private := []string{
		"/api/v1/workflows", "/api/v1/auth/me", "/api/v1/auth/logout", "/api/v1/users",
		"/api/v1/webhooks", "/api/v1/webhooks/abc", "/api/v1/login",
		"/api/v1/auth/login/../../workflows", "/webhook/../api/v1/workflows",
	}
	for _, p := range private {
		assert.False(t, isPublicEndpoint(p), p)
	}
}

func TestAPIAuthMiddleware_Scope(t *testing.T) {
	am := auth.NewAuthManager(auth.NewPersistentUserStorage(storage.NewMemoryStorage()), "middleware-test-secret-0123456789abcdef", time.Hour)
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	handler := APIAuthMiddleware(am)(ok)

	for path, want := range map[string]int{
		"/":                       http.StatusOK, // web UI
		"/assets/app.js":          http.StatusOK,
		"/workflows/123":          http.StatusOK, // SPA route
		"/health":                 http.StatusOK,
		"/api/v1/auth/login":      http.StatusOK,
		"/api/v1/workflows":       http.StatusUnauthorized,
		"/api":                    http.StatusUnauthorized,
		"/api/plugins":            http.StatusUnauthorized,
		"//api/v1/workflows":      http.StatusUnauthorized,
		"/x/../api/v1/workflows":  http.StatusUnauthorized,
		"/api/v1/push?token=nope": http.StatusUnauthorized,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", "http://m9m.test"+path, nil))
		assert.Equal(t, want, rec.Code, path)
	}
}

func TestAuthMiddlewareWithManager_SetsContext(t *testing.T) {
	am := auth.NewAuthManager(auth.NewPersistentUserStorage(storage.NewMemoryStorage()), "middleware-test-secret-0123456789abcdef", time.Hour)
	_, err := am.RegisterFirstUser(&auth.UserRegistration{Email: "admin@example.com", Password: "Str0ng!Pass"})
	require.NoError(t, err)
	token, user, err := am.Login(&auth.UserCredentials{Email: "admin@example.com", Password: "Str0ng!Pass"})
	require.NoError(t, err)

	var gotAuth *AuthContext
	var gotUser *auth.User
	handler := AuthMiddlewareWithManager(am)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = AuthFromContext(r.Context())
		gotUser = auth.UserFromContext(r.Context())
	}))

	req := httptest.NewRequest("GET", "/api/v1/workflows", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(httptest.NewRecorder(), req)

	require.NotNil(t, gotAuth)
	assert.Equal(t, user.ID, gotAuth.UserID)
	assert.Equal(t, "jwt", gotAuth.AuthMethod)
	assert.True(t, gotAuth.HasPermission("admin"))
	require.NotNil(t, gotUser)
	assert.Equal(t, user.ID, gotUser.ID)
}
