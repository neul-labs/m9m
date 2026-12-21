package webhooks

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/mux"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serveWebhook registers wh and sends one request to it through the real
// router, returning the response status.
func serveWebhook(t *testing.T, mgr *WebhookManager, wh *Webhook, setup func(r *http.Request)) int {
	t.Helper()
	require.NoError(t, mgr.RegisterWebhook(wh))

	router := mux.NewRouter()
	NewHandler(mgr).RegisterRoutes(router)

	req := httptest.NewRequest(http.MethodPost, "/webhook"+wh.Path, nil)
	if setup != nil {
		setup(req)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec.Code
}

func authWebhook(path, authType string, authData map[string]interface{}) *Webhook {
	return &Webhook{
		ID:         "wh" + path,
		WorkflowID: "wf-1",
		Path:       path,
		Method:     http.MethodPost,
		Active:     true,
		AuthType:   authType,
		AuthData:   authData,
	}
}

func TestAuth_HeaderAuth_NoHeaderRejected(t *testing.T) {
	mgr, _, _ := newTestManager()
	wh := authWebhook("/h-none", "header", map[string]interface{}{"headerName": "Authorization", "headerValue": "Bearer s3cret"})
	assert.Equal(t, http.StatusUnauthorized, serveWebhook(t, mgr, wh, nil))
}

func TestAuth_HeaderAuth_WrongHeaderRejected(t *testing.T) {
	mgr, _, _ := newTestManager()
	wh := authWebhook("/h-wrong", "header", map[string]interface{}{"headerName": "Authorization", "headerValue": "Bearer s3cret"})
	code := serveWebhook(t, mgr, wh, func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") })
	assert.Equal(t, http.StatusUnauthorized, code)
}

func TestAuth_HeaderAuth_CorrectHeaderAccepted(t *testing.T) {
	h := NewHandler(&WebhookManager{})
	wh := authWebhook("/h-ok", "header", map[string]interface{}{"headerName": "X-Token", "headerValue": "s3cret"})
	req := httptest.NewRequest(http.MethodPost, "/webhook/h-ok", nil)
	req.Header.Set("X-Token", "s3cret")
	assert.NoError(t, h.authenticateRequest(req, wh))
}

// An auth type with no expected value configured must reject every request,
// including one that sends nothing or an empty value.
func TestAuth_EmptyExpectedValueFailsClosed(t *testing.T) {
	cases := []struct {
		name     string
		authType string
		authData map[string]interface{}
		setup    func(r *http.Request)
	}{
		{"header/no data, no header", "header", nil, nil},
		{"header/empty value, empty header", "header", map[string]interface{}{"headerName": "X-Token", "headerValue": ""}, func(r *http.Request) { r.Header.Set("X-Token", "") }},
		{"header/empty name", "header", map[string]interface{}{"headerName": "", "headerValue": "x"}, nil},
		{"basic/empty credentials", "basic", map[string]interface{}{"username": "", "password": ""}, func(r *http.Request) { r.SetBasicAuth("", "") }},
		{"basic/empty password", "basic", map[string]interface{}{"username": "u", "password": ""}, func(r *http.Request) { r.SetBasicAuth("u", "") }},
		{"apiKey/empty key", "apiKey", map[string]interface{}{"apiKey": ""}, func(r *http.Request) { r.Header.Set("X-API-Key", "") }},
		{"n8n headerAuth/no credential", "headerAuth", nil, nil},
		{"n8n basicAuth/no credential", "basicAuth", nil, func(r *http.Request) { r.SetBasicAuth("", "") }},
		{"unknown type", "jwtAuth", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHandler(&WebhookManager{})
			wh := authWebhook("/x", tc.authType, tc.authData)
			req := httptest.NewRequest(http.MethodPost, "/webhook/x", nil)
			if tc.setup != nil {
				tc.setup(req)
			}
			err := h.authenticateRequest(req, wh)
			require.Error(t, err)
			assert.True(t, isAuthConfigError(err), "want a configuration error, got %v", err)
		})
	}
}

func TestAuth_EmptyExpectedValue_Returns401(t *testing.T) {
	mgr, _, _ := newTestManager()
	wh := authWebhook("/h-empty", "header", nil)
	assert.Equal(t, http.StatusUnauthorized, serveWebhook(t, mgr, wh, nil))
}

func TestAuth_N8nAliasNames(t *testing.T) {
	assert.Equal(t, AuthTypeBasic, canonicalAuthType("basicAuth"))
	assert.Equal(t, AuthTypeHeader, canonicalAuthType("headerAuth"))
	assert.Equal(t, AuthTypeNone, canonicalAuthType(""))

	h := NewHandler(&WebhookManager{})

	basic := authWebhook("/b", "basicAuth", map[string]interface{}{"username": "alice", "password": "pw"})
	req := httptest.NewRequest(http.MethodPost, "/webhook/b", nil)
	req.SetBasicAuth("alice", "pw")
	assert.NoError(t, h.authenticateRequest(req, basic))

	header := authWebhook("/h", "headerAuth", map[string]interface{}{"headerName": "X-Token", "headerValue": "tok"})
	req = httptest.NewRequest(http.MethodPost, "/webhook/h", nil)
	req.Header.Set("X-Token", "tok")
	assert.NoError(t, h.authenticateRequest(req, header))

	req = httptest.NewRequest(http.MethodPost, "/webhook/h", nil)
	assert.Error(t, h.authenticateRequest(req, header))
}

func TestAuth_BasicAuth_WrongCredentialsRejected(t *testing.T) {
	data := map[string]interface{}{"username": "alice", "password": "pw"}
	cases := map[string]func(r *http.Request){
		"no header":       nil,
		"wrong password":  func(r *http.Request) { r.SetBasicAuth("alice", "nope") },
		"wrong username":  func(r *http.Request) { r.SetBasicAuth("bob", "pw") },
		"any basic value": func(r *http.Request) { r.Header.Set("Authorization", "Basic Zm9vOmJhcg==") },
		"bearer":          func(r *http.Request) { r.Header.Set("Authorization", "Bearer pw") },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			mgr, _, _ := newTestManager()
			wh := authWebhook("/basic", "basic", data)
			assert.Equal(t, http.StatusUnauthorized, serveWebhook(t, mgr, wh, setup))
		})
	}
}

