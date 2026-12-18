// Package lmstore is a small client for LMStore's LMQL query API, used by the
// m9m MCP `traces_query` tool.
//
// Endpoint (goodput-dev/lmstore, crates/lmql-server/src/api/{mod,query}.rs):
//
//	POST {baseURL}/query
//	Authorization: Bearer <api key>      (or X-API-Key; omitted when empty, for `lmstore server --no-auth`)
//	x-lmql-project: <project>            (optional; same as body "project")
//	{"query": "<lmql>", "timeout_ms": 30000, "project": "<project>"}
//	-> 200 {"rows": [...], "stats": {"rows_returned", "segments_scanned", "execution_time_ms"}}
//	-> 4xx/5xx {"error": "...", "code": "PARSE_ERROR|...", "details": "..."}
//
// # Scoping
//
// The query API has no service filter parameter, so the client rewrites the
// LMQL source stage (see ScopeQuery):
//
//   - `from spans(...)` becomes `from spans(...) | where span.service = "m9m"`.
//   - `from traces(...)` becomes `from spans(...) | where span.service = "m9m" | toTraces`,
//     so traces are built only from m9m's spans.
//   - With an org, the source gets `project = "<org>"` and the request carries
//     the same project in the body and x-lmql-project header; a query naming a
//     different project is rejected. LMStore also enforces this server-side for
//     project-scoped API keys.
//   - SQL queries (`SELECT ...`), `diff` queries, events/metrics sources and
//     queries with more than one `from` are rejected, since they cannot be
//     scoped reliably.
package lmstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ServiceName is the service.name every query is restricted to.
const ServiceName = "m9m"

// DefaultTimeout is the server-side query timeout requested.
const DefaultTimeout = 30 * time.Second

// Client queries LMStore.
type Client struct {
	baseURL    string
	apiKey     string
	org        string
	service    string
	timeout    time.Duration
	httpClient *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithOrg scopes every query to the LMStore project of this Neul org.
func WithOrg(org string) Option { return func(c *Client) { c.org = strings.TrimSpace(org) } }

// WithHTTPClient sets the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.httpClient = h } }

// WithTimeout sets the server-side query timeout.
func WithTimeout(d time.Duration) Option { return func(c *Client) { c.timeout = d } }

// New returns a client for the LMStore HTTP API at baseURL (e.g.
// http://localhost:8080). apiKey may be empty for `lmstore server --no-auth`.
func New(baseURL, apiKey string, opts ...Option) *Client {
	c := &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:     strings.TrimSpace(apiKey),
		service:    ServiceName,
		timeout:    DefaultTimeout,
		httpClient: &http.Client{Timeout: DefaultTimeout + 5*time.Second},
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Org returns the org the client is scoped to, if any.
func (c *Client) Org() string { return c.org }

// Stats are LMStore's query execution statistics.
type Stats struct {
	RowsReturned    int   `json:"rows_returned"`
	SegmentsScanned int   `json:"segments_scanned"`
	ExecutionTimeMS int64 `json:"execution_time_ms"`
}

// Result is a query response.
type Result struct {
	// Query is the scoped LMQL that was actually executed.
	Query string            `json:"query"`
	Rows  []json.RawMessage `json:"rows"`
	Stats Stats             `json:"stats"`
}

// Error is an error response from LMStore.
type Error struct {
	Status  int    `json:"-"`
	Message string `json:"error"`
	Code    string `json:"code"`
	Details string `json:"details,omitempty"`
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("lmstore: %s (HTTP %d", e.Message, e.Status)
	if e.Code != "" {
		msg += ", " + e.Code
	}
	msg += ")"
	if e.Details != "" {
		msg += ": " + e.Details
	}
	return msg
}

// Query runs an LMQL query scoped to service.name = "m9m" (and the org's
// project, if set).
func (c *Client) Query(ctx context.Context, lmql string) (*Result, error) {
	return c.QueryLimit(ctx, lmql, 0)
}

// QueryLimit is Query with an extra `| limit n` stage when n > 0.
func (c *Client) QueryLimit(ctx context.Context, lmql string, limit int) (*Result, error) {
	scoped, err := ScopeQuery(lmql, c.service, c.org, limit)
	if err != nil {
		return nil, err
	}

	body := map[string]any{"query": scoped, "timeout_ms": c.timeout.Milliseconds()}
	if c.org != "" {
		body["project"] = c.org
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/query", bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("lmstore: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	if c.org != "" {
		req.Header.Set("x-lmql-project", c.org)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("lmstore: query %s: %w", c.baseURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("lmstore: read response: %w", err)
	}

	if resp.StatusCode/100 != 2 {
		apiErr := &Error{Status: resp.StatusCode}
		if json.Unmarshal(data, apiErr) != nil || apiErr.Message == "" {
			apiErr.Message = strings.TrimSpace(string(data))
			if apiErr.Message == "" {
				apiErr.Message = http.StatusText(resp.StatusCode)
			}
		}
		return nil, apiErr
	}

	var out Result
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("lmstore: decode response: %w", err)
	}
	if out.Rows == nil {
		out.Rows = []json.RawMessage{}
	}
	out.Query = scoped
	return &out, nil
}
