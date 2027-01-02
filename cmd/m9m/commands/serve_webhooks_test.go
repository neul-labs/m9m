package commands

import (
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/api"
	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/storage"
	"github.com/neul-labs/m9m/internal/webhooks"
)

// webhookTestServer runs the serve handler with webhook routes wired the
// way runServe wires them.
func webhookTestServer(t *testing.T, am *auth.AuthManager, store storage.WorkflowStorage) *httptest.Server {
	t.Helper()
	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)
	apiServer := api.NewAPIServerWithConfig(eng, scheduler.NewWorkflowScheduler(eng), store, &api.APIServerConfig{MaxPaginationLimit: 100})
	manager := newServeWebhookManager(eng, store, log.New(os.Stderr, "[test] ", 0))
	apiServer.SetWebhookManager(manager)
	srv := httptest.NewServer(buildServeHandler(apiServer, am, webhooks.NewHandler(manager), nil))
	t.Cleanup(srv.Close)
	return srv
}

func webhookWorkflow(name, path, authentication string, creds map[string]interface{}) map[string]interface{} {
	node := map[string]interface{}{
		"id":          "wh",
		"name":        "Webhook",
		"type":        "n8n-nodes-base.webhook",
		"typeVersion": 2,
		"position":    []int{0, 0},
		"parameters": map[string]interface{}{
			"path":           path,
			"httpMethod":     "POST",
			"authentication": authentication,
		},
	}
	if creds != nil {
		node["credentials"] = creds
	}
	return map[string]interface{}{
		"name":        name,
		"nodes":       []interface{}{node},
		"connections": map[string]interface{}{},
	}
}

func TestServeWebhookTriggers(t *testing.T) {
	clearSecretEnv(t)
	c := testClient{t: t, url: webhookTestServer(t, nil, storage.NewMemoryStorage()).URL}

	status, body := c.do("POST", "/api/v1/workflows", webhookWorkflow("open hook", "orders", "none", nil), nil)
	require.Equal(t, http.StatusCreated, status, body)
	id := body["id"].(string)

	// Not active yet: no trigger.
	status, _ = c.do("POST", "/webhook/orders", map[string]string{"a": "b"}, nil)
	assert.Equal(t, http.StatusNotFound, status)

	status, _ = c.do("POST", "/api/v1/workflows/"+id+"/activate", nil, nil)
	require.Equal(t, http.StatusOK, status)
	status, body = c.do("POST", "/webhook/orders", map[string]string{"a": "b"}, nil)
	assert.Equal(t, http.StatusOK, status, body)

	status, _ = c.do("POST", "/api/v1/workflows/"+id+"/deactivate", nil, nil)
	require.Equal(t, http.StatusOK, status)
	status, _ = c.do("POST", "/webhook/orders", nil, nil)
	assert.Equal(t, http.StatusNotFound, status)
}

func TestServeWebhookTriggers_HeaderAuthCredential(t *testing.T) {
	clearSecretEnv(t)
	c := testClient{t: t, url: webhookTestServer(t, nil, storage.NewMemoryStorage()).URL}

	status, body := c.do("POST", "/api/v1/credentials", map[string]interface{}{
		"id": "cred-hook", "name": "Hook token", "type": "httpHeaderAuth",
		"data": map[string]string{"name": "X-Hook-Token", "value": "s3cret"},
	}, nil)
	require.Equal(t, http.StatusCreated, status, body)

	wf := webhookWorkflow("guarded hook", "guarded", "headerAuth", map[string]interface{}{
		"httpHeaderAuth": map[string]string{"id": "cred-hook", "name": "Hook token"},
	})
	status, body = c.do("POST", "/api/v1/workflows", wf, nil)
	require.Equal(t, http.StatusCreated, status, body)
	status, _ = c.do("POST", "/api/v1/workflows/"+body["id"].(string)+"/activate", nil, nil)
	require.Equal(t, http.StatusOK, status)

	status, _ = c.do("POST", "/webhook/guarded", nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status, "no header")
	status, _ = c.do("POST", "/webhook/guarded", nil, map[string]string{"X-Hook-Token": "wrong"})
	assert.Equal(t, http.StatusUnauthorized, status, "wrong header")
	status, _ = c.do("POST", "/webhook/guarded", nil, map[string]string{"X-Hook-Token": "s3cret"})
	assert.Equal(t, http.StatusOK, status, "right header")
}

// Webhook triggers are public (they check their own auth); the webhook
// management API still needs a token.
func TestServeWebhookTriggers_PublicWithAuthEnabled(t *testing.T) {
	clearSecretEnv(t)
	store := storage.NewMemoryStorage()
	require.NoError(t, store.SaveWorkflow(&model.Workflow{
		ID: "wf-active", Name: "active at start", Active: true,
		Nodes: []model.Node{{
			ID: "wh", Name: "Webhook", Type: "n8n-nodes-base.webhook",
			Parameters: map[string]interface{}{"path": "boot", "httpMethod": "POST"},
		}},
	}))
	// Activation is stored separately by some backends; make sure it is set.
	require.NoError(t, store.ActivateWorkflow("wf-active"))

	c := testClient{t: t, url: webhookTestServer(t, newTestAuthManager(), store).URL}

	status, body := c.do("POST", "/webhook/boot", nil, nil)
	assert.Equal(t, http.StatusOK, status, "a workflow active at start-up is served without an API token: %v", body)
	status, _ = c.do("GET", "/api/v1/webhooks", nil, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
}
