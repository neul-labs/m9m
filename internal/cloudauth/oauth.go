package cloudauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/offline"
)

const deviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"

// ErrOffline is returned instead of a call to *.neullabs.com when
// NEUL_OFFLINE=1 (decision #11). Self-hosted issuers stay reachable.
var ErrOffline = errors.New("cloudauth: NEUL_OFFLINE is set; refusing to contact *.neullabs.com")

// ErrNotLoggedIn is returned when a cloud or self-hosted profile has no login.
var ErrNotLoggedIn = errors.New("cloudauth: not logged in; run `m9m login`")

// OAuthError is an RFC 6749 §5.2 error returned by the issuer.
type OAuthError struct {
	Status      int    `json:"-"`
	Code        string `json:"error"`
	Description string `json:"error_description,omitempty"`
}

func (e *OAuthError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("cloudauth: %s: %s", e.Code, e.Description)
	}
	return "cloudauth: " + e.Code
}

// Test seams.
var (
	now        = time.Now
	httpClient = &http.Client{Timeout: 30 * time.Second}
	sleep      = func(ctx context.Context, d time.Duration) error {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
)

// blockedOffline reports whether NEUL_OFFLINE forbids calling endpoint.
func blockedOffline(endpoint string) bool { return offline.BlocksCall(endpoint) }

type deviceCodeResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int64  `json:"expires_in"`
	Interval                int64  `json:"interval"`
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	Audience     string `json:"audience"`
	Org          string `json:"org"`
}

