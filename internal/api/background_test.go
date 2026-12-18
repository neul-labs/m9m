package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/auth"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes"
	"github.com/neul-labs/m9m/internal/queue"
	"github.com/neul-labs/m9m/internal/runs"
	"github.com/neul-labs/m9m/internal/scheduler"
	"github.com/neul-labs/m9m/internal/storage"
)

func webhookWorkflow(name, path string) map[string]interface{} {
	return map[string]interface{}{
		"name": name,
		"nodes": []interface{}{
			map[string]interface{}{"id": "1", "name": "Webhook", "type": "n8n-nodes-base.webhook", "typeVersion": 2,
				"position": []int{0, 0}, "webhookId": "wh-" + name,
				"parameters": map[string]interface{}{"path": path, "httpMethod": "POST", "responseMode": "lastNode"}},
			map[string]interface{}{"id": "2", "name": "NoOp", "type": "n8n-nodes-base.noOp", "typeVersion": 1,
				"position": []int{200, 0}, "parameters": map[string]interface{}{}},
		},
		"connections": map[string]interface{}{
			"Webhook": map[string]interface{}{"main": [][]map[string]interface{}{{{"node": "NoOp", "type": "main", "index": 0}}}},
		},
	}
}

func idOf(t *testing.T, body []byte) string {
	t.Helper()
	var v struct{ ID string }
	require.NoError(t, json.Unmarshal(body, &v), string(body))
	require.NotEmpty(t, v.ID, string(body))
	return v.ID
}

// TestBackgroundTenantIsolation drives webhooks, activation, schedules, async
// jobs, the DLQ and executions for two OIDC tenants through the real router.
func TestBackgroundTenantIsolation(t *testing.T) {
	idp := newOIDCFixture(t)
	verifier, err := auth.NewOIDCVerifier(auth.OIDCConfig{Issuer: idp.issuer})
	require.NoError(t, err)

	store := storage.NewMemoryStorage()
	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)
	sched := scheduler.NewWorkflowScheduler(eng)
	require.NoError(t, sched.Start())
	t.Cleanup(func() { _ = sched.Stop() })
	jq := queue.NewMemoryJobQueue(100)
	pool := queue.NewWorkerPool(jq, eng, 2)
	pool.Start()
	t.Cleanup(pool.Stop)

	apiServer := NewAPIServer(eng, sched, store)
	apiServer.SetJobQueue(jq)
	stop := apiServer.EnableBackground(context.Background(), BackgroundOptions{Pool: pool})
	t.Cleanup(stop)
	srv := httptest.NewServer(NewHandler(apiServer, nil, AuthOptions{OIDC: verifier}))
	t.Cleanup(srv.Close)

	a := apiClient{t, srv.URL, idp.token(t, "usr_a", "org_a", "admin")}
	b := apiClient{t, srv.URL, idp.token(t, "usr_b", "org_b", "member")}

	// --- Webhooks and activation.
	code, body := a.do("POST", "/api/v1/workflows", webhookWorkflow("a-hook", "shared-path"))
	require.Equal(t, http.StatusCreated, code, string(body))
	aWF := idOf(t, body)
	code, body = a.do("POST", "/api/v1/workflows/"+aWF+"/activate", nil)
	require.Equal(t, http.StatusOK, code, string(body))

	resp, err := http.Post(srv.URL+"/webhook/shared-path", "application/json", strings.NewReader(`{"name":"alice"}`))
	require.NoError(t, err)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode, string(raw))
	assert.Contains(t, string(raw), "alice")

	// B cannot take A's path: activation fails and B's workflow stays inactive.
	code, body = b.do("POST", "/api/v1/workflows", webhookWorkflow("b-hook", "shared-path"))
	require.Equal(t, http.StatusCreated, code, string(body))
	bHookWF := idOf(t, body)
	code, _ = b.do("POST", "/api/v1/workflows/"+bHookWF+"/activate", nil)
	assert.Equal(t, http.StatusConflict, code)
	code, body = b.do("GET", "/api/v1/workflows/"+bHookWF, nil)
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, string(body), `"active":false`)

	// Webhook management is tenant-scoped.
	code, body = a.do("GET", "/api/v1/webhooks", nil)
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, string(body), "/shared-path")
	code, body = b.do("GET", "/api/v1/webhooks", nil)
	require.Equal(t, http.StatusOK, code)
	assert.NotContains(t, string(body), "shared-path")

	// The webhook run is A's execution, invisible to B.
	require.Eventually(t, func() bool {
		_, body := a.do("GET", "/api/v1/executions?workflowId="+aWF, nil)
		return strings.Contains(string(body), `"mode":"webhook"`)
	}, 5*time.Second, 20*time.Millisecond)
	_, body = b.do("GET", "/api/v1/executions", nil)
	assert.NotContains(t, string(body), aWF)

	// Deactivating removes the webhook.
	code, _ = a.do("POST", "/api/v1/workflows/"+aWF+"/deactivate", nil)
	require.Equal(t, http.StatusOK, code)
	resp, err = http.Post(srv.URL+"/webhook/shared-path", "application/json", strings.NewReader(`{}`))
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// --- Schedules.
	code, body = a.do("POST", "/api/v1/schedules", map[string]interface{}{"workflowId": aWF, "cronExpression": "0 0 1 1 *", "enabled": true})
	require.Equal(t, http.StatusCreated, code, string(body))
	schedID := idOf(t, body)
	_, body = b.do("GET", "/api/v1/schedules", nil)
	assert.NotContains(t, string(body), schedID)
	code, _ = b.do("GET", "/api/v1/schedules/"+schedID, nil)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = b.do("DELETE", "/api/v1/schedules/"+schedID, nil)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = b.do("POST", "/api/v1/schedules", map[string]interface{}{"workflowId": aWF, "cronExpression": "0 0 1 1 *"})
	assert.Equal(t, http.StatusNotFound, code, "B must not schedule A's workflow")
	_, body = a.do("GET", "/api/v1/schedules", nil)
	assert.Contains(t, string(body), schedID)

	// Activating a Schedule Trigger workflow creates a tenant schedule.
	code, body = b.do("POST", "/api/v1/workflows", map[string]interface{}{
		"name": "b-cron", "active": false,
		"nodes": []interface{}{map[string]interface{}{"id": "1", "name": "Schedule Trigger", "type": "n8n-nodes-base.scheduleTrigger",
			"typeVersion": 1.2, "position": []int{0, 0},
			"parameters": map[string]interface{}{"rule": map[string]interface{}{"interval": []interface{}{map[string]interface{}{"field": "hours", "hoursInterval": 6}}}}}},
		"connections": map[string]interface{}{},
	})
	require.Equal(t, http.StatusCreated, code, string(body))
	bCron := idOf(t, body)
	code, body = b.do("POST", "/api/v1/workflows/"+bCron+"/activate", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	_, body = b.do("GET", "/api/v1/schedules", nil)
	assert.Contains(t, string(body), `"triggerNode":"Schedule Trigger"`)
	_, body = a.do("GET", "/api/v1/schedules", nil)
	assert.NotContains(t, string(body), "Schedule Trigger")

	// --- Async jobs.
	code, body = b.do("POST", "/api/v1/workflows/"+bHookWF+"/execute-async", map[string]interface{}{"inputData": []interface{}{map[string]interface{}{"json": map[string]interface{}{"x": 1}}}})
	require.Equal(t, http.StatusAccepted, code, string(body))
	var job struct{ JobID string }
	require.NoError(t, json.Unmarshal(body, &job))
	code, _ = b.do("GET", "/api/v1/jobs/"+job.JobID, nil)
	assert.Equal(t, http.StatusOK, code)
	code, _ = a.do("GET", "/api/v1/jobs/"+job.JobID, nil)
	assert.Equal(t, http.StatusNotFound, code)
	_, body = a.do("GET", "/api/v1/jobs", nil)
	assert.NotContains(t, string(body), job.JobID)
	require.Eventually(t, func() bool {
		_, body := b.do("GET", "/api/v1/executions?workflowId="+bHookWF, nil)
		return strings.Contains(string(body), `"mode":"async"`)
	}, 5*time.Second, 20*time.Millisecond)

	// --- DLQ: a job that keeps failing lands in B's dead-letter queue only.
	code, body = b.do("POST", "/api/v1/workflows", map[string]interface{}{
		"name": "b-broken",
		"nodes": []interface{}{map[string]interface{}{"id": "1", "name": "Broken", "type": "n8n-nodes-base.doesNotExist",
			"typeVersion": 1, "position": []int{0, 0}, "parameters": map[string]interface{}{}}},
		"connections": map[string]interface{}{},
	})
	require.Equal(t, http.StatusCreated, code, string(body))
	broken := idOf(t, body)
	code, _ = b.do("POST", "/api/v1/workflows/"+broken+"/execute-async", nil)
	require.Equal(t, http.StatusAccepted, code)
	require.Eventually(t, func() bool {
		_, body := b.do("GET", "/api/v1/dlq", nil)
		return strings.Contains(string(body), broken)
	}, 10*time.Second, 50*time.Millisecond)
	_, body = a.do("GET", "/api/v1/dlq", nil)
	assert.NotContains(t, string(body), broken)
	_, body = b.do("GET", "/api/v1/dlq", nil)
	var dl struct {
		Data []struct{ ID string }
	}
	require.NoError(t, json.Unmarshal(body, &dl))
	require.NotEmpty(t, dl.Data)
	code, _ = a.do("POST", "/api/v1/dlq/"+dl.Data[0].ID+"/discard", nil)
	assert.Equal(t, http.StatusNotFound, code)
	code, _ = b.do("POST", "/api/v1/dlq/"+dl.Data[0].ID+"/discard", nil)
	assert.Equal(t, http.StatusOK, code)
}

