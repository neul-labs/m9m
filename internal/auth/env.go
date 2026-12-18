package auth

import (
	"fmt"
	"os"
	"strings"

	"github.com/neul-labs/m9m/internal/config"
)

// ServerExtras are the optional authentication sources a server reads from
// its environment, on top of OIDC and local sign-in.
type ServerExtras struct {
	// Introspector verifies nk_ org keys; nil unless NEUL_INTROSPECT_TOKEN
	// (or NEUL_INTROSPECT_TOKEN_FILE) is set and an issuer or
	// NEUL_INTROSPECT_URL is known.
	Introspector *KeyIntrospector
	// StaticKeys come from M9M_API_KEYS_FILE; nil when unset.
	StaticKeys *StaticKeySet
	// License comes from M9M_LICENSE_FILE; nil when unset. It is read and
	// reported, never enforced.
	License *LicenseInfo
}

// ServerExtrasFromEnv reads NEUL_INTROSPECT_TOKEN[_FILE], NEUL_INTROSPECT_URL,
// M9M_API_KEYS_FILE and M9M_LICENSE_FILE. issuer and audience come from the
// server's OIDC settings (either may be empty). A license that cannot be
// parsed is reported through logf, not returned as an error, because it is
// not enforced.
func ServerExtrasFromEnv(issuer, audience string, logf func(string, ...interface{})) (*ServerExtras, error) {
	if logf == nil {
		logf = func(string, ...interface{}) {}
	}
	ex := &ServerExtras{}
	token, err := config.SecretFromEnv("NEUL_INTROSPECT_TOKEN")
	if err != nil {
		return nil, err
	}
	if token != "" {
		url := strings.TrimSpace(os.Getenv("NEUL_INTROSPECT_URL"))
		if url == "" && issuer == "" {
			return nil, fmt.Errorf("NEUL_INTROSPECT_TOKEN is set but there is no issuer: set M9M_OIDC_ISSUER or NEUL_INTROSPECT_URL")
		}
		ex.Introspector, err = NewKeyIntrospector(IntrospectionConfig{URL: url, Issuer: issuer, Token: token, Audience: audience})
		if err != nil {
			return nil, err
		}
		logf("Neul org API keys (nk_) are verified at %s", ex.Introspector.cfg.URL)
	}
	if path := strings.TrimSpace(os.Getenv("M9M_API_KEYS_FILE")); path != "" {
		ex.StaticKeys, err = LoadStaticKeys(path)
		if err != nil {
			return nil, err
		}
		logf("Loaded %d API key(s) from M9M_API_KEYS_FILE", ex.StaticKeys.Len())
	}
	if path := strings.TrimSpace(os.Getenv("M9M_LICENSE_FILE")); path != "" {
		lic, lerr := ReadLicense(path)
		if lerr != nil {
			logf("Warning: could not read the license (not enforced): %v", lerr)
		} else {
			ex.License = lic
			exp := "no expiry"
			if !lic.ExpiresAt.IsZero() {
				exp = "expires " + lic.ExpiresAt.Format("2006-01-02")
			}
			logf("License read for %q (plan %q, %s); licenses are not enforced yet", firstNonEmpty(lic.Customer, lic.Subject), lic.Plan, exp)
		}
	}
	return ex, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
