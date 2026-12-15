package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/neul-labs/m9m/internal/mcp"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/storage"
)

func newResourceServer(t *testing.T) *mcp.Server {
	t.Helper()
	store := storage.NewMemoryStorage()
	if err := store.SaveWorkflow(&model.Workflow{ID: "wf-1", Name: "Daily report", Nodes: []model.Node{{Name: "Start"}}}); err != nil {
		t.Fatal(err)
	}
	finished := time.Now()
	if err := store.SaveExecution(&model.WorkflowExecution{
		ID:         "exec-1",
		WorkflowID: "wf-1",
		Status:     "completed",
		Mode:       "manual",
		StartedAt:  finished.Add(-time.Second),
		FinishedAt: &finished,
		NodeData:   map[string][]model.DataItem{"Start": {{JSON: map[string]interface{}{"ok": true}}}},
	}); err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer()
	RegisterWorkflowResources(server, store)
	return server
}

func readResource(t *testing.T, server *mcp.Server, uri string) (map[string]interface{}, *mcp.Error) {
	t.Helper()
	params, _ := json.Marshal(mcp.ReadResourceParams{URI: uri})
	r := server.HandleRequest(context.Background(), &mcp.Request{JSONRPC: "2.0", ID: 1, Method: "resources/read", Params: params})
	if r.Error != nil {
		return nil, r.Error
	}
	contents := r.Result.(*mcp.ReadResourceResult).Contents
	if len(contents) != 1 || contents[0].URI != uri || contents[0].MimeType != "application/json" {
		t.Fatalf("unexpected contents for %s: %+v", uri, contents)
	}
	var body map[string]interface{}
	if err := json.Unmarshal([]byte(contents[0].Text), &body); err != nil {
		t.Fatalf("%s: invalid JSON: %v", uri, err)
	}
	return body, nil
}

func TestWorkflowResourcesRead(t *testing.T) {
	server := newResourceServer(t)

	for _, tc := range []struct {
		uri   string
		check func(map[string]interface{}) bool
	}{
		{"m9m://workflows", func(b map[string]interface{}) bool {
			wfs := b["workflows"].([]interface{})
			return b["total"].(float64) == 1 && wfs[0].(map[string]interface{})["id"] == "wf-1"
		}},
		{"m9m://workflows/wf-1", func(b map[string]interface{}) bool { return b["name"] == "Daily report" }},
		{"m9m://executions", func(b map[string]interface{}) bool {
			execs := b["executions"].([]interface{})
			return b["total"].(float64) == 1 && execs[0].(map[string]interface{})["id"] == "exec-1"
		}},
		{"m9m://executions/exec-1", func(b map[string]interface{}) bool { return b["status"] == "completed" }},
		{"m9m://executions/exec-1/logs", func(b map[string]interface{}) bool {
			return b["executionId"] == "exec-1" && b["level"] == "detailed" && len(b["logs"].([]interface{})) == 3
		}},
	} {
		t.Run(tc.uri, func(t *testing.T) {
			body, rpcErr := readResource(t, server, tc.uri)
			if rpcErr != nil {
				t.Fatalf("read failed: %+v", rpcErr)
			}
			if !tc.check(body) {
				t.Fatalf("unexpected body: %v", body)
			}
		})
	}
}

func TestWorkflowResourcesNotFound(t *testing.T) {
	server := newResourceServer(t)
	for _, uri := range []string{
		"m9m://workflows/missing",
		"m9m://executions/missing",
		"m9m://executions/missing/logs",
		"m9m://executions/exec-1/unknown",
	} {
		if _, rpcErr := readResource(t, server, uri); rpcErr == nil || rpcErr.Code != mcp.ErrCodeResourceNotFound {
			t.Errorf("%s: want resource-not-found, got %+v", uri, rpcErr)
		}
	}
}

func TestWorkflowResourcesListed(t *testing.T) {
	server := newResourceServer(t)

	r := server.HandleRequest(context.Background(), &mcp.Request{Method: "resources/list"})
	var uris []string
	for _, res := range r.Result.(mcp.ListResourcesResult).Resources {
		uris = append(uris, res.URI)
	}
	if len(uris) != 2 || uris[0] != "m9m://executions" || uris[1] != "m9m://workflows" {
		t.Fatalf("resources/list = %v", uris)
	}

	r = server.HandleRequest(context.Background(), &mcp.Request{Method: "resources/templates/list"})
	if got := len(r.Result.(mcp.ListResourceTemplatesResult).ResourceTemplates); got != 5 {
		t.Fatalf("want 5 templates, got %d", got)
	}
}