// TestPushIsTenantScoped checks that execution updates only reach push
// clients of the execution's tenant.
func TestPushIsTenantScoped(t *testing.T) {
	idp := newOIDCFixture(t)
	verifier, err := auth.NewOIDCVerifier(auth.OIDCConfig{Issuer: idp.issuer})
	require.NoError(t, err)
	apiServer := NewAPIServer(nil, nil, storage.NewMemoryStorage())
	srv := httptest.NewServer(NewHandler(apiServer, nil, AuthOptions{OIDC: verifier}))
	t.Cleanup(srv.Close)
	stop := apiServer.ObserveRuns()
	t.Cleanup(stop)

	dial := func(org string) *websocket.Conn {
		h := http.Header{"Authorization": {"Bearer " + idp.token(t, "u_"+org, org, "member")}}
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/push", h)
		require.NoError(t, err)
		var hello map[string]interface{}
		require.NoError(t, c.ReadJSON(&hello))
		return c
	}
	ca, cb := dial("org_a"), dial("org_b")
	defer ca.Close()
	defer cb.Close()

	runs.Notify("org_a", &model.WorkflowExecution{ID: "exec_for_a", WorkspaceID: "org_a"})
	var msg map[string]interface{}
	require.NoError(t, ca.ReadJSON(&msg))
	assert.Contains(t, fmt.Sprint(msg["data"]), "exec_for_a")
	_ = cb.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	assert.Error(t, cb.ReadJSON(&msg), "org_b must not receive org_a's update")
}
