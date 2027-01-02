package commands

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/api"
	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/storage"
)

const testPassword = "Str0ng!Pass"

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true,
		"127.1.2.3": true,
		"::1":       true,
		"[::1]":     true,
		"localhost": true,
		"LocalHost": true,
		"0.0.0.0":   false,
		"::":        false,
		"":          false,
		"10.0.0.5":  false,
		"example":   false,
	} {
		assert.Equal(t, want, isLoopbackHost(host), host)
	}
}

func TestCheckServeAuth(t *testing.T) {
	assert.NoError(t, checkServeAuth("0.0.0.0", false), "auth on: any host")
	assert.NoError(t, checkServeAuth("127.0.0.1", true), "no-auth on loopback")
	assert.NoError(t, checkServeAuth("localhost", true), "no-auth on localhost")

	err := checkServeAuth("0.0.0.0", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--no-auth is only allowed")
	assert.Contains(t, err.Error(), "0.0.0.0")

	err = checkServeAuth("", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "all interfaces")
}

func TestServeFlagDefaults(t *testing.T) {
	for name, cmdFlags := range map[string]func(string) string{
		"serve": func(n string) string { return serveCmd.Flags().Lookup(n).DefValue },
		"root":  func(n string) string { return rootCmd.Flags().Lookup(n).DefValue },
	} {
		assert.Equal(t, "127.0.0.1", cmdFlags("host"), name)
		assert.Equal(t, "false", cmdFlags("no-auth"), name)
	}
}

func clearSecretEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"M9M_JWT_SECRET", "M9M_JWT_SECRET_FILE", "M9M_ADMIN_EMAIL", "M9M_ADMIN_PASSWORD", "M9M_ADMIN_PASSWORD_FILE"} {
		t.Setenv(name, "")
	}
}

func TestResolveJWTSecret(t *testing.T) {
	long := strings.Repeat("s", 40)

	t.Run("environment", func(t *testing.T) {
		clearSecretEnv(t)
		t.Setenv("M9M_JWT_SECRET", long)
		dir := t.TempDir()

		secret, source, err := resolveJWTSecret(dir)
		require.NoError(t, err)
		assert.Equal(t, long, secret)
		assert.Equal(t, "M9M_JWT_SECRET", source)
		assert.NoFileExists(t, filepath.Join(dir, jwtSecretFileName), "nothing is written when the secret is given")
	})

	t.Run("file", func(t *testing.T) {
		clearSecretEnv(t)
		path := filepath.Join(t.TempDir(), "secret")
		require.NoError(t, os.WriteFile(path, []byte(long+"\n"), 0600))
		t.Setenv("M9M_JWT_SECRET_FILE", path)

		secret, source, err := resolveJWTSecret(t.TempDir())
		require.NoError(t, err)
		assert.Equal(t, long, secret)
		assert.Equal(t, "M9M_JWT_SECRET_FILE", source)
	})

	t.Run("both set is an error", func(t *testing.T) {
		clearSecretEnv(t)
		path := filepath.Join(t.TempDir(), "secret")
		require.NoError(t, os.WriteFile(path, []byte(long), 0600))
		t.Setenv("M9M_JWT_SECRET", long)
		t.Setenv("M9M_JWT_SECRET_FILE", path)

		_, _, err := resolveJWTSecret(t.TempDir())
		assert.Error(t, err)
	})

	t.Run("short secret rejected", func(t *testing.T) {
		clearSecretEnv(t)
		t.Setenv("M9M_JWT_SECRET", "too-short")

		_, _, err := resolveJWTSecret(t.TempDir())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "at least 32")
	})

	t.Run("generated once, saved 0600, reused", func(t *testing.T) {
		clearSecretEnv(t)
		dir := filepath.Join(t.TempDir(), "data")

		first, source, err := resolveJWTSecret(dir)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, len(first), minJWTSecretLength)
		assert.True(t, strings.HasSuffix(source, "(generated)"), source)

		path := filepath.Join(dir, jwtSecretFileName)
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0600), info.Mode().Perm())

		second, source, err := resolveJWTSecret(dir)
		require.NoError(t, err)
		assert.Equal(t, first, second, "tokens must survive a restart")
		assert.Equal(t, path, source)
	})

	t.Run("loose permissions are tightened", func(t *testing.T) {
		clearSecretEnv(t)
		dir := t.TempDir()
		path := filepath.Join(dir, jwtSecretFileName)
		require.NoError(t, os.WriteFile(path, []byte(long), 0600))
		require.NoError(t, os.Chmod(path, 0644))

		secret, _, err := resolveJWTSecret(dir)
		require.NoError(t, err)
		assert.Equal(t, long, secret)
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
	})
}

func newTestAuthManager() *auth.AuthManager {
	store := storage.NewMemoryStorage()
	return auth.NewAuthManager(auth.NewPersistentUserStorage(store), strings.Repeat("k", 40), time.Hour)
}

