package api

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// oidcFixture is an httptest JWKS server plus a signing key.
type oidcFixture struct {
	issuer string
	key    *rsa.PrivateKey
}

func newOIDCFixture(t *testing.T) *oidcFixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": srv.URL, "jwks_uri": srv.URL + "/.well-known/jwks.json"})
	})
	mux.HandleFunc("/.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{{
			"kty": "RSA", "kid": "test-key", "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	return &oidcFixture{issuer: srv.URL, key: key}
}

func (f *oidcFixture) token(t *testing.T, sub, org string, roles ...string) string {
	t.Helper()
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": f.issuer, "sub": sub, "aud": "m9m-cloud", "org": org, "roles": roles,
		"scp": "m9m:read m9m:write", "client_id": "m9m-cli",
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jti": sub + org,
	})
	tok.Header["kid"] = "test-key"
	s, err := tok.SignedString(f.key)
	require.NoError(t, err)
	return s
}

type apiClient struct {
	t     *testing.T
	base  string
	token string
}

func (c apiClient) do(method, path string, body interface{}) (int, []byte) {
	c.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(c.t, json.NewEncoder(&buf).Encode(body))
	}
	req, err := http.NewRequest(method, c.base+path, &buf)
	require.NoError(c.t, err)
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(c.t, err)
	defer resp.Body.Close()
	var out bytes.Buffer
	_, _ = out.ReadFrom(resp.Body)
	return resp.StatusCode, out.Bytes()
}

