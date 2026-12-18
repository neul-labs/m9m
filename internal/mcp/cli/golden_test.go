package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/neul-labs/m9m/internal/mcp"
	"github.com/neul-labs/m9m/internal/mcp/tools"
)

var update = flag.Bool("update", false, "rewrite golden transcripts")

// isolate points HOME and the Neul config at a temp dir so tests never
// read or write the developer's real ~/.m9m or ~/.config/neul.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for _, k := range []string{"M9M_PROFILE", "NEUL_PROFILE", "M9M_API_URL", "M9M_API_KEY", "M9M_DB_POSTGRES_URL", "OTEL_EXPORTER_OTLP_ENDPOINT", "M9M_DATA_DIR", "M9M_LMSTORE_URL"} {
		t.Setenv(k, "")
	}
	t.Setenv("M9M_SOCKET", filepath.Join(home, "no-daemon.sock"))
	return home
}

func newTestInstance(t *testing.T, toolSpec string) *Instance {
	t.Helper()
	home := isolate(t)
	inst, err := Build(context.Background(), Options{
		Tools:   toolSpec,
		DataDir: filepath.Join(home, "data"),
		Version: "test",
		Logger:  log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inst.Close)
	return inst
}

var (
	uuidRe  = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	timeRe  = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)
	durRe   = regexp.MustCompile(`"(duration|durationMs|executionTime|elapsed|elapsedMs|totalDuration|avgDuration)":\s*[0-9.e+-]+`)
	tmpRe   = regexp.MustCompile(`"backend":\s*"[^"]*"`)
	execRe  = regexp.MustCompile(`exec_[0-9a-zA-Z_]+`)
	goDurRe = regexp.MustCompile(`\b\d+(\.\d+)?(ns|µs|ms|s|m)\b`)
	pathRe  = regexp.MustCompile(`local:/[^"\\ ]*`)
)

func normalize(s string) string {
	s = uuidRe.ReplaceAllString(s, "<uuid>")
	s = timeRe.ReplaceAllString(s, "<time>")
	s = durRe.ReplaceAllString(s, `"$1": <n>`)
	s = tmpRe.ReplaceAllString(s, `"backend": "<backend>"`)
	s = execRe.ReplaceAllString(s, "<exec>")
	s = goDurRe.ReplaceAllString(s, "<dur>")
	s = pathRe.ReplaceAllString(s, "local:<path>")
	return s
}

// step is one JSON-RPC request; capture names a value to pull from the
// result (structuredContent path) for later {{name}} substitution.
type step struct {
	req     string
	capture map[string]string
}

func structuredPath(result interface{}, path string) string {
	cur := result
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]interface{})
		if !ok {
			return ""
		}
		cur = m[p]
	}
	if s, ok := cur.(string); ok {
		return s
	}
	return ""
}

// runTranscript sends each request through the server and returns a
// normalized transcript of request/response pairs.
func runTranscript(t *testing.T, server *mcp.Server, steps []step) string {
	t.Helper()
	vars := map[string]string{}
	var out bytes.Buffer
	for _, st := range steps {
		reqText := st.req
		for k, v := range vars {
			reqText = strings.ReplaceAll(reqText, "{{"+k+"}}", v)
		}
		var req mcp.Request
		if err := json.Unmarshal([]byte(reqText), &req); err != nil {
			t.Fatalf("bad request %s: %v", reqText, err)
		}
		resp := server.HandleRequest(context.Background(), &req)
		out.WriteString("--> " + st.req + "\n")
		if resp == nil {
			out.WriteString("<-- (no response)\n\n")
			continue
		}
		data, _ := json.MarshalIndent(resp, "", "  ")
		var generic map[string]interface{}
		_ = json.Unmarshal(data, &generic)
		for name, path := range st.capture {
			vars[name] = structuredPath(generic["result"], path)
			if vars[name] == "" {
				t.Fatalf("could not capture %s from %s", path, data)
			}
		}
		out.WriteString("<-- " + normalize(string(data)) + "\n\n")
	}
	return out.String()
}

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden file (run go test -update): %v", err)
	}
	if string(want) != got {
		t.Errorf("transcript %s differs from golden; run `go test ./internal/mcp/cli -update` and review the diff.\n--- got ---\n%s", name, got)
	}
}

