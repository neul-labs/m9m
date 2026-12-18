package commands

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/pflag"

	"github.com/neul-labs/m9m/internal/auth"
)

// Authentication modes for `m9m serve` (--auth-mode / M9M_AUTH_MODE). They
// match the helm chart's auth.mode values.
const (
	authModeNone   = "none"   // no sign-in; loopback only (same as --no-auth)
	authModeAPIKey = "apiKey" // local sign-in: HS256 session tokens and API keys
	authModeOIDC   = "oidc"   // OIDC access tokens, plus local sign-in and API keys
)

var (
	serveAuthMode        string
	serveOIDCIssuer      string
	serveOIDCAudience    string
	serveOIDCTenantClaim string
	serveOIDCJWKSURL     string
)

// addServeAuthFlags defines the authentication-mode and OIDC flags. Each
// falls back to its environment variable when not given.
func addServeAuthFlags(flags *pflag.FlagSet) {
	flags.StringVar(&serveAuthMode, "auth-mode", "", "Authentication mode: oidc, apiKey or none (env M9M_AUTH_MODE; default oidc when an issuer is set, else apiKey)")
	flags.StringVar(&serveOIDCIssuer, "oidc-issuer", "", "OIDC issuer URL whose RS256 access tokens are accepted (env M9M_OIDC_ISSUER)")
	flags.StringVar(&serveOIDCAudience, "oidc-audience", "", "Required token audience (env M9M_OIDC_AUDIENCE, default "+auth.DefaultOIDCAudience+")")
	flags.StringVar(&serveOIDCTenantClaim, "oidc-tenant-claim", "", "Token claim holding the tenant ID (env M9M_OIDC_TENANT_CLAIM, default "+auth.DefaultOIDCTenantClaim+")")
	flags.StringVar(&serveOIDCJWKSURL, "oidc-jwks-url", "", "JWKS URL; default is discovery from the issuer (env M9M_OIDC_JWKS_URL)")
}

// serveAuthSettings is the resolved authentication configuration.
type serveAuthSettings struct {
	Mode string
	OIDC auth.OIDCConfig
}

func flagOrEnv(flag, env string) string {
	if v := strings.TrimSpace(flag); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(env))
}

// normalizeAuthMode accepts the documented spellings case-insensitively.
func normalizeAuthMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "":
		return "", nil
	case "none", "off", "disabled":
		return authModeNone, nil
	case "apikey", "api-key", "api_key", "local":
		return authModeAPIKey, nil
	case "oidc":
		return authModeOIDC, nil
	}
	return "", fmt.Errorf("unknown auth mode %q: use oidc, apiKey or none", mode)
}

// resolveServeAuth combines --no-auth, --auth-mode/M9M_AUTH_MODE and the OIDC
// flags/env vars. With no mode given it is oidc when an issuer is set, none
// with --no-auth, and apiKey otherwise.
func resolveServeAuth(noAuth bool) (serveAuthSettings, error) {
	mode, err := normalizeAuthMode(flagOrEnv(serveAuthMode, "M9M_AUTH_MODE"))
	if err != nil {
		return serveAuthSettings{}, err
	}
	cfg := auth.OIDCConfig{
		Issuer:      flagOrEnv(serveOIDCIssuer, "M9M_OIDC_ISSUER"),
		Audience:    flagOrEnv(serveOIDCAudience, "M9M_OIDC_AUDIENCE"),
		TenantClaim: flagOrEnv(serveOIDCTenantClaim, "M9M_OIDC_TENANT_CLAIM"),
		JWKSURL:     flagOrEnv(serveOIDCJWKSURL, "M9M_OIDC_JWKS_URL"),
	}

	if noAuth {
		if mode != "" && mode != authModeNone {
			return serveAuthSettings{}, fmt.Errorf("--no-auth conflicts with auth mode %q", mode)
		}
		mode = authModeNone
	}
	if mode == "" {
		if cfg.Issuer != "" {
			mode = authModeOIDC
		} else {
			mode = authModeAPIKey
		}
	}
	if mode == authModeOIDC && cfg.Issuer == "" {
		return serveAuthSettings{}, fmt.Errorf("auth mode oidc needs an issuer: set --oidc-issuer or M9M_OIDC_ISSUER")
	}
	if cfg.Audience == "" {
		cfg.Audience = auth.DefaultOIDCAudience
	}
	if cfg.TenantClaim == "" {
		cfg.TenantClaim = auth.DefaultOIDCTenantClaim
	}
	return serveAuthSettings{Mode: mode, OIDC: cfg}, nil
}
