package lmstore

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestScopeQuery(t *testing.T) {
	cases := []struct {
		name, in, project string
		limit             int
		want              string
	}{
		{
			name: "spans no args",
			in:   `from spans | where span.name matches "^chat"`,
			want: `from spans() | where span.service = "m9m" | where span.name matches "^chat"`,
		},
		{
			name:    "spans with org",
			in:      `from spans() | limit 5`,
			project: "acme",
			want:    `from spans(project = "acme") | where span.service = "m9m" | limit 5`,
		},
		{
			name:    "same project allowed",
			in:      `FROM spans(project = "acme")`,
			project: "acme",
			want:    `from spans(project = "acme") | where span.service = "m9m"`,
		},
		{
			name: "local keeps user project",
			in:   `from spans(project='m9m')`,
			want: `from spans(project = "m9m") | where span.service = "m9m"`,
		},
		{
			name:  "traces rewritten via toTraces with limit",
			in:    "let bad = span(span.status matches \"^error\");\nfrom traces() | where exists bad # from here",
			limit: 20,
			want:  "let bad = span(span.status matches \"^error\");\nfrom spans() | where span.service = \"m9m\" | toTraces | where exists bad # from here\n| limit 20",
		},
		{
			name: "from inside strings and attribute paths ignored",
			in:   `from spans() | where span.attributes.from = "select from x" and span.name != 'from'`,
			want: `from spans() | where span.service = "m9m" | where span.attributes.from = "select from x" and span.name != 'from'`,
		},
		{
			name:    "org is quoted",
			in:      `from spans()`,
			project: `a"b\c`,
			want:    `from spans(project = "a\"b\\c") | where span.service = "m9m"`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ScopeQuery(c.in, "m9m", c.project, c.limit)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

func TestScopeQueryRejects(t *testing.T) {
	for name, in := range map[string]string{
		"empty":          "  ",
		"sql":            "SELECT * FROM spans",
		"diff":           `diff (from spans()) vs (from spans())`,
		"no source":      `where span.name = "x"`,
		"events":         `from events()`,
		"other project":  `from spans(project = "other")`,
		"two froms":      `from spans() | where x in (from spans())`,
		"unterminated":   `from spans() | where span.name = "x`,
		"unknown arg":    `from spans(service = "x")`,
		"unclosed paren": `from spans(project = "acme"`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ScopeQuery(in, "m9m", "acme", 0)
			if !errors.Is(err, ErrUnscopable) {
				t.Fatalf("err = %v, want ErrUnscopable", err)
			}
		})
	}
}

func TestClientQuery(t *testing.T) {
	var gotBody map[string]any
	var gotAuth, gotProject, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotProject = r.Method+" "+r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("x-lmql-project")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"rows":[{"span.name":"chat gpt-4o"}],"stats":{"rows_returned":1,"segments_scanned":2,"execution_time_ms":3}}`))
	}))
	defer srv.Close()

	c := New(srv.URL+"/", "key-123", WithOrg("acme"))
	res, err := c.QueryLimit(context.Background(), `from spans()`, 10)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "POST /query" || gotAuth != "Bearer key-123" || gotProject != "acme" {
		t.Fatalf("request = %q auth=%q project=%q", gotPath, gotAuth, gotProject)
	}
	if gotBody["project"] != "acme" || gotBody["timeout_ms"].(float64) != 30000 {
		t.Fatalf("body = %v", gotBody)
	}
	q, _ := gotBody["query"].(string)
	if !strings.Contains(q, `where span.service = "m9m"`) || !strings.Contains(q, `project = "acme"`) || !strings.HasSuffix(q, "| limit 10") {
		t.Fatalf("query not scoped: %s", q)
	}
	if len(res.Rows) != 1 || res.Stats.RowsReturned != 1 || res.Stats.SegmentsScanned != 2 || res.Query != q {
		t.Fatalf("result = %+v", res)
	}
}

func TestClientQueryNoAuthNoOrg(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("x-lmql-project") != "" {
			t.Errorf("unexpected auth/project headers")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, ok := body["project"]; ok {
			t.Errorf("project sent without org")
		}
		_, _ = w.Write([]byte(`{"rows":[],"stats":{}}`))
	}))
	defer srv.Close()
	res, err := New(srv.URL, "").Query(context.Background(), `from spans()`)
	if err != nil || len(res.Rows) != 0 {
		t.Fatalf("res=%v err=%v", res, err)
	}
}

func TestClientQueryErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"Parse error","code":"PARSE_ERROR","details":"unexpected token"}`))
	}))
	defer srv.Close()
	_, err := New(srv.URL, "k").Query(context.Background(), `from spans() | bogus`)
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Status != 400 || apiErr.Code != "PARSE_ERROR" || apiErr.Details != "unexpected token" {
		t.Fatalf("err = %#v", err)
	}

	// Unscopable queries never reach the server.
	called := false
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv2.Close()
	if _, err := New(srv2.URL, "k").Query(context.Background(), "SELECT 1"); !errors.Is(err, ErrUnscopable) || called {
		t.Fatalf("err=%v called=%v", err, called)
	}
}