func TestGoldenLifecycle(t *testing.T) {
	inst := newTestInstance(t, "default")
	export, err := os.ReadFile("testdata/n8n-export.json")
	if err != nil {
		t.Fatal(err)
	}
	exportArg, _ := json.Marshal(string(export))

	steps := []step{
		{req: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"golden","version":"1"}}}`},
		{req: `{"jsonrpc":"2.0","method":"notifications/initialized"}`},
		{req: `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`},
		{req: `{"jsonrpc":"2.0","id":3,"method":"prompts/list"}`},
		{req: `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"workflow_validate","arguments":{"workflow":{"name":"hello","nodes":[{"name":"Start","type":"n8n-nodes-base.start","typeVersion":1,"position":[0,0],"parameters":{}},{"name":"Set","type":"n8n-nodes-base.set","typeVersion":1,"position":[200,0],"parameters":{"assignments":{"assignments":[{"name":"greeting","value":"hello","type":"string"}]}}}],"connections":{"Start":{"main":[[{"node":"Set","type":"main","index":0}]]}}}}}}`},
		{req: `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"workflow_create","arguments":{"name":"hello","nodes":[{"name":"Start","type":"n8n-nodes-base.start","typeVersion":1,"position":[0,0],"parameters":{}},{"name":"Set","type":"n8n-nodes-base.set","typeVersion":1,"position":[200,0],"parameters":{"assignments":{"assignments":[{"name":"greeting","value":"hello","type":"string"}]}}}],"connections":{"Start":{"main":[[{"node":"Set","type":"main","index":0}]]}}}}}`,
			capture: map[string]string{"wf": "structuredContent.workflow.id"}},
		{req: `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"execution_run","arguments":{"workflowId":"{{wf}}"}}}`},
		{req: `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"workflow_list","arguments":{}}}`},
		{req: `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"workflow_import","arguments":{"workflow":` + string(exportArg) + `,"dryRun":true}}}`},
		{req: `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"node_types_list","arguments":{"category":"flow"}}}`},
		{req: `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"auth_status","arguments":{}}}`},
		{req: `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"no_such_tool","arguments":{}}}`},
		{req: `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"workflow_get","arguments":{"id":"missing"}}}`},
	}
	checkGolden(t, "lifecycle", runTranscript(t, inst.Server, steps))
}

func TestDefaultToolSetMatchesContract(t *testing.T) {
	inst := newTestInstance(t, "default")
	names := inst.Server.ToolNames()
	if len(names) > 25 {
		t.Fatalf("default tool set has %d tools; contract allows at most 25", len(names))
	}
	for _, required := range []string{"auth_status", "workflow_import", "workflow_create", "execution_run"} {
		found := false
		for _, n := range names {
			found = found || n == required
		}
		if !found {
			t.Errorf("default tool set lacks %s", required)
		}
	}
}

func TestAllToolsHaveCatalogEntries(t *testing.T) {
	inst := newTestInstance(t, "all")
	resp := inst.Server.HandleRequest(context.Background(), &mcp.Request{JSONRPC: "2.0", ID: 1, Method: "tools/list"})
	defs := resp.Result.(mcp.ListToolsResult).Tools
	if len(defs) < 37 {
		t.Fatalf("--tools all exposes %d tools, want >= 37", len(defs))
	}
	nameRe := regexp.MustCompile(`^[a-z]+(_[a-z0-9]+)+$`)
	for _, d := range defs {
		if !nameRe.MatchString(d.Name) {
			t.Errorf("tool %q is not <noun>_<verb> snake_case", d.Name)
		}
		if d.Annotations == nil || d.Annotations.Title == "" || d.Annotations.Title == d.Name {
			t.Errorf("tool %s has no catalog entry", d.Name)
		}
		if d.Annotations != nil && d.Annotations.ReadOnlyHint && d.Annotations.DestructiveHint {
			t.Errorf("tool %s is both read-only and destructive", d.Name)
		}
		if d.OutputSchema == nil {
			t.Errorf("tool %s has no outputSchema", d.Name)
		}
		for _, verb := range []string{"_delete", "_cancel", "_deactivate"} {
			if strings.HasSuffix(d.Name, verb) && !d.Annotations.DestructiveHint {
				t.Errorf("tool %s must set destructiveHint", d.Name)
			}
		}
	}
}

func TestReadOnlyHidesWriters(t *testing.T) {
	isolate(t)
	inst, err := Build(context.Background(), Options{Tools: "all", ReadOnly: true, DataDir: t.TempDir(), Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	for _, n := range inst.Server.ToolNames() {
		if !tools.MetaFor(n).ReadOnly {
			t.Errorf("--read-only exposed %s", n)
		}
	}
}

func TestToolListSelection(t *testing.T) {
	inst := newTestInstance(t, "workflow_list,debug_execution_logs")
	got := strings.Join(inst.Server.ToolNames(), ",")
	if got != "execution_logs_get,workflow_list" {
		t.Fatalf("selection = %s", got)
	}
}

func TestStdioRoundTrip(t *testing.T) {
	home := isolate(t)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}` + "\n" +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n")
	var out bytes.Buffer
	err := Run(context.Background(), Options{DataDir: filepath.Join(home, "d"), Logger: log.New(io.Discard, "", 0)}, in, &out)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 responses (notification gets none), got %d: %s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2024-11-05"`) {
		t.Errorf("older client version not negotiated: %s", lines[0])
	}
	if _, err := os.Stat(filepath.Join(home, "d", "m9m.db")); err != nil {
		t.Errorf("database not created in data dir: %v", err)
	}
}