// postForm POSTs a form and decodes a JSON success body into out, or returns
// an *OAuthError for an OAuth error body.
func postForm(ctx context.Context, endpoint string, form url.Values, out any) error {
	if blockedOffline(endpoint) {
		return ErrOffline
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("cloudauth: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("cloudauth: POST %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("cloudauth: read response from %s: %w", endpoint, err)
	}
	if resp.StatusCode/100 != 2 {
		oe := &OAuthError{Status: resp.StatusCode}
		if json.Unmarshal(body, oe) == nil && oe.Code != "" {
			return oe
		}
		return fmt.Errorf("cloudauth: POST %s: HTTP %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("cloudauth: decode response from %s: %w", endpoint, err)
	}
	return nil
}

// deviceLogin runs the RFC 8628 device authorization grant against issuer.
// prompt is called once with the device code response before polling starts.
func deviceLogin(ctx context.Context, issuer, scope string, prompt func(*deviceCodeResponse)) (*tokenResponse, error) {
	var dc deviceCodeResponse
	form := url.Values{"client_id": {ClientID}, "scope": {scope}}
	if err := postForm(ctx, issuer+"/oauth/device/code", form, &dc); err != nil {
		return nil, err
	}
	if dc.DeviceCode == "" {
		return nil, errors.New("cloudauth: issuer returned no device_code")
	}
	if prompt != nil {
		prompt(&dc)
	}
	interval := time.Duration(dc.Interval) * time.Second
	if dc.Interval <= 0 {
		interval = 5 * time.Second
	}
	var deadline time.Time
	if dc.ExpiresIn > 0 {
		deadline = now().Add(time.Duration(dc.ExpiresIn) * time.Second)
	}
	poll := url.Values{
		"grant_type":  {deviceGrantType},
		"client_id":   {ClientID},
		"device_code": {dc.DeviceCode},
	}
	for {
		if err := sleep(ctx, interval); err != nil {
			return nil, err
		}
		if !deadline.IsZero() && now().After(deadline) {
			return nil, errors.New("cloudauth: the device code expired before it was approved; run `m9m login` again")
		}
		var tr tokenResponse
		err := postForm(ctx, issuer+"/oauth/token", poll, &tr)
		if err == nil {
			if tr.AccessToken == "" {
				return nil, errors.New("cloudauth: issuer returned no access_token")
			}
			return &tr, nil
		}
		var oe *OAuthError
		if !errors.As(err, &oe) {
			return nil, err
		}
		switch oe.Code {
		case "authorization_pending":
		case "slow_down":
			interval += 5 * time.Second
		case "access_denied":
			return nil, errors.New("cloudauth: the login request was denied")
		case "expired_token":
			return nil, errors.New("cloudauth: the device code expired before it was approved; run `m9m login` again")
		default:
			return nil, err
		}
	}
}

// refresh exchanges a refresh token for a new m9m access token (and a new,
// rotated refresh token).
func refresh(ctx context.Context, issuer, refreshToken string) (*tokenResponse, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {ClientID},
		"refresh_token": {refreshToken},
		"audience":      {Audience},
	}
	var tr tokenResponse
	if err := postForm(ctx, issuer+"/oauth/token", form, &tr); err != nil {
		return nil, err
	}
	if tr.AccessToken == "" {
		return nil, errors.New("cloudauth: issuer returned no access_token")
	}
	return &tr, nil
}

// Claims are the access-token claims from contracts/identity.md, also used
// for the issuer's /v1/whoami answer. Both shapes of org are accepted: the
// JWT claim (a string) and the whoami object {id, name} (decision #3); aud
// may be a string or an array.
type Claims struct {
	Iss      string   `json:"iss"`
	Sub      string   `json:"sub"`
	Email    string   `json:"email"`
	Aud      string   `json:"-"`
	Org      string   `json:"-"`
	OrgName  string   `json:"-"`
	Roles    []string `json:"roles"`
	Scp      string   `json:"scp"`
	ClientID string   `json:"client_id"`
	Iat      int64    `json:"iat"`
	Exp      int64    `json:"exp"`
	Jti      string   `json:"jti"`
}

// UnmarshalJSON decodes the flexible org and aud shapes.
func (c *Claims) UnmarshalJSON(b []byte) error {
	type plain Claims
	var aux struct {
		plain
		Aud json.RawMessage `json:"aud"`
		Org json.RawMessage `json:"org"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	*c = Claims(aux.plain)
	if len(aux.Aud) > 0 {
		var s string
		var list []string
		if json.Unmarshal(aux.Aud, &s) == nil {
			c.Aud = s
		} else if json.Unmarshal(aux.Aud, &list) == nil {
			c.Aud = strings.Join(list, " ")
		}
	}
	if len(aux.Org) > 0 {
		var s string
		var o struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(aux.Org, &s) == nil {
			c.Org = s
		} else if json.Unmarshal(aux.Org, &o) == nil {
			c.Org, c.OrgName = o.ID, o.Name
		}
	}
	return nil
}

// decodeClaims reads a JWT payload WITHOUT verifying the signature. It is only
// used to display information about the caller's own token.
func decodeClaims(token string) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("cloudauth: access token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, fmt.Errorf("cloudauth: decode JWT payload: %w", err)
	}
	var c Claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, fmt.Errorf("cloudauth: parse JWT payload: %w", err)
	}
	return &c, nil
}

// fetchWhoami calls GET {issuer}/v1/whoami with the bearer token.
func fetchWhoami(ctx context.Context, issuer, token string) (*Claims, error) {
	if blockedOffline(issuer) {
		return nil, ErrOffline
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/v1/whoami", nil)
	if err != nil {
		return nil, fmt.Errorf("cloudauth: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cloudauth: GET %s/v1/whoami: %w", issuer, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cloudauth: GET %s/v1/whoami: HTTP %d: %s", issuer, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("cloudauth: decode whoami: %w", err)
	}
	return &c, nil
}

// revoke calls the issuer's RFC 7009 endpoint, POST {issuer}/oauth/revoke,
// with token and token_type_hint (decision #4). Per RFC 7009 the issuer
// answers 200 for unknown tokens too, so only transport errors and non-2xx
// statuses are errors.
func revoke(ctx context.Context, issuer, token, hint string) error {
	endpoint := issuer + "/oauth/revoke"
	if blockedOffline(endpoint) {
		return ErrOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	form := url.Values{"token": {token}, "token_type_hint": {hint}, "client_id": {ClientID}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("cloudauth: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("cloudauth: POST %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("cloudauth: POST %s: HTTP %d", endpoint, resp.StatusCode)
	}
	return nil
}