func TestAuth_APIKey_QueryParamNotAccepted(t *testing.T) {
	h := NewHandler(&WebhookManager{})
	wh := authWebhook("/k", "apiKey", map[string]interface{}{"apiKey": "k1"})
	req := httptest.NewRequest(http.MethodPost, "/webhook/k?apiKey=k1", nil)
	assert.Error(t, h.authenticateRequest(req, wh))

	req = httptest.NewRequest(http.MethodPost, "/webhook/k", nil)
	req.Header.Set("X-API-Key", "k1")
	assert.NoError(t, h.authenticateRequest(req, wh))
}

// secureEqual hashes both sides before a constant-time compare, so its
// result never depends on a length shortcut, and an empty expected value
// never matches. (Timing itself is not measured: that would be flaky.)
func TestSecureEqual(t *testing.T) {
	assert.True(t, secureEqual("s3cret", "s3cret"))
	assert.False(t, secureEqual("s3cre", "s3cret"))
	assert.False(t, secureEqual("s3cret-and-more", "s3cret"))
	assert.False(t, secureEqual("S3cret", "s3cret"))
	assert.False(t, secureEqual("", ""))
	assert.False(t, secureEqual("anything", ""))
}

// --- Workflow-created webhooks ---------------------------------------------

func webhookNodeWorkflow(auth string, creds map[string]model.Credential) *model.Workflow {
	return &model.Workflow{
		ID:     "wf-auth",
		Name:   "auth",
		Active: true,
		Nodes: []model.Node{{
			ID:   "n1",
			Name: "Webhook",
			Type: "n8n-nodes-base.webhook",
			Parameters: map[string]interface{}{
				"path":           "secured",
				"httpMethod":     "POST",
				"authentication": auth,
			},
			Credentials: creds,
		}},
	}
}

func TestCreateWebhookFromNode_ResolvesHeaderAuthCredential(t *testing.T) {
	mgr, _, ws := newTestManager()
	require.NoError(t, ws.SaveCredential(&storage.Credential{
		ID: "cred-h", Name: "Header Auth account", Type: "httpHeaderAuth",
		Data: map[string]interface{}{"name": "X-Webhook-Token", "value": "tok-123"},
	}))
	wf := webhookNodeWorkflow("headerAuth", map[string]model.Credential{
		"httpHeaderAuth": {ID: "cred-h", Name: "Header Auth account"},
	})

	wh := mgr.createWebhookFromNode(wf, &wf.Nodes[0], false)
	assert.Equal(t, AuthTypeHeader, wh.AuthType)
	assert.Empty(t, wh.AuthError)
	// The secret is referenced, not copied into the webhook record.
	assert.NotContains(t, wh.AuthData, "headerValue")

	h := NewHandler(mgr)
	req := httptest.NewRequest(http.MethodPost, "/webhook/secured", nil)
	assert.Error(t, h.authenticateRequest(req, wh), "no header must be rejected")
	req.Header.Set("X-Webhook-Token", "wrong")
	assert.Error(t, h.authenticateRequest(req, wh))
	req.Header.Set("X-Webhook-Token", "tok-123")
	assert.NoError(t, h.authenticateRequest(req, wh))
}

