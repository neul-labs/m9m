package auth

import (
	"bufio"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

// MethodStaticKey is the authentication method for keys from
// M9M_API_KEYS_FILE.
const MethodStaticKey = "static-api-key"

// StaticKey is one entry of an API keys file.
type StaticKey struct {
	Name string
	hash [sha256.Size]byte
	Role UserRole
}

// StaticKeySet is the operator-provisioned key list mounted from the Helm
// value auth.apiKeys.existingSecret (decision #12): the Secret key
// "api-keys" holds newline-separated "name:sha256hex" lines. An optional
// third field sets the role ("name:sha256hex:viewer"); the default is
// member. Blank lines and lines starting with # are ignored. Only hashes are
// held in memory.
type StaticKeySet struct {
	keys []StaticKey
}

// LoadStaticKeys reads an API keys file.
func LoadStaticKeys(path string) (*StaticKeySet, error) {
	f, err := os.Open(path) // #nosec G304 -- operator-provided path
	if err != nil {
		return nil, fmt.Errorf("api keys file: %w", err)
	}
	defer f.Close()
	set := &StaticKeySet{}
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		parts := strings.Split(text, ":")
		if len(parts) < 2 || len(parts) > 3 || parts[0] == "" {
			return nil, fmt.Errorf("api keys file %s:%d: want name:sha256hex[:role]", path, line)
		}
		raw, err := hex.DecodeString(strings.ToLower(parts[1]))
		if err != nil || len(raw) != sha256.Size {
			return nil, fmt.Errorf("api keys file %s:%d: %q is not a hex SHA-256", path, line, parts[0])
		}
		k := StaticKey{Name: parts[0], Role: RoleMember}
		copy(k.hash[:], raw)
		if len(parts) == 3 {
			switch r := UserRole(strings.ToLower(parts[2])); r {
			case RoleAdmin, RoleMember, RoleViewer:
				k.Role = r
			default:
				return nil, fmt.Errorf("api keys file %s:%d: unknown role %q", path, line, parts[2])
			}
		}
		set.keys = append(set.keys, k)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("api keys file: %w", err)
	}
	return set, nil
}

// Len is the number of keys.
func (s *StaticKeySet) Len() int {
	if s == nil {
		return 0
	}
	return len(s.keys)
}

// Match returns the key whose hash equals sha256(key), comparing in
// constant time.
func (s *StaticKeySet) Match(key string) (*StaticKey, bool) {
	if s == nil || key == "" {
		return nil, false
	}
	sum := sha256.Sum256([]byte(key))
	var found *StaticKey
	for i := range s.keys {
		if subtle.ConstantTimeCompare(sum[:], s.keys[i].hash[:]) == 1 {
			found = &s.keys[i]
		}
	}
	return found, found != nil
}

// User returns a synthetic user for the key.
func (k *StaticKey) User() *User {
	return &User{ID: "apikey:" + k.Name, Email: "", Role: string(k.Role), Active: true}
}
