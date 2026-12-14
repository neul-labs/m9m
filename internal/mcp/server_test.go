package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestHandleRequest(t *testing.T) {
	s := NewServer(WithName("fixture"), WithVersion("2.3.4"))
	s.RegisterTool("echo", func(_ context.Context, args map[string]interface{}) (*CallToolResult, error) {
		return &CallToolResult{Content: []ContentBlock{TextContent(args["message"].(string))}}, nil
	})
	s.RegisterResource("m9m://runs/", func(_ context.Context, uri string) (*ReadResourceResult, error) {
		return &ReadResourceResult{Contents: []ResourceContent{{URI: uri, Text: "ready"}}}, nil
	})
	for _, tc := range []struct {
		name, method, params string
		want                 interface{}
		code                 int
	}{
		{"ping", "ping", "", map[string]interface{}{}, 0},
		{"call", "tools/call", `{"name":"echo","arguments":{"message":"hello"}}`, &CallToolResult{Content: []ContentBlock{TextContent("hello")}}, 0},
		{"unknown tool", "tools/call", `{"name":"absent"}`, nil, -32601},
		{"unknown method", "absent", "", nil, -32601},
		{"invalid arguments", "tools/call", `{"name":"echo","arguments":42}`, nil, -32602},
		{"read", "resources/read", `{"uri":"m9m://runs/42"}`, &ReadResourceResult{Contents: []ResourceContent{{URI: "m9m://runs/42", Text: "ready"}}}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := s.HandleRequest(context.Background(), &Request{JSONRPC: "2.0", ID: "request", Method: tc.method, Params: json.RawMessage(tc.params)})
			if r == nil || r.ID != "request" || r.JSONRPC != "2.0" {
				t.Fatalf("unexpected response: %+v", r)
			}
			if tc.code != 0 {
				if r.Error == nil || r.Error.Code != tc.code || r.Result != nil {
					t.Fatalf("want error %d, got %+v", tc.code, r)
				}
			} else if r.Error != nil || !reflect.DeepEqual(r.Result, tc.want) {
				t.Fatalf("want %+v, got %+v", tc.want, r)
			}
		})
	}
	t.Run("initialize", func(t *testing.T) {
		r := s.HandleRequest(context.Background(), &Request{Method: "initialize"})
		info := r.Result.(InitializeResult).ServerInfo
		if info.Name != "fixture" || info.Version != "2.3.4" {
			t.Fatalf("unexpected identity: %+v", info)
		}
	})
	t.Run("list", func(t *testing.T) {
		r := s.HandleRequest(context.Background(), &Request{Method: "tools/list"})
		tools := r.Result.(ListToolsResult).Tools
		if len(tools) != 1 || tools[0].Name != "echo" {
			t.Fatalf("unexpected tools: %+v", tools)
		}
	})
}

func TestMatchResourcePattern(t *testing.T) {
	// Current matching uses literal prefixes, without path boundaries or template expansion.
	for _, tc := range []struct {
		pattern, uri string
		want         bool
	}{
		{"m9m://runs", "m9m://runs", true},
		{"m9m://runs", "m9m://runs/42", true},
		{"m9m://runs", "m9m://runs-extra", true},
		{"m9m://runs/{id}", "m9m://runs/42", false},
		{"m9m://runs", "m9m://run", false},
		{"m9m://runs", "m9m://jobs", false},
	} {
		if got := matchResourcePattern(tc.pattern, tc.uri); got != tc.want {
			t.Errorf("matchResourcePattern(%q, %q) = %v, want %v", tc.pattern, tc.uri, got, tc.want)
		}
	}
}
