package cloudauth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// refreshSkew is how close to expiry an access token is refreshed.
const refreshSkew = 60 * time.Second

// Resolved is the outcome of profile resolution: where m9m should send API
// calls and how to authenticate them.
type Resolved struct {
	// Profile is the resolved profile name ("env" for M9M_API_URL+M9M_API_KEY).
	Profile string
	// Kind is KindLocal, KindCloud, KindSelfHosted or KindAPIKey.
	Kind string
	// APIURL is the m9m API base URL (empty for local).
	APIURL string
	// Issuer is the Neul identity issuer (empty for local and apikey).
	Issuer string
	// Org is the org recorded at login, if any.
	Org string
	// LMStoreURL and LMStoreQueryKey are the profile's optional LMStore
	// query endpoint and key (decision #7). Empty when not configured.
	LMStoreURL      string
	LMStoreQueryKey string
	// Token returns a bearer token for APIURL, refreshing and persisting it
	// when needed. It returns "" and no error for the local profile.
	Token func(ctx context.Context) (string, error)
}

// IsLocal reports whether m9m should use its embedded engine and local data.
func (r *Resolved) IsLocal() bool { return r.Kind == KindLocal }

// resolveName applies the profile order from contracts/profiles.md and
// returns the name and where it came from.
func resolveName(f *credFile, flagProfile string) (name, source string) {
	switch {
	case strings.TrimSpace(flagProfile) != "":
		return strings.TrimSpace(flagProfile), "flag"
	case os.Getenv("M9M_PROFILE") != "":
		return os.Getenv("M9M_PROFILE"), "M9M_PROFILE"
	case os.Getenv("NEUL_PROFILE") != "":
		return os.Getenv("NEUL_PROFILE"), "NEUL_PROFILE"
	case f.current() != "":
		return f.current(), "current"
	}
	return ProfileLocal, "default"
}

func envAPIOverride() (apiURL, apiKey string, ok bool) {
	apiURL = strings.TrimRight(os.Getenv("M9M_API_URL"), "/")
	apiKey = os.Getenv("M9M_API_KEY")
	return apiURL, apiKey, apiURL != "" && apiKey != ""
}

// Resolve picks the active profile (--profile flag, M9M_PROFILE, NEUL_PROFILE,
// the file's "current", then "local") and returns its API URL and a token
// source. M9M_API_URL together with M9M_API_KEY overrides everything; with a
// non-local profile, M9M_API_KEY alone replaces the login token.
// Resolve never makes a network call.
func Resolve(ctx context.Context, flagProfile string) (*Resolved, error) {
	if apiURL, apiKey, ok := envAPIOverride(); ok {
		return &Resolved{
			Profile: "env",
			Kind:    KindAPIKey,
			APIURL:  apiURL,
			Token:   func(context.Context) (string, error) { return apiKey, nil },
		}, nil
	}
	f, err := loadCredFile()
	if err != nil {
		return nil, err
	}
	name, _ := resolveName(f, flagProfile)
	v := f.view(name)
	if !v.Exists && name != ProfileLocal && name != ProfileCloud {
		return nil, fmt.Errorf("cloudauth: unknown profile %q (see `m9m profiles`)", name)
	}
	r := &Resolved{Profile: name, Kind: v.Kind, APIURL: v.APIURL, Issuer: v.Issuer, Org: v.Org,
		LMStoreURL: v.LMStoreURL, LMStoreQueryKey: v.LMStoreQueryKey}
	if v.Kind == KindLocal {
		r.APIURL, r.Issuer = "", ""
		r.Token = func(context.Context) (string, error) { return "", nil }
		return r, nil
	}
	if r.APIURL == "" {
		return nil, fmt.Errorf("cloudauth: profile %q has no api_url; run `m9m login --profile %s --api-url URL`", name, name)
	}
	if key := os.Getenv("M9M_API_KEY"); key != "" {
		r.Token = func(context.Context) (string, error) { return key, nil }
		return r, nil
	}
	r.Token = func(ctx context.Context) (string, error) { return accessToken(ctx, name) }
	return r, nil
}

// tokenMu serialises refreshes within this process. Refresh tokens rotate, so
// two concurrent refreshes with the same token would invalidate the login.
// Across processes (other Neul CLIs) the flock on credentials.json.lock does
// the same; see lockCredentials.
var tokenMu sync.Mutex

