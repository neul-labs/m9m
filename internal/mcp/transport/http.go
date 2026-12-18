package transport

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/neul-labs/m9m/internal/mcp"
)

// maxHTTPBody bounds a single JSON-RPC message over HTTP.
const maxHTTPBody = 8 << 20

// ServerResolver returns the MCP server that should answer a request,
// typically one per tenant derived from the authenticated request context.
type ServerResolver func(r *http.Request) (*mcp.Server, error)

// HTTPOptions configures the streamable HTTP transport.
type HTTPOptions struct {
	// AllowedOrigins lists browser origins that may call the endpoint.
	// Requests without an Origin header (CLIs, Claude Code, Codex) are
	// always allowed; any other Origin is rejected to stop DNS rebinding.
	AllowedOrigins []string
}

// NewHTTPHandler serves MCP's streamable HTTP transport (2025-06-18) in its
// stateless JSON-response form:
//
//   - POST a single JSON-RPC request: 200 with an application/json response.
//   - POST a notification or response: 202 Accepted, no body.
//   - GET: 405, since this server never opens a server-to-client SSE stream.
//   - DELETE: 204; sessions hold no server-side state.
//
// An Mcp-Session-Id is issued on initialize for clients that expect one.
func NewHTTPHandler(resolve ServerResolver, opts HTTPOptions) http.Handler {
	allowed := map[string]bool{}
	for _, o := range opts.AllowedOrigins {
		allowed[strings.TrimRight(o, "/")] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && !allowed[strings.TrimRight(origin, "/")] {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
		if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !supportedVersion(v) {
			http.Error(w, "unsupported MCP-Protocol-Version: "+v, http.StatusBadRequest)
			return
		}
		switch r.Method {
		case http.MethodPost:
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			w.Header().Set("Allow", "POST, DELETE")
			http.Error(w, "this MCP endpoint does not offer an SSE stream; POST JSON-RPC messages", http.StatusMethodNotAllowed)
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, maxHTTPBody+1))
		if err != nil || len(body) > maxHTTPBody {
			writeRPCError(w, nil, mcp.ErrCodeInvalidRequest, "request body too large or unreadable")
			return
		}
		var req mcp.Request
		if err := json.Unmarshal(body, &req); err != nil {
			writeRPCError(w, nil, mcp.ErrCodeParseError, "parse error: "+err.Error())
			return
		}
		// A JSON-RPC response from the client (this server never sends
		// requests) or a notification: acknowledge without a body.
		if req.Method == "" || req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		server, err := resolve(r)
		if err != nil {
			writeRPCError(w, req.ID, mcp.ErrCodeInternal, err.Error())
			return
		}
		resp := server.HandleRequest(r.Context(), &req)
		if resp == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", newSessionID())
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
}

func supportedVersion(v string) bool {
	for _, s := range mcp.SupportedProtocolVersions {
		if s == v {
			return true
		}
	}
	return false
}

func writeRPCError(w http.ResponseWriter, id interface{}, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(&mcp.Response{JSONRPC: mcp.JSONRPCVersion, ID: id, Error: mcp.NewError(code, msg, nil)})
}

func newSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