func TestBootstrapAdmin(t *testing.T) {
	t.Run("not configured", func(t *testing.T) {
		clearSecretEnv(t)
		created, err := bootstrapAdmin(newTestAuthManager())
		require.NoError(t, err)
		assert.False(t, created)
	})

	t.Run("half configured is an error", func(t *testing.T) {
		clearSecretEnv(t)
		t.Setenv("M9M_ADMIN_EMAIL", "admin@example.com")
		_, err := bootstrapAdmin(newTestAuthManager())
		assert.Error(t, err)
	})

	t.Run("creates the first admin once", func(t *testing.T) {
		clearSecretEnv(t)
		t.Setenv("M9M_ADMIN_EMAIL", "admin@example.com")
		t.Setenv("M9M_ADMIN_PASSWORD", testPassword)
		am := newTestAuthManager()

		created, err := bootstrapAdmin(am)
		require.NoError(t, err)
		assert.True(t, created)

		setup, err := am.SetupRequired()
		require.NoError(t, err)
		assert.False(t, setup)

		_, user, err := am.Login(&auth.UserCredentials{Email: "admin@example.com", Password: testPassword})
		require.NoError(t, err)
		assert.Equal(t, string(auth.RoleAdmin), user.Role)

		created, err = bootstrapAdmin(am)
		require.NoError(t, err)
		assert.False(t, created, "a second start leaves existing users alone")
	})
}

// testServer runs the serve handler (without the web UI) against memory storage.
func testServer(t *testing.T, am *auth.AuthManager) *httptest.Server {
	t.Helper()
	eng := engine.NewWorkflowEngine()
	apiServer := api.NewAPIServerWithConfig(eng, scheduler.NewWorkflowScheduler(eng), storage.NewMemoryStorage(), &api.APIServerConfig{MaxPaginationLimit: 100})
	srv := httptest.NewServer(buildServeHandler(apiServer, am, nil, nil))
	t.Cleanup(srv.Close)
	return srv
}

type testClient struct {
	t   *testing.T
	url string
}

func (c testClient) do(method, path string, body interface{}, headers map[string]string) (int, map[string]interface{}) {
	c.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		require.NoError(c.t, err)
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, c.url+path, reader)
	require.NoError(c.t, err)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()

	var out map[string]interface{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func TestServeAuthFlow(t *testing.T) {
	clearSecretEnv(t)
	c := testClient{t: t, url: testServer(t, newTestAuthManager()).URL}

	// Public endpoints stay public.
	status, _ := c.do("GET", "/health", nil, nil)
	assert.Equal(t, http.StatusOK, status)

	status, body := c.do("GET", "/api/v1/auth/status", nil, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, true, body["setupRequired"])
	assert.Equal(t, true, body["authEnabled"])

	// The API needs a token.
	for _, path := range []string{"/api/v1/workflows", "/api/v1/credentials", "/api/v1/users", "/api/v1/auth/me", "/api/v1/webhooks", "/api//v1/workflows"} {
		status, _ = c.do("GET", path, nil, nil)
		assert.Equal(t, http.StatusUnauthorized, status, path)
	}
	status, _ = c.do("GET", "/api/v1/workflows", nil, bearer("not-a-token"))
	assert.Equal(t, http.StatusUnauthorized, status)

	// The first account becomes the admin and is signed in.
	status, body = c.do("POST", "/api/v1/auth/register", map[string]string{"email": "Admin@Example.com", "password": testPassword}, nil)
	require.Equal(t, http.StatusCreated, status, body)
	adminToken, _ := body["token"].(string)
	require.NotEmpty(t, adminToken)
	assert.Equal(t, "admin", body["user"].(map[string]interface{})["role"])

	// Sign-up is now closed.
	status, body = c.do("POST", "/api/v1/auth/register", map[string]string{"email": "second@example.com", "password": testPassword}, nil)
	assert.Equal(t, http.StatusForbidden, status, body)
	status, body = c.do("GET", "/api/v1/auth/status", nil, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, false, body["setupRequired"])

	// The token opens the API.
	status, _ = c.do("GET", "/api/v1/workflows", nil, bearer(adminToken))
	assert.Equal(t, http.StatusOK, status)
	status, body = c.do("GET", "/api/v1/auth/me", nil, bearer(adminToken))
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "admin@example.com", body["email"])

	// Login works, with the email in any case.
	status, body = c.do("POST", "/api/v1/auth/login", map[string]string{"email": "admin@example.com", "password": testPassword}, nil)
	require.Equal(t, http.StatusOK, status, body)
	loginToken := body["token"].(string)
	status, _ = c.do("POST", "/api/v1/auth/login", map[string]string{"email": "admin@example.com", "password": "Wr0ng!Pass"}, nil)
	assert.Equal(t, http.StatusUnauthorized, status)

	// Only admins create users.
	status, body = c.do("POST", "/api/v1/users", map[string]string{"email": "member@example.com", "password": testPassword}, bearer(adminToken))
	require.Equal(t, http.StatusCreated, status, body)
	assert.Equal(t, "member", body["role"])

	status, body = c.do("POST", "/api/v1/auth/login", map[string]string{"email": "member@example.com", "password": testPassword}, nil)
	require.Equal(t, http.StatusOK, status, body)
	memberToken := body["token"].(string)

	status, _ = c.do("POST", "/api/v1/users", map[string]string{"email": "x@example.com", "password": testPassword}, bearer(memberToken))
	assert.Equal(t, http.StatusForbidden, status)
	status, _ = c.do("GET", "/api/v1/users", nil, bearer(memberToken))
	assert.Equal(t, http.StatusForbidden, status)
	status, _ = c.do("POST", "/api/v1/invites", map[string]string{"email": "y@example.com", "role": "admin"}, bearer(memberToken))
	assert.Equal(t, http.StatusForbidden, status, "members cannot invite")

	// A member cannot make themselves admin through /me.
	status, body = c.do("PATCH", "/api/v1/auth/me", map[string]string{"role": "admin"}, bearer(memberToken))
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "member", body["role"])

	// Logout ends the session.
	status, _ = c.do("POST", "/api/v1/auth/logout", nil, bearer(loginToken))
	assert.Equal(t, http.StatusNoContent, status)
	status, _ = c.do("GET", "/api/v1/workflows", nil, bearer(loginToken))
	assert.Equal(t, http.StatusUnauthorized, status)
	status, _ = c.do("GET", "/api/v1/workflows", nil, bearer(adminToken))
	assert.Equal(t, http.StatusOK, status, "other sessions are unaffected")
}