func listWorkflowIDs(t *testing.T, c apiClient) []string {
	t.Helper()
	code, body := c.do("GET", "/api/v1/workflows", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	ids := []string{}
	for _, w := range resp.Data {
		ids = append(ids, w.ID)
	}
	return ids
}

// TestTenancyIsolation_OIDC drives the real router and auth middleware with
// OIDC tokens for two organisations and checks that neither can see or
// change the other's data, on SQLite and memory storage.
func TestTenancyIsolation_OIDC(t *testing.T) {
	idp := newOIDCFixture(t)
	verifier, err := auth.NewOIDCVerifier(auth.OIDCConfig{Issuer: idp.issuer})
	require.NoError(t, err)

	backends := map[string]func(t *testing.T) storage.WorkflowStorage{
		"sqlite": func(t *testing.T) storage.WorkflowStorage {
			s, err := storage.NewSQLiteStorage(filepath.Join(t.TempDir(), "m9m.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = s.Close() })
			return s
		},
		"memory": func(t *testing.T) storage.WorkflowStorage { return storage.NewMemoryStorage() },
	}

	for name, newStore := range backends {
		t.Run(name, func(t *testing.T) {
			store := newStore(t)
			am := auth.NewAuthManager(auth.NewPersistentUserStorage(store), "tenancy-test-secret-0123456789abcdef", time.Hour)
			srv := httptest.NewServer(NewHandler(NewAPIServer(nil, nil, store), am, AuthOptions{OIDC: verifier}))
			t.Cleanup(srv.Close)

			a := apiClient{t, srv.URL, idp.token(t, "usr_alice", "org_a", "admin")}
			b := apiClient{t, srv.URL, idp.token(t, "usr_bob", "org_b", "member")}
			bViewer := apiClient{t, srv.URL, idp.token(t, "usr_vic", "org_b", "viewer")}

			// Tenant A creates a workflow and a credential.
			code, body := a.do("POST", "/api/v1/workflows", map[string]interface{}{"name": "a-secret-flow", "nodes": []interface{}{}})
			require.Equal(t, http.StatusCreated, code, string(body))
			var wf struct {
				ID          string `json:"id"`
				WorkspaceID string `json:"workspaceId"`
			}
			require.NoError(t, json.Unmarshal(body, &wf))
			require.NotEmpty(t, wf.ID)
			assert.Equal(t, "org_a", wf.WorkspaceID)

			code, body = a.do("POST", "/api/v1/credentials", map[string]interface{}{"name": "a-cred", "type": "httpBasicAuth", "data": map[string]string{"user": "u"}})
			require.Equal(t, http.StatusCreated, code, string(body))
			var cred struct{ ID string }
			require.NoError(t, json.Unmarshal(body, &cred))

			assert.Equal(t, []string{wf.ID}, listWorkflowIDs(t, a))

			// Tenant B cannot list, get, update, delete or activate it.
			assert.Empty(t, listWorkflowIDs(t, b))
			code, _ = b.do("GET", "/api/v1/workflows/"+wf.ID, nil)
			assert.Equal(t, http.StatusNotFound, code)
			code, _ = b.do("PUT", "/api/v1/workflows/"+wf.ID, map[string]interface{}{"name": "hijacked"})
			assert.Equal(t, http.StatusNotFound, code)
			code, _ = b.do("DELETE", "/api/v1/workflows/"+wf.ID, nil)
			assert.Equal(t, http.StatusNotFound, code)
			code, _ = b.do("POST", "/api/v1/workflows/"+wf.ID+"/activate", nil)
			assert.Equal(t, http.StatusNotFound, code)
			code, _ = b.do("POST", "/api/v1/workflows/"+wf.ID+"/duplicate", nil)
			assert.Equal(t, http.StatusNotFound, code)
			// Nor overwrite it by reusing its ID on create.
			code, _ = b.do("POST", "/api/v1/workflows", map[string]interface{}{"id": wf.ID, "name": "steal", "nodes": []interface{}{}})
			assert.Equal(t, http.StatusConflict, code)

			// Credentials likewise.
			code, body = b.do("GET", "/api/v1/credentials", nil)
			require.Equal(t, http.StatusOK, code)
			assert.JSONEq(t, `[]`, string(body))
			code, _ = b.do("GET", "/api/v1/credentials/"+cred.ID, nil)
			assert.Equal(t, http.StatusNotFound, code)
			code, _ = b.do("PUT", "/api/v1/credentials/"+cred.ID, map[string]interface{}{"name": "x", "type": "t"})
			assert.Equal(t, http.StatusNotFound, code)
			code, _ = b.do("DELETE", "/api/v1/credentials/"+cred.ID, nil)
			assert.Equal(t, http.StatusNotFound, code)

			// Process-wide endpoints are closed to non-default tenants;
			// tenant-scoped ones (schedules, jobs, DLQ) are open; local
			// identity management is closed to OIDC principals.
			code, _ = b.do("GET", "/api/v1/metrics", nil)
			assert.Equal(t, http.StatusForbidden, code)
			code, _ = b.do("GET", "/api/v1/schedules", nil)
			assert.Equal(t, http.StatusOK, code)
			code, _ = b.do("GET", "/api/v1/dlq", nil)
			assert.Equal(t, http.StatusOK, code)
			code, _ = b.do("GET", "/api/v1/users", nil)
			assert.Equal(t, http.StatusForbidden, code)

			// A viewer can read but not write.
			code, _ = bViewer.do("GET", "/api/v1/workflows", nil)
			assert.Equal(t, http.StatusOK, code)
			code, _ = bViewer.do("POST", "/api/v1/workflows", map[string]interface{}{"name": "nope", "nodes": []interface{}{}})
			assert.Equal(t, http.StatusForbidden, code)

			// A's workflow is untouched and still A's.
			code, body = a.do("GET", "/api/v1/workflows/"+wf.ID, nil)
			require.Equal(t, http.StatusOK, code)
			assert.Contains(t, string(body), "a-secret-flow")

			// Local sign-in uses the default tenant: it sees neither org's rows,
			// and its own rows are invisible to the orgs.
			_, err := am.RegisterFirstUser(&auth.UserRegistration{Email: "admin@example.com", Password: "Correct-Horse-Battery-9!"})
			require.NoError(t, err)
			session, _, err := am.Login(&auth.UserCredentials{Email: "admin@example.com", Password: "Correct-Horse-Battery-9!"})
			require.NoError(t, err)
			local := apiClient{t, srv.URL, session}
			assert.Empty(t, listWorkflowIDs(t, local))
			code, body = local.do("POST", "/api/v1/workflows", map[string]interface{}{"name": "local-flow", "nodes": []interface{}{}})
			require.Equal(t, http.StatusCreated, code, string(body))
			require.NoError(t, json.Unmarshal(body, &wf))
			assert.Equal(t, tenancy.DefaultID, wf.WorkspaceID)
			assert.Len(t, listWorkflowIDs(t, a), 1)
			assert.Empty(t, listWorkflowIDs(t, b))

			// Malformed bearer tokens are rejected.
			code, _ = apiClient{t, srv.URL, "garbage.token.value"}.do("GET", "/api/v1/workflows", nil)
			assert.Equal(t, http.StatusUnauthorized, code)

			// A deletes its own workflow.
			code, _ = a.do("DELETE", "/api/v1/workflows/"+listWorkflowIDs(t, a)[0], nil)
			assert.Equal(t, http.StatusNoContent, code)
		})
	}
}

// TestRBAC_DenyReason covers the role and tenant checks, which apply to
// local sign-in and API keys as well as OIDC.
func TestRBAC_DenyReason(t *testing.T) {
	assert.Empty(t, denyReason(auth.RoleViewer, auth.MethodJWT, tenancy.DefaultID, "GET", "/api/v1/workflows"))
	assert.NotEmpty(t, denyReason(auth.RoleViewer, auth.MethodJWT, tenancy.DefaultID, "POST", "/api/v1/workflows"))
	assert.NotEmpty(t, denyReason(auth.RoleViewer, auth.MethodAPIKey, tenancy.DefaultID, "DELETE", "/api/v1/workflows/x"))
	assert.Empty(t, denyReason(auth.RoleViewer, auth.MethodJWT, tenancy.DefaultID, "POST", "/api/v1/auth/logout"))
	assert.Empty(t, denyReason(auth.RoleMember, auth.MethodOIDC, "org_a", "POST", "/api/v1/workflows"))
	assert.Empty(t, denyReason(auth.RoleAdmin, auth.MethodOIDC, "org_a", "DELETE", "/api/v1/workflows/x"))
	assert.NotEmpty(t, denyReason(auth.RoleAdmin, auth.MethodOIDC, "org_a", "GET", "/api/v1/api-keys"))
	assert.Empty(t, denyReason(auth.RoleAdmin, auth.MethodOIDC, "org_a", "POST", "/api/v1/workflows/x/execute-async"))
	assert.Empty(t, denyReason(auth.RoleAdmin, auth.MethodOIDC, "org_a", "GET", "/api/v1/schedules"))
	assert.NotEmpty(t, denyReason(auth.RoleAdmin, auth.MethodOIDC, "org_a", "GET", "/api/v1/metrics"))
	assert.Empty(t, denyReason(auth.RoleAdmin, auth.MethodJWT, tenancy.DefaultID, "GET", "/api/v1/schedules"))
}