// lockAll takes tokenMu and the cross-process credentials lock, in that
// order, and returns the function that releases both.
func lockAll() (func(), error) {
	tokenMu.Lock()
	unlock, err := lockCredentials()
	if err != nil {
		tokenMu.Unlock()
		return nil, err
	}
	return func() { unlock(); tokenMu.Unlock() }, nil
}

func tokenFresh(v profileView) bool {
	if v.AccessToken == "" || v.AccessToken == keychainSentinel {
		return false
	}
	exp := v.ExpiresAt
	if exp.IsZero() {
		c, err := decodeClaims(v.AccessToken)
		if err != nil || c.Exp == 0 {
			return false
		}
		exp = time.Unix(c.Exp, 0)
	}
	return exp.Sub(now()) > refreshSkew
}

// accessToken returns a valid m9m access token for profile, refreshing it
// (with audience=m9m-cloud) when missing or within 60s of expiry, and writing
// the rotated refresh token and the new access token back to the file.
func accessToken(ctx context.Context, profile string) (string, error) {
	// Fast path: a fresh token needs no lock.
	if f, err := loadCredFile(); err == nil && tokenFresh(f.view(profile)) {
		return f.view(profile).AccessToken, nil
	}
	unlock, err := lockAll()
	if err != nil {
		return "", err
	}
	defer unlock()
	return accessTokenLocked(ctx, profile, false)
}

func accessTokenLocked(ctx context.Context, profile string, force bool) (string, error) {
	f, err := loadCredFile()
	if err != nil {
		return "", err
	}
	v := f.view(profile)
	if !force && tokenFresh(v) {
		return v.AccessToken, nil
	}
	if v.RefreshToken == "" {
		return "", ErrNotLoggedIn
	}
	if v.RefreshToken == keychainSentinel {
		return "", ErrKeychainUnsupported
	}
	if v.Issuer == "" {
		return "", fmt.Errorf("cloudauth: profile %q has no issuer; run `m9m login --profile %s --issuer URL`", profile, profile)
	}
	tr, err := refresh(ctx, v.Issuer, v.RefreshToken)
	var oe *OAuthError
	if errors.As(err, &oe) && oe.Code == "invalid_grant" {
		// Another Neul CLI may have rotated the shared refresh token since we
		// read the file. Re-read it and retry once with the newer token.
		if f2, lerr := loadCredFile(); lerr == nil {
			v2 := f2.view(profile)
			if v2.RefreshToken != "" && v2.RefreshToken != v.RefreshToken && v2.RefreshToken != keychainSentinel {
				tr, err = refresh(ctx, v.Issuer, v2.RefreshToken)
			}
		}
		if err != nil {
			return "", fmt.Errorf("%w (the login is no longer valid; run `m9m login`)", err)
		}
	}
	if err != nil {
		return "", err
	}
	// Re-read so that changes other products made meanwhile are preserved.
	if f, err = loadCredFile(); err != nil {
		return "", err
	}
	f.storeTokens(profile, tr, now())
	if err := f.save(); err != nil {
		return "", err
	}
	return tr.AccessToken, nil
}

// Refresh forces a token refresh for the profile (resolved as in Resolve) and
// returns the new access-token expiry.
func Refresh(ctx context.Context, flagProfile string) (time.Time, error) {
	unlock, err := lockAll()
	if err != nil {
		return time.Time{}, err
	}
	defer unlock()
	f, err := loadCredFile()
	if err != nil {
		return time.Time{}, err
	}
	name, _ := resolveName(f, flagProfile)
	if _, err = accessTokenLocked(ctx, name, true); err != nil {
		return time.Time{}, err
	}
	f, err = loadCredFile()
	if err != nil {
		return time.Time{}, err
	}
	return f.view(name).ExpiresAt, nil
}

// AuthStatus describes the active login. It never contains tokens.
type AuthStatus struct {
	Profile         string     `json:"profile"`
	ProfileSource   string     `json:"profileSource"` // flag, M9M_PROFILE, NEUL_PROFILE, current, default, env
	Kind            string     `json:"kind"`
	APIURL          string     `json:"apiUrl,omitempty"`
	Issuer          string     `json:"issuer,omitempty"`
	Org             string     `json:"org,omitempty"`
	Sub             string     `json:"sub,omitempty"`
	Roles           []string   `json:"roles,omitempty"`
	Scope           string     `json:"scope,omitempty"`
	LoggedIn        bool       `json:"loggedIn"`
	AuthMethod      string     `json:"authMethod"` // none, device-login, api-key, keychain
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
	TokenValid      bool       `json:"tokenValid"` // access token present and not within 60s of expiry
	CredentialsFile string     `json:"credentialsFile"`
}

