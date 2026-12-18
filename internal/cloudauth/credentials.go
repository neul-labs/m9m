// Package cloudauth implements the Neul login client for m9m: the shared
// credentials file (~/.config/neul/credentials.json), profile resolution, the
// OAuth 2.0 device authorization grant (RFC 8628) and refresh-token rotation.
//
// The behaviour follows the frozen contracts in api-neullabs-com
// (contracts/identity.md and contracts/profiles.md). The credentials file is
// shared by every Neul product, so every write preserves keys this package
// does not understand.
package cloudauth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	// Product is this product's key under profiles.<name>.products.
	Product = "m9m"
	// ClientID is the public OAuth client used by the m9m CLI.
	ClientID = "m9m-cli"
	// Audience is the access-token audience for m9m-cloud.
	Audience = "m9m-cloud"
	// Scope is requested at device login.
	Scope = "m9m:read m9m:write offline_access"
	// AdminScope is added by `m9m login --admin`. The issuer grants
	// m9m:admin only when requested and only to org admins; without it an
	// admin acts as a member (decision #2).
	AdminScope = "m9m:admin"

	// DefaultIssuer is the issuer of the "cloud" profile.
	DefaultIssuer = "https://api.neullabs.com"
	// DefaultAPIURL is the m9m API base URL of the "cloud" profile.
	DefaultAPIURL = "https://m9m-cloud.neullabs.com"

	// ProfileLocal and ProfileCloud are the two built-in profile names.
	ProfileLocal = "local"
	ProfileCloud = "cloud"

	// Profile kinds reported in Resolved.Kind and AuthStatus.Kind.
	KindLocal      = "local"
	KindCloud      = "cloud"
	KindSelfHosted = "self-hosted"
	KindAPIKey     = "apikey" // M9M_API_URL + M9M_API_KEY

	keychainSentinel = "keychain"
	fileVersion      = 1
)

// ErrKeychainUnsupported is returned when the credentials file says a secret
// lives in the OS keychain, which this client does not read yet.
var ErrKeychainUnsupported = errors.New("cloudauth: credentials are stored in the OS keychain, which m9m does not support yet; run `m9m login` to store them in the credentials file")

// CredentialsPath returns the shared credentials file path:
// %APPDATA%\neul\credentials.json on Windows, otherwise
// $XDG_CONFIG_HOME/neul/credentials.json or ~/.config/neul/credentials.json.
func CredentialsPath() (string, error) {
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "neul", "credentials.json"), nil
		}
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "neul", "credentials.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cloudauth: cannot locate home directory: %w", err)
	}
	return filepath.Join(home, ".config", "neul", "credentials.json"), nil
}

// credFile is the parsed credentials file. It is kept as generic maps so that
// keys written by other products survive a read-modify-write untouched.
type credFile struct {
	path string
	m    map[string]any
}

func loadCredFile() (*credFile, error) {
	path, err := CredentialsPath()
	if err != nil {
		return nil, err
	}
	f := &credFile{path: path, m: map[string]any{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cloudauth: read %s: %w", path, err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return f, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // keep numbers written by other products exact
	if err := dec.Decode(&f.m); err != nil {
		return nil, fmt.Errorf("cloudauth: parse %s: %w", path, err)
	}
	if f.m == nil {
		f.m = map[string]any{}
	}
	return f, nil
}

// save writes the file atomically (temp file + rename) with mode 0600.
func (f *credFile) save() error {
	if _, ok := f.m["version"]; !ok {
		f.m["version"] = fileVersion
	}
	data, err := json.MarshalIndent(f.m, "", "  ")
	if err != nil {
		return fmt.Errorf("cloudauth: encode credentials: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cloudauth: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".credentials-*.json")
	if err != nil {
		return fmt.Errorf("cloudauth: create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		cleanup()
		return fmt.Errorf("cloudauth: chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("cloudauth: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return fmt.Errorf("cloudauth: sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("cloudauth: close temp file: %w", err)
	}
	if err := os.Rename(tmpName, f.path); err != nil {
		cleanup()
		return fmt.Errorf("cloudauth: replace %s: %w", f.path, err)
	}
	return nil
}

// child returns m[key] as an object, creating it when create is true.
// A non-object value is only replaced when create is true.
func child(m map[string]any, key string, create bool) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	if !create {
		return nil
	}
	v := map[string]any{}
	m[key] = v
	return v
}

func str(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func (f *credFile) current() string { return str(f.m, "current") }

func (f *credFile) profiles(create bool) map[string]any { return child(f.m, "profiles", create) }

func (f *credFile) profile(name string, create bool) map[string]any {
	return child(f.profiles(create), name, create)
}

func (f *credFile) product(profile string, create bool) map[string]any {
	return child(child(f.profile(profile, create), "products", create), Product, create)
}

func (f *credFile) profileNames() []string {
	names := []string{}
	for k := range f.profiles(false) {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// profileView is the m9m-relevant view of one profile.
type profileView struct {
	Name         string
	Kind         string
	Exists       bool
	Issuer       string
	APIURL       string
	Org          string
	RefreshToken string
	AccessToken  string
	ExpiresAt    time.Time
	// LMStoreURL and LMStoreQueryKey come from the profile's optional
	// lmstore:{url, query_key} (decision #7), used by traces_query.
	LMStoreURL      string
	LMStoreQueryKey string
}

func kindFor(name string, p map[string]any) string {
	if k := str(p, "kind"); k != "" {
		return k
	}
	switch name {
	case ProfileLocal:
		return KindLocal
	case ProfileCloud:
		return KindCloud
	}
	return KindSelfHosted
}

func (f *credFile) view(name string) profileView {
	p := f.profile(name, false)
	prod := f.product(name, false)
	v := profileView{
		Name:         name,
		Exists:       p != nil,
		Kind:         kindFor(name, p),
		Issuer:       str(p, "issuer"),
		Org:          str(p, "org"),
		RefreshToken: str(p, "refresh_token"),
		AccessToken:  str(prod, "access_token"),
		APIURL:       str(prod, "api_url"),
	}
	if v.APIURL == "" {
		// Legacy: profiles written before decision #7 kept a profile-level
		// api_url. It is still read, never written.
		v.APIURL = str(p, "api_url")
	}
	if lm := child(p, "lmstore", false); lm != nil {
		v.LMStoreURL = strings.TrimRight(str(lm, "url"), "/")
		v.LMStoreQueryKey = str(lm, "query_key")
	}
	if v.Kind == KindCloud {
		if v.Issuer == "" {
			v.Issuer = DefaultIssuer
		}
		if v.APIURL == "" {
			v.APIURL = DefaultAPIURL
		}
	}
	if t, err := time.Parse(time.RFC3339, str(prod, "expires_at")); err == nil {
		v.ExpiresAt = t
	}
	v.Issuer = strings.TrimRight(v.Issuer, "/")
	v.APIURL = strings.TrimRight(v.APIURL, "/")
	return v
}

// storeTokens records a token response for a profile: the profile-wide
// (rotated) refresh token and org, plus m9m's access token and expiry.
func (f *credFile) storeTokens(profile string, tr *tokenResponse, at time.Time) {
	p := f.profile(profile, true)
	if tr.RefreshToken != "" {
		p["refresh_token"] = tr.RefreshToken
	}
	if tr.Org != "" {
		p["org"] = tr.Org
	}
	prod := f.product(profile, true)
	prod["access_token"] = tr.AccessToken
	if tr.ExpiresIn > 0 {
		prod["expires_at"] = at.Add(time.Duration(tr.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	} else {
		delete(prod, "expires_at")
	}
}
