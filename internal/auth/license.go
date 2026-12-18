package auth

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// LicenseInfo is what m9m reads from M9M_LICENSE_FILE (the Secret key
// "license.jwt" of license.existingSecret, decision #12). The license is
// read and reported but NOT enforced, and its signature is not verified yet.
type LicenseInfo struct {
	Path      string    `json:"path"`
	Subject   string    `json:"sub,omitempty"`
	Customer  string    `json:"customer,omitempty"`
	Plan      string    `json:"plan,omitempty"`
	ExpiresAt time.Time `json:"expiresAt,omitempty"`
	Expired   bool      `json:"expired"`
	Enforced  bool      `json:"enforced"`
}

// ReadLicense decodes the license JWT's payload without verifying it.
func ReadLicense(path string) (*LicenseInfo, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- operator-provided path
	if err != nil {
		return nil, fmt.Errorf("license file: %w", err)
	}
	tok := strings.TrimSpace(string(data))
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("license file %s: not a JWT", path)
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, fmt.Errorf("license file %s: %w", path, err)
	}
	var c struct {
		Sub      string `json:"sub"`
		Customer string `json:"customer"`
		Plan     string `json:"plan"`
		Exp      int64  `json:"exp"`
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, fmt.Errorf("license file %s: %w", path, err)
	}
	info := &LicenseInfo{Path: path, Subject: c.Sub, Customer: c.Customer, Plan: c.Plan}
	if c.Exp > 0 {
		info.ExpiresAt = time.Unix(c.Exp, 0).UTC()
		info.Expired = time.Now().After(info.ExpiresAt)
	}
	return info, nil
}
