package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/neul-labs/m9m/internal/offline"
)

// MethodOrgKey is the authentication method reported for Neul org API keys
// (nk_…) verified through the issuer's introspection endpoint.
const MethodOrgKey = "org-api-key"

// OrgKeyPrefix marks a Neul org API key.
const OrgKeyPrefix = "nk_"

// MaxIntrospectionCacheTTL is the longest an active introspection answer may
// be reused (decision #1). Inactive answers are never cached.
const MaxIntrospectionCacheTTL = 60 * time.Second

// ErrInactiveKey is returned for a key the issuer reports as inactive
// (unknown, revoked, wrong audience or no entitlement).
var ErrInactiveKey = errors.New("introspect: key is not active")

// IntrospectionConfig configures verification of nk_ org API keys through
// POST {issuer}/v1/keys/introspect (contracts/identity.md).
type IntrospectionConfig struct {
	// URL is the full introspection endpoint. When empty it is
	// Issuer + "/v1/keys/introspect".
	URL    string
	Issuer string
	// Token is this product's introspection token (NEUL_INTROSPECT_TOKEN).
	Token string
	// Audience, when set, must equal the answer's aud. Default "m9m-cloud".
	Audience string
	// CacheTTL for active answers; capped at MaxIntrospectionCacheTTL.
	CacheTTL   time.Duration
	HTTPClient *http.Client
	Now        func() time.Time
}

type introspectEntry struct {
	p   *OIDCPrincipal
	exp time.Time
}

// KeyIntrospector checks nk_ keys against the issuer and caches active
// answers for at most 60 seconds.
type KeyIntrospector struct {
	cfg    IntrospectionConfig
	client *http.Client

	mu    sync.Mutex
	cache map[string]introspectEntry
}

// NewKeyIntrospector validates cfg and applies defaults.
func NewKeyIntrospector(cfg IntrospectionConfig) (*KeyIntrospector, error) {
	if cfg.URL == "" {
		if cfg.Issuer == "" {
			return nil, errors.New("introspect: set the issuer or the introspection URL")
		}
		cfg.URL = strings.TrimRight(cfg.Issuer, "/") + "/v1/keys/introspect"
	}
	if cfg.Token == "" {
		return nil, errors.New("introspect: the introspection token (NEUL_INTROSPECT_TOKEN) is required")
	}
	if cfg.Audience == "" {
		cfg.Audience = DefaultOIDCAudience
	}
	if cfg.CacheTTL <= 0 || cfg.CacheTTL > MaxIntrospectionCacheTTL {
		cfg.CacheTTL = MaxIntrospectionCacheTTL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &KeyIntrospector{cfg: cfg, client: client, cache: map[string]introspectEntry{}}, nil
}

// IsOrgKey reports whether token looks like a Neul org API key.
func IsOrgKey(token string) bool { return strings.HasPrefix(token, OrgKeyPrefix) }

// Introspect returns the principal for an active key. Its org and roles are
// treated exactly like JWT claims; it carries no scp, so the role alone
// decides (decision #2).
func (k *KeyIntrospector) Introspect(ctx context.Context, key string) (*OIDCPrincipal, error) {
	sum := sha256.Sum256([]byte(key))
	id := hex.EncodeToString(sum[:])
	now := k.cfg.Now()
	k.mu.Lock()
	if e, ok := k.cache[id]; ok {
		if now.Before(e.exp) {
			k.mu.Unlock()
			return e.p, nil
		}
		delete(k.cache, id)
	}
	k.mu.Unlock()

	if offline.BlocksCall(k.cfg.URL) {
		return nil, errors.New("introspect: NEUL_OFFLINE is set; refusing to contact *.neullabs.com")
	}
	body, _ := json.Marshal(map[string]string{"token": key})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, k.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("introspect: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+k.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("introspect: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("introspect: HTTP %d", resp.StatusCode)
	}
	var ans struct {
		Active    bool     `json:"active"`
		TokenType string   `json:"token_type"`
		Sub       string   `json:"sub"`
		KeyID     string   `json:"key_id"`
		Org       string   `json:"org"`
		Name      string   `json:"name"`
		Roles     []string `json:"roles"`
		Aud       string   `json:"aud"`
		Scp       string   `json:"scp"`
	}
	if err := json.Unmarshal(raw, &ans); err != nil {
		return nil, fmt.Errorf("introspect: decode: %w", err)
	}
	if !ans.Active {
		return nil, ErrInactiveKey
	}
	if ans.Org == "" {
		return nil, errors.New("introspect: active key without org")
	}
	if ans.Aud != "" && ans.Aud != k.cfg.Audience {
		return nil, fmt.Errorf("introspect: key audience %q, want %q", ans.Aud, k.cfg.Audience)
	}
	sub := ans.Sub
	if sub == "" {
		sub = ans.KeyID
	}
	p := &OIDCPrincipal{
		Subject: sub,
		Tenant:  ans.Org,
		Roles:   ans.Roles,
		Role:    MapOIDCRoles(ans.Roles),
		Scope:   ans.Scp,
		Claims: jwt.MapClaims{
			"sub": sub, "org": ans.Org, "name": ans.Name, "aud": ans.Aud, "token_type": ans.TokenType,
		},
	}
	k.mu.Lock()
	k.cache[id] = introspectEntry{p: p, exp: now.Add(k.cfg.CacheTTL)}
	k.mu.Unlock()
	return p, nil
}
