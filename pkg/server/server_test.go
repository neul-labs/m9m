package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type idp struct {
	issuer string
	key    *rsa.PrivateKey
}

func newIDP(t *testing.T) *idp {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": srv.URL, "jwks_uri": srv.URL + "/.well-known/jwks.json"})
	})
	mux.HandleFunc("/.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "use": "sig", "alg": "RS256",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	return &idp{issuer: srv.URL, key: key}
}

func (p *idp) token(t *testing.T, sub, org, role string) string {
	t.Helper()
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": p.issuer, "sub": sub, "aud": "m9m-cloud", "org": org, "roles": []string{role},
		"scp": "m9m:read m9m:write", "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "jti": sub + org + role,
	})
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(p.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newTestServer(t *testing.T, p *idp, requireTenant string) *httptest.Server {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("M9M_LMSTORE_URL", "")
	s, err := New(context.Background(), Config{
		DataDir:       t.TempDir(),
		OIDC:          &OIDCConfig{Issuer: p.issuer, Audience: "m9m-cloud"},
		RequireTenant: requireTenant,
		PublicURL:     "https://m9m-cloud.example",
		Version:       "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

type rpcResult struct {
	Result struct {
		Tools             []struct{ Name string } `json:"tools"`
		IsError           bool                    `json:"isError"`
		StructuredContent map[string]interface{}  `json:"structuredContent"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func mcpCall(t *testing.T, base, token, method string, params interface{}) (int, rpcResult, http.Header) {
	t.Helper()
	body, _ := json.Marshal(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest("POST", base+"/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out rpcResult
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out, resp.Header
}

func toolCall(name string, args map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"name": name, "arguments": args}
}

var helloWorkflow = map[string]interface{}{
	"name": "hello",
	"nodes": []interface{}{
		map[string]interface{}{"name": "Start", "type": "n8n-nodes-base.manualTrigger", "typeVersion": 1, "position": []int{0, 0}, "parameters": map[string]interface{}{}},
		map[string]interface{}{"name": "Set", "type": "n8n-nodes-base.set", "typeVersion": 3.4, "position": []int{200, 0},
			"parameters": map[string]interface{}{"assignments": map[string]interface{}{"assignments": []interface{}{
				map[string]interface{}{"name": "greeting", "value": "hi", "type": "string"}}}}},
	},
	"connections": map[string]interface{}{"Start": map[string]interface{}{"main": []interface{}{[]interface{}{
		map[string]interface{}{"node": "Set", "type": "main", "index": 0}}}}},
}

func TestRemoteMCPTenantIsolation(t *testing.T) {
	p := newIDP(t)
	ts := newTestServer(t, p, "")
	a := p.token(t, "usr_a", "org_a", "member")
	b := p.token(t, "usr_b", "org_b", "admin")

	code, init, hdr := mcpCall(t, ts.URL, a, "initialize", map[string]interface{}{"protocolVersion": "2025-06-18"})
	if code != 200 || init.Error != nil || hdr.Get("Mcp-Session-Id") == "" {
		t.Fatalf("initialize: %d %+v session=%q", code, init.Error, hdr.Get("Mcp-Session-Id"))
	}

	_, created, _ := mcpCall(t, ts.URL, a, "tools/call", toolCall("workflow_create", helloWorkflow))
	if created.Result.IsError {
		t.Fatalf("workflow_create failed: %+v", created)
	}
	wf := created.Result.StructuredContent["workflow"].(map[string]interface{})["id"].(string)

	_, run, _ := mcpCall(t, ts.URL, a, "tools/call", toolCall("execution_run", map[string]interface{}{"workflowId": wf}))
	if run.Result.IsError || run.Result.StructuredContent["status"] != "completed" {
		t.Fatalf("execution_run: %+v", run.Result)
	}

	_, listA, _ := mcpCall(t, ts.URL, a, "tools/call", toolCall("workflow_list", map[string]interface{}{}))
	_, listB, _ := mcpCall(t, ts.URL, b, "tools/call", toolCall("workflow_list", map[string]interface{}{}))
	if n := listA.Result.StructuredContent["total"]; n != float64(1) {
		t.Fatalf("org_a sees %v workflows, want 1", n)
	}
	if n := listB.Result.StructuredContent["total"]; n != float64(0) {
		t.Fatalf("org_b sees %v workflows over MCP, want 0", n)
	}
	_, getB, _ := mcpCall(t, ts.URL, b, "tools/call", toolCall("workflow_get", map[string]interface{}{"id": wf}))
	if !getB.Result.IsError {
		t.Fatalf("org_b could read org_a's workflow over MCP")
	}

	// The REST API agrees with MCP.
	req, _ := http.NewRequest("GET", ts.URL+"/api/v1/workflows/"+wf, nil)
	req.Header.Set("Authorization", "Bearer "+b)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("org_b REST get = %d, want 404", resp.StatusCode)
	}
}

func TestRemoteMCPAuth(t *testing.T) {
	p := newIDP(t)
	ts := newTestServer(t, p, "org_a")

	code, _, hdr := mcpCall(t, ts.URL, "", "tools/list", nil)
	if code != http.StatusUnauthorized || !strings.Contains(hdr.Get("WWW-Authenticate"), "resource_metadata=") {
		t.Fatalf("anonymous: %d %q", code, hdr.Get("WWW-Authenticate"))
	}

	code, _, _ = mcpCall(t, ts.URL, p.token(t, "usr_x", "org_x", "admin"), "tools/list", nil)
	if code != http.StatusForbidden {
		t.Fatalf("other org on a bound worker: %d, want 403", code)
	}

	viewer := p.token(t, "usr_v", "org_a", "viewer")
	_, list, _ := mcpCall(t, ts.URL, viewer, "tools/list", nil)
	for _, tool := range list.Result.Tools {
		if tool.Name == "workflow_create" || tool.Name == "workflow_delete" || tool.Name == "execution_run" {
			t.Fatalf("viewer sees write tool %s", tool.Name)
		}
	}
	if len(list.Result.Tools) == 0 {
		t.Fatal("viewer sees no tools")
	}
	_, call, _ := mcpCall(t, ts.URL, viewer, "tools/call", toolCall("workflow_create", helloWorkflow))
	if call.Error == nil {
		t.Fatal("viewer could call workflow_create")
	}

	resp, err := http.Get(ts.URL + "/.well-known/oauth-protected-resource")
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]interface{}
	_ = json.NewDecoder(resp.Body).Decode(&meta)
	resp.Body.Close()
	if meta["resource"] != "https://m9m-cloud.example/mcp" {
		t.Fatalf("metadata: %v", meta)
	}

	member := p.token(t, "usr_m", "org_a", "member")
	req, _ := http.NewRequest("GET", ts.URL+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+member)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp = %d, want 405", resp.StatusCode)
	}
	req, _ = http.NewRequest("POST", ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+member)
	req.Header.Set("Origin", "https://evil.example")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign Origin = %d, want 403", resp.StatusCode)
	}
}