// Status reports the resolved profile and login state without any network
// call and without exposing secrets. Claims (sub, roles, scope) are decoded
// from the cached access token without verifying it.
func Status(flagProfile string) (*AuthStatus, error) {
	path, err := CredentialsPath()
	if err != nil {
		return nil, err
	}
	if apiURL, _, ok := envAPIOverride(); ok {
		return &AuthStatus{Profile: "env", ProfileSource: "env", Kind: KindAPIKey, APIURL: apiURL,
			LoggedIn: true, AuthMethod: "api-key", TokenValid: true, CredentialsFile: path}, nil
	}
	f, err := loadCredFile()
	if err != nil {
		return nil, err
	}
	name, source := resolveName(f, flagProfile)
	v := f.view(name)
	if !v.Exists && name != ProfileLocal && name != ProfileCloud {
		return nil, fmt.Errorf("cloudauth: unknown profile %q (see `m9m profiles`)", name)
	}
	st := &AuthStatus{Profile: name, ProfileSource: source, Kind: v.Kind, CredentialsFile: path, AuthMethod: "none"}
	if v.Kind == KindLocal {
		return st, nil
	}
	st.APIURL, st.Issuer, st.Org = v.APIURL, v.Issuer, v.Org
	switch {
	case os.Getenv("M9M_API_KEY") != "":
		st.LoggedIn, st.AuthMethod, st.TokenValid = true, "api-key", true
	case v.RefreshToken == keychainSentinel:
		st.LoggedIn, st.AuthMethod = true, "keychain"
	case v.RefreshToken != "":
		st.LoggedIn, st.AuthMethod = true, "device-login"
	}
	if v.AccessToken != "" && v.AccessToken != keychainSentinel {
		if c, err := decodeClaims(v.AccessToken); err == nil {
			st.Sub, st.Roles, st.Scope = c.Sub, c.Roles, c.Scp
			if st.Org == "" {
				st.Org = c.Org
			}
			if v.ExpiresAt.IsZero() && c.Exp > 0 {
				v.ExpiresAt = time.Unix(c.Exp, 0).UTC()
			}
		}
		if st.AuthMethod != "api-key" {
			st.TokenValid = tokenFresh(v)
		}
	}
	if !v.ExpiresAt.IsZero() {
		t := v.ExpiresAt
		st.ExpiresAt = &t
	}
	return st, nil
}

// LoginOptions configures Login.
type LoginOptions struct {
	Profile   string    // default "cloud"
	Issuer    string    // overrides the profile's issuer (default https://api.neullabs.com for cloud)
	APIURL    string    // overrides the profile's m9m api_url
	NoBrowser bool      // do not try to open the verification URL
	Admin     bool      // also request m9m:admin
	Out       io.Writer // where instructions are printed (default os.Stderr)
	// OpenBrowser overrides the browser launcher (tests). Errors are ignored.
	OpenBrowser func(url string) error
}

