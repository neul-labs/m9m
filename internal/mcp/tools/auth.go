package tools

import (
	"context"
	"fmt"

	"github.com/neul-labs/m9m/internal/mcp"
)

// AuthStatus is what auth_status reports. It never carries tokens.
type AuthStatus struct {
	Profile   string `json:"profile"`
	Kind      string `json:"kind"` // local | cloud | self-hosted | env
	Backend   string `json:"backend"`
	APIURL    string `json:"apiUrl,omitempty"`
	Issuer    string `json:"issuer,omitempty"`
	Org       string `json:"org,omitempty"`
	Subject   string `json:"sub,omitempty"`
	LoggedIn  bool   `json:"loggedIn"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	Hint      string `json:"hint,omitempty"`
}

// AuthStatusFunc produces the current status.
type AuthStatusFunc func(ctx context.Context) AuthStatus

// AuthStatusTool reports the active profile and login state.
type AuthStatusTool struct {
	*BaseTool
	status AuthStatusFunc
}

// NewAuthStatusTool creates the auth_status tool.
func NewAuthStatusTool(status AuthStatusFunc) *AuthStatusTool {
	return &AuthStatusTool{
		BaseTool: NewBaseTool(
			"auth_status",
			"Show which m9m profile this MCP server uses (local or cloud), the org, and whether you are logged in. Never returns tokens. To switch, the user runs `m9m login` / `m9m use <profile>` and restarts the MCP server.",
			ObjectSchema(map[string]interface{}{}, nil),
		),
		status: status,
	}
}

// Execute reports the status.
func (t *AuthStatusTool) Execute(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	st := t.status(ctx)
	res := mcp.SuccessJSON(st)
	summary := fmt.Sprintf("profile=%s backend=%s loggedIn=%v", st.Profile, st.Backend, st.LoggedIn)
	if st.Org != "" {
		summary += " org=" + st.Org
	}
	res.Content = append([]mcp.ContentBlock{mcp.TextContent(summary)}, res.Content...)
	return res, nil
}

// RegisterAuthTools registers auth_status.
func RegisterAuthTools(registry *Registry, status AuthStatusFunc) {
	registry.Register(NewAuthStatusTool(status))
}
