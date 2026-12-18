package cloudauth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// isolate points HOME and XDG_CONFIG_HOME at temp dirs (never the real
// ~/.config/neul), clears the resolution env vars and stubs out sleeping.
func isolate(t *testing.T) (credPath string, sleeps *[]time.Duration) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("APPDATA", xdg)
	for _, k := range []string{"M9M_PROFILE", "NEUL_PROFILE", "M9M_API_URL", "M9M_API_KEY", "NEUL_OFFLINE"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	var mu sync.Mutex
	var rec []time.Duration
	oldSleep := sleep
	sleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		rec = append(rec, d)
		mu.Unlock()
		return ctx.Err()
	}
	t.Cleanup(func() { sleep = oldSleep })
	p, err := CredentialsPath()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p, xdg) {
		t.Fatalf("credentials path %s is not under temp XDG_CONFIG_HOME %s", p, xdg)
	}
	return p, &rec
}

func fakeJWT(claims map[string]any) string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." + enc(claims) + ".c2ln"
}

// fakeIssuer is a programmable stand-in for api-neullabs-com.
type fakeIssuer struct {
	t   *testing.T
	srv *httptest.Server

	mu            sync.Mutex
	pollScript    []string // OAuth error codes returned before success
	polls         int
	refreshCalls  []map[string]string
	validRefresh  map[string]bool
	nextRefresh   int
	whoamiStatus  int
	whoamiBearers []string
	revoked       []map[string]string
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	fi := &fakeIssuer{t: t, validRefresh: map[string]bool{}, whoamiStatus: http.StatusOK}
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/device/code", fi.deviceCode)
	mux.HandleFunc("/oauth/token", fi.token)
	mux.HandleFunc("/v1/whoami", fi.whoami)
	mux.HandleFunc("/oauth/revoke", fi.revoke)
	fi.srv = httptest.NewServer(mux)
	t.Cleanup(fi.srv.Close)
	return fi
}

func (fi *fakeIssuer) URL() string { return fi.srv.URL }

func oauthErr(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": code})
}

func (fi *fakeIssuer) deviceCode(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if r.Method != http.MethodPost || r.PostForm.Get("client_id") != ClientID || r.PostForm.Get("scope") != Scope {
		fi.t.Errorf("bad device code request: %s %v", r.Method, r.PostForm)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"device_code": "ndc_test", "user_code": "ABCD-EFGH",
		"verification_uri":          "http://console.test/activate",
		"verification_uri_complete": "http://console.test/activate?code=ABCD-EFGH",
		"expires_in":                600, "interval": 1,
	})
}

func (fi *fakeIssuer) issue(w http.ResponseWriter, aud string) {
	fi.nextRefresh++
	rt := fmt.Sprintf("nrt_%d", fi.nextRefresh)
	fi.validRefresh[rt] = true
	iat := now().Unix()
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": fakeJWT(map[string]any{"iss": fi.srv.URL, "sub": "usr_1", "aud": aud, "org": "org_1",
			"roles": []string{"admin"}, "scp": Scope, "client_id": ClientID, "iat": iat, "exp": iat + 3600, "jti": rt}),
		"token_type": "Bearer", "expires_in": 3600, "refresh_token": rt,
		"scope": Scope, "audience": aud, "org": "org_1",
	})
}

func (fi *fakeIssuer) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	fi.mu.Lock()
	defer fi.mu.Unlock()
	if r.PostForm.Get("client_id") != ClientID {
		oauthErr(w, "invalid_client")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case deviceGrantType:
		if r.PostForm.Get("device_code") != "ndc_test" {
			oauthErr(w, "invalid_grant")
			return
		}
		fi.polls++
		if len(fi.pollScript) > 0 {
			code := fi.pollScript[0]
			fi.pollScript = fi.pollScript[1:]
			oauthErr(w, code)
			return
		}
		fi.issue(w, Audience)
	case "refresh_token":
		call := map[string]string{}
		for k := range r.PostForm {
			call[k] = r.PostForm.Get(k)
		}
		fi.refreshCalls = append(fi.refreshCalls, call)
		rt := r.PostForm.Get("refresh_token")
		if !fi.validRefresh[rt] {
			oauthErr(w, "invalid_grant")
			return
		}
		delete(fi.validRefresh, rt) // rotation: old token stops working
		fi.issue(w, r.PostForm.Get("audience"))
	default:
		oauthErr(w, "unsupported_grant_type")
	}
}