func TestServeAPIKeys(t *testing.T) {
	clearSecretEnv(t)
	c := testClient{t: t, url: testServer(t, newTestAuthManager()).URL}

	status, body := c.do("POST", "/api/v1/auth/register", map[string]string{"email": "admin@example.com", "password": testPassword}, nil)
	require.Equal(t, http.StatusCreated, status, body)
	token := body["token"].(string)

	status, body = c.do("POST", "/api/v1/api-keys", map[string]string{"name": "ci"}, bearer(token))
	require.Equal(t, http.StatusCreated, status, body)
	key, _ := body["key"].(string)
	require.NotEmpty(t, key)
	apiKey := body["apiKey"].(map[string]interface{})
	assert.Empty(t, apiKey["key"], "the stored hash is never returned")
	keyID := apiKey["id"].(string)

	for name, headers := range map[string]map[string]string{
		"X-API-Key":      {"X-API-Key": key},
		"Bearer":         {"Authorization": "Bearer " + key},
		"Api-Key scheme": {"Authorization": "Api-Key " + key},
	} {
		status, _ = c.do("GET", "/api/v1/workflows", nil, headers)
		assert.Equal(t, http.StatusOK, status, name)
	}

	status, _ = c.do("GET", "/api/v1/workflows", nil, map[string]string{"X-API-Key": key[:8] + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="})
	assert.Equal(t, http.StatusUnauthorized, status, "matching prefix, wrong key")

	status, body = c.do("GET", "/api/v1/api-keys", nil, bearer(token))
	require.Equal(t, http.StatusOK, status)
	assert.EqualValues(t, 1, body["count"])

	status, _ = c.do("DELETE", "/api/v1/api-keys/"+keyID, nil, bearer(token))
	assert.Equal(t, http.StatusNoContent, status)
	status, _ = c.do("GET", "/api/v1/workflows", nil, map[string]string{"X-API-Key": key})
	assert.Equal(t, http.StatusUnauthorized, status, "deleted keys stop working")
}

func TestServeQueryTokenOnlyForPush(t *testing.T) {
	clearSecretEnv(t)
	c := testClient{t: t, url: testServer(t, newTestAuthManager()).URL}

	status, body := c.do("POST", "/api/v1/auth/register", map[string]string{"email": "admin@example.com", "password": testPassword}, nil)
	require.Equal(t, http.StatusCreated, status, body)
	token := body["token"].(string)

	status, _ = c.do("GET", "/api/v1/workflows?token="+token, nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status, "query tokens are not accepted on the REST API")

	status, _ = c.do("GET", "/api/v1/push", nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status)

	// With the token the request reaches the WebSocket upgrader, which
	// rejects this plain GET as a bad request rather than unauthorized.
	status, _ = c.do("GET", "/api/v1/push?token="+token, nil, nil)
	assert.Equal(t, http.StatusBadRequest, status)
}

func TestServeNoAuth(t *testing.T) {
	c := testClient{t: t, url: testServer(t, nil).URL}

	status, _ := c.do("GET", "/api/v1/workflows", nil, nil)
	assert.Equal(t, http.StatusOK, status)

	status, body := c.do("GET", "/api/v1/auth/status", nil, nil)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, false, body["authEnabled"])
}