func TestCreateWebhookFromNode_ResolvesBasicAuthCredential(t *testing.T) {
	mgr, _, ws := newTestManager()
	require.NoError(t, ws.SaveCredential(&storage.Credential{
		ID: "cred-b", Name: "Basic", Type: "httpBasicAuth",
		Data: map[string]interface{}{"user": "alice", "password": "pw"},
	}))
	wf := webhookNodeWorkflow("basicAuth", map[string]model.Credential{
		"httpBasicAuth": {ID: "cred-b", Name: "Basic"},
	})

	wh := mgr.createWebhookFromNode(wf, &wf.Nodes[0], false)
	assert.Equal(t, AuthTypeBasic, wh.AuthType)
	assert.Empty(t, wh.AuthError)

	h := NewHandler(mgr)
	req := httptest.NewRequest(http.MethodPost, "/webhook/secured", nil)
	req.SetBasicAuth("alice", "wrong")
	assert.Error(t, h.authenticateRequest(req, wh))
	req.SetBasicAuth("alice", "pw")
	assert.NoError(t, h.authenticateRequest(req, wh))
}

func TestCreateWebhookFromNode_UnresolvableCredentialRejectsAll(t *testing.T) {
	cases := map[string]struct {
		auth  string
		creds map[string]model.Credential
		saved *storage.Credential
	}{
		"no credential reference": {auth: "headerAuth"},
		"missing credential":      {auth: "headerAuth", creds: map[string]model.Credential{"httpHeaderAuth": {ID: "gone"}}},
		"wrong credential type": {
			auth:  "headerAuth",
			creds: map[string]model.Credential{"httpHeaderAuth": {ID: "c1"}},
			saved: &storage.Credential{ID: "c1", Name: "b", Type: "httpBasicAuth", Data: map[string]interface{}{"user": "u", "password": "p"}},
		},
		"empty credential value": {
			auth:  "headerAuth",
			creds: map[string]model.Credential{"httpHeaderAuth": {ID: "c2"}},
			saved: &storage.Credential{ID: "c2", Name: "h", Type: "httpHeaderAuth", Data: map[string]interface{}{"name": "Authorization", "value": ""}},
		},
		"unsupported n8n auth": {auth: "jwtAuth"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mgr, _, ws := newTestManager()
			if tc.saved != nil {
				require.NoError(t, ws.SaveCredential(tc.saved))
			}
			wf := webhookNodeWorkflow(tc.auth, tc.creds)
			require.NoError(t, ws.SaveWorkflow(wf))
			require.NoError(t, mgr.RegisterWorkflowWebhooks(wf, false))

			wh, err := mgr.GetWebhookByPath("/secured", http.MethodPost, false)
			require.NoError(t, err, "the webhook is still created")
			assert.NotEmpty(t, wh.AuthError, "the reason is recorded")

			router := mux.NewRouter()
			NewHandler(mgr).RegisterRoutes(router)
			for _, setup := range []func(r *http.Request){
				nil,
				func(r *http.Request) { r.Header.Set("Authorization", "") },
				func(r *http.Request) { r.SetBasicAuth("", "") },
			} {
				req := httptest.NewRequest(http.MethodPost, "/webhook/secured", nil)
				if setup != nil {
					setup(req)
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				assert.Equal(t, http.StatusUnauthorized, rec.Code)
			}
		})
	}
}

func TestCreateWebhookFromNode_NoAuth(t *testing.T) {
	mgr, _, _ := newTestManager()
	wf := webhookNodeWorkflow("none", nil)
	wh := mgr.createWebhookFromNode(wf, &wf.Nodes[0], false)
	assert.Equal(t, AuthTypeNone, wh.AuthType)
	assert.Empty(t, wh.AuthError)
}
