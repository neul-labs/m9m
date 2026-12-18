package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/neul-labs/m9m/internal/lmstore"
)

func TestTraceQueryToolNotConfigured(t *testing.T) {
	r := NewRegistry()
	RegisterTraceTools(r, nil)
	tool, ok := r.Get("traces_query")
	if !ok {
		t.Fatal("traces_query not registered")
	}
	res, err := tool.Execute(context.Background(), map[string]interface{}{"query": "from spans()"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].Text, "M9M_LMSTORE_URL") || !strings.Contains(res.Content[0].Text, "--no-auth") {
		t.Fatalf("result = %+v", res)
	}
	if !MetaFor("traces_query").ReadOnly {
		t.Fatal("traces_query must be read-only")
	}
}

func TestTraceQueryToolRunsScopedQuery(t *testing.T) {
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent, _ = body["query"].(string)
		_, _ = w.Write([]byte(`{"rows":[{"n":1}],"stats":{"rows_returned":1,"segments_scanned":1,"execution_time_ms":1}}`))
	}))
	defer srv.Close()

	tool := NewTracesQueryTool(lmstore.New(srv.URL, "", lmstore.WithOrg("acme")))
	res, err := tool.Execute(context.Background(), map[string]interface{}{"query": "from spans()", "limit": float64(5000)})
	if err != nil || res.IsError {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if !strings.Contains(sent, `where span.service = "m9m"`) || !strings.Contains(sent, `project = "acme"`) || !strings.HasSuffix(sent, "| limit 1000") {
		t.Fatalf("query = %q", sent)
	}
	if res.StructuredContent == nil {
		t.Fatal("missing structured content")
	}

	res, _ = tool.Execute(context.Background(), map[string]interface{}{"query": "SELECT * FROM spans"})
	if !res.IsError {
		t.Fatal("SQL should be rejected")
	}
	res, _ = tool.Execute(context.Background(), map[string]interface{}{})
	if !res.IsError {
		t.Fatal("missing query should be an error")
	}
}
