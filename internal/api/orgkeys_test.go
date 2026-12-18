package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/storage"
)

// scopedToken signs a token like idp.token but with an explicit scp.
func (f *oidcFixture) scopedToken(t *testing.T, sub, org, scp string, roles ...string) string {
	t.Helper()
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": f.issuer, "sub": sub, "aud": "m9m-cloud", "org": org, "roles": roles,
		"scp": scp, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	tok.Header["kid"] = "test-key"
	s, err := tok.SignedString(f.key)
	require.NoError(t, err)
	return s
}

// TestOrgKeysScopesAndStaticKeys covers decisions #1, #2 and #12: nk_ keys
// through introspection (Bearer and X-API-Key), scp narrowing the role, and
// operator keys from M9M_API_KEYS_FILE.
func TestOrgKeysScopesAndStaticKeys(t *testing.T) {
	idp := newOIDCFixture(t)
	verifier, err := auth.NewOIDCVerifier(auth.OIDCConfig{Issuer: idp.issuer})
	require.NoError(t, err)

	keys := map[string]map[string]interface{}{
		"nk_member_a": {"active": true, "sub": "key_m", "org": "org_a", "roles": []string{"member"}, "aud": "m9m-cloud"},
		"nk_viewer_a": {"active": true, "sub": "key_v", "org": "org_a", "roles": []string{"viewer"}, "aud": "m9m-cloud"},
	}
	calls := 0
	intro := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer m9m-intro", r.Header.Get("Authorization"))
		var body struct{ Token string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls++
		ans, ok := keys[body.Token]
		if !ok {
			ans = map[string]interface{}{"active": false}
		}
		_ = json.NewEncoder(w).Encode(ans)
	}))
	t.Cleanup(intro.Close)
	ki, err := auth.NewKeyIntrospector(auth.IntrospectionConfig{URL: intro.URL + "/v1/keys/introspect", Token: "m9m-intro"})
	require.NoError(t, err)

	sum := sha256.Sum256([]byte("operator-key"))
	keysFile := filepath.Join(t.TempDir(), "api-keys")
	require.NoError(t, os.WriteFile(keysFile, []byte("ops:"+hex.EncodeToString(sum[:])+"\n"), 0o600))
	static, err := auth.LoadStaticKeys(keysFile)
	require.NoError(t, err)

	store := storage.NewMemoryStorage()
	am := auth.NewAuthManager(auth.NewPersistentUserStorage(store), "orgkeys-test-secret-0123456789abcdef", time.Hour)
	srv := httptest.NewServer(NewHandler(NewAPIServer(nil, nil, store), am,
		AuthOptions{OIDC: verifier, Introspector: ki, StaticKeys: static}))
	t.Cleanup(srv.Close)

	do := func(method, path, header, value string, body interface{}) (int, []byte) {
		c := apiClient{t: t, base: srv.URL}
		if header == "Authorization" {
			c.token = value
			return c.do(method, path, body)
		}
		req, _ := http.NewRequest(method, srv.URL+path, nil)
		req.Header.Set(header, value)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		return resp.StatusCode, nil
	}

	// A member nk_ key (Bearer) writes into its org.
	code, body := do("POST", "/api/v1/workflows", "Authorization", "nk_member_a", map[string]interface{}{"name": "via-key", "nodes": []interface{}{}})
	require.Equal(t, http.StatusCreated, code, string(body))
	var wf struct{ WorkspaceID string }
	require.NoError(t, json.Unmarshal(body, &wf))
	assert.Equal(t, "org_a", wf.WorkspaceID)
	// The org's OIDC user sees it.
	a := apiClient{t, srv.URL, idp.token(t, "usr_a", "org_a", "admin")}
	assert.Len(t, listWorkflowIDs(t, a), 1)
	// Another org does not.
	b := apiClient{t, srv.URL, idp.token(t, "usr_b", "org_b", "admin")}
	assert.Len(t, listWorkflowIDs(t, b), 0)

	// X-API-Key works too; the viewer key reads but cannot write.
	code, _ = do("GET", "/api/v1/workflows", "X-API-Key", "nk_viewer_a", nil)
	assert.Equal(t, http.StatusOK, code)
	code, _ = do("POST", "/api/v1/workflows", "X-API-Key", "nk_viewer_a", nil)
	assert.Equal(t, http.StatusForbidden, code)
	// Revoked/unknown keys are 401 and never cached.
	before := calls
	code, _ = do("GET", "/api/v1/workflows", "Authorization", "nk_revoked", nil)
	assert.Equal(t, http.StatusUnauthorized, code)
	code, _ = do("GET", "/api/v1/workflows", "Authorization", "nk_revoked", nil)
	assert.Equal(t, http.StatusUnauthorized, code)
	assert.Equal(t, before+2, calls)
	// An nk_ key cannot manage local users or keys.
	code, _ = do("GET", "/api/v1/users", "Authorization", "nk_member_a", nil)
	assert.Equal(t, http.StatusForbidden, code)

	// scp narrows: an admin with only m9m:read cannot write.
	ro := apiClient{t, srv.URL, idp.scopedToken(t, "usr_ro", "org_a", "m9m:read offline_access", "admin")}
	code, _ = ro.do("GET", "/api/v1/workflows", nil)
	assert.Equal(t, http.StatusOK, code)
	code, _ = ro.do("POST", "/api/v1/workflows", map[string]interface{}{"name": "x", "nodes": []interface{}{}})
	assert.Equal(t, http.StatusForbidden, code)
	// A token scoped to another product gets nothing.
	other := apiClient{t, srv.URL, idp.scopedToken(t, "usr_o", "org_a", "onto:read onto:write", "admin")}
	code, _ = other.do("GET", "/api/v1/workflows", nil)
	assert.Equal(t, http.StatusForbidden, code)

	// Operator keys authenticate in the default tenant.
	code, _ = do("GET", "/api/v1/workflows", "X-API-Key", "operator-key", nil)
	assert.Equal(t, http.StatusOK, code)
	code, _ = do("GET", "/api/v1/workflows", "Authorization", "wrong-operator-key", nil)
	assert.Equal(t, http.StatusUnauthorized, code)
}
