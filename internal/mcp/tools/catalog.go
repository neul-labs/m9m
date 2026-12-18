package tools

import (
	"sort"
	"strings"

	"github.com/neul-labs/m9m/internal/mcp"
)

// ToolMeta is the per-tool metadata the MCP layer advertises: behavioural
// annotations, whether the tool is in the curated default set, and the
// legacy names it used to be called by (kept as callable aliases).
type ToolMeta struct {
	Title       string
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
	Default     bool
	Aliases     []string
}

// toolCatalog is the single source of truth for annotations and the
// default tool set. Names follow the Neul `<noun>_<verb>` convention.
var toolCatalog = map[string]ToolMeta{
	// Workflows
	"workflow_list":       {Title: "List workflows", ReadOnly: true, Default: true},
	"workflow_get":        {Title: "Get workflow", ReadOnly: true, Default: true},
	"workflow_create":     {Title: "Create workflow", Default: true},
	"workflow_update":     {Title: "Update workflow", Idempotent: true, Default: true},
	"workflow_delete":     {Title: "Delete workflow", Destructive: true, Default: true},
	"workflow_activate":   {Title: "Activate workflow", Idempotent: true, Default: true},
	"workflow_deactivate": {Title: "Deactivate workflow", Destructive: true, Idempotent: true, Default: true},
	"workflow_duplicate":  {Title: "Duplicate workflow"},
	"workflow_validate":   {Title: "Validate workflow", ReadOnly: true, Default: true},
	"workflow_import":     {Title: "Import n8n workflow JSON", Default: true},

	// Executions
	"execution_run":             {Title: "Run workflow (sync)", Default: true, OpenWorld: true},
	"execution_run_async":       {Title: "Run workflow (async)", Default: true, OpenWorld: true},
	"execution_get":             {Title: "Get execution", ReadOnly: true, Default: true},
	"execution_list":            {Title: "List executions", ReadOnly: true, Default: true},
	"execution_cancel":          {Title: "Cancel execution", Destructive: true, Default: true},
	"execution_retry":           {Title: "Retry execution", OpenWorld: true},
	"execution_wait":            {Title: "Wait for execution", ReadOnly: true, Default: true},
	"execution_logs_get":        {Title: "Get execution logs", ReadOnly: true, Default: true, Aliases: []string{"debug_execution_logs"}},
	"execution_node_output_get": {Title: "Get node output", ReadOnly: true, Aliases: []string{"debug_node_output"}},
	"execution_event_list":      {Title: "List execution events", ReadOnly: true, Aliases: []string{"debug_list_events"}},
	"execution_performance_get": {Title: "Get execution performance", ReadOnly: true, Aliases: []string{"debug_performance"}},
	"execution_status_get":      {Title: "Get live execution status", ReadOnly: true, Aliases: []string{"debug_live_status"}},

	// Nodes
	"node_list":          {Title: "List node types", ReadOnly: true, Default: true, Aliases: []string{"node_types_list"}},
	"node_get":           {Title: "Get node type", ReadOnly: true, Default: true, Aliases: []string{"node_type_get"}},
	"node_category_list": {Title: "List node categories", ReadOnly: true, Aliases: []string{"node_categories_list"}},
	"node_search":        {Title: "Search node types", ReadOnly: true, Default: true},

	// Direct actions (reach external services)
	"http_request":   {Title: "HTTP request", OpenWorld: true},
	"slack_send":     {Title: "Send Slack message", OpenWorld: true, Aliases: []string{"send_slack"}},
	"discord_send":   {Title: "Send Discord message", OpenWorld: true, Aliases: []string{"send_discord"}},
	"openai_chat":    {Title: "OpenAI completion", OpenWorld: true, Aliases: []string{"ai_openai"}},
	"anthropic_chat": {Title: "Anthropic completion", OpenWorld: true, Aliases: []string{"ai_anthropic"}},
	"data_transform": {Title: "Transform data", ReadOnly: true, Aliases: []string{"transform_data"}},

	// Plugins
	"plugin_create_js":   {Title: "Create JavaScript node plugin", Default: true},
	"plugin_create_rest": {Title: "Create REST node plugin"},
	"plugin_list":        {Title: "List plugins", ReadOnly: true, Default: true},
	"plugin_get":         {Title: "Get plugin", ReadOnly: true},
	"plugin_reload":      {Title: "Reload plugins", Idempotent: true},
	"plugin_delete":      {Title: "Delete plugin", Destructive: true},

	// Platform (required by the Neul MCP contract)
	"auth_status":  {Title: "Auth status", ReadOnly: true, Default: true},
	"traces_query": {Title: "Query traces (LMQL)", ReadOnly: true, Default: true, OpenWorld: true},
}

// MetaFor returns the catalog metadata for a tool. Unknown tools are
// treated conservatively: not read-only, not in the default set.
func MetaFor(name string) ToolMeta {
	if m, ok := toolCatalog[name]; ok {
		return m
	}
	return ToolMeta{Title: name}
}

// DefaultToolNames returns the curated default tool set, sorted.
func DefaultToolNames() []string {
	var names []string
	for name, m := range toolCatalog {
		if m.Default {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// Definition builds the advertised MCP definition for a tool.
func Definition(t Tool) mcp.Tool {
	m := MetaFor(t.Name())
	def := mcp.Tool{
		Name:         t.Name(),
		Title:        m.Title,
		Description:  t.Description(),
		InputSchema:  t.InputSchema(),
		OutputSchema: map[string]interface{}{"type": "object"},
		Annotations: &mcp.ToolAnnotations{
			Title:           m.Title,
			ReadOnlyHint:    m.ReadOnly,
			DestructiveHint: m.Destructive,
			IdempotentHint:  m.Idempotent || m.ReadOnly,
			OpenWorldHint:   m.OpenWorld,
		},
	}
	if os, ok := t.(interface{ OutputSchema() map[string]interface{} }); ok {
		def.OutputSchema = os.OutputSchema()
	}
	return def
}

// Selection decides which registered tools a server exposes.
type Selection struct {
	// Spec is "default", "all", or a comma-separated list of tool names
	// (legacy aliases accepted).
	Spec string
	// ReadOnly hides every tool that is not read-only.
	ReadOnly bool
}

// Allows reports whether the selection exposes the named tool.
func (s Selection) Allows(name string) bool {
	m := MetaFor(name)
	if s.ReadOnly && !m.ReadOnly {
		return false
	}
	spec := strings.TrimSpace(s.Spec)
	switch spec {
	case "", "default":
		return m.Default
	case "all":
		return true
	}
	for _, want := range strings.Split(spec, ",") {
		want = strings.TrimSpace(want)
		if want == name {
			return true
		}
		for _, a := range m.Aliases {
			if a == want {
				return true
			}
		}
	}
	return false
}