// Login runs the device flow, stores the tokens in the profile, and makes it
// the current profile.
func Login(ctx context.Context, opts LoginOptions) (*AuthStatus, error) {
	name := strings.TrimSpace(opts.Profile)
	if name == "" {
		name = ProfileCloud
	}
	if name == ProfileLocal || name == "env" {
		return nil, fmt.Errorf("cloudauth: cannot log in to the %q profile", name)
	}
	out := opts.Out
	if out == nil {
		out = os.Stderr
	}
	f, err := loadCredFile()
	if err != nil {
		return nil, err
	}
	v := f.view(name)
	if v.Kind == KindLocal {
		return nil, fmt.Errorf("cloudauth: profile %q is a local profile", name)
	}
	issuer := strings.TrimRight(strings.TrimSpace(opts.Issuer), "/")
	if issuer == "" {
		issuer = v.Issuer
	}
	if issuer == "" {
		return nil, fmt.Errorf("cloudauth: profile %q has no issuer; pass --issuer URL", name)
	}
	apiURL := strings.TrimRight(strings.TrimSpace(opts.APIURL), "/")
	if apiURL == "" {
		apiURL = v.APIURL
	}
	if apiURL == "" {
		return nil, fmt.Errorf("cloudauth: profile %q has no m9m api_url; pass --api-url URL", name)
	}
	open := opts.OpenBrowser
	if open == nil {
		open = OpenBrowser
	}

	scope := Scope
	if opts.Admin {
		scope += " " + AdminScope
	}
	tr, err := deviceLogin(ctx, issuer, scope, func(dc *deviceCodeResponse) {
		fmt.Fprintf(out, "To sign in to Neul, open:\n\n  %s\n\nand enter the code: %s\n\n", dc.VerificationURI, dc.UserCode)
		if dc.VerificationURIComplete != "" {
			fmt.Fprintf(out, "Or open this link directly:\n\n  %s\n\n", dc.VerificationURIComplete)
			if !opts.NoBrowser {
				_ = open(dc.VerificationURIComplete)
			}
		}
		fmt.Fprintln(out, "Waiting for approval...")
	})
	if err != nil {
		return nil, err
	}

	unlock, err := lockAll()
	if err != nil {
		return nil, err
	}
	if f, err = loadCredFile(); err != nil {
		unlock()
		return nil, err
	}
	p := f.profile(name, true)
	if _, ok := p["kind"]; !ok {
		// Decision #7: profiles carry their kind; a non-cloud profile with
		// an issuer is self-hosted. api_url is always per product.
		if name == ProfileCloud {
			p["kind"] = KindCloud
		} else {
			p["kind"] = KindSelfHosted
		}
	}
	p["issuer"] = issuer
	f.product(name, true)["api_url"] = apiURL
	f.storeTokens(name, tr, now())
	f.m["current"] = name
	err = f.save()
	unlock()
	if err != nil {
		return nil, err
	}
	return Status(name)
}

// LogoutResult reports what Logout did. It never contains tokens.
type LogoutResult struct {
	Profile string `json:"profile"`
	// Removed is true when tokens were deleted from the credentials file.
	Removed bool `json:"removed"`
	// Revoked is true when the issuer accepted the RFC 7009 revocation of
	// the refresh token.
	Revoked bool `json:"revoked"`
	// RevokeError explains why revocation was skipped or failed. Logout
	// still clears the profile: revocation is best effort (decision #4).
	RevokeError string `json:"revokeError,omitempty"`
}

// Logout revokes the profile's refresh token at {issuer}/oauth/revoke (RFC
// 7009, best effort: skipped under NEUL_OFFLINE, errors are reported but do
// not stop the logout), then removes the profile's tokens: the shared
// refresh token and every product's cached access token. Other settings
// (kind, issuer, api_url, unknown keys) are kept. An empty flagProfile
// resolves as in Resolve.
func Logout(ctx context.Context, flagProfile string) (*LogoutResult, error) {
	unlock, err := lockAll()
	if err != nil {
		return nil, err
	}
	defer unlock()
	f, err := loadCredFile()
	if err != nil {
		return nil, err
	}
	name, _ := resolveName(f, flagProfile)
	res := &LogoutResult{Profile: name}
	p := f.profile(name, false)
	if p == nil {
		return res, nil
	}
	v := f.view(name)
	if rt := v.RefreshToken; rt != "" && rt != keychainSentinel {
		if v.Issuer == "" {
			res.RevokeError = "profile has no issuer"
		} else if rerr := revoke(ctx, v.Issuer, rt, "refresh_token"); rerr != nil {
			res.RevokeError = rerr.Error()
		} else {
			res.Revoked = true
		}
	}
	if _, ok := p["refresh_token"]; ok {
		delete(p, "refresh_token")
		res.Removed = true
	}
	for _, pv := range child(p, "products", false) {
		if prod, ok := pv.(map[string]any); ok {
			for _, k := range []string{"access_token", "expires_at"} {
				if _, ok := prod[k]; ok {
					delete(prod, k)
					res.Removed = true
				}
			}
		}
	}
	if !res.Removed {
		return res, nil
	}
	return res, f.save()
}

// Use sets "current" in the credentials file.
func Use(profile string) error {
	profile = strings.TrimSpace(profile)
	if profile == "" {
		return errors.New("cloudauth: profile name required")
	}
	unlock, err := lockAll()
	if err != nil {
		return err
	}
	defer unlock()
	f, err := loadCredFile()
	if err != nil {
		return err
	}
	if f.profile(profile, false) == nil && profile != ProfileLocal && profile != ProfileCloud {
		return fmt.Errorf("cloudauth: unknown profile %q; create it with `m9m login --profile %s --issuer URL --api-url URL`", profile, profile)
	}
	f.m["current"] = profile
	return f.save()
}

