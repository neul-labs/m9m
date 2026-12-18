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
	s.RegisterResource("m9m://runs/{id}", func(_ context.Context, uri string) (*ReadResourceResult, error) {
		return &ReadResourceResult{Contents: []ResourceContent{{URI: uri, Text: "ready"}}}, nil
	})
	for _, tc := range []struct {
		name, method, params string
		want                 interface{}
		code                 int
	}{
		{"ping", "ping", "", map[string]interface{}{}, 0},
		{"call", "tools/call", `{"name":"echo","arguments":{"message":"hello"}}`, &CallToolResult{Content: []ContentBlock{TextContent("hello")}}, 0},
		{"unknown tool", "tools/call", `{"name":"absent"}`, nil, -32602},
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
	// Segments match one for one; {var} matches exactly one non-empty segment.
	for _, tc := range []struct {
		pattern, uri string
		want         bool
	}{
		{"m9m://runs", "m9m://runs", true},
		{"m9m://runs", "m9m://runs/", true},
		{"m9m://runs", "m9m://runs/42", false},
		{"m9m://runs", "m9m://runs-extra", false},
		{"m9m://runs/{id}", "m9m://runs/42", true},
		{"m9m://runs/{id}", "m9m://runs/", false},
		{"m9m://runs/{id}", "m9m://runs/42/logs", false},
		{"m9m://runs/{id}/logs", "m9m://runs/42/logs", true},
		{"m9m://runs", "m9m://run", false},
		{"m9m://runs", "m9m://jobs", false},
	} {
		if got := matchResourcePattern(tc.pattern, tc.uri); got != tc.want {
			t.Errorf("matchResourcePattern(%q, %q) = %v, want %v", tc.pattern, tc.uri, got, tc.want)
		}
	}
}

func TestMatchResourceTemplateVars(t *testing.T) {
	vars, ok := MatchResourceTemplate("m9m://executions/{id}/logs", "m9m://executions/exec-1/logs")
	if !ok || !reflect.DeepEqual(vars, map[string]string{"id": "exec-1"}) {
		t.Fatalf("got %v, %v", vars, ok)
	}
}

func TestReadResourcePrefersMostSpecificPattern(t *testing.T) {
	s := NewServer()
	handler := func(name string) ResourceHandler {
		return func(_ context.Context, uri string) (*ReadResourceResult, error) {
			return &ReadResourceResult{Contents: []ResourceContent{{URI: uri, Text: name}}}, nil
		}
	}
	s.RegisterResource("m9m://workflows/{id}", handler("template"))
	s.RegisterResource("m9m://workflows/{a}", handler("other-template"))
	s.RegisterResource("m9m://workflows/active", handler("literal"))

	read := func(uri string) string {
		r := s.HandleRequest(context.Background(), &Request{Method: "resources/read", Params: json.RawMessage(`{"uri":"` + uri + `"}`)})
		if r.Error != nil {
			t.Fatalf("read %s: %+v", uri, r.Error)
		}
		return r.Result.(*ReadResourceResult).Contents[0].Text
	}
	// Run several times: map iteration order must not change the answer.
	for i := 0; i < 20; i++ {
		if got := read("m9m://workflows/active"); got != "literal" {
			t.Fatalf("literal pattern should win, got %q", got)
		}
		if got := read("m9m://workflows/wf-1"); got != "other-template" {
			t.Fatalf("equally specific templates should resolve by pattern order, got %q", got)
		}
	}
}

func TestResourceListsFollowRegisteredTemplates(t *testing.T) {
	s := NewServer()
	noop := func(_ context.Context, uri string) (*ReadResourceResult, error) {
		return nil, ErrResourceNotFound
	}
	s.RegisterResourceTemplate(ResourceTemplate{URITemplate: "m9m://workflows/{id}", Name: "Workflow"}, noop)
	s.RegisterResourceTemplate(ResourceTemplate{URITemplate: "m9m://workflows", Name: "Workflows"}, noop)

	r := s.HandleRequest(context.Background(), &Request{Method: "resources/list"})
	resources := r.Result.(ListResourcesResult).Resources
	if want := []Resource{{URI: "m9m://workflows", Name: "Workflows"}}; !reflect.DeepEqual(resources, want) {
		t.Fatalf("resources/list = %+v, want %+v", resources, want)
	}

	r = s.HandleRequest(context.Background(), &Request{Method: "resources/templates/list"})
	templates := r.Result.(ListResourceTemplatesResult).ResourceTemplates
	if len(templates) != 2 || templates[0].URITemplate != "m9m://workflows" || templates[1].URITemplate != "m9m://workflows/{id}" {
		t.Fatalf("resources/templates/list = %+v", templates)
	}

	r = s.HandleRequest(context.Background(), &Request{Method: "resources/read", Params: json.RawMessage(`{"uri":"m9m://workflows/missing"}`)})
	if r.Error == nil || r.Error.Code != ErrCodeResourceNotFound {
		t.Fatalf("want resource-not-found error, got %+v", r)
	}
}
