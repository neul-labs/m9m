package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testIdP serves discovery and a JWKS whose keys can be swapped (rotation).
type testIdP struct {
	srv       *httptest.Server
	mu        sync.Mutex
	keys      map[string]*rsa.PrivateKey
	jwksHits  atomic.Int32
	discovery bool
}

func newTestIdP(t *testing.T, discovery bool) *testIdP {
	t.Helper()
	idp := &testIdP{keys: map[string]*rsa.PrivateKey{}, discovery: discovery}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		if !idp.discovery {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": idp.srv.URL, "jwks_uri": idp.srv.URL + "/keys"})
	})
	jwks := func(w http.ResponseWriter, r *http.Request) {
		idp.jwksHits.Add(1)
		idp.mu.Lock()
		defer idp.mu.Unlock()
		var keys []map[string]string
		for kid, k := range idp.keys {
			keys = append(keys, map[string]string{
				"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256",
				"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes()),
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"keys": keys})
	}
	mux.HandleFunc("/keys", jwks)
	mux.HandleFunc("/.well-known/jwks.json", jwks)
	idp.srv = httptest.NewServer(mux)
	t.Cleanup(idp.srv.Close)
	return idp
}

var (
	testKeyOnce sync.Once
	testKeys    []*rsa.PrivateKey
)

// testRSAKey returns one of a few shared 2048-bit keys (generation is slow).
func testRSAKey(t *testing.T, i int) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		for n := 0; n < 3; n++ {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				panic(err)
			}
			testKeys = append(testKeys, k)
		}
	})
	return testKeys[i]
}

func (idp *testIdP) setKeys(keys map[string]*rsa.PrivateKey) {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	idp.keys = keys
}

func signRS256(t *testing.T, key *rsa.PrivateKey, kid string, claims jwt.MapClaims) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	if kid != "" {
		tok.Header["kid"] = kid
	}
	s, err := tok.SignedString(key)
	require.NoError(t, err)
	return s
}

func baseClaims(iss string) jwt.MapClaims {
	now := time.Now()
	return jwt.MapClaims{
		"iss": iss, "sub": "usr_1", "aud": "m9m-cloud", "org": "org_a",
		"roles": []string{"member"}, "scp": "m9m:read m9m:write",
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}
}

func TestOIDCVerifier_ValidTokenViaDiscovery(t *testing.T) {
	idp := newTestIdP(t, true)
	idp.setKeys(map[string]*rsa.PrivateKey{"k1": testRSAKey(t, 0)})
	v, err := NewOIDCVerifier(OIDCConfig{Issuer: idp.srv.URL})
	require.NoError(t, err)

	tok := signRS256(t, testRSAKey(t, 0), "k1", baseClaims(idp.srv.URL))
	assert.True(t, IsOIDCToken(tok))
	p, err := v.Verify(context.Background(), tok)
	require.NoError(t, err)
	assert.Equal(t, "usr_1", p.Subject)
	assert.Equal(t, "org_a", p.Tenant)
	assert.Equal(t, RoleMember, p.Role)
	assert.Equal(t, "usr_1", p.User().ID)
	assert.Equal(t, "member", p.User().Role)

	// Cached: a second verify does not refetch.
	_, err = v.Verify(context.Background(), tok)
	require.NoError(t, err)
	assert.EqualValues(t, 1, idp.jwksHits.Load())
}

func TestOIDCVerifier_FallbackJWKSAndArrayAudience(t *testing.T) {
	idp := newTestIdP(t, false) // no discovery document
	idp.setKeys(map[string]*rsa.PrivateKey{"k1": testRSAKey(t, 0)})
	v, err := NewOIDCVerifier(OIDCConfig{Issuer: idp.srv.URL, TenantClaim: "tenant"})
	require.NoError(t, err)

	c := baseClaims(idp.srv.URL)
	c["aud"] = []string{"other", "m9m-cloud"}
	delete(c, "org")
	c["tenant"] = "acme"
	p, err := v.Verify(context.Background(), signRS256(t, testRSAKey(t, 0), "k1", c))
	require.NoError(t, err)
	assert.Equal(t, "acme", p.Tenant)
}

func TestOIDCVerifier_KidRotation(t *testing.T) {
	idp := newTestIdP(t, true)
	idp.setKeys(map[string]*rsa.PrivateKey{"k1": testRSAKey(t, 0)})
	v, err := NewOIDCVerifier(OIDCConfig{Issuer: idp.srv.URL, RefreshRateLimit: time.Nanosecond})
	require.NoError(t, err)

	_, err = v.Verify(context.Background(), signRS256(t, testRSAKey(t, 0), "k1", baseClaims(idp.srv.URL)))
	require.NoError(t, err)

	// The IdP rotates to k2 (and drops k1). The unknown kid forces a refetch
	// well within the 5 minute cache window.
	idp.setKeys(map[string]*rsa.PrivateKey{"k2": testRSAKey(t, 1)})
	time.Sleep(time.Millisecond)
	_, err = v.Verify(context.Background(), signRS256(t, testRSAKey(t, 1), "k2", baseClaims(idp.srv.URL)))
	require.NoError(t, err)
	assert.EqualValues(t, 2, idp.jwksHits.Load())

	// A token signed with the wrong key for a known kid fails.
	_, err = v.Verify(context.Background(), signRS256(t, testRSAKey(t, 2), "k2", baseClaims(idp.srv.URL)))
	assert.Error(t, err)
}

