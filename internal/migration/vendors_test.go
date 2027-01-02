package migration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/neul-labs/m9m/internal/mcp"
)

func TestVendors(t *testing.T) {
	for _, tc := range []struct {
		file, cases string
		sources     []string
	}{
		{"vendors", "cases", []string{"make", "power-automate", "logic-apps", "step-functions", "activepieces", "portable"}},
		{"node-red", "node-red-cases", []string{"node-red"}},
	} {
		rows, err := Analyze(fixture(t, tc.file))
		if err != nil || len(rows) != len(tc.sources) {
			t.Fatalf("%v %+v", err, rows)
		}
		var cases []Case
		if err := Decode(fixture(t, tc.cases), &cases); err != nil {
			t.Fatal(err)
		}
		for i, row := range rows {
			if row.Package == nil || row.Source != tc.sources[i] || row.Package.Workflow.Active {
				t.Fatalf("%+v", row)
			}
			check, err := row.Package.Verify(cases)
			if err != nil || check.Status != "verified" {
				t.Fatalf("%s %v %+v", row.Source, err, check)
			}
			raw, _ := json.Marshal(row.Package)
			if bytes.Contains(raw, []byte("example.invalid")) {
				t.Fatal("retained endpoint")
			}
		}
	}
}

func TestBlockedVendors(t *testing.T) {
	for _, tc := range []struct {
		file, old, new string
		index          int
	}{
		{"vendors", "{{1.name}}", "{{1.name + 3}}", 0},
		{"vendors", "@triggerBody()?['name']", "@parameters('sample')", 1},
		{"vendors", "\"statusCode\":200", "\"statusCode\":400", 2},
		{"vendors", "\"End\":true", "\"Next\":\"Map\"", 3},
		{"vendors", "send_request", "execute_code", 4},
		{"vendors", "\"path\":\"name\"", "\"path\":\"token\"", 5},
		{"node-red", "\"map\"]", "\"map\",\"end\"]", 0},
	} {
		raw := bytes.Replace(fixture(t, tc.file), []byte(tc.old), []byte(tc.new), 1)
		rows, err := Analyze(raw)
		if err != nil || rows[tc.index].Package != nil {
			t.Fatalf("%+v %v", tc, err)
		}
	}
}

func TestMCPScopes(t *testing.T) {
	for access, count := range map[string]int{"": 6, "unknown": 6, "read": 10, "stage": 12, "operate": 15} {
		server := mcp.NewServer()
		RegisterMCP(server, access, nil)
		list := server.HandleRequest(context.Background(), &mcp.Request{Method: "tools/list"}).Result.(mcp.ListToolsResult)
		if len(list.Tools) != count {
			t.Fatal(access, list)
		}
		for _, tool := range list.Tools {
			if tool.Name == "migration_accounts" {
				t.Fatal("account management must stay outside MCP")
			}
			if tool.Description == "" || tool.InputSchema["additionalProperties"] != false {
				t.Fatal(tool)
			}
		}
	}
	t.Setenv("M9M_MCP_ACCESS", "")
	var out bytes.Buffer
	data := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"migration_vendors","arguments":{}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"migration_scan","arguments":{"action":"promote","export":{}}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"migration_promote","arguments":{}}}`
	if err := serveMCP(context.Background(), strings.NewReader(data), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 || !strings.Contains(lines[0], "2025-06-18") || !strings.Contains(lines[1], "zapier") || !strings.Contains(lines[2], `"isError":true`) || !strings.Contains(lines[3], `"error"`) {
		t.Fatal(out.String())
	}
}

func TestOpenCodePath(t *testing.T) {
	dir := t.TempDir()
	name := "opencode-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	good := filepath.Join(dir, name)
	other := filepath.Join(dir, "other-"+name)
	for _, file := range []string{good, other} {
		if err := os.WriteFile(file, []byte("test fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if path, err := openCodePath(good); err != nil || path != good {
		t.Fatalf("expected absolute CLI path: %v", err)
	}
	for _, path := range []string{"", name, other, good + " acp", good + ".cmd", filepath.Join(dir, "missing", name)} {
		if _, err := openCodePath(path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}

func TestOneShotApproval(t *testing.T) {
	t.Setenv("M9M_PLATFORM_URL", "http://127.0.0.1:8787")
	events := make(chan object, 4)
	a := approvals{waiting: map[string]chan bool{}, emit: func(msg object) { events <- msg }}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	a.turn(true)
	result := make(chan error, 1)
	go func() { result <- a.ask(ctx, "promote", object{}) }()
	id := text((<-events)["id"])
	a.answer(id, true)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	go func() { result <- a.ask(ctx, "pause", object{}) }()
	<-events
	a.answer(id, true)
	a.turn(false)
	if err := <-result; err == nil {
		t.Fatal("approval reused")
	}
}
