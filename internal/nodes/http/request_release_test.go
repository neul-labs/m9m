package http

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/neul-labs/m9m/internal/model"
)

// releaseChecker sends requests on, and fails the test if the one before still
// has its body open or its timeout running.
type releaseChecker struct {
	t        *testing.T
	last     context.Context
	open     int
	requests int
}

type countedBody struct {
	io.ReadCloser
	checker *releaseChecker
}

func (b countedBody) Close() error {
	b.checker.open--
	return b.ReadCloser.Close()
}

func (c *releaseChecker) RoundTrip(req *http.Request) (*http.Response, error) {
	c.check()
	c.requests++
	c.last = req.Context()
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil {
		c.open++
		resp.Body = countedBody{resp.Body, c}
	}
	return resp, err
}

func (c *releaseChecker) check() {
	c.t.Helper()
	if c.open != 0 {
		c.t.Errorf("after %d requests, %d response bodies are open", c.requests, c.open)
	}
	if c.last != nil && c.last.Err() == nil {
		c.t.Errorf("after %d requests, the last one's timeout is still running", c.requests)
	}
}

func TestHTTPRequestNode_ReleasesEachItemsResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer server.Close()

	node := NewHTTPRequestNode()
	checker := &releaseChecker{t: t}
	node.client.Transport = checker

	items := make([]model.DataItem, 50)
	for i := range items {
		items[i] = model.DataItem{JSON: map[string]interface{}{}}
	}
	result, err := node.Execute(items, map[string]interface{}{
		"url":                   server.URL,
		"allowInternalRequests": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	checker.check()
	if len(result) != len(items) || checker.requests != len(items) {
		t.Fatalf("got %d results from %d requests, want %d", len(result), checker.requests, len(items))
	}
	for i, item := range result {
		if item.JSON["body"] != "ok" {
			t.Fatalf("item %d: body = %v", i, item.JSON["body"])
		}
	}
}
