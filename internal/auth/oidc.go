package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// MethodOIDC is the authentication method reported for tokens verified
// against an external OIDC issuer's JWKS.
const MethodOIDC = "oidc"

// Defaults for OIDCConfig.
const (
	DefaultOIDCAudience     = "m9m-cloud"
	DefaultOIDCTenantClaim  = "org"
	DefaultJWKSCacheTTL     = 5 * time.Minute
	DefaultJWKSRefreshLimit = 10 * time.Second
	defaultOIDCLeeway       = 30 * time.Second
	maxJWKSBytes            = 1 << 20
)

// OIDCConfig configures verification of RS256 access tokens issued by an
// OIDC provider (api.neullabs.com, or a customer's own Okta/Entra/... IdP).
type OIDCConfig struct {
	// Issuer must equal the token's iss claim exactly. Required.
	Issuer string
	// Audience must appear in the token's aud claim (string or array).
	// Defaults to DefaultOIDCAudience.
	Audience string
	// TenantClaim names the claim that carries the tenant (organisation) ID.
	// Defaults to DefaultOIDCTenantClaim. Tokens without it are rejected.
	TenantClaim string
	// JWKSURL overrides key discovery. When empty the verifier reads
	// {Issuer}/.well-known/openid-configuration and uses its jwks_uri,
	// falling back to {Issuer}/.well-known/jwks.json.
	JWKSURL string

	// HTTPClient fetches discovery and JWKS documents. Defaults to a client
	// with a 10 second timeout.
	HTTPClient *http.Client
	// CacheTTL is how long fetched keys are trusted before a refetch.
	// Defaults to DefaultJWKSCacheTTL (5 minutes).
	CacheTTL time.Duration
	// RefreshRateLimit is the minimum time between two JWKS fetches, which
	// bounds refetches triggered by tokens with unknown key IDs. Defaults to
	// DefaultJWKSRefreshLimit.
	RefreshRateLimit time.Duration
	// Now overrides the clock (tests).
	Now func() time.Time
}

// OIDCPrincipal is the identity carried by a verified OIDC access token.
type OIDCPrincipal struct {
	Subject string
	Tenant  string
	Email   string
	Roles   []string
	// Role is the strongest m9m role among Roles. Tokens without a
	// recognised role get RoleViewer (read only).
	Role   UserRole
	Scope  string
	Claims jwt.MapClaims
}

// User returns a synthetic, non-persisted user for the principal. OIDC
// users are not provisioned into the local user store: the IdP owns the
// identity, and the role and tenant come from each token. The user ID is the
// token's sub claim.
func (p *OIDCPrincipal) User() *User {
	return &User{
		ID:     p.Subject,
		Email:  p.Email,
		Role:   string(p.Role),
		Active: true,
	}
}

// OIDCVerifier verifies RS256 JWTs against a JWKS, caching keys by kid.
type OIDCVerifier struct {
	cfg    OIDCConfig
	client *http.Client

	mu          sync.Mutex
	jwksURL     string
	keys        map[string]*rsa.PublicKey
	fetchedAt   time.Time
	lastAttempt time.Time
}

// NewOIDCVerifier validates cfg, applies defaults and returns a verifier.
// Keys are fetched lazily on the first token.
func NewOIDCVerifier(cfg OIDCConfig) (*OIDCVerifier, error) {
	cfg.Issuer = strings.TrimSpace(cfg.Issuer)
	if cfg.Issuer == "" {
		return nil, errors.New("oidc: issuer is required")
	}
	if cfg.Audience == "" {
		cfg.Audience = DefaultOIDCAudience
	}
	if cfg.TenantClaim == "" {
		cfg.TenantClaim = DefaultOIDCTenantClaim
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = DefaultJWKSCacheTTL
	}
	if cfg.RefreshRateLimit <= 0 {
		cfg.RefreshRateLimit = DefaultJWKSRefreshLimit
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &OIDCVerifier{cfg: cfg, client: client, jwksURL: cfg.JWKSURL}, nil
}

// Config returns the effective configuration (defaults applied).
func (v *OIDCVerifier) Config() OIDCConfig { return v.cfg }

// IsOIDCToken reports whether token should be routed to OIDC verification:
// a JWT whose header names an RSA algorithm and carries a kid. HS256
// session tokens and API keys return false.
func IsOIDCToken(token string) bool {
	if strings.Count(token, ".") != 2 {
		return false
	}
	head, _, _ := strings.Cut(token, ".")
	raw, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil {
		return false
	}
	var h struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return false
	}
	return strings.HasPrefix(h.Alg, "RS") && h.Kid != ""
}