func (fi *fakeIssuer) whoami(w http.ResponseWriter, r *http.Request) {
	fi.mu.Lock()
	defer fi.mu.Unlock()
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	fi.whoamiBearers = append(fi.whoamiBearers, tok)
	if fi.whoamiStatus != http.StatusOK {
		w.WriteHeader(fi.whoamiStatus)
		return
	}
	c, err := decodeClaims(tok)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	// The decision #3 shape, not raw claims.
	_ = json.NewEncoder(w).Encode(map[string]any{
		"sub": c.Sub, "email": "dev@example.test",
		"org":   map[string]string{"id": c.Org, "name": "Acme"},
		"roles": c.Roles, "aud": c.Aud, "scp": c.Scp, "exp": c.Exp,
	})
}

func (fi *fakeIssuer) revoke(w http.ResponseWriter, r *http.Request) {
	fi.mu.Lock()
	defer fi.mu.Unlock()
	_ = r.ParseForm()
	fi.revoked = append(fi.revoked, map[string]string{
		"token": r.Form.Get("token"), "hint": r.Form.Get("token_type_hint"), "client_id": r.Form.Get("client_id"),
	})
	delete(fi.validRefresh, r.Form.Get("token"))
	w.WriteHeader(http.StatusOK)
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func dig(m map[string]any, keys ...string) any {
	var v any = m
	for _, k := range keys {
		mm, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = mm[k]
	}
	return v
}

func TestDeviceFlowWithSlowDown(t *testing.T) {
	path, sleeps := isolate(t)
	fi := newFakeIssuer(t)
	fi.pollScript = []string{"authorization_pending", "slow_down", "authorization_pending"}

	var out bytes.Buffer
	var opened []string
	st, err := Login(context.Background(), LoginOptions{
		Issuer: fi.URL(), Out: &out,
		OpenBrowser: func(u string) error { opened = append(opened, u); return errors.New("no browser") },
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	want := []time.Duration{time.Second, time.Second, 6 * time.Second, 6 * time.Second}
	if fmt.Sprint(*sleeps) != fmt.Sprint(want) {
		t.Errorf("poll intervals = %v, want %v", *sleeps, want)
	}
	if fi.polls != 4 {
		t.Errorf("polls = %d, want 4", fi.polls)
	}
	if !strings.Contains(out.String(), "ABCD-EFGH") {
		t.Errorf("user code not printed: %q", out.String())
	}
	if len(opened) != 1 || opened[0] != "http://console.test/activate?code=ABCD-EFGH" {
		t.Errorf("browser opened %v", opened)
	}
	if st.Profile != "cloud" || !st.LoggedIn || st.Sub != "usr_1" || st.Org != "org_1" || st.APIURL != DefaultAPIURL {
		t.Errorf("status = %+v", st)
	}

	m := readJSON(t, path)
	if m["current"] != "cloud" || dig(m, "profiles", "cloud", "kind") != "cloud" ||
		dig(m, "profiles", "cloud", "issuer") != fi.URL() ||
		dig(m, "profiles", "cloud", "refresh_token") != "nrt_1" ||
		dig(m, "profiles", "cloud", "org") != "org_1" ||
		dig(m, "profiles", "cloud", "products", "m9m", "api_url") != DefaultAPIURL ||
		dig(m, "profiles", "cloud", "products", "m9m", "access_token") == nil ||
		dig(m, "profiles", "cloud", "products", "m9m", "expires_at") == nil {
		t.Errorf("credentials file = %v", m)
	}
	if v, ok := m["version"].(float64); !ok || v != 1 {
		t.Errorf("version = %v", m["version"])
	}
	// Status never leaks tokens.
	b, _ := json.Marshal(st)
	if strings.Contains(string(b), "nrt_") || strings.Contains(string(b), "eyJ") {
		t.Errorf("status leaks a token: %s", b)
	}
}

func TestDeviceFlowNoBrowser(t *testing.T) {
	isolate(t)
	fi := newFakeIssuer(t)
	_, err := Login(context.Background(), LoginOptions{Issuer: fi.URL(), Out: &bytes.Buffer{}, NoBrowser: true,
		OpenBrowser: func(string) error { t.Error("browser opened with NoBrowser"); return nil }})
	if err != nil {
		t.Fatal(err)
	}
}

func TestDeviceFlowStops(t *testing.T) {
	for _, code := range []string{"access_denied", "expired_token", "invalid_grant"} {
		t.Run(code, func(t *testing.T) {
			path, _ := isolate(t)
			fi := newFakeIssuer(t)
			fi.pollScript = []string{"authorization_pending", code}
			_, err := Login(context.Background(), LoginOptions{Issuer: fi.URL(), Out: &bytes.Buffer{}, NoBrowser: true})
			if err == nil {
				t.Fatal("expected an error")
			}
			if fi.polls != 2 {
				t.Errorf("polls = %d, want 2", fi.polls)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("credentials file written after failed login")
			}
		})
	}
}

func TestFileMode0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	path, _ := isolate(t)
	if err := Use("cloud"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	// A pre-existing file with looser permissions is tightened on rewrite.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Use("local"); err != nil {
		t.Fatal(err)
	}
	fi, _ = os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode after rewrite = %v, want 0600", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		// credentials.json.lock is the persistent flock file (decision #5).
		if e.Name() != "credentials.json" && e.Name() != "credentials.json.lock" {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

func seedCloud(t *testing.T, path, issuer, refreshToken, accessToken string, expiresAt time.Time, extra string) {
	t.Helper()
	writeFile(t, path, fmt.Sprintf(`{
  "version": 1,
  "current": "cloud",
  "x_top": {"nested": [1, 2, {"deep": true}]},
  "big": 12345678901234567890,
  "profiles": {
    "local": {"kind": "local", "x_local": "keep"},
    "cloud": {
      "kind": "cloud",
      "issuer": %q,
      "org": "org_1",
      "refresh_token": %q,
      "x_profile": {"a": 1.5},
      "products": {
        "m9m": {"api_url": "http://m9m.test", "access_token": %q, "expires_at": %q, "x_m9m": "keep"},
        "onto": {"api_url": "https://onto-cloud.neullabs.com", "access_token": "onto-token", "expires_at": "2099-01-01T00:00:00Z"}
      }%s
    },
    "acme": {"api_url": "https://m9m.acme.test", "issuer": "https://idp.acme.test", "x_acme": null}
  }
}`, issuer, refreshToken, accessToken, expiresAt.UTC().Format(time.RFC3339), extra))
}

func TestRefreshRotationAndPreservation(t *testing.T) {
	path, _ := isolate(t)
	fi := newFakeIssuer(t)
	fi.validRefresh["nrt_seed"] = true
	seedCloud(t, path, fi.URL(), "nrt_seed", "old-token", now().Add(-time.Hour), "")

	r, err := Resolve(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Profile != "cloud" || r.Kind != KindCloud || r.APIURL != "http://m9m.test" || r.Issuer != fi.URL() || r.Org != "org_1" {
		t.Fatalf("resolved = %+v", r)
	}
	tok, err := r.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tok == "old-token" {
		t.Fatal("expired token returned without refresh")
	}
	if len(fi.refreshCalls) != 1 {
		t.Fatalf("refresh calls = %d", len(fi.refreshCalls))
	}
	call := fi.refreshCalls[0]
	if call["audience"] != Audience || call["refresh_token"] != "nrt_seed" || call["client_id"] != ClientID {
		t.Errorf("refresh request = %v", call)
	}
	m := readJSON(t, path)
	if dig(m, "profiles", "cloud", "refresh_token") != "nrt_1" {
		t.Errorf("rotated refresh token not stored: %v", dig(m, "profiles", "cloud", "refresh_token"))
	}
	if dig(m, "profiles", "cloud", "products", "m9m", "access_token") != tok {
		t.Errorf("new access token not stored")
	}

	// Unknown keys survive at every level.
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), "12345678901234567890") {
		t.Errorf("big number not preserved exactly:\n%s", raw)
	}
	checks := map[string]any{
		"x_top":         dig(m, "x_top", "nested"),
		"x_local":       dig(m, "profiles", "local", "x_local"),
		"x_profile":     dig(m, "profiles", "cloud", "x_profile", "a"),
		"x_m9m":         dig(m, "profiles", "cloud", "products", "m9m", "x_m9m"),
		"onto token":    dig(m, "profiles", "cloud", "products", "onto", "access_token"),
		"acme api_url":  dig(m, "profiles", "acme", "api_url"),
		"m9m api_url":   dig(m, "profiles", "cloud", "products", "m9m", "api_url"),
		"cloud kind":    dig(m, "profiles", "cloud", "kind"),
		"current":       m["current"],
		"version":       m["version"],
		"cloud org":     dig(m, "profiles", "cloud", "org"),
		"onto api_url":  dig(m, "profiles", "cloud", "products", "onto", "api_url"),
		"acme issuer":   dig(m, "profiles", "acme", "issuer"),
		"local kind":    dig(m, "profiles", "local", "kind"),
		"x_profile obj": dig(m, "profiles", "cloud", "x_profile"),
	}
	for name, v := range checks {
		if v == nil {
			t.Errorf("%s lost after refresh", name)
		}
	}
	if _, ok := dig(m, "profiles", "acme").(map[string]any)["x_acme"]; !ok {
		t.Errorf("null-valued unknown key dropped")
	}

	// A fresh token is reused without a network call.
	tok2, err := r.Token(context.Background())
	if err != nil || tok2 != tok || len(fi.refreshCalls) != 1 {
		t.Errorf("fresh token not reused: err=%v calls=%d", err, len(fi.refreshCalls))
	}

	// A token within 60s of expiry is refreshed with the rotated token.
	f, _ := loadCredFile()
	f.product("cloud", false)["expires_at"] = now().Add(30 * time.Second).UTC().Format(time.RFC3339)
	if err := f.save(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fi.refreshCalls) != 2 || fi.refreshCalls[1]["refresh_token"] != "nrt_1" {
		t.Errorf("second refresh = %v", fi.refreshCalls)
	}
	if got := dig(readJSON(t, path), "profiles", "cloud", "refresh_token"); got != "nrt_2" {
		t.Errorf("refresh token after second rotation = %v", got)
	}
}

func TestRefreshMissingAccessTokenAndForce(t *testing.T) {
	path, _ := isolate(t)
	fi := newFakeIssuer(t)
	fi.validRefresh["nrt_seed"] = true
	writeFile(t, path, fmt.Sprintf(`{"current":"cloud","profiles":{"cloud":{"kind":"cloud","issuer":%q,"refresh_token":"nrt_seed"}}}`, fi.URL()))
	r, err := Resolve(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if r.APIURL != DefaultAPIURL {
		t.Errorf("api url default = %q", r.APIURL)
	}
	if _, err := r.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	exp, err := Refresh(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if exp.Before(now().Add(50*time.Minute)) || len(fi.refreshCalls) != 2 {
		t.Errorf("forced refresh: exp=%v calls=%d", exp, len(fi.refreshCalls))
	}
}

func TestRefreshInvalidGrantRetriesWithRotatedToken(t *testing.T) {
	path, _ := isolate(t)
	fi := newFakeIssuer(t)
	seedCloud(t, path, fi.URL(), "nrt_stale", "", time.Time{}, "")
	// Simulate another product rotating the token between our read and refresh:
	// the stale token is invalid, the file now holds a valid one.
	fi.validRefresh["nrt_other"] = true
	origClient := httpClient
	t.Cleanup(func() { httpClient = origClient })
	httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		f, _ := loadCredFile()
		if f.view("cloud").RefreshToken == "nrt_stale" {
			f.profile("cloud", false)["refresh_token"] = "nrt_other"
			_ = f.save()
		}
		return http.DefaultTransport.RoundTrip(req)
	})}
	r, _ := Resolve(context.Background(), "")
	if _, err := r.Token(context.Background()); err != nil {
		t.Fatalf("retry with rotated token failed: %v", err)
	}
	if len(fi.refreshCalls) != 2 || fi.refreshCalls[1]["refresh_token"] != "nrt_other" {
		t.Errorf("refresh calls = %v", fi.refreshCalls)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResolutionOrder(t *testing.T) {
	type env map[string]string
	cases := []struct {
		name    string
		flag    string
		env     env
		current string
		want    string
		kind    string
	}{
		{"default local", "", nil, "", "local", KindLocal},
		{"current", "", nil, "cloud", "cloud", KindCloud},
		{"NEUL_PROFILE beats current", "", env{"NEUL_PROFILE": "acme"}, "cloud", "acme", KindSelfHosted},
		{"M9M_PROFILE beats NEUL_PROFILE", "", env{"M9M_PROFILE": "cloud", "NEUL_PROFILE": "acme"}, "local", "cloud", KindCloud},
		{"flag beats all", "local", env{"M9M_PROFILE": "cloud", "NEUL_PROFILE": "acme"}, "cloud", "local", KindLocal},
		{"api url+key beats flag", "cloud", env{"M9M_API_URL": "http://ci.test/", "M9M_API_KEY": "nk_ci"}, "cloud", "env", KindAPIKey},
		{"api url alone ignored", "", env{"M9M_API_URL": "http://ci.test"}, "cloud", "cloud", KindCloud},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, _ := isolate(t)
			writeFile(t, path, fmt.Sprintf(`{"current":%q,"profiles":{"acme":{"api_url":"https://m9m.acme.test","issuer":"https://idp.acme.test"}}}`, tc.current))
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			r, err := Resolve(context.Background(), tc.flag)
			if err != nil {
				t.Fatal(err)
			}
			if r.Profile != tc.want || r.Kind != tc.kind {
				t.Errorf("resolved %s/%s, want %s/%s", r.Profile, r.Kind, tc.want, tc.kind)
			}
			st, err := Status(tc.flag)
			if err != nil {
				t.Fatal(err)
			}
			if st.Profile != tc.want {
				t.Errorf("status profile = %s", st.Profile)
			}
			if tc.kind == KindAPIKey {
				tok, _ := r.Token(context.Background())
				if tok != "nk_ci" || r.APIURL != "http://ci.test" {
					t.Errorf("api key override: %q %q", tok, r.APIURL)
				}
			}
			if tc.kind == KindLocal {
				tok, err := r.Token(context.Background())
				if tok != "" || err != nil || !r.IsLocal() || r.APIURL != "" {
					t.Errorf("local: %q %v %+v", tok, err, r)
				}
			}
		})
	}
}

func TestAPIKeyAloneWithCloudProfile(t *testing.T) {
	isolate(t)
	t.Setenv("M9M_API_KEY", "nk_headless")
	t.Setenv("NEUL_OFFLINE", "1") // proves no network call is needed
	r, err := Resolve(context.Background(), "cloud")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := r.Token(context.Background())
	if err != nil || tok != "nk_headless" || r.APIURL != DefaultAPIURL || r.Issuer != DefaultIssuer {
		t.Errorf("headless: tok=%q err=%v r=%+v", tok, err, r)
	}
	st, _ := Status("cloud")
	if !st.LoggedIn || st.AuthMethod != "api-key" {
		t.Errorf("status = %+v", st)
	}
}

func TestUnknownProfile(t *testing.T) {
	isolate(t)
	if _, err := Resolve(context.Background(), "nope"); err == nil {
		t.Error("Resolve accepted an unknown profile")
	}
	if err := Use("nope"); err == nil {
		t.Error("Use accepted an unknown profile")
	}
}

func TestNotLoggedIn(t *testing.T) {
	isolate(t)
	r, err := Resolve(context.Background(), "cloud")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Token(context.Background()); !errors.Is(err, ErrNotLoggedIn) {
		t.Errorf("err = %v, want ErrNotLoggedIn", err)
	}
}

func TestOffline(t *testing.T) {
	path, _ := isolate(t)
	fi := newFakeIssuer(t)
	fi.validRefresh["nrt_seed"] = true
	// NEUL_OFFLINE forbids *.neullabs.com only (decision #11).
	seedCloud(t, path, "https://api.neullabs.com", "nrt_seed", "", time.Time{}, "")
	t.Setenv("NEUL_OFFLINE", "1")
	if _, err := Login(context.Background(), LoginOptions{Out: &bytes.Buffer{}, NoBrowser: true}); !errors.Is(err, ErrOffline) {
		t.Errorf("login err = %v", err)
	}
	r, _ := Resolve(context.Background(), "")
	if _, err := r.Token(context.Background()); !errors.Is(err, ErrOffline) {
		t.Errorf("refresh err = %v", err)
	}
	res, err := Logout(context.Background(), "")
	if err != nil || !res.Removed || res.Revoked || !strings.Contains(res.RevokeError, "NEUL_OFFLINE") {
		t.Errorf("offline logout = %+v %v", res, err)
	}
	// A self-hosted (loopback) issuer is still reachable offline.
	seedCloud(t, path, fi.URL(), "nrt_seed", "", time.Time{}, "")
	r, _ = Resolve(context.Background(), "")
	if _, err := r.Token(context.Background()); err != nil {
		t.Errorf("self-hosted refresh offline: %v", err)
	}
}

func TestKeychainSentinel(t *testing.T) {
	path, _ := isolate(t)
	seedCloud(t, path, "http://issuer.test", "keychain", "keychain", time.Time{}, "")
	r, _ := Resolve(context.Background(), "")
	if _, err := r.Token(context.Background()); !errors.Is(err, ErrKeychainUnsupported) {
		t.Errorf("err = %v", err)
	}
	st, _ := Status("")
	if st.AuthMethod != "keychain" {
		t.Errorf("status = %+v", st)
	}
}

func TestLogoutKeepsSettings(t *testing.T) {
	path, _ := isolate(t)
	fi := newFakeIssuer(t)
	seedCloud(t, path, fi.URL(), "nrt_x", "tok", now().Add(time.Hour), "")
	res, err := Logout(context.Background(), "")
	if err != nil || res.Profile != "cloud" || !res.Removed || !res.Revoked {
		t.Fatalf("logout = %+v %v", res, err)
	}
	if len(fi.revoked) != 1 || fi.revoked[0]["token"] != "nrt_x" || fi.revoked[0]["hint"] != "refresh_token" || fi.revoked[0]["client_id"] != ClientID {
		t.Errorf("revocations = %v", fi.revoked)
	}
	m := readJSON(t, path)
	if dig(m, "profiles", "cloud", "refresh_token") != nil ||
		dig(m, "profiles", "cloud", "products", "m9m", "access_token") != nil ||
		dig(m, "profiles", "cloud", "products", "onto", "access_token") != nil {
		t.Errorf("tokens remain: %v", m)
	}
	if dig(m, "profiles", "cloud", "products", "m9m", "api_url") != "http://m9m.test" ||
		dig(m, "profiles", "cloud", "issuer") != fi.URL() ||
		dig(m, "profiles", "cloud", "products", "m9m", "x_m9m") != "keep" {
		t.Errorf("settings lost: %v", m)
	}
	if res, _ := Logout(context.Background(), ""); res.Removed || len(fi.revoked) != 1 {
		t.Error("second logout reported removal")
	}
	st, _ := Status("")
	if st.LoggedIn {
		t.Error("still logged in")
	}
}

func TestLogoutRevocationFailureStillClears(t *testing.T) {
	path, _ := isolate(t)
	// Nothing listens on this port: revocation fails, the logout succeeds.
	seedCloud(t, path, "http://127.0.0.1:1", "nrt_x", "tok", now().Add(time.Hour), "")
	res, err := Logout(context.Background(), "")
	if err != nil || !res.Removed || res.Revoked || res.RevokeError == "" {
		t.Fatalf("logout = %+v %v", res, err)
	}
	if dig(readJSON(t, path), "profiles", "cloud", "refresh_token") != nil {
		t.Error("refresh token kept")
	}
}

func TestRefreshTakesFileLock(t *testing.T) {
	path, _ := isolate(t)
	fi := newFakeIssuer(t)
	fi.validRefresh["nrt_seed"] = true
	seedCloud(t, path, fi.URL(), "nrt_seed", "", time.Time{}, "")
	unlock, err := lockCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Fatalf("lock file: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		r, _ := Resolve(context.Background(), "")
		_, err := r.Token(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("refresh did not wait for the lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	fi.mu.Lock()
	calls := len(fi.refreshCalls)
	fi.mu.Unlock()
	if calls != 0 {
		t.Fatal("refreshed while another process held the lock")
	}
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestProfilesAndUse(t *testing.T) {
	path, _ := isolate(t)
	seedCloud(t, path, "http://issuer.test", "nrt_x", "tok", now().Add(time.Hour), "")
	if err := Use("acme"); err != nil {
		t.Fatal(err)
	}
	ps, err := Profiles()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ProfileSummary{}
	for _, p := range ps {
		got[p.Name] = p
	}
	if !got["acme"].Current || got["cloud"].Current || got["acme"].Kind != KindSelfHosted ||
		got["acme"].APIURL != "https://m9m.acme.test" || !got["cloud"].LoggedIn || got["local"].Kind != KindLocal {
		t.Errorf("profiles = %+v", ps)
	}
	b, _ := json.Marshal(ps)
	if strings.Contains(string(b), "nrt_x") || strings.Contains(string(b), `"tok"`) {
		t.Errorf("profiles leak tokens: %s", b)
	}
}

func TestSelfHostedLogin(t *testing.T) {
	path, _ := isolate(t)
	fi := newFakeIssuer(t)
	if _, err := Login(context.Background(), LoginOptions{Profile: "acme", Issuer: fi.URL(), Out: &bytes.Buffer{}, NoBrowser: true}); err == nil {
		t.Error("self-hosted login without api url should fail")
	}
	if _, err := Login(context.Background(), LoginOptions{Profile: "acme", Issuer: fi.URL(), APIURL: "https://m9m.acme.test/", Out: &bytes.Buffer{}, NoBrowser: true}); err != nil {
		t.Fatal(err)
	}
	m := readJSON(t, path)
	if m["current"] != "acme" || dig(m, "profiles", "acme", "products", "m9m", "api_url") != "https://m9m.acme.test" ||
		dig(m, "profiles", "acme", "api_url") != nil || dig(m, "profiles", "acme", "kind") != KindSelfHosted {
		t.Errorf("file = %v", m)
	}
	r, err := Resolve(context.Background(), "")
	if err != nil || r.Kind != KindSelfHosted || r.APIURL != "https://m9m.acme.test" {
		t.Errorf("resolve = %+v %v", r, err)
	}
}

func TestWhoami(t *testing.T) {
	path, _ := isolate(t)
	fi := newFakeIssuer(t)
	fi.validRefresh["nrt_seed"] = true
	seedCloud(t, path, fi.URL(), "nrt_seed", "", time.Time{}, "")

	w, err := Whoami(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !w.Verified || w.Sub != "usr_1" || w.Org.ID != "org_1" || w.Org.Name != "Acme" || w.Email != "dev@example.test" ||
		w.Aud != Audience || w.ExpiresAt().IsZero() {
		t.Errorf("whoami = %+v", w)
	}
	if len(fi.whoamiBearers) != 1 || fi.whoamiBearers[0] == "" {
		t.Errorf("bearer not sent")
	}

	fi.whoamiStatus = http.StatusInternalServerError
	w, err = Whoami(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if w.Verified || w.Warning == "" || w.Sub != "usr_1" || w.Org.ID != "org_1" {
		t.Errorf("fallback whoami = %+v", w)
	}
}

func TestCredentialsPathDefault(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	p, err := CredentialsPath()
	if err != nil || p != filepath.Join(home, ".config", "neul", "credentials.json") {
		t.Errorf("path = %s %v", p, err)
	}
}

func TestProfileLMStoreAndSelfHostedShape(t *testing.T) {
	path, _ := isolate(t)
	seedCloud(t, path, "http://issuer.test", "nrt_x", "tok", now().Add(time.Hour),
		`, "lmstore": {"url": "http://lmstore.test/", "query_key": "lmq_1"}`)
	r, err := Resolve(context.Background(), "")
	if err != nil || r.LMStoreURL != "http://lmstore.test" || r.LMStoreQueryKey != "lmq_1" {
		t.Fatalf("resolve = %+v %v", r, err)
	}
	// Decision #7 self-hosted shape: kind + issuer + products.m9m.api_url.
	writeFile(t, path, `{"version":1,"current":"corp","profiles":{"corp":{"kind":"self-hosted","issuer":"https://id.corp.test","products":{"m9m":{"api_url":"https://m9m.corp.test/"}}}}}`)
	r, err = Resolve(context.Background(), "")
	if err != nil || r.Kind != KindSelfHosted || r.APIURL != "https://m9m.corp.test" || r.Issuer != "https://id.corp.test" {
		t.Fatalf("resolve = %+v %v", r, err)
	}
}