func TestOIDCVerifier_UnknownKidRefetchIsRateLimited(t *testing.T) {
	idp := newTestIdP(t, true)
	idp.setKeys(map[string]*rsa.PrivateKey{"k1": testRSAKey(t, 0)})
	v, err := NewOIDCVerifier(OIDCConfig{Issuer: idp.srv.URL}) // default 10s limit
	require.NoError(t, err)

	_, err = v.Verify(context.Background(), signRS256(t, testRSAKey(t, 0), "k1", baseClaims(idp.srv.URL)))
	require.NoError(t, err)
	for i := 0; i < 5; i++ {
		_, err = v.Verify(context.Background(), signRS256(t, testRSAKey(t, 1), "bogus", baseClaims(idp.srv.URL)))
		assert.Error(t, err)
	}
	assert.EqualValues(t, 1, idp.jwksHits.Load(), "unknown kids must not hammer the JWKS endpoint")
}

func TestOIDCVerifier_CacheExpires(t *testing.T) {
	idp := newTestIdP(t, true)
	idp.setKeys(map[string]*rsa.PrivateKey{"k1": testRSAKey(t, 0)})
	now := time.Now()
	clock := func() time.Time { return now }
	v, err := NewOIDCVerifier(OIDCConfig{Issuer: idp.srv.URL, Now: clock})
	require.NoError(t, err)
	tok := signRS256(t, testRSAKey(t, 0), "k1", baseClaims(idp.srv.URL))
	_, err = v.Verify(context.Background(), tok)
	require.NoError(t, err)
	now = now.Add(4 * time.Minute)
	_, err = v.Verify(context.Background(), tok)
	require.NoError(t, err)
	assert.EqualValues(t, 1, idp.jwksHits.Load())
	now = now.Add(2 * time.Minute)
	_, err = v.Verify(context.Background(), tok)
	require.NoError(t, err)
	assert.EqualValues(t, 2, idp.jwksHits.Load(), "keys older than 5 minutes are refetched")
}

func TestOIDCVerifier_Rejects(t *testing.T) {
	idp := newTestIdP(t, true)
	idp.setKeys(map[string]*rsa.PrivateKey{"k1": testRSAKey(t, 0)})
	v, err := NewOIDCVerifier(OIDCConfig{Issuer: idp.srv.URL})
	require.NoError(t, err)

	cases := map[string]func(jwt.MapClaims){
		"wrong audience":   func(c jwt.MapClaims) { c["aud"] = "onto-cloud" },
		"wrong issuer":     func(c jwt.MapClaims) { c["iss"] = "https://evil.example.com" },
		"expired":          func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"no exp":           func(c jwt.MapClaims) { delete(c, "exp") },
		"no tenant claim":  func(c jwt.MapClaims) { delete(c, "org") },
		"no subject":       func(c jwt.MapClaims) { delete(c, "sub") },
		"audience missing": func(c jwt.MapClaims) { delete(c, "aud") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := baseClaims(idp.srv.URL)
			mutate(c)
			_, err := v.Verify(context.Background(), signRS256(t, testRSAKey(t, 0), "k1", c))
			assert.Error(t, err)
		})
	}

	t.Run("HS256 with kid", func(t *testing.T) {
		tok := jwt.NewWithClaims(jwt.SigningMethodHS256, baseClaims(idp.srv.URL))
		tok.Header["kid"] = "k1"
		s, err := tok.SignedString([]byte("a-very-long-shared-secret-for-tests"))
		require.NoError(t, err)
		assert.False(t, IsOIDCToken(s))
		_, err = v.Verify(context.Background(), s)
		assert.Error(t, err)
	})
}

func TestIsOIDCToken(t *testing.T) {
	assert.False(t, IsOIDCToken("nk_abcdef"))
	assert.False(t, IsOIDCToken("not.a.jwt"))
	assert.False(t, IsOIDCToken(signRS256(t, testRSAKey(t, 0), "", jwt.MapClaims{"sub": "x"})), "no kid")
	assert.True(t, IsOIDCToken(signRS256(t, testRSAKey(t, 0), "k", jwt.MapClaims{"sub": "x"})))
}

func TestMapOIDCRoles(t *testing.T) {
	assert.Equal(t, RoleAdmin, MapOIDCRoles([]string{"viewer", "admin"}))
	assert.Equal(t, RoleMember, MapOIDCRoles([]string{"member"}))
	assert.Equal(t, RoleViewer, MapOIDCRoles([]string{"viewer"}))
	assert.Equal(t, RoleViewer, MapOIDCRoles(nil))
	assert.Equal(t, RoleViewer, MapOIDCRoles([]string{"owner"}))
}

func TestNewOIDCVerifier_Defaults(t *testing.T) {
	_, err := NewOIDCVerifier(OIDCConfig{})
	assert.Error(t, err)
	v, err := NewOIDCVerifier(OIDCConfig{Issuer: "https://api.neullabs.com"})
	require.NoError(t, err)
	cfg := v.Config()
	assert.Equal(t, "m9m-cloud", cfg.Audience)
	assert.Equal(t, "org", cfg.TenantClaim)
	assert.Equal(t, 5*time.Minute, cfg.CacheTTL)
}