// ProfileSummary is one row of `m9m profiles`. It never contains tokens.
type ProfileSummary struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Current  bool   `json:"current"` // "current" in the file
	Active   bool   `json:"active"`  // what Resolve picks, env vars considered
	LoggedIn bool   `json:"loggedIn"`
	Org      string `json:"org,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	APIURL   string `json:"apiUrl,omitempty"`
}

// Profiles lists the profiles in the credentials file plus the built-in
// "local" and "cloud" profiles.
func Profiles() ([]ProfileSummary, error) {
	f, err := loadCredFile()
	if err != nil {
		return nil, err
	}
	active, _ := resolveName(f, "")
	names := f.profileNames()
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	for _, n := range []string{ProfileCloud, ProfileLocal} {
		if !seen[n] {
			names = append([]string{n}, names...)
		}
	}
	cur := f.current()
	if cur == "" {
		cur = ProfileLocal
	}
	out := make([]ProfileSummary, 0, len(names))
	for _, n := range names {
		v := f.view(n)
		s := ProfileSummary{Name: n, Kind: v.Kind, Current: n == cur, Active: n == active,
			LoggedIn: v.RefreshToken != "", Org: v.Org}
		if v.Kind != KindLocal {
			s.Issuer, s.APIURL = v.Issuer, v.APIURL
		}
		out = append(out, s)
	}
	return out, nil
}

// OrgRef is the org in the whoami shape: {id, name}.
type OrgRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// WhoamiResult is the output of Whoami. Its identity fields follow the
// issuer's /v1/whoami shape (decision #3): {sub, email, org:{id,name},
// roles, aud, scp, exp}; profile, issuer, apiUrl, verified and warning
// describe where it came from. It never contains tokens.
type WhoamiResult struct {
	Profile string   `json:"profile"`
	Issuer  string   `json:"issuer"`
	APIURL  string   `json:"apiUrl"`
	Sub     string   `json:"sub"`
	Email   string   `json:"email,omitempty"`
	Org     OrgRef   `json:"org"`
	Roles   []string `json:"roles"`
	Aud     string   `json:"aud,omitempty"`
	Scp     string   `json:"scp,omitempty"`
	Exp     int64    `json:"exp,omitempty"`
	// Verified is true when the issuer's /v1/whoami confirmed the token, and
	// false when the claims were only decoded locally.
	Verified bool   `json:"verified"`
	Warning  string `json:"warning,omitempty"`
}

// ExpiresAt is Exp as a time (zero when unknown).
func (w *WhoamiResult) ExpiresAt() time.Time {
	if w.Exp <= 0 {
		return time.Time{}
	}
	return time.Unix(w.Exp, 0).UTC()
}

// Whoami returns the identity behind the profile's access token, refreshing
// it if needed. It asks GET {issuer}/v1/whoami and falls back to decoding
// the token locally when that call fails.
func Whoami(ctx context.Context, flagProfile string) (*WhoamiResult, error) {
	r, err := Resolve(ctx, flagProfile)
	if err != nil {
		return nil, err
	}
	switch r.Kind {
	case KindLocal:
		return nil, fmt.Errorf("cloudauth: profile %q is local and has no login (run `m9m login`)", r.Profile)
	case KindAPIKey:
		return nil, errors.New("cloudauth: using M9M_API_URL/M9M_API_KEY; an API key has no user identity")
	}
	if os.Getenv("M9M_API_KEY") != "" {
		return nil, errors.New("cloudauth: using M9M_API_KEY; an API key has no user identity")
	}
	token, err := r.Token(ctx)
	if err != nil {
		return nil, err
	}
	res := &WhoamiResult{Profile: r.Profile, Issuer: r.Issuer, APIURL: r.APIURL}
	c, werr := fetchWhoami(ctx, r.Issuer, token)
	if werr == nil {
		res.Verified = true
	} else {
		res.Warning = "issuer whoami failed, showing unverified local claims: " + werr.Error()
		if c, err = decodeClaims(token); err != nil {
			return nil, fmt.Errorf("%v; %w", werr, err)
		}
	}
	res.Sub, res.Email, res.Roles, res.Scp, res.Aud, res.Exp = c.Sub, c.Email, c.Roles, c.Scp, c.Aud, c.Exp
	res.Org = OrgRef{ID: c.Org, Name: c.OrgName}
	if res.Org.ID == "" {
		res.Org.ID = r.Org
	}
	if res.Roles == nil {
		res.Roles = []string{}
	}
	return res, nil
}
