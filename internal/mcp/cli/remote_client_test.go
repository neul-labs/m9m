package cli

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/neul-labs/m9m/internal/api"
	"github.com/neul-labs/m9m/internal/engine"
	"github.com/neul-labs/m9m/internal/mcp"
	"github.com/neul-labs/m9m/internal/nodes"
	"github.com/neul-labs/m9m/internal/storage"
)

// TestRemoteBackendAgainstRealAPI drives the MCP tools through
// RemoteClient against the real REST router (no auth), checking the routes
// it calls exist and round-trip.
func TestRemoteBackendAgainstRealAPI(t *testing.T) {
	home := isolate(t)
	store, err := storage.NewSQLiteStorage(filepath.Join(home, "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	eng := engine.NewWorkflowEngine()
	nodes.RegisterAll(eng)
	srv := httptest.NewServer(api.NewHandler(api.NewAPIServer(eng, nil, store), nil, api.AuthOptions{}))
	defer srv.Close()

	inst, err := Build(context.Background(), Options{APIURL: srv.URL, Tools: "all", Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()

	call := func(name string, args map[string]interface{}) map[string]interface{} {
		t.Helper()
		params, _ := json.Marshal(map[string]interface{}{"name": name, "arguments": args})
		resp := inst.Server.HandleRequest(context.Background(), &mcp.Request{JSONRPC: "2.0", ID: 1, Method: "tools/call", Params: params})
		if resp.Error != nil {
			t.Fatalf("%s: %+v", name, resp.Error)
		}
		res := resp.Result.(*mcp.CallToolResult)
		if res.IsError {
			t.Fatalf("%s: %s", name, res.Content[0].Text)
		}
		return res.StructuredContent.(map[string]interface{})
	}

	created := call("workflow_create", map[string]interface{}{
		"name": "remote",
		"nodes": []interface{}{
			map[string]interface{}{"name": "Start", "type": "n8n-nodes-base.start", "parameters": map[string]interface{}{}},
			map[string]interface{}{"name": "Set", "type": "n8n-nodes-base.set", "parameters": map[string]interface{}{
				"assignments": []interface{}{map[string]interface{}{"name": "x", "value": "y"}}}},
		},
		"connections": map[string]interface{}{"Start": map[string]interface{}{"main": []interface{}{[]interface{}{
			map[string]interface{}{"node": "Set", "type": "main", "index": 0}}}}},
	})
	id := created["workflow"].(map[string]interface{})["id"].(string)
	if got := call("workflow_get", map[string]interface{}{"id": id}); got["name"] != "remote" && got["workflow"] == nil {
		t.Fatalf("workflow_get: %v", got)
	}
	if run := call("execution_run", map[string]interface{}{"workflowId": id}); run["status"] != "completed" {
		t.Fatalf("execution_run: %v", run)
	}
	if list := call("execution_list", map[string]interface{}{}); list["total"] == float64(0) {
		t.Fatalf("execution_list empty: %v", list)
	}
	if nodes := call("node_search", map[string]interface{}{"query": "http"}); nodes["count"] == float64(0) {
		t.Fatalf("node_search over REST found nothing: %v", nodes)
	}
	call("workflow_delete", map[string]interface{}{"id": id})
}
