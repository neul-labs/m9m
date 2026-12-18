package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type fakeIntrospect struct {
	mu    sync.Mutex
	calls int
	keys  map[string]map[string]interface{}
}

func newFakeIntrospect(t *testing.T) (*fakeIntrospect, *httptest.Server) {
	f := &fakeIntrospect{keys: map[string]map[string]interface{}{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/keys/introspect" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer intro-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct{ Token string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.calls++
		ans, ok := f.keys[body.Token]
		f.mu.Unlock()
		if !ok {
			ans = map[string]interface{}{"active": false}
		}
		_ = json.NewEncoder(w).Encode(ans)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func activeKey(org string, roles ...string) map[string]interface{} {
	return map[string]interface{}{
		"active": true, "token_type": "org_api_key", "sub": "key_1", "key_id": "key_1",
		"org": org, "name": "ci", "roles": roles, "aud": "m9m-cloud",
	}
}

func TestIntrospector_ActiveCachedInactiveNot(t *testing.T) {
	f, srv := newFakeIntrospect(t)
	f.keys["nk_good"] = activeKey("org_a", "member")
	clock := time.Unix(1000, 0)
	ki, err := NewKeyIntrospector(IntrospectionConfig{Issuer: srv.URL, Token: "intro-secret", CacheTTL: time.Hour, Now: func() time.Time { return clock }})
	if err != nil {
		t.Fatal(err)
	}
	p, err := ki.Introspect(context.Background(), "nk_good")
	if err != nil || p.Tenant != "org_a" || p.Role != RoleMember || p.Subject != "key_1" {
		t.Fatalf("principal = %+v %v", p, err)
	}
	if _, err := ki.Introspect(context.Background(), "nk_good"); err != nil || f.calls != 1 {
		t.Fatalf("cached call: calls=%d err=%v", f.calls, err)
	}
	// CacheTTL is capped at 60s.
	clock = clock.Add(61 * time.Second)
	if _, err := ki.Introspect(context.Background(), "nk_good"); err != nil || f.calls != 2 {
		t.Fatalf("after 61s: calls=%d err=%v", f.calls, err)
	}
	// Inactive answers are never cached.
	for i := 0; i < 2; i++ {
		if _, err := ki.Introspect(context.Background(), "nk_revoked"); !errors.Is(err, ErrInactiveKey) {
			t.Fatalf("inactive err = %v", err)
		}
	}
	if f.calls != 4 {
		t.Fatalf("inactive cached: calls=%d", f.calls)
	}
}

func TestIntrospector_Rejects(t *testing.T) {
	f, srv := newFakeIntrospect(t)
	other := activeKey("org_a", "admin")
	other["aud"] = "onto-cloud"
	f.keys["nk_other"] = other
	ki, _ := NewKeyIntrospector(IntrospectionConfig{Issuer: srv.URL, Token: "intro-secret"})
	if _, err := ki.Introspect(context.Background(), "nk_other"); err == nil {
		t.Error("wrong audience accepted")
	}
	bad, _ := NewKeyIntrospector(IntrospectionConfig{Issuer: srv.URL, Token: "wrong"})
	if _, err := bad.Introspect(context.Background(), "nk_x"); err == nil {
		t.Error("401 accepted")
	}
	if _, err := NewKeyIntrospector(IntrospectionConfig{Issuer: srv.URL}); err == nil {
		t.Error("missing token accepted")
	}
	t.Setenv("NEUL_OFFLINE", "1")
	off, _ := NewKeyIntrospector(IntrospectionConfig{Issuer: "https://api.neullabs.com", Token: "t"})
	if _, err := off.Introspect(context.Background(), "nk_x"); err == nil {
		t.Error("offline call to neullabs.com allowed")
	}
}

func TestEffectiveRole(t *testing.T) {
	cases := []struct {
		role UserRole
		scp  string
		want UserRole
		ok   bool
	}{
		{RoleAdmin, "", RoleAdmin, true},
		{RoleAdmin, "m9m:read m9m:write offline_access", RoleMember, true}, // m9m:admin not requested
		{RoleAdmin, "m9m:read m9m:write m9m:admin", RoleAdmin, true},
		{RoleAdmin, "m9m:admin", RoleAdmin, true},
		{RoleMember, "m9m:admin", RoleMember, true},
		{RoleAdmin, "m9m:read", RoleViewer, true},
		{RoleMember, "m9m:read offline_access", RoleViewer, true},
		{RoleViewer, "m9m:read m9m:write", RoleViewer, true}, // scp never widens
		{RoleMember, "m9m:write", RoleMember, true},
		{RoleAdmin, "onto:read onto:write", RoleAdmin, false},
		{RoleAdmin, "offline_access", RoleAdmin, false},
	}
	for _, c := range cases {
		got, ok := EffectiveRole(c.role, c.scp)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("EffectiveRole(%s, %q) = %s %v, want %s %v", c.role, c.scp, got, ok, c.want, c.ok)
		}
	}
}

func TestStaticKeysAndLicense(t *testing.T) {
	dir := t.TempDir()
	h := sha256.Sum256([]byte("secret-key-1"))
	h2 := sha256.Sum256([]byte("viewer-key"))
	path := filepath.Join(dir, "api-keys")
	content := "# comment\nci:" + hex.EncodeToString(h[:]) + "\n\nro:" + hex.EncodeToString(h2[:]) + ":viewer\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := LoadStaticKeys(path)
	if err != nil || set.Len() != 2 {
		t.Fatalf("load = %v %v", set, err)
	}
	if k, ok := set.Match("secret-key-1"); !ok || k.Name != "ci" || k.Role != RoleMember {
		t.Errorf("match = %+v %v", k, ok)
	}
	if k, ok := set.Match("viewer-key"); !ok || k.Role != RoleViewer {
		t.Errorf("viewer = %+v", k)
	}
	if _, ok := set.Match("nope"); ok {
		t.Error("unknown key matched")
	}
	_ = os.WriteFile(path, []byte("bad-line\n"), 0o600)
	if _, err := LoadStaticKeys(path); err == nil {
		t.Error("bad file accepted")
	}

	lic := filepath.Join(dir, "license.jwt")
	// header {"alg":"none"} . {"sub":"cust_1","plan":"enterprise","exp":4102444800} . sig
	_ = os.WriteFile(lic, []byte("eyJhbGciOiJub25lIn0.eyJzdWIiOiJjdXN0XzEiLCJwbGFuIjoiZW50ZXJwcmlzZSIsImV4cCI6NDEwMjQ0NDgwMH0.x\n"), 0o600)
	info, err := ReadLicense(lic)
	if err != nil || info.Subject != "cust_1" || info.Plan != "enterprise" || info.Expired || info.Enforced {
		t.Fatalf("license = %+v %v", info, err)
	}
}