// Verify checks the token's RS256 signature against the issuer's JWKS and
// its iss, aud and exp claims, and returns the principal.
func (v *OIDCVerifier) Verify(ctx context.Context, token string) (*OIDCPrincipal, error) {
	claims := jwt.MapClaims{}
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer(v.cfg.Issuer),
		jwt.WithAudience(v.cfg.Audience),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(defaultOIDCLeeway),
		jwt.WithTimeFunc(v.cfg.Now),
	)
	_, err := parser.ParseWithClaims(token, claims, func(t *jwt.Token) (interface{}, error) {
		kid, _ := t.Header["kid"].(string)
		if kid == "" {
			return nil, errors.New("token has no kid")
		}
		return v.key(ctx, kid)
	})
	if err != nil {
		return nil, fmt.Errorf("oidc: %w", err)
	}

	sub, _ := claims["sub"].(string)
	if sub == "" {
		return nil, errors.New("oidc: token has no sub claim")
	}
	tenant, _ := claims[v.cfg.TenantClaim].(string)
	if tenant == "" {
		return nil, fmt.Errorf("oidc: token has no %q tenant claim", v.cfg.TenantClaim)
	}

	p := &OIDCPrincipal{Subject: sub, Tenant: tenant, Claims: claims}
	p.Email, _ = claims["email"].(string)
	p.Scope, _ = claims["scp"].(string)
	if p.Scope == "" {
		p.Scope, _ = claims["scope"].(string)
	}
	p.Roles = stringsClaim(claims["roles"])
	if r, ok := claims["role"].(string); ok && r != "" {
		p.Roles = append(p.Roles, r)
	}
	p.Role = MapOIDCRoles(p.Roles)
	return p, nil
}

// MapOIDCRoles maps identity roles onto m9m's RBAC: admin is full access,
// member is read and write, viewer is read only. The strongest role wins;
// with no recognised role the principal is a viewer.
func MapOIDCRoles(roles []string) UserRole {
	best := RoleViewer
	for _, r := range roles {
		switch UserRole(strings.ToLower(strings.TrimSpace(r))) {
		case RoleAdmin:
			return RoleAdmin
		case RoleMember:
			best = RoleMember
		}
	}
	return best
}

func stringsClaim(v interface{}) []string {
	switch t := v.(type) {
	case string:
		return strings.Fields(t)
	case []interface{}:
		out := make([]string, 0, len(t))
		for _, e := range t {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// key returns the public key for kid. Keys are cached for CacheTTL; an
// unknown kid triggers a refetch, at most once per RefreshRateLimit. If a
// refetch fails, a previously cached key is still used.
func (v *OIDCVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	now := v.cfg.Now()
	k, known := v.keys[kid]
	stale := v.keys == nil || now.Sub(v.fetchedAt) >= v.cfg.CacheTTL
	if known && !stale {
		return k, nil
	}

	var fetchErr error
	if v.lastAttempt.IsZero() || now.Sub(v.lastAttempt) >= v.cfg.RefreshRateLimit {
		v.lastAttempt = now
		keys, err := v.fetchKeys(ctx)
		if err == nil {
			v.keys = keys
			v.fetchedAt = now
		} else {
			fetchErr = err
		}
	}

	if nk, ok := v.keys[kid]; ok {
		return nk, nil
	}
	if fetchErr != nil {
		return nil, fmt.Errorf("fetching JWKS: %w", fetchErr)
	}
	return nil, fmt.Errorf("unknown signing key %q", kid)
}

func (v *OIDCVerifier) fetchKeys(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	if v.jwksURL == "" {
		v.jwksURL = v.discoverJWKSURL(ctx)
	}
	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Use string `json:"use"`
			Alg string `json:"alg"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := v.getJSON(ctx, v.jwksURL, &doc); err != nil {
		return nil, err
	}
	keys := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, k := range doc.Keys {
		if k.Kty != "RSA" || k.Kid == "" || (k.Use != "" && k.Use != "sig") {
			continue
		}
		if k.Alg != "" && k.Alg != "RS256" {
			continue
		}
		pub, err := rsaKey(k.N, k.E)
		if err != nil {
			continue
		}
		keys[k.Kid] = pub
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("no usable RSA signing keys at %s", v.jwksURL)
	}
	return keys, nil
}

// discoverJWKSURL reads the issuer's discovery document, falling back to
// {issuer}/.well-known/jwks.json.
func (v *OIDCVerifier) discoverJWKSURL(ctx context.Context) string {
	base := strings.TrimSuffix(v.cfg.Issuer, "/")
	var doc struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := v.getJSON(ctx, base+"/.well-known/openid-configuration", &doc); err == nil && doc.JWKSURI != "" {
		return doc.JWKSURI
	}
	return base + "/.well-known/jwks.json"
}

func (v *OIDCVerifier) getJSON(ctx context.Context, url string, out interface{}) error {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxJWKSBytes)).Decode(out)
}

func rsaKey(n, e string) (*rsa.PublicKey, error) {
	nb, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(n, "="))
	if err != nil {
		return nil, err
	}
	eb, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(e, "="))
	if err != nil {
		return nil, err
	}
	if len(nb) == 0 || len(eb) == 0 || len(eb) > 4 {
		return nil, errors.New("invalid RSA key")
	}
	exp := 0
	for _, b := range eb {
		exp = exp<<8 | int(b)
	}
	if exp < 3 {
		return nil, errors.New("invalid RSA exponent")
	}
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: exp}
	if pub.N.BitLen() < 2048 {
		return nil, errors.New("RSA key shorter than 2048 bits")
	}
	return pub, nil
}
