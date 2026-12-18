package commands

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func clearAuthEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"M9M_AUTH_MODE", "M9M_OIDC_ISSUER", "M9M_OIDC_AUDIENCE", "M9M_OIDC_TENANT_CLAIM", "M9M_OIDC_JWKS_URL"} {
		t.Setenv(k, "")
	}
	serveAuthMode, serveOIDCIssuer, serveOIDCAudience, serveOIDCTenantClaim, serveOIDCJWKSURL = "", "", "", "", ""
	t.Cleanup(func() {
		serveAuthMode, serveOIDCIssuer, serveOIDCAudience, serveOIDCTenantClaim, serveOIDCJWKSURL = "", "", "", "", ""
	})
}

func TestResolveServeAuth(t *testing.T) {
	t.Run("default is apiKey", func(t *testing.T) {
		clearAuthEnv(t)
		s, err := resolveServeAuth(false)
		require.NoError(t, err)
		assert.Equal(t, authModeAPIKey, s.Mode)
	})
	t.Run("no-auth is none", func(t *testing.T) {
		clearAuthEnv(t)
		s, err := resolveServeAuth(true)
		require.NoError(t, err)
		assert.Equal(t, authModeNone, s.Mode)
	})
	t.Run("issuer from env implies oidc with defaults", func(t *testing.T) {
		clearAuthEnv(t)
		t.Setenv("M9M_OIDC_ISSUER", "https://api.neullabs.com")
		s, err := resolveServeAuth(false)
		require.NoError(t, err)
		assert.Equal(t, authModeOIDC, s.Mode)
		assert.Equal(t, "https://api.neullabs.com", s.OIDC.Issuer)
		assert.Equal(t, "m9m-cloud", s.OIDC.Audience)
		assert.Equal(t, "org", s.OIDC.TenantClaim)
		assert.Empty(t, s.OIDC.JWKSURL)
	})
	t.Run("env names match the helm chart", func(t *testing.T) {
		clearAuthEnv(t)
		t.Setenv("M9M_AUTH_MODE", "oidc")
		t.Setenv("M9M_OIDC_ISSUER", "https://idp.example.com")
		t.Setenv("M9M_OIDC_AUDIENCE", "custom")
		t.Setenv("M9M_OIDC_TENANT_CLAIM", "tid")
		t.Setenv("M9M_OIDC_JWKS_URL", "https://idp.example.com/keys")
		s, err := resolveServeAuth(false)
		require.NoError(t, err)
		assert.Equal(t, "custom", s.OIDC.Audience)
		assert.Equal(t, "tid", s.OIDC.TenantClaim)
		assert.Equal(t, "https://idp.example.com/keys", s.OIDC.JWKSURL)
	})
	t.Run("flags win over env", func(t *testing.T) {
		clearAuthEnv(t)
		t.Setenv("M9M_OIDC_ISSUER", "https://env.example.com")
		serveOIDCIssuer = "https://flag.example.com"
		s, err := resolveServeAuth(false)
		require.NoError(t, err)
		assert.Equal(t, "https://flag.example.com", s.OIDC.Issuer)
	})
	t.Run("apiKey spelling", func(t *testing.T) {
		clearAuthEnv(t)
		t.Setenv("M9M_AUTH_MODE", "apiKey")
		s, err := resolveServeAuth(false)
		require.NoError(t, err)
		assert.Equal(t, authModeAPIKey, s.Mode)
	})
	t.Run("errors", func(t *testing.T) {
		clearAuthEnv(t)
		t.Setenv("M9M_AUTH_MODE", "oidc")
		_, err := resolveServeAuth(false)
		assert.Error(t, err, "oidc needs an issuer")

		t.Setenv("M9M_AUTH_MODE", "bogus")
		_, err = resolveServeAuth(false)
		assert.Error(t, err)

		t.Setenv("M9M_AUTH_MODE", "oidc")
		t.Setenv("M9M_OIDC_ISSUER", "https://api.neullabs.com")
		_, err = resolveServeAuth(true)
		assert.Error(t, err, "--no-auth conflicts with oidc")
	})
}
